package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/godbus/dbus/v5"
)

// Архив — LUKS2 в файле. Подключение файла как диска (loop), шифрование,
// файловая система и монтирование — всё через udisks2 по D-Bus, без
// cryptsetup и без своего кода с root. Права проверяет polkit: то, что
// требует пароля системы (loop-setup, take-ownership), он спрашивает у
// нашего агента (internal/polkit), а мы — у строки окна.
//
// Пароль архива уходит в udisks2 только как байты ('ay') внутри вызова
// D-Bus: без перевода строки, не через аргументы команд и не через файлы.

const (
	udisksDest    = "org.freedesktop.UDisks2"
	udisksManager = "/org/freedesktop/UDisks2/Manager"
	udisksErr     = "org.freedesktop.UDisks2.Error."

	ifManager   = "org.freedesktop.UDisks2.Manager"
	ifBlock     = "org.freedesktop.UDisks2.Block"
	ifLoop      = "org.freedesktop.UDisks2.Loop"
	ifEncrypted = "org.freedesktop.UDisks2.Encrypted"
	ifFS        = "org.freedesktop.UDisks2.Filesystem"

	// Действия polkit, на которые наш агент отвечает паролем системы.
	actLoopSetup     = "org.freedesktop.udisks2.loop-setup"
	actTakeOwnership = "org.freedesktop.udisks2.filesystem-take-ownership"
)

// Label — метка файловой системы и заголовка LUKS. Точку монтирования
// udisks2 строит из неё (/run/media/$USER/arkancrypt), но путь всегда
// берём из MountPoints: при совпадении меток udisks2 добавит цифру.
const Label = "arkancrypt"

// Сложность Argon2id: время открытия на этой машине. Память (до 1 ГБ) и
// потоки (до 4) cryptsetup подбирает сам при создании.
const pbkdfTimeMs = 5000

type opts = map[string]dbus.Variant

// interactive — polkit может спросить пароль системы у нашего агента.
const interactive = dbus.FlagAllowInteractiveAuthorization

type udisks struct{ conn *dbus.Conn }

func (u udisks) obj(p dbus.ObjectPath) dbus.BusObject { return u.conn.Object(udisksDest, p) }

// loopSetup подключает открытый файл архива как loop-устройство и
// возвращает его объект. Разделы на нём не ищем: там LUKS целиком.
func (u udisks) loopSetup(f *os.File) (dbus.ObjectPath, error) {
	var p dbus.ObjectPath
	err := u.obj(udisksManager).Call(ifManager+".LoopSetup", interactive,
		dbus.UnixFD(f.Fd()), opts{"no-part-scan": dbus.MakeVariant(true)}).Store(&p)
	return p, err
}

// format шифрует устройство (LUKS2, Argon2id) и создаёт внутри btrfs.
// take-ownership: без него корень новой файловой системы принадлежит
// root, и писать в неё нельзя.
func (u udisks) format(dev dbus.ObjectPath, pass []byte) error {
	return u.obj(dev).Call(ifBlock+".Format", interactive, "btrfs", opts{
		"label":              dbus.MakeVariant(Label),
		"take-ownership":     dbus.MakeVariant(true),
		"encrypt.passphrase": dbus.MakeVariant(pass),
		"encrypt.type":       dbus.MakeVariant("luks2"),
		"encrypt.label":      dbus.MakeVariant(Label),
		"encrypt.pbkdf":      dbus.MakeVariant("argon2id"),
		"encrypt.time":       dbus.MakeVariant(uint32(pbkdfTimeMs)),
	}).Err
}

// cleartext — расшифрованное устройство поверх dev ("/" — заперто).
func (u udisks) cleartext(dev dbus.ObjectPath) dbus.ObjectPath {
	v, err := u.obj(dev).GetProperty(ifEncrypted + ".CleartextDevice")
	if err != nil {
		return "/"
	}
	p, _ := v.Value().(dbus.ObjectPath)
	if p == "" {
		return "/"
	}
	return p
}

// mountPoints — куда смонтировано устройство.
func (u udisks) mountPoints(dev dbus.ObjectPath) []string {
	v, err := u.obj(dev).GetProperty(ifFS + ".MountPoints")
	if err != nil {
		return nil
	}
	raw, _ := v.Value().([][]byte)
	var res []string
	for _, b := range raw {
		res = append(res, strings.TrimRight(string(b), "\x00"))
	}
	return res
}

// shutdown закрывает всё поверх loop-устройства и само устройство:
// отмонтировать → запереть → отключить. Ленивого отмонтирования нет
// никогда: архив выглядел бы закрытым, а ключ оставался бы в ядре.
func (u udisks) shutdown(loop dbus.ObjectPath) error {
	if clear := u.cleartext(loop); clear != "/" {
		if len(u.mountPoints(clear)) > 0 {
			if err := u.obj(clear).Call(ifFS+".Unmount", interactive, opts{}).Err; err != nil {
				return err
			}
		}
		if err := u.obj(loop).Call(ifEncrypted+".Lock", interactive, opts{}).Err; err != nil {
			return err
		}
	}
	err := u.obj(loop).Call(ifLoop+".Delete", interactive, opts{}).Err
	if isDBus(err, "org.freedesktop.DBus.Error.UnknownObject", "org.freedesktop.DBus.Error.UnknownMethod") {
		return nil // loop уже убран ядром (autoclear)
	}
	return err
}

func isDBus(err error, names ...string) bool {
	var de dbus.Error
	if !errors.As(err, &de) {
		return false
	}
	for _, n := range names {
		if de.Name == n {
			return true
		}
	}
	return false
}

// describe переводит ошибку udisks2 в короткую подпись.
func describe(err error) string {
	var de dbus.Error
	if errors.As(err, &de) {
		switch strings.TrimPrefix(de.Name, udisksErr) {
		case "NotAuthorizedDismissed":
			return "canceled"
		case "NotAuthorized", "NotAuthorizedCanObtain":
			return "not allowed"
		case "DeviceBusy":
			return "busy"
		}
	}
	return "failed · " + firstLine(err.Error())
}

// createArchive — всё создание: папка, пустой разреженный файл, loop,
// Format, закрытие. Если что-то не вышло, файл, созданный здесь же,
// удаляется: недоделанный архив не нужен никому. Существующий архив не
// трогается (errExists ещё до loop).
func createArchive(u udisks, p paths, pass []byte) (err error) {
	if _, err := prepareData(p.Data); err != nil {
		return err
	}
	f, err := newArchive(p.Archive())
	if err != nil {
		return err
	}
	defer f.Close()
	loop := dbus.ObjectPath("")
	formatted := false
	defer func() {
		if err == nil || formatted {
			return // готовый архив не удаляем, даже если не удалось его закрыть
		}
		if loop != "" {
			u.shutdown(loop)
		}
		os.Remove(p.Archive())
	}()

	if loop, err = u.loopSetup(f); err != nil {
		return fmt.Errorf("loop: %w", err)
	}
	if err = u.format(loop, pass); err != nil {
		return err
	}
	formatted = true
	return u.shutdown(loop)
}
