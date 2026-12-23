package main

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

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

// archState — что udisks2 знает об архиве. Loop-устройств с одним файлом
// может быть несколько (подключили руками): здесь — то, что открыто дальше
// всех, своё важнее чужого.
type archState struct {
	Stage  stage
	Loop   dbus.ObjectPath
	Clear  dbus.ObjectPath
	Mount  string            // точка монтирования
	Device string            // /dev/loopN
	Names  []string          // имена расшифрованного устройства (/dev/dm-N, /dev/mapper/…)
	UUID   string            // файловая система внутри (для здоровья: /sys/fs/btrfs)
	Other  bool              // loop подключил другой пользователь
	Gone   bool              // файл архива удалили, пока он открыт
	Own    []dbus.ObjectPath // все свои loop с этим файлом: закрыть надо каждый
}

// half — полусостояние после сбоя или убитого процесса.
func (s archState) half() bool { return s.Stage == stLoop || s.Stage == stUnlocked }

type managed = map[dbus.ObjectPath]map[string]map[string]dbus.Variant

// FindWait — сколько ждать ответа udisks2 о состоянии.
const FindWait = 10 * time.Second

func (u udisks) objects() (managed, error) {
	ctx, cancel := context.WithTimeout(context.Background(), FindWait)
	defer cancel()
	var objs managed
	err := u.obj("/org/freedesktop/UDisks2").CallWithContext(ctx,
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

// loopFile — файл за loop-устройством dev, как его называет ядро: настоящим
// именем без ссылок, нынешним (udisks2 помнит имя на момент подключения) и с
// « (deleted)», если файл удалили. "" — не узнать. Переменная — для тестов.
var loopFile = func(dev string) string {
	b, err := os.ReadFile(filepath.Join("/sys/class/block", filepath.Base(dev), "loop/backing_file"))
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(string(b), "\n")
}

// archiveMatcher — за каким loop стоит файл path, сколько бы ссылок ни было
// по дороге к нему; gone — этот файл уже удалён.
func archiveMatcher(path string) func(backing string) (mine, gone bool) {
	real := realName(path)
	want, _ := os.Stat(path)
	return func(backing string) (bool, bool) {
		if backing == "" {
			return false, false
		}
		if backing == path || backing == real {
			return true, false
		}
		if name, ok := strings.CutSuffix(backing, " (deleted)"); ok && (name == path || name == real) {
			return true, true
		}
		if want != nil {
			if fi, err := os.Stat(backing); err == nil && os.SameFile(fi, want) {
				return true, false
			}
		}
		return false, false
	}
}

// findIn — состояние архива по списку объектов udisks2 (отдельно — для тестов).
func findIn(objs managed, path string, uid uint32) archState {
	match := archiveMatcher(path)
	clear := map[dbus.ObjectPath]dbus.ObjectPath{} // loop → расшифрованное поверх него
	for p, ifs := range objs {
		if back, _ := ifs[ifBlock]["CryptoBackingDevice"].Value().(dbus.ObjectPath); back != "" && back != "/" {
			clear[back] = p
		}
	}
	var best archState
	var own []dbus.ObjectPath
	for _, p := range slices.Sorted(maps.Keys(objs)) {
		loop, ok := objs[p][ifLoop]
		if !ok {
			continue
		}
		s := archState{Stage: stLoop, Loop: p, Device: bytesProp(objs[p][ifBlock]["Device"])}
		backing := loopFile(s.Device)
		if backing == "" {
			backing = bytesProp(loop["BackingFile"])
		}
		if ok, s.Gone = match(backing); !ok {
			continue
		}
		if by, ok := loop["SetupByUID"].Value().(uint32); ok && by != uid {
			s.Other = true
		} else {
			own = append(own, p)
		}
		if c, ok := clear[p]; ok {
			s.Stage, s.Clear = stUnlocked, c
			s.UUID, _ = objs[c][ifBlock]["IdUUID"].Value().(string)
			for _, name := range []string{"Device", "PreferredDevice"} {
				if dev := bytesProp(objs[c][ifBlock][name]); dev != "" {
					s.Names = append(s.Names, dev)
				}
			}
			if mps, _ := objs[c][ifFS]["MountPoints"].Value().([][]byte); len(mps) > 0 {
				s.Stage, s.Mount = stMounted, strings.TrimRight(string(mps[0]), "\x00")
			}
		}
		if best.Loop == "" || (best.Other && !s.Other) || (best.Other == s.Other && s.Stage > best.Stage) {
			best = s
		}
	}
	best.Own = own
	return best
}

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
//
// Не вышло на любом шаге — пароль не подошёл, не смонтировалось, отменили
// (ctx) — закрывается всё, что успело открыться: полуоткрытым, с ключом в
// памяти, архив не остаётся. Служба автозакрытия запускается до
// расшифровки: убьют arkancrypt посередине — закроет она.
func (u udisks) open(ctx context.Context, p paths, pass []byte) (s archState, err error) {
	s, err = u.find(p.Archive())
	if err != nil {
		return s, err
	}
	if s.Other {
		return s, errOtherUser
	}
	if s.Stage == stMounted {
		return s, prepareInside(p, s.Mount)
	}
	if s.Stage < stUnlocked && len(pass) == 0 {
		return s, errWrongPass
	}
	alarm, _ := lastAlarm(p)
	startWatch()
	defer func() {
		if err == nil {
			startWatch() // не вышла ли служба, пока архив ещё был закрыт
			return
		}
		if s.Loop != "" {
			u.shutdown(s.Loop)
		}
		if now, ferr := u.find(p.Archive()); ferr == nil {
			s = now
		}
	}()
	step := func() error {
		if now, _ := lastAlarm(p); ctx.Err() != nil || !now.Equal(alarm) {
			return errCanceled // отменили, или за это время нажали тревожную кнопку
		}
		return nil
	}
	if s.Stage == stClosed {
		if err := openable(p); err != nil {
			return s, err
		}
		f, err := os.OpenFile(p.Archive(), os.O_RDWR, 0)
		if err != nil {
			return s, err
		}
		loop, err := u.loopSetup(f)
		f.Close()
		if err != nil {
			return s, err
		}
		s.Stage, s.Loop = stLoop, loop
	}
	if err := step(); err != nil {
		return s, err
	}
	if s.Stage == stLoop {
		if s.Clear, err = u.unlock(p.Archive(), s.Loop, pass); err != nil {
			return s, err
		}
		s.Stage = stUnlocked
	}
	if err := step(); err != nil {
		return s, err
	}
	var where string
	err = u.call(s.Clear, ifFS+".Mount", opts{}).Store(&where)
	if isDBus(err, udisksErr+"AlreadyMounted") { // опередила программа, которая монтирует всё новое
		var now archState
		if now, err = u.find(p.Archive()); err == nil {
			if where = now.Mount; where == "" {
				err = errStillOpen
			}
		}
	}
	if err != nil {
		return s, err
	}
	s.Stage, s.Mount = stMounted, where
	if err := step(); err != nil {
		return s, err
	}
	return s, prepareInside(p, s.Mount)
}

// openable — можно ли открыть закрытый архив: файл на месте, это LUKS, и на
// диске есть куда писать.
func openable(p paths) error {
	if !p.exists() {
		return errNoArchive
	}
	if f := p.fault(); f != "" {
		return plain(f)
	}
	if free, err := archiveFree(p); err == nil && free < MinFree {
		return lowSpace(MinFree)
	}
	return nil
}

// unlock расшифровывает loop паролем pass. Ключ восстановления, набранный не
// в точной записи (строчными, без дефисов), — ещё раз в точной.
func (u udisks) unlock(archive string, loop dbus.ObjectPath, pass []byte) (dbus.ObjectPath, error) {
	// keyfile_contents — ровно эти байты, как cryptsetup --key-file=-.
	// discard — возврат места: btrfs → LUKS → loop → файл.
	try := func(secret []byte) (clear dbus.ObjectPath, err error) {
		err = u.call(loop, ifEncrypted+".Unlock", "", opts{
			"keyfile_contents": dbus.MakeVariant(secret),
			"discard":          dbus.MakeVariant(true),
		}).Store(&clear)
		if err != nil && wrongPass(err) {
			err = errWrongPass
		}
		return clear, err
	}
	opened, err := try(pass)
	if isDBus(err, udisksErr+"Failed") {
		// Текст ошибки незнакомый (другая версия, другой язык): пароль ли это,
		// точно знает cryptsetup.
		if _, e := passSlot(archive, pass); errors.Is(e, errWrongPass) {
			err = errWrongPass
		}
	}
	if errors.Is(err, errWrongPass) {
		if key := recoveryForm(pass); key != nil {
			if !bytes.Equal(key, pass) {
				opened, err = try(key)
			}
			clear(key)
		}
	}
	return opened, err
}

// prepareInside — папки внутри открытого архива и ссылки на них. Папки не
// создать (кончилось место, на её месте файл) или ~/Depot занята чужим —
// архив всё равно открыт: иначе до своих данных было бы не добраться, — а окно
// предупреждает (notes).
func prepareInside(p paths, mount string) error {
	for _, d := range []string{"depot", "lagezentrum"} {
		os.MkdirAll(filepath.Join(mount, d), 0o700)
	}
	if err := linkMount(p, mount); err != nil {
		return err
	}
	if err := linkDepot(p); err != nil && !errors.Is(err, errDepotTaken) {
		return err
	}
	return nil
}

// GoneAfter — сколько ждать, пока udisks2 подтвердит, что архив закрыт.
// Переменная — для тестов.
var GoneAfter = 3 * time.Second

// close доводит архив до закрытого состояния с любого места, все свои loop с
// его файлом. Закрыт — только когда это подтвердил udisks2: ядро отвечает
// «отключено» и тогда, когда устройство ещё кто-то держит.
func (u udisks) close(p paths) (archState, error) {
	s, err := u.find(p.Archive())
	if err != nil {
		return s, err
	}
	if s.Other && len(s.Own) == 0 {
		return s, errOtherUser
	}
	for _, loop := range s.Own { // один не закрылся — остальные всё равно закрыть
		if e := u.shutdown(loop); e != nil && err == nil {
			err = e
		}
	}
	wait := GoneAfter
	if err != nil {
		wait = 0 // ждать нечего: только узнать, докуда успели
	}
	for deadline := time.Now().Add(wait); ; time.Sleep(50 * time.Millisecond) {
		now, ferr := u.find(p.Archive())
		if ferr == nil && len(now.Own) == 0 {
			linkMount(p, NoMount)
			return now, nil
		}
		if time.Now().Before(deadline) {
			continue
		}
		switch {
		case ferr != nil && err == nil:
			err = ferr
		case err == nil:
			err = errStillOpen
		case isBusy(err) && now.Stage == stMounted:
			err = errBusy
		case isBusy(err) && now.Stage == stUnlocked:
			err = errKeyInRAM
		}
		return now, err
	}
}

// closeWith закрывает архив и, если не дали, узнаёт кто (blockers). Держит — а
// держателей уже нет: файл отпустили в этот миг — попробовать ещё.
func closeWith(u udisks, p paths) doneMsg {
	for try := 0; ; try++ {
		s, err := u.close(p)
		msg := doneMsg{closing: true, s: s, err: err}
		switch {
		case errors.Is(err, errKeyInRAM):
			if msg.holders = pinned(s.Names); len(msg.holders) > 0 {
				msg.err = detail{errKeyInRAM, "unmounted, but the key is still in memory · used by " +
					fitNames(holderNames(msg.holders), NamesW)}
			}
			return msg
		case !errors.Is(err, errBusy):
			return msg
		}
		if msg.holders, msg.err = u.blockers(p, s.Mount); !errors.Is(msg.err, errHeldOthers) || try == 2 {
			return msg
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// NamesW — сколько места в сообщении именам программ.
const NamesW = 40

// blockers — кто не дал закрыть архив, смонтированный в mount: свои процессы
// (errBusy); их нет — смонтированное внутри (errNested); нет и его — те, кто
// прячет свои файлы, а если нет и таких, то кто-то невидимый: root или другой
// пользователь (errHeldOthers).
func (u udisks) blockers(p paths, mount string) ([]holder, error) {
	if hs := holders(mount); len(hs) > 0 {
		return hs, errBusy
	}
	objs, _ := u.objects()
	if hs := nested(objs, mount); len(hs) > 0 {
		return hs, detail{errNested, string(errNested) + " · " + shortFile(mount, hs[0].File)}
	}
	if hs := suspects(openedAt(p, mount)); len(hs) > 0 {
		return hs, detail{errHeldOthers, "held by root or by " + fitNames(holderNames(hs), NamesW)}
	}
	return nil, errHeldOthers
}

// nested — что смонтировано внутри архива (сетевая папка) и из него (образ
// диска). Держит его ядро: среди программ его не видно.
func nested(objs managed, mount string) []holder {
	var res []holder
	for _, m := range mountedInside(mount) {
		res = append(res, holder{Name: strings.TrimPrefix(m.kind, "fuse."), File: m.point})
	}
	for _, file := range images(objs, mount) {
		res = append(res, holder{Name: "disk image", File: file})
	}
	return res
}

// images — свои loop-устройства, чей файл лежит в архиве, и этот файл.
func images(objs managed, mount string) map[dbus.ObjectPath]string {
	res := map[dbus.ObjectPath]string{}
	for p, ifs := range objs {
		loop, ok := ifs[ifLoop]
		if by, _ := loop["SetupByUID"].Value().(uint32); !ok || mount == "" || by != uint32(os.Getuid()) {
			continue
		}
		file := loopFile(bytesProp(ifs[ifBlock]["Device"]))
		if file == "" {
			file = bytesProp(loop["BackingFile"])
		}
		if inside(file, mount) {
			res[p] = file
		}
	}
	return res
}

// detach убирает из-под архива то, что нашёл nested и что можно убрать без
// root: свои сетевые папки (FUSE) и образы дисков со всем, что с них
// смонтировано. kill — убить тех, кто держит файлы уже на них.
func (u udisks) detach(mount string, kill func(list func() []holder)) {
	for _, m := range slices.Backward(mountedInside(mount)) { // вложенное — первым
		if m.kind == "fuse" || strings.HasPrefix(m.kind, "fuse.") {
			unfuse(m.point)
		}
	}
	objs, err := u.objects()
	if err != nil {
		return
	}
	for loop := range images(objs, mount) {
		u.release(objs, loop, kill)
		patient(func() error { return u.obj(loop).Call(ifLoop+".Delete", interactive, opts{}).Err })
	}
}

// release отмонтирует и запирает всё, что стоит на устройстве dev: его
// разделы, расшифрованное поверх него, файловые системы.
func (u udisks) release(objs managed, dev dbus.ObjectPath, kill func(list func() []holder)) {
	for p, ifs := range objs {
		table, _ := ifs[ifPartition]["Table"].Value().(dbus.ObjectPath)
		back, _ := ifs[ifBlock]["CryptoBackingDevice"].Value().(dbus.ObjectPath)
		if p == dev || (table != dev && back != dev) {
			continue
		}
		u.release(objs, p, kill)
		if back == dev {
			patient(func() error { return u.obj(dev).Call(ifEncrypted+".Lock", interactive, opts{}).Err })
		}
	}
	points, _ := objs[dev][ifFS]["MountPoints"].Value().([][]byte)
	for _, raw := range points {
		point := strings.TrimRight(string(raw), "\x00")
		kill(func() []holder { return holders(point) })
		u.obj(dev).Call(ifFS+".Unmount", interactive, opts{})
	}
}
