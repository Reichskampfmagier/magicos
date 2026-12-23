package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

var bg = context.Background()

// Пароль не подошёл — архив остаётся закрытым, а не полуоткрытым: loop,
// подключённый ради попытки, убирается.
func TestOpenWrongPass(t *testing.T) {
	d, u, p := testDisks(t)
	s, err := u.open(bg, p, []byte("wrong"))
	if !errors.Is(err, errWrongPass) {
		t.Fatalf("err = %v", err)
	}
	if s.Stage != stClosed || d.count() != 0 {
		t.Errorf("stage %v, loops left %d (%s)", s.Stage, d.count(), d.calls())
	}
	if s, err = u.open(bg, p, []byte("pass")); err != nil || s.Stage != stMounted {
		t.Fatalf("right password: %v %v", s.Stage, err)
	}
	if s, err = u.close(p); err != nil || s.Stage != stClosed || d.count() != 0 {
		t.Fatalf("close: %v %v, loops %d", s.Stage, err, d.count())
	}
}

// Не вышло на любом шаге — всё, что открылось, закрывается: ключа в памяти не
// остаётся.
func TestOpenRollsBack(t *testing.T) {
	d, u, p := testDisks(t)
	d.set(func() { d.mountErr = failedErr("wrong fs type") })
	s, err := u.open(bg, p, []byte("pass"))
	if err == nil || s.Stage != stClosed || d.count() != 0 {
		t.Fatalf("mount failed: %v %v, loops %d (%s)", s.Stage, err, d.count(), d.calls())
	}
	if got := explain(err); !strings.HasPrefix(got, "failed · wrong fs type") {
		t.Errorf("explained %q", got)
	}
	// На месте ссылки mnt — папка с файлами: их ничто не шифрует, и новые попали
	// бы туда же. Архив уже смонтирован — и всё равно закрывается.
	d.set(func() { d.mountErr = nil })
	os.MkdirAll(p.MountLink(), 0o700)
	os.WriteFile(filepath.Join(p.MountLink(), "secret.txt"), nil, 0o600)
	if s, err = u.open(bg, p, []byte("pass")); err == nil || s.Stage != stClosed || d.count() != 0 {
		t.Fatalf("mnt is a folder: %v %v, loops %d", s.Stage, err, d.count())
	}
	if !strings.Contains(explain(err), "move your files") {
		t.Errorf("explained %q", explain(err))
	}
}

// Папку depot внутри не создать (на её месте файл) — архив всё равно открыт,
// иначе до данных не добраться, а окно предупреждает.
func TestOpenWithoutDepot(t *testing.T) {
	d, u, p := testDisks(t)
	os.WriteFile(filepath.Join(d.mount, "depot"), nil, 0o600)
	if s, err := u.open(bg, p, []byte("pass")); err != nil || s.Stage != stMounted {
		t.Fatalf("%v %v", s.Stage, err)
	}
	if _, warns := look(u, p).notes(); !strings.Contains(strings.Join(warns, "|"), "no depot folder") {
		t.Errorf("warnings %q", warns)
	}
}

// Отменили (Esc, закрыли окно) или нажали тревожную кнопку, пока шла
// расшифровка, — архив не открывается.
func TestOpenCanceled(t *testing.T) {
	d, u, p := testDisks(t)
	ctx, cancel := context.WithCancel(bg)
	d.set(func() { d.onUnlock = cancel })
	if s, err := u.open(ctx, p, []byte("pass")); !errors.Is(err, errCanceled) || s.Stage != stClosed || d.count() != 0 {
		t.Fatalf("canceled: %v %v, loops %d", s.Stage, err, d.count())
	}
	d.set(func() { d.onUnlock = func() { raiseAlarm(p, alarmPanic) } })
	if s, err := u.open(bg, p, []byte("pass")); !errors.Is(err, errCanceled) || s.Stage != stClosed || d.count() != 0 {
		t.Fatalf("panic: %v %v, loops %d", s.Stage, err, d.count())
	}
	if strings.Contains(d.calls(), "mount") {
		t.Errorf("mounted after a cancel: %s", d.calls())
	}
	d.set(func() { d.onUnlock = nil })
	if s, err := u.open(bg, p, []byte("pass")); err != nil || s.Stage != stMounted {
		t.Fatalf("old alarm must not cancel a new opening: %v %v", s.Stage, err)
	}
}

// Полусостояния: запертый loop — с паролем, расшифрованный — без; второго loop
// не появляется. Неверный пароль закрывает и чужое полусостояние.
func TestOpenHalf(t *testing.T) {
	d, u, p := testDisks(t)
	d.attach(t, p.Archive(), "unlocked")
	if s, err := u.open(bg, p, nil); err != nil || s.Stage != stMounted || d.count() != 1 {
		t.Fatalf("unlocked: %v %v, loops %d", s.Stage, err, d.count())
	}
	if _, err := u.close(p); err != nil {
		t.Fatal(err)
	}
	d.attach(t, p.Archive(), "loop")
	if _, err := u.open(bg, p, nil); !errors.Is(err, errWrongPass) {
		t.Fatalf("locked without a password: %v", err)
	}
	if s, err := u.open(bg, p, []byte("wrong")); !errors.Is(err, errWrongPass) || s.Stage != stClosed || d.count() != 0 {
		t.Fatalf("wrong: %v %v, loops %d", s.Stage, err, d.count())
	}
	d.attach(t, p.Archive(), "loop")
	if s, err := u.open(bg, p, []byte("pass")); err != nil || s.Stage != stMounted || d.count() != 1 {
		t.Fatalf("right: %v %v, loops %d", s.Stage, err, d.count())
	}
}

// udisks2 узнаёт, что на новом устройстве, не сразу: ждём, а не отказываем.
func TestOpenWaitsForDevice(t *testing.T) {
	d, u, p := testDisks(t)
	d.set(func() { d.noIface = 4 })
	if s, err := u.open(bg, p, []byte("pass")); err != nil || s.Stage != stMounted {
		t.Fatalf("%v %v (%s)", s.Stage, err, d.calls())
	}
}

// Не архив, ссылка в никуда, мало места — отказ сразу, до подключения.
func TestOpenRefuses(t *testing.T) {
	d, u, p := testDisks(t)
	good, _ := os.ReadFile(p.Archive())
	os.WriteFile(p.Archive(), make([]byte, 8192), 0o600)
	if _, err := u.open(bg, p, []byte("pass")); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Errorf("not LUKS: %v", err)
	}
	os.Remove(p.Archive())
	if _, err := u.open(bg, p, []byte("pass")); !errors.Is(err, errNoArchive) {
		t.Errorf("no archive: %v", err)
	}
	os.Symlink("/nonexistent/disk/archive.img", p.Archive())
	if _, err := u.open(bg, p, []byte("pass")); err == nil || !strings.Contains(err.Error(), "away") {
		t.Errorf("dangling link: %v", err)
	}
	os.Remove(p.Archive())
	os.WriteFile(p.Archive(), good, 0o600)
	freeSpace = func(string) (uint64, error) { return MinFree - 1, nil }
	if _, err := u.open(bg, p, []byte("pass")); err == nil || !strings.Contains(err.Error(), "low space") {
		t.Errorf("low space: %v", err)
	}
	if d.calls() != "" {
		t.Errorf("udisks2 was asked: %s", d.calls())
	}
}

// Ошибка расшифровки незнакомая (другой язык, другая версия): пароль ли это,
// решает cryptsetup по самому файлу.
func TestUnlockUnknownError(t *testing.T) {
	d, u, p := testDisks(t)
	src := testLuks(t, "pass")
	if err := os.Rename(src, p.Archive()); err != nil {
		t.Fatal(err)
	}
	d.set(func() { d.unlockErr = failedErr("Fehler beim Entsperren") })
	if _, err := u.open(bg, p, []byte("wrong")); !errors.Is(err, errWrongPass) {
		t.Errorf("wrong password: %v", err)
	}
	if _, err := u.open(bg, p, []byte("pass")); err == nil || errors.Is(err, errWrongPass) {
		t.Errorf("right password, another failure: %v", err)
	}
	if d.count() != 0 {
		t.Errorf("loops left: %d", d.count())
	}
}

// Ключ восстановления, набранный как угодно, открывает: вторая попытка — в
// точной записи.
func TestOpenWithTypedKey(t *testing.T) {
	d, u, p := testDisks(t)
	key, _ := newRecoveryKey()
	d.set(func() { d.pass = string(key) })
	typed := strings.ToLower(strings.ReplaceAll(string(key), "-", " "))
	if s, err := u.open(bg, p, []byte(typed)); err != nil || s.Stage != stMounted {
		t.Fatalf("%v %v", s.Stage, err)
	}
}

// Архив — ссылка на другой диск: udisks2 называет настоящий файл, и мы его
// узнаём — ни второго loop, ни «sealed» у открытого архива.
func TestArchiveIsLink(t *testing.T) {
	d, u, p := testDisks(t)
	disk := t.TempDir()
	real := filepath.Join(disk, "big.img")
	if err := os.Rename(p.Archive(), real); err != nil {
		t.Fatal(err)
	}
	os.Symlink(real, p.Archive())
	if s, err := u.open(bg, p, []byte("pass")); err != nil || s.Stage != stMounted {
		t.Fatalf("%v %v", s.Stage, err)
	}
	if s, err := u.find(p.Archive()); err != nil || s.Stage != stMounted || s.Gone {
		t.Fatalf("find: %+v %v", s, err)
	}
	if sn := look(u, p); !sn.away || sn.place() != "disk" {
		t.Errorf("free space is on another disk: away %v", sn.away)
	}
	if s, err := u.close(p); err != nil || s.Stage != stClosed || d.count() != 0 {
		t.Fatalf("close: %v %v", s.Stage, err)
	}
}

// Файл архива удалили, пока он открыт: он всё ещё наш, но окно предупреждает,
// и закрыть его можно.
func TestArchiveDeletedWhileOpen(t *testing.T) {
	d, u, p := testDisks(t)
	if _, err := u.open(bg, p, []byte("pass")); err != nil {
		t.Fatal(err)
	}
	os.Remove(p.Archive())
	sn := look(u, p)
	if sn.s.Stage != stMounted || !sn.s.Gone {
		t.Fatalf("state %+v", sn.s)
	}
	if errs, _ := sn.notes(); len(errs) != 1 || !strings.Contains(errs[0], "deleted") {
		t.Errorf("errors %q", errs)
	}
	m := newModel(p, u, nil)
	m.loaded, m.snap = true, sn
	if m.canSettings() {
		t.Error("settings on a deleted archive")
	}
	if s, err := u.close(p); err != nil || s.Stage != stClosed || d.count() != 0 {
		t.Fatalf("close: %v %v", s.Stage, err)
	}
}

// Два loop на один файл и две точки монтирования: закрывается всё.
func TestCloseEverything(t *testing.T) {
	d, u, p := testDisks(t)
	d.attach(t, p.Archive(), "unlocked")
	l := d.attach(t, p.Archive(), "mounted")
	d.set(func() { l.mounts = append(l.mounts, "/elsewhere") })
	if s, err := u.find(p.Archive()); err != nil || s.Stage != stMounted || len(s.Own) != 2 {
		t.Fatalf("find: %+v %v", s, err)
	}
	if s, err := u.close(p); err != nil || s.Stage != stClosed || d.count() != 0 {
		t.Fatalf("%v %v, loops %d (%s)", s.Stage, err, d.count(), d.calls())
	}
	if where, _ := os.Readlink(p.MountLink()); where != NoMount {
		t.Errorf("mnt leads to %q", where)
	}
}

// udisks2 не сказал, расшифровано ли устройство, — его не отключаем: ядро
// ответило бы «готово» и на расшифрованное, и архив выглядел бы закрытым.
func TestCloseUnsure(t *testing.T) {
	quick(t, 50*time.Millisecond)
	d, u, p := testDisks(t)
	d.attach(t, p.Archive(), "unlocked")
	d.set(func() { d.propErr = &dbus.Error{Name: "org.freedesktop.DBus.Error.NoReply", Body: []any{"no reply"}} })
	if _, err := u.close(p); err == nil {
		t.Fatal("closed without knowing")
	}
	if strings.Contains(d.calls(), "delete") {
		t.Errorf("detached anyway: %s", d.calls())
	}
}

// «Готово» от udisks2 проверяется: loop остался — архив не закрыт.
func TestCloseIsVerified(t *testing.T) {
	quick(t, 100*time.Millisecond)
	d, u, p := testDisks(t)
	d.attach(t, p.Archive(), "mounted")
	d.set(func() { d.sticky = true })
	if s, err := u.close(p); !errors.Is(err, errStillOpen) || s.Stage != stLoop {
		t.Fatalf("%v %v", s.Stage, err)
	}
}

// Отмонтировали, а запереть не дали: ключ в памяти — об этом и говорим.
func TestCloseKeyInMemory(t *testing.T) {
	quick(t, 50*time.Millisecond)
	d, u, p := testDisks(t)
	d.attach(t, p.Archive(), "mounted")
	d.set(func() { d.lockErr = failedErr("Device or resource busy") })
	if s, err := u.close(p); !errors.Is(err, errKeyInRAM) || s.Stage != stUnlocked {
		t.Fatalf("%v %v", s.Stage, err)
	}
	d.set(func() { d.lockErr = nil })
	if s, err := u.close(p); err != nil || s.Stage != stClosed {
		t.Fatalf("again: %v %v", s.Stage, err)
	}
}

// Файлы заняты: своя программа — видно, кто; не видно никого — так и говорим.
func TestCloseBusy(t *testing.T) {
	d, u, p := testDisks(t)
	d.attach(t, p.Archive(), "mounted")
	d.set(func() { d.unmountErr = failedErr("target is busy") })
	if msg := closeWith(u, p); !errors.Is(msg.err, errHeldOthers) || msg.s.Stage != stMounted {
		t.Fatalf("hidden holder: %v %v", msg.s.Stage, msg.err)
	}
	c := exec.Command("sleep", "60")
	c.Dir = d.mount
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { c.Process.Kill(); c.Wait() }()
	msg := closeWith(u, p)
	if !errors.Is(msg.err, errBusy) || len(msg.holders) != 1 || msg.holders[0].PID != c.Process.Pid {
		t.Fatalf("%v, holders %+v", msg.err, msg.holders)
	}
}

// Чужой loop (подключил другой пользователь) не трогаем и не открываем.
func TestOtherUser(t *testing.T) {
	d, u, p := testDisks(t)
	d.attach(t, p.Archive(), "mounted")
	d.set(func() { d.uid++ })
	if _, err := u.open(bg, p, []byte("pass")); !errors.Is(err, errOtherUser) {
		t.Errorf("open: %v", err)
	}
	if _, err := u.close(p); !errors.Is(err, errOtherUser) {
		t.Errorf("close: %v", err)
	}
	if d.calls() != "" || d.count() != 1 {
		t.Errorf("touched: %s", d.calls())
	}
}

// Создание: архив встаёт на место, только когда готов; не вышло — не остаётся
// ничего; брошенное убитым arkancrypt убирается вместе с его loop.
func TestCreateArchive(t *testing.T) {
	d, u, p := testDisks(t)
	if err := createArchive(u, p, []byte("a good password")); !errors.Is(err, errExists) {
		t.Fatalf("over an archive: %v", err)
	}
	os.Remove(p.Archive())
	left := filepath.Join(p.Data, newPrefix+"old")
	os.WriteFile(left, []byte("x"), 0o600)
	d.attach(t, left, "unlocked")
	os.Mkdir(filepath.Join(p.Data, restorePrefix+"old"), 0o700)

	files := func() string {
		var names []string
		es, _ := os.ReadDir(p.Data)
		for _, e := range es {
			names = append(names, e.Name())
		}
		return strings.Join(names, " ")
	}
	d.set(func() { d.formatErr = failedErr("mkfs failed") })
	if err := createArchive(u, p, []byte("a good password")); err == nil || files() != "" || d.count() != 0 {
		t.Fatalf("failed: %v, left %q, loops %d", err, files(), d.count())
	}
	d.set(func() { d.formatErr = nil })
	key, _ := newRecoveryKey()
	if err := createArchive(u, p, key); !errors.Is(err, errPassIsKey) {
		t.Fatalf("password like a key: %v", err)
	}
	if err := createArchive(u, p, []byte("a good password")); err != nil || files() != ArchiveName || d.count() != 0 {
		t.Fatalf("created: %v, files %q, loops %d", err, files(), d.count())
	}
	if p.fault() != "" {
		t.Errorf("new archive: %s", p.fault())
	}
	if s, err := u.open(bg, p, []byte("a good password")); err != nil || s.Stage != stMounted {
		t.Errorf("new archive does not open: %v %v", s.Stage, err)
	}
}

// Места мало — архив не создаётся.
func TestCreateLowSpace(t *testing.T) {
	d, u, p := testDisks(t)
	os.Remove(p.Archive())
	freeSpace = func(string) (uint64, error) { return MinFree - 1, nil }
	if err := createArchive(u, p, []byte("a good password")); err == nil || p.exists() || d.calls() != "" {
		t.Errorf("%v (%s)", err, d.calls())
	}
}
