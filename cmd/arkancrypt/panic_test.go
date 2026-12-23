package main

import (
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/unix"

	"magicos/internal/theme"
)

// Сокет: первое окно слушает, второе — нет; нажатие доходит и подтверждается.
// Окно зависло — подтверждения нет: нажавший узнаёт, что надо закрывать самому.
func TestPanicSocket(t *testing.T) {
	p := testPaths(t)
	if tell(p, "panic\n") {
		t.Fatal("told with no window")
	}
	l := listenPanic(p)
	if l == nil {
		t.Fatal("no listener")
	}
	defer l.Close()
	if listenPanic(p) != nil {
		t.Error("second window must not listen")
	}
	got := make(chan tea.Msg, 8)
	var hung atomic.Bool
	go servePanic(l, func(msg tea.Msg) {
		got <- msg
		if hung.Load() {
			return
		}
		switch msg := msg.(type) {
		case panicMsg:
			accept(msg.ack)
		case toggleMsg:
			accept(msg.ack)
		}
	})
	for line, want := range map[string]tea.Msg{"panic\n": panicMsg{}, "popped\n": panicMsg{popped: true}, "toggle\n": toggleMsg{}} {
		if !tell(p, line) {
			t.Fatalf("%q: no answer", line)
		}
		switch msg := (<-got).(type) {
		case panicMsg:
			if w, ok := want.(panicMsg); !ok || w.popped != msg.popped {
				t.Errorf("%q: got %+v", line, msg)
			}
		case toggleMsg:
			if _, ok := want.(toggleMsg); !ok {
				t.Errorf("%q: got toggle", line)
			}
		}
	}
	if tell(p, "nonsense\n") {
		t.Error("nonsense accepted")
	}
	hung.Store(true)
	if t0 := time.Now(); tell(p, "panic\n") || time.Since(t0) > 2*AckWait {
		t.Errorf("hung window: told, or waited %v", time.Since(t0))
	}
}

// Второе нажатие раньше PanicGap ничего не делает, позже — убивает и
// закрывает; Enter — сразу; Esc снимает экран тревоги, а окно, открытое
// тревожной кнопкой, закрывает; ctrl (от повторной ctrl+win+a) не в счёт.
func TestPanicGap(t *testing.T) {
	m := newModel(testPaths(t), udisks{}, nil)
	m.loaded = true
	m.snap = snapshot{exists: true, s: archState{Stage: stMounted, Mount: "/m"}}
	m.panicAt, m.panicView = time.Now(), true
	next, cmd := m.update(panicMsg{}) // без Update: тот ещё запускает анимацию «kill?»
	if m2 := next.(model); m2.working != "" || m2.panicAt.IsZero() || cmd != nil {
		t.Fatal("second press inside gap must do nothing")
	}
	m.panicAt = time.Now().Add(-PanicGap)
	next, _ = m.Update(panicMsg{})
	if m2 := next.(model); m2.working != "closing" || !m2.panicAt.IsZero() {
		t.Error("second press after gap must kill and close")
	}
	m.panicAt = time.Now()
	if m2 := key(m, tea.KeyEnter, ""); m2.working != "closing" {
		t.Error("enter must kill now")
	}
	if m2 := key(m, tea.KeyEscape, ""); m2.working != "" || !m2.panicAt.IsZero() || m2.panicView || m2.quit {
		t.Error("esc must only drop the question")
	}
	if m2 := key(m, tea.KeyLeftCtrl, ""); !m2.panicView || m2.panicAt.IsZero() {
		t.Error("ctrl must not cancel")
	}
	m.panicPopped = true
	if m2 := key(m, tea.KeyEscape, ""); !m2.quit {
		t.Error("esc must close the window panic opened")
	}
	// Архив закрыт: открытое тревожной кнопкой окно закрывается само.
	next, cmd = m.Update(doneMsg{closing: true})
	if m2 := next.(model); m2.panicView || m2.quit || cmd == nil {
		t.Error("closed archive must leave the panic screen and close later")
	}
	next, _ = next.Update(closeMsg{})
	if !next.(model).quit {
		t.Error("close message must quit")
	}
}

// Экран тревоги: состояние, линия, кто держит файлы — колонками.
func TestPanicRows(t *testing.T) {
	m := newModel(testPaths(t), udisks{}, nil)
	m.loaded, m.panicView, m.panicAt = true, true, time.Now()
	m.snap = snapshot{exists: true, s: archState{Stage: stMounted, Mount: "/m"},
		holders: []holder{{PID: 7, Name: "nvim", File: "/m/depot/a.txt"}, {PID: 1234, Name: "bash", File: "/m/depot"}}}
	rows := m.panicRows(m.st, 60, 4)
	got := make([]string, len(rows))
	for i, r := range rows {
		got[i] = ansi.Strip(r)
	}
	if !strings.Contains(got[0], "busy") || !strings.Contains(got[0], "kill?") || strings.Contains(got[0], "busy ·") {
		t.Errorf("status %q", got[0])
	}
	if !strings.HasPrefix(got[1], "──") || len(got) != 4 { // линия — от левого края
		t.Errorf("rows %q", got)
	}
	if got[2] != "  "+theme.GlyphBusy+" nvim    7  ~/Depot/a.txt" || got[3] != "  "+theme.GlyphBusy+" bash 1234  ~/Depot" {
		t.Errorf("holders %q", got[2:])
	}
}

// Сигнал получают только те, кто держит файлы под mount.
func TestSignalAll(t *testing.T) {
	dir, other := t.TempDir(), t.TempDir()
	in := exec.Command("sleep", "60")
	in.Dir = dir
	out := exec.Command("sleep", "60")
	out.Dir = other
	for _, c := range []*exec.Cmd{in, out} {
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
	}
	defer out.Process.Kill()
	done := make(chan struct{})
	go func() { in.Wait(); close(done) }()

	signalAll(func() []holder { return holders(dir) }, unix.SIGTERM)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		in.Process.Kill()
		t.Fatal("holder not signalled")
	}
	if err := out.Process.Signal(unix.Signal(0)); err != nil {
		t.Error("process outside the mount was signalled")
	}
}

// Свои предки: родитель теста среди них, посторонний процесс — нет.
func TestAncestors(t *testing.T) {
	a := ancestors("/proc", os.Getpid())
	if !a[os.Getpid()] || !a[os.Getppid()] {
		t.Errorf("ancestors %v lack self or parent", a)
	}
	c := exec.Command("sleep", "60")
	c.Start()
	defer c.Process.Kill()
	if a[c.Process.Pid] {
		t.Error("child is not an ancestor")
	}
}

// Экран тревоги в окне — окно помечается для sway (pinPanic: переносится
// за фокусом); экран закрыли, окно осталось — метка снимается.
func TestPanicPin(t *testing.T) {
	m := newModel(testPaths(t), udisks{}, nil)
	m.window = true
	s := archState{Stage: stMounted, Mount: "/m"}
	next, _ := m.Update(panicAskMsg{s: snapshot{exists: true, s: s, holders: []holder{{PID: 7, Name: "vim"}}}})
	if m = next.(model); !m.panicView || !m.pinned {
		t.Fatal("panic screen must pin the window")
	}
	if m = key(m, tea.KeyEscape, ""); m.panicView || m.pinned {
		t.Error("closing the panic screen must unpin the window")
	}
}
