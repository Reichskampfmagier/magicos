package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/godbus/dbus/v5"
)

// Состояние архива arkancrypt у себя не хранит: каждый раз оно берётся из
// udisks2 — есть ли loop-устройство с файлом архива (BackingFile),
// расшифровано ли оно, смонтировано ли и куда.

// stage — насколько архив открыт.
type stage int

const (
	stClosed   stage = iota // loop-устройства нет
	stLoop                  // loop есть, но заперт (полусостояние)
	stUnlocked              // расшифрован, но не смонтирован (полусостояние)
	stMounted               // открыт
)

// archState — что udisks2 знает об архиве.
type archState struct {
	Stage  stage
	Loop   dbus.ObjectPath
	Clear  dbus.ObjectPath
	Mount  string // точка монтирования
	Device string // /dev/loopN
	UUID   string // файловая система внутри (для здоровья: /sys/fs/btrfs)
	Other  bool   // loop подключил другой пользователь
}

// half — полусостояние после сбоя или убитого процесса.
func (s archState) half() bool { return s.Stage == stLoop || s.Stage == stUnlocked }

type managed = map[dbus.ObjectPath]map[string]map[string]dbus.Variant

func (u udisks) objects() (managed, error) {
	var objs managed
	err := u.obj("/org/freedesktop/UDisks2").Call(
		"org.freedesktop.DBus.ObjectManager.GetManagedObjects", 0).Store(&objs)
	return objs, err
}

func bytesProp(v dbus.Variant) string {
	b, _ := v.Value().([]byte)
	return strings.TrimRight(string(b), "\x00")
}

// find — состояние архива с файлом path.
func (u udisks) find(path string) (archState, error) {
	objs, err := u.objects()
	if err != nil {
		return archState{}, err
	}
	return findIn(objs, path, uint32(os.Getuid())), nil
}

// findIn — состояние архива по списку объектов udisks2 (отдельно — для тестов).
func findIn(objs managed, path string, uid uint32) archState {
	var s archState
	for p, ifs := range objs {
		loop, ok := ifs[ifLoop]
		if !ok || bytesProp(loop["BackingFile"]) != path {
			continue
		}
		s.Stage, s.Loop = stLoop, p
		s.Device = bytesProp(ifs[ifBlock]["Device"])
		if by, ok := loop["SetupByUID"].Value().(uint32); ok && by != uid {
			s.Other = true
		}
		break
	}
	if s.Loop == "" {
		return s
	}
	for p, ifs := range objs {
		b, ok := ifs[ifBlock]
		if !ok {
			continue
		}
		if back, _ := b["CryptoBackingDevice"].Value().(dbus.ObjectPath); back != s.Loop {
			continue
		}
		s.Stage, s.Clear = stUnlocked, p
		s.UUID, _ = b["IdUUID"].Value().(string)
		if fs, ok := ifs[ifFS]; ok {
			if mps, _ := fs["MountPoints"].Value().([][]byte); len(mps) > 0 {
				s.Stage, s.Mount = stMounted, strings.TrimRight(string(mps[0]), "\x00")
			}
		}
		break
	}
	return s
}

// Ошибки открытия и закрытия — словом.
var (
	errWrongPass  = errors.New("wrong password")
	errNoArchive  = errors.New("no archive")
	errOtherUser  = errors.New("used by another user")
	errLowSpace   = errors.New("low space in home")
	errHeldOthers = errors.New("held by another user")
)

// wrongPass — udisks2 (libblockdev) не смог открыть LUKS этим паролем.
func wrongPass(err error) bool {
	msg := err.Error()
	for _, s := range []string{"Operation not permitted", "No key available", "incorrect passphrase", "Incorrect passphrase"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// open доводит архив до открытого состояния с любого места: подключает
// файл (если loop ещё нет — второго не создаёт никогда), расшифровывает
// (pass нужен, только если заперто), монтирует, готовит папки и ссылки.
// Если loop подключили здесь же, а пароль не подошёл, — loop убирается:
// архив остаётся закрытым, а не полуоткрытым.
func (u udisks) open(p paths, pass []byte) (s archState, err error) {
	s, err = u.find(p.Archive())
	if err != nil {
		return s, err
	}
	if s.Other {
		return s, errOtherUser
	}
	if s.Stage == stClosed {
		if !p.exists() {
			return s, errNoArchive
		}
		if free, err := freeSpace(p.Data); err == nil && free < MinFree {
			return s, errLowSpace
		}
		f, err := os.OpenFile(p.Archive(), os.O_RDWR, 0)
		if err != nil {
			return s, err
		}
		loop, err := u.loopSetup(f)
		f.Close()
		if err != nil {
			return s, fmt.Errorf("loop: %w", err)
		}
		s.Stage, s.Loop = stLoop, loop
		defer func() {
			if err != nil && s.Stage == stLoop {
				u.obj(loop).Call(ifLoop+".Delete", interactive, opts{})
				s = archState{}
			}
		}()
	}
	if s.Stage == stLoop {
		if len(pass) == 0 {
			return s, errWrongPass
		}
		// keyfile_contents — ровно эти байты, как cryptsetup --key-file=-.
		// discard — возврат места: btrfs → LUKS → loop → файл.
		unlock := func(secret []byte) (dbus.ObjectPath, error) {
			var clear dbus.ObjectPath
			err := u.obj(s.Loop).Call(ifEncrypted+".Unlock", interactive, "", opts{
				"keyfile_contents": dbus.MakeVariant(secret),
				"discard":          dbus.MakeVariant(true),
			}).Store(&clear)
			if err != nil && wrongPass(err) {
				err = errWrongPass
			}
			return clear, err
		}
		clear, err := unlock(pass)
		if errors.Is(err, errWrongPass) {
			// Ключ восстановления, набранный не в точной записи (строчными,
			// без дефисов), — ещё раз в точной.
			if key := recoveryForm(pass); key != nil && !bytes.Equal(key, pass) {
				clear, err = unlock(key)
				for i := range key {
					key[i] = 0 // clear здесь — путь, а не встроенная функция
				}
			}
		}
		if err != nil {
			return s, err
		}
		s.Stage, s.Clear = stUnlocked, clear
	}
	if s.Stage == stUnlocked {
		var where string
		if err := u.obj(s.Clear).Call(ifFS+".Mount", interactive, opts{}).Store(&where); err != nil {
			return s, err
		}
		s.Stage, s.Mount = stMounted, where
	}
	return s, prepareInside(p, s.Mount)
}

// prepareInside — папки внутри открытого архива и ссылки на них.
func prepareInside(p paths, mount string) error {
	for _, d := range []string{"depot", "lagezentrum"} {
		if err := os.MkdirAll(filepath.Join(mount, d), 0o700); err != nil {
			return err
		}
	}
	if err := linkMount(p, mount); err != nil {
		return err
	}
	if err := linkDepot(p); err != nil && !errors.Is(err, errDepotTaken) {
		return err
	}
	return nil
}

// close доводит архив до закрытого состояния с любого места.
func (u udisks) close(p paths) (archState, error) {
	s, err := u.find(p.Archive())
	if err != nil || s.Stage == stClosed {
		return s, err
	}
	if s.Other {
		return s, errOtherUser
	}
	if err := u.shutdown(s.Loop); err != nil {
		if isDBus(err, udisksErr+"DeviceBusy") {
			return s, errBusy
		}
		return s, err
	}
	return archState{}, nil
}

var errBusy = errors.New("busy")
