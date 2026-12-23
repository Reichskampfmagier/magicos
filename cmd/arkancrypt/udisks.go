package main

import (
	"os"
	"path/filepath"
	"strings"
	"time"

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
	ifPartition = "org.freedesktop.UDisks2.Partition"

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

// Сколько ждать: ReadyWait — пока udev опознает новое устройство и udisks2
// покажет, что с ним можно делать; BusyWait — пока udev и другие отпустят
// устройство, с которого только что сняли файловую систему. Переменные — для
// тестов.
var (
	ReadyWait = 5 * time.Second
	BusyWait  = 3 * time.Second
)

// call — действие над только что появившимся устройством: udisks2 ещё не
// знает, что на нём, — повторить.
func (u udisks) call(dev dbus.ObjectPath, method string, args ...any) *dbus.Call {
	for deadline := time.Now().Add(ReadyWait); ; time.Sleep(50 * time.Millisecond) {
		c := u.obj(dev).Call(method, interactive, args...)
		if !notThere(c.Err) || time.Now().After(deadline) {
			return c
		}
	}
}

// patient — действие над устройством, которое ещё мгновение может быть
// занято.
func patient(do func() error) error {
	for deadline := time.Now().Add(BusyWait); ; time.Sleep(100 * time.Millisecond) {
		err := do()
		if !isBusy(err) || time.Now().After(deadline) {
			return err
		}
	}
}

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
	return u.call(dev, ifBlock+".Format", "btrfs", opts{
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
func (u udisks) cleartext(dev dbus.ObjectPath) (dbus.ObjectPath, error) {
	v, err := u.obj(dev).GetProperty(ifEncrypted + ".CleartextDevice")
	if notThere(err) || isDBus(err, "org.freedesktop.DBus.Error.InvalidArgs") {
		return "/", nil // на устройстве нет LUKS — расшифровывать нечего
	}
	if err != nil {
		return "", err
	}
	if p, _ := v.Value().(dbus.ObjectPath); p != "" {
		return p, nil
	}
	return "/", nil
}

// mountPoints — куда смонтировано устройство.
func (u udisks) mountPoints(dev dbus.ObjectPath) ([]string, error) {
	v, err := u.obj(dev).GetProperty(ifFS + ".MountPoints")
	if notThere(err) || isDBus(err, "org.freedesktop.DBus.Error.InvalidArgs") {
		return nil, nil // на устройстве нет файловой системы
	}
	if err != nil {
		return nil, err
	}
	raw, _ := v.Value().([][]byte)
	var res []string
	for _, b := range raw {
		res = append(res, strings.TrimRight(string(b), "\x00"))
	}
	return res, nil
}

// shutdown закрывает всё поверх loop-устройства и само устройство:
// отмонтировать (отовсюду) → запереть → отключить. Ленивого отмонтирования
// нет никогда: архив выглядел бы закрытым, а ключ оставался бы в ядре. Не
// ясно, расшифровано ли устройство, — не отключается: ядро ответило бы
// «готово» и на расшифрованное.
func (u udisks) shutdown(loop dbus.ObjectPath) error {
	opened, err := u.cleartext(loop)
	if err != nil {
		return err
	}
	if opened != "/" {
		for range 16 { // одно отмонтирование — одна точка; столько их не бывает
			points, err := u.mountPoints(opened)
			if err != nil {
				return err
			}
			if len(points) == 0 {
				break
			}
			err = u.obj(opened).Call(ifFS+".Unmount", interactive, opts{}).Err
			if isDBus(err, udisksErr+"NotMounted") {
				break
			}
			if err != nil {
				return err
			}
		}
		if err := patient(func() error { return u.obj(loop).Call(ifEncrypted+".Lock", interactive, opts{}).Err }); err != nil {
			if now, cerr := u.cleartext(loop); cerr != nil || now != "/" {
				return err
			}
		}
	}
	err = patient(func() error { return u.obj(loop).Call(ifLoop+".Delete", interactive, opts{}).Err })
	if notThere(err) {
		return nil // loop уже убран ядром (autoclear)
	}
	return err
}

// createArchive — всё создание: папка, пустой разреженный файл под временным
// именем, loop, Format, закрытие, и только тогда — на место архива.
// Существующий архив не трогается. Не вышло — от нового не остаётся ничего.
func createArchive(u udisks, p paths, pass []byte) (err error) {
	if p.exists() {
		return errExists
	}
	if looksLikeKey(pass) {
		return errPassIsKey
	}
	if _, err := prepareData(p.Data); err != nil {
		return err
	}
	sweep(u, p)
	if free, err := freeSpace(p.Data); err == nil && free < MinFree {
		return lowSpace(MinFree)
	}
	tmp := filepath.Join(p.Data, newPrefix+time.Now().Format("20060102-150405"))
	f, err := newArchive(tmp)
	if err != nil {
		return err
	}
	defer f.Close()
	defer func() {
		if err != nil {
			os.Remove(tmp)
		}
	}()
	loop, err := u.loopSetup(f)
	if err != nil {
		return err
	}
	if err := u.format(loop, pass); err != nil {
		u.shutdown(loop)
		return err
	}
	// Архив готов: даже если отключить его сейчас не дают, он встаёт на место —
	// окно покажет его полуоткрытым, и закрыть можно будет ещё раз.
	closeErr := u.shutdown(loop)
	if err := f.Sync(); err != nil {
		return err
	}
	if err := install(tmp, p.Archive()); err != nil {
		return err
	}
	if closeErr != nil {
		return plainf("created, but still open · %s", explain(closeErr))
	}
	return nil
}

// sweep убирает брошенное убитым arkancrypt: недоделанные архивы (вместе с их
// loop-устройствами) и недоставшиеся из бэкапа. Только под замком: иначе это
// может быть чужая работа.
func sweep(u udisks, p paths) {
	left, _ := os.ReadDir(p.Data)
	for _, e := range left {
		path := filepath.Join(p.Data, e.Name())
		switch {
		case strings.HasPrefix(e.Name(), newPrefix):
			if u.conn != nil {
				s, err := u.find(path)
				if err != nil {
					continue
				}
				for _, loop := range s.Own {
					u.shutdown(loop)
				}
			}
			os.Remove(path)
		case strings.HasPrefix(e.Name(), restorePrefix):
			os.RemoveAll(path)
		}
	}
}
