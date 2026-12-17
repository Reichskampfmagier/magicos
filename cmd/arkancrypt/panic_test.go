package main

import (
	"os"
	"os/exec"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/sys/unix"
)

// Сокет: первое окно слушает, второе — нет; нажатие доходит.
func TestPanicSocket(t *testing.T) {
	p := testPaths(t)
	if sendPanic(p) {
		t.Fatal("sent with no window")
	}
	l := listenPanic(p)
	if l == nil {
		t.Fatal("no listener")
	}
	defer l.Close()
	if listenPanic(p) != nil {
		t.Error("second window must not listen")
	}
	got := make(chan string, 1)
	go func() { // пустые подключения (проверка «слушает ли кто») пропускаем
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			b := make([]byte, 16)
			n, _ := c.Read(b)
			c.Close()
			if n > 0 {
				got <- string(b[:n])
				return
			}
		}
	}()
	if !sendPanic(p) {
		t.Fatal("send failed")
	}
	if s := <-got; s != "panic\n" {
		t.Errorf("got %q", s)
	}
}

// Второе нажатие раньше PanicGap ничего не делает, позже — убивает и
// закрывает; Enter — сразу; Esc только снимает вопрос.
func TestPanicGap(t *testing.T) {
	m := newModel(testPaths(t), udisks{}, nil)
	m.loaded = true
	m.snap = snapshot{exists: true, s: archState{Stage: stMounted, Mount: "/m"}}
	m.panicAt = time.Now()
	next, cmd := m.Update(panicMsg{})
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
	if m2 := key(m, tea.KeyEscape, ""); m2.working != "" || !m2.panicAt.IsZero() || m2.quit {
		t.Error("esc must only drop the question")
	}
}

// Сигнал получают только те, кто держит файлы под mount.
func TestSignalHolders(t *testing.T) {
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

	signalHolders(dir, unix.SIGTERM)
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
