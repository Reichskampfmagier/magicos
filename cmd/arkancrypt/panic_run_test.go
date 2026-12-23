package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/godbus/dbus/v5"
)

// hold — программа, чья текущая папка внутри архива; gone закрывается, когда
// она умерла.
func hold(t *testing.T, dir string) (c *exec.Cmd, gone chan struct{}) {
	t.Helper()
	c = exec.Command("sleep", "60")
	c.Dir = dir
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	gone = make(chan struct{})
	go func() { c.Wait(); close(gone) }()
	t.Cleanup(func() { c.Process.Kill(); <-gone })
	return c, gone
}

func dead(gone chan struct{}) bool {
	select {
	case <-gone:
		return true
	case <-time.After(300 * time.Millisecond):
		return false
	}
}

// Тревожная кнопка без окна: никто не держит — закрыто; держат — зовёт окно;
// окна не показать — просит нажать ещё раз, и второе нажатие убивает.
func TestPanicAlone(t *testing.T) {
	d, u, p := testDisks(t)
	pops := 0
	noWindow := func() error { pops++; return errors.New("no kitty") }

	d.attach(t, p.Archive(), "mounted")
	if err := panicAlone(u, p, time.Time{}, noWindow); err != nil || d.count() != 0 || pops != 0 {
		t.Fatalf("free archive: %v, loops %d, windows %d", err, d.count(), pops)
	}
	if err := panicAlone(u, p, time.Time{}, noWindow); err != nil || pops != 0 {
		t.Fatalf("closed archive: %v, windows %d", err, pops)
	}

	d.attach(t, p.Archive(), "mounted")
	_, gone := hold(t, d.mount)
	if err := panicAlone(u, p, time.Time{}, func() error { pops++; return nil }); err != nil || pops != 1 || d.count() != 1 {
		t.Fatalf("window asks: %v, windows %d, loops %d", err, pops, d.count())
	}
	err := panicAlone(u, p, time.Time{}, noWindow)
	if err == nil || !strings.Contains(explain(err), "press again") || dead(gone) {
		t.Fatalf("first press: %v", err)
	}
	if err := panicAlone(u, p, time.Now().Add(-PanicGap/2), noWindow); err == nil || dead(gone) {
		t.Fatal("double click killed")
	}
	if err := panicAlone(u, p, time.Now().Add(-2*PanicAgain), noWindow); err == nil || dead(gone) {
		t.Fatal("killed by a press from long ago")
	}
	if err := panicAlone(u, p, time.Now().Add(-2*PanicGap), noWindow); err != nil || d.count() != 0 || !dead(gone) {
		t.Fatalf("second press: %v, loops %d, holder alive %v", err, d.count(), !dead(gone))
	}
}

// Чужой архив: ни закрыть, ни убивать тех, кто в нём работает.
func TestPanicOtherUser(t *testing.T) {
	d, u, p := testDisks(t)
	d.attach(t, p.Archive(), "mounted")
	d.set(func() { d.uid++ })
	_, gone := hold(t, d.mount)
	if msg := forceClose(u, p, true, 0); !errors.Is(msg.err, errOtherUser) || dead(gone) {
		t.Errorf("%v, holder dead %v", msg.err, dead(gone))
	}
}

// only — из найденных — только процесс c: остальные — программы того, кто
// запустил тесты.
func only(c *exec.Cmd, hs []holder) []holder {
	var mine []holder
	for _, h := range hs {
		if h.PID == c.Process.Pid {
			mine = append(mine, h)
		}
	}
	return mine
}

func alive(c *exec.Cmd) bool {
	b, err := os.ReadFile("/proc/" + itoa(c.Process.Pid) + "/stat")
	return err == nil && !strings.Contains(string(b), ") Z ")
}

// Программа прячет свои файлы, а отмонтировать не дают: кнопка находит и её.
func TestForceCloseHidden(t *testing.T) {
	d, u, p := testDisks(t)
	d.attach(t, p.Archive(), "mounted")
	linkMount(p, d.mount)
	c := hide(t, d.mount)
	old := suspects
	suspects = func(since time.Time) []holder { return only(c, hidden("/proc", since)) }
	defer func() { suspects = old }()
	d.set(func() {
		d.onUnmount = func() {
			var err *dbus.Error
			if alive(c) {
				err = failedErr("target is busy")
			}
			d.set(func() { d.unmountErr = err })
		}
	})
	msg := closeWith(u, p)
	if !errors.Is(msg.err, errHeldOthers) || !strings.Contains(explain(msg.err), "held by root or by") {
		t.Fatalf("plain close: %v", msg.err)
	}
	noWindow := func() error { return errors.New("no kitty") }
	if err := panicAlone(u, p, time.Time{}, noWindow); err == nil || !strings.Contains(explain(err), "press again") || !alive(c) {
		t.Fatalf("first press: %v, alive %v", err, alive(c))
	}
	if err := panicAlone(u, p, time.Now().Add(-2*PanicGap), noWindow); err != nil || d.count() != 0 || alive(c) {
		t.Fatalf("second press: %v, loops %d, alive %v", err, d.count(), alive(c))
	}
}

// Внутри архива смонтирована сетевая папка, а образ диска из него подключён:
// среди программ никого, но закрыть не дают. Окно спрашивает «kill?» и
// показывает, что мешает; Enter отцепляет и это.
func TestForceCloseNested(t *testing.T) {
	d, u, p := testDisks(t)
	arch := d.attach(t, p.Archive(), "mounted")
	linkMount(p, d.mount)
	os.MkdirAll(d.mount+"/depot", 0o700)
	remote, image := d.mount+"/depot/remote", d.mount+"/depot/disk.img"

	old, unf := selfMounts, unfuse
	defer func() { selfMounts, unfuse = old, unf }()
	selfMounts = t.TempDir() + "/mountinfo"
	os.WriteFile(selfMounts, []byte("90 1 0:99 / "+remote+" rw,nosuid shared:9 - fuse.sshfs host:/ rw\n"), 0o600)
	unfuse = func(point string) {
		if point == remote {
			os.WriteFile(selfMounts, nil, 0o600)
		}
	}

	os.WriteFile(image, []byte("image"), 0o600)
	disk, where := d.attach(t, image, "mounted"), t.TempDir()
	d.set(func() { disk.mounts = []string{where} })
	_, gone := hold(t, where) // программа работает уже на самом образе
	d.set(func() {
		d.deny = func(l *fakeLoop) *dbus.Error {
			b, _ := os.ReadFile(selfMounts)
			if l == arch && (len(b) > 0 || len(d.loops) > 1) || l == disk && !dead(gone) {
				return busyErr()
			}
			return nil
		}
	})

	if msg := closeWith(u, p); !errors.Is(msg.err, errNested) || !strings.Contains(explain(msg.err), "~/Depot/") {
		t.Fatalf("plain close: %v", msg.err)
	}
	m := newModel(p, u, nil)
	m.window, m.width, m.height = true, WindowCols, WindowRows
	m = feed(m, snapMsg(look(u, p)))
	next, cmd := m.Update(panicMsg{})
	if m, _ = drain(t, next.(model), cmd); !m.panicView || m.panicAt.IsZero() {
		t.Fatalf("no question: view %v, status %q", m.panicView, m.status)
	}
	out := ansi.Strip(m.View().Content)
	for _, want := range []string{"kill?", "sshfs", "~/Depot/remote", "disk image", "~/Depot/disk.img"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m = next.(model); m.working != "closing" {
		t.Fatalf("enter does nothing: working %q", m.working)
	}
	eventually(t, "closed", func() bool {
		m, _ = drain(t, m, cmd)
		cmd = nil
		return m.working == ""
	})
	if d.count() != 0 || !dead(gone) || m.panicView || m.snap.s.Stage != stClosed {
		t.Errorf("loops %d, program on the image alive %v, view %v, status %q", d.count(), !dead(gone), m.panicView, m.status)
	}
}

// Держит root: убивать некого — вопроса нет, видно почему.
func TestPanicHeldByRoot(t *testing.T) {
	d, u, p := testDisks(t)
	d.attach(t, p.Archive(), "mounted")
	d.set(func() { d.unmountErr = busyErr() })
	msg, ok := panicFirst(u, p).(doneMsg)
	if !ok || !errors.Is(msg.err, errHeldOthers) {
		t.Fatalf("%T %v", msg, msg.err)
	}
	t0 := time.Now()
	if msg := forceClose(u, p, true, 0); !errors.Is(msg.err, errHeldOthers) || time.Since(t0) > 3*time.Second {
		t.Errorf("%v after %v", msg.err, time.Since(t0))
	}
}

// Архив смонтирован ещё и в контейнере: у нас отмонтирован, а ключ в памяти,
// пока контейнер жив. Кнопка закрывает и его.
func TestForceClosePinned(t *testing.T) {
	quick(t, 50*time.Millisecond)
	d, u, p := testDisks(t)
	d.attach(t, p.Archive(), "mounted")
	d.set(func() { d.dev = deviceOf(d.mount).source })
	c := sandbox(t, d.mount, false)
	old := pinned
	pinned = func(names []string) []holder { return only(c, pinners("/proc", names)) }
	defer func() { pinned = old }()
	d.set(func() {
		d.onLock = func() {
			var err *dbus.Error
			if alive(c) {
				err = failedErr("Device or resource busy")
			}
			d.set(func() { d.lockErr = err })
		}
	})
	msg := closeWith(u, p)
	if !errors.Is(msg.err, errKeyInRAM) || msg.s.Stage != stUnlocked || !strings.Contains(explain(msg.err), "used by") {
		t.Fatalf("plain close: %v %v", msg.s.Stage, msg.err)
	}
	// Уже отмонтирован, но кнопка спрашивает — и по Enter убивает.
	m := feed(newModel(p, u, nil), snapMsg(look(u, p)))
	next, cmd := m.Update(panicMsg{})
	if m, _ = drain(t, next.(model), cmd); !m.panicView || len(m.held) != 1 || m.snap.s.Stage != stUnlocked {
		t.Fatalf("no question: view %v, held %v, stage %v, status %q", m.panicView, m.held, m.snap.s.Stage, m.status)
	}
	next, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(model)
	eventually(t, "closed", func() bool {
		m, _ = drain(t, m, cmd)
		cmd = nil
		return m.working == ""
	})
	if d.count() != 0 || alive(c) || m.snap.s.Stage != stClosed {
		t.Fatalf("loops %d, alive %v, status %q", d.count(), alive(c), m.status)
	}
}

// Нажали, пока архив открывается: открытие отменяется, пароль с экрана убран,
// и сразу после — закрытие.
func TestPanicWhileOpening(t *testing.T) {
	d, u, p := testDisks(t)
	m := newModel(p, u, nil)
	m.jobs = newJobs()
	m = feed(m, snapMsg(look(u, p)))
	m = key(m, 'f', "f")
	m = letters(m, "pass")
	hold := make(chan struct{})
	d.set(func() { d.onUnlock = func() { <-hold } })
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = next.(model)
	if m.working != "opening" || m.cancel == nil {
		t.Fatalf("working %q", m.working)
	}
	ack := make(chan struct{})
	raiseAlarm(p, alarmPanic)
	m = feed(m, panicMsg{ack: ack})
	select {
	case <-ack:
	default:
		t.Fatal("press not acknowledged")
	}
	if !m.pressed || !m.stopping {
		t.Fatalf("pressed %v, stopping %v", m.pressed, m.stopping)
	}
	close(hold)
	m, msgs := drain(t, m, cmd)
	if d.count() != 0 || m.working != "" || m.asking || m.snap.s.Stage != stClosed {
		t.Errorf("loops %d, working %q, asking %v, after %v", d.count(), m.working, m.asking, msgs)
	}
	if strings.Contains(d.calls(), "mount") {
		t.Errorf("mounted after the press: %s", d.calls())
	}
}

// Нажали, пока меняется ключ восстановления: закрытие не ждёт, а новый ключ на
// экран уже не выводится.
func TestPanicWhileUpdating(t *testing.T) {
	d, u, p := testDisks(t)
	d.attach(t, p.Archive(), "mounted")
	m := newModel(p, u, nil)
	m.window = true
	m = feed(m, snapMsg(look(u, p)))
	m.settings, m.working = true, "updating"
	next, cmd := m.Update(panicMsg{})
	if m = next.(model); m.working != "closing" || !m.hush || m.settings {
		t.Fatalf("working %q, hush %v, settings %v", m.working, m.hush, m.settings)
	}
	key := []byte("0000-1111")
	m = feed(m, keyMsg{form: formAddKey, key: key})
	if m.shownKey != nil || key[0] != 0 || m.working != "closing" {
		t.Fatalf("key on screen %q, bytes %q, working %q", m.shownKey, key, m.working)
	}
	if m, _ = drain(t, m, cmd); d.count() != 0 || m.snap.s.Stage != stClosed {
		t.Errorf("not closed: loops %d", d.count())
	}
}

// Второе нажатие, пока первое ещё проверяет архив, не теряется.
func TestPanicSecondPressWhileChecking(t *testing.T) {
	m := newModel(testPaths(t), udisks{}, nil)
	m = feed(m, snapMsg{exists: true, s: archState{Stage: stMounted, Mount: "/m"}})
	m = feed(m, panicMsg{})
	if !m.alarm || m.working != "closing" {
		t.Fatalf("alarm %v, working %q", m.alarm, m.working)
	}
	if m = feed(m, panicMsg{}); m.killNext {
		t.Fatal("double click counted")
	}
	m.alarmAt = time.Now().Add(-2 * PanicGap)
	m = feed(m, panicMsg{})
	next, cmd := m.Update(panicAskMsg{s: snapshot{exists: true, s: m.snap.s, holders: []holder{{PID: 1 << 30}}}})
	if m = next.(model); m.panicView || m.working != "closing" || cmd == nil {
		t.Errorf("asked again: view %v, working %q", m.panicView, m.working)
	}
}

// Тревога в другом окне: пароль и ключ с экрана убираются и здесь.
func TestAlarmHidesSecrets(t *testing.T) {
	m := newModel(testPaths(t), udisks{}, nil)
	first := snapMsg{exists: true, free: MinFree, alarm: time.Now().Add(-time.Hour)}
	m = feed(m, first)
	m = letters(key(m, 'f', "f"), "secret")
	if m = feed(m, first); !m.asking || string(m.pass.text) != "secret" {
		t.Fatal("old alarm dropped the field")
	}
	first.alarm = time.Now()
	if m = feed(m, first); m.asking || len(m.pass.text) != 0 || m.pass.text[:6][0] != 0 {
		t.Error("password still there after an alarm")
	}

	m = newModel(testPaths(t), udisks{}, nil)
	open := snapMsg{exists: true, s: archState{Stage: stMounted, Mount: "/m"}}
	m = feed(m, open)
	secret := []byte("0000-1111")
	m = feed(m, keyMsg{form: formAddKey, key: secret})
	open.gen = m.gen
	if m.shownKey == nil {
		t.Fatal("key not shown")
	}
	if m = feed(m, toggleMsg{}); m.quit {
		t.Fatal("window closed while the key is on screen")
	}
	open.alarm = time.Now()
	if m = feed(m, open); m.shownKey != nil || secret[0] != 0 || m.status == "" {
		t.Error("recovery key still there after an alarm")
	}
}

// drain выполняет команду и всё, что из неё следует (кроме ожиданий), и
// возвращает модель и пришедшие сообщения.
func drain(t *testing.T, m model, cmd tea.Cmd) (model, []tea.Msg) {
	t.Helper()
	msgs := make(chan tea.Msg, 64)
	ctx, stop := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer stop()
	var run func(tea.Cmd)
	run = func(c tea.Cmd) {
		if c == nil {
			return
		}
		go func() {
			msg := c()
			if b, ok := msg.(tea.BatchMsg); ok {
				for _, c := range b {
					run(c)
				}
				return
			}
			msgs <- msg
		}()
	}
	run(cmd)
	var seen []tea.Msg
	for {
		select {
		case msg := <-msgs:
			switch msg.(type) {
			case nil, pulseMsg, refreshMsg:
				continue
			}
			seen = append(seen, msg)
			next, more := m.Update(msg)
			m = next.(model)
			run(more)
		case <-ctx.Done():
			return m, seen
		}
	}
}

func feed(m model, msg tea.Msg) model {
	next, _ := m.Update(msg)
	return next.(model)
}

func letters(m model, s string) model {
	for _, r := range s {
		m = key(m, r, string(r))
	}
	return m
}
