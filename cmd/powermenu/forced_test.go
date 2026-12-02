package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/power"
)

func newForcedModel(f *fake) model {
	m := newModel(f)
	m.window, m.forced, m.width, m.height = true, true, 81, 21
	return m
}

// findClosed выполняет команду (и команды из пачки) и ищет итог закрытия
// принудительного меню.
func findClosed(cmd tea.Cmd) (closedMsg, bool) {
	if cmd == nil {
		return closedMsg{}, false
	}
	switch msg := cmd().(type) {
	case closedMsg:
		return msg, true
	case tea.BatchMsg:
		for _, c := range msg {
			if d, ok := findClosed(c); ok {
				return d, true
			}
		}
	}
	return closedMsg{}, false
}

// closeForced — q в принудительном меню и итог закрытия.
func closeForced(t *testing.T, m model) model {
	t.Helper()
	mm, cmd := m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"}) // не press: она сама выполняет команды
	m = mm.(model)
	msg, ok := findClosed(cmd)
	if !ok {
		t.Fatal("q must close the forced menu")
	}
	mm, _ = m.Update(msg)
	return mm.(model)
}

// В принудительном меню — logout, reboot, poweroff; сна нет, буква s
// ничего не выбирает.
func TestForcedActions(t *testing.T) {
	m := newForcedModel(&fake{})
	m, _ = press(t, m, "s")
	if m.opts != nil {
		t.Fatal("no suspend in the forced menu")
	}
	m, _ = press(t, m, "down", "down", "down", "enter")
	if m.opts == nil || m.opts.action != power.Poweroff {
		t.Fatalf("last row must be poweroff: %+v", m.opts)
	}
	view := ansi.Strip(m.View().Content)
	if strings.Contains(view, "suspend") || strings.Contains(view, "when") || !strings.Contains(view, "bed time") {
		t.Errorf("forced menu:\n%s", view)
	}
}

// Перезагрузка — всегда с обновлением, строки update нет; при сбое —
// только продолжить.
func TestForcedReboot(t *testing.T) {
	f := &fake{}
	m := newForcedModel(f)
	m, _ = press(t, m, "r")
	o := m.opts
	if got := o.fields(); len(got) != 2 || got[1] != fOnError || o.current() != fOnError {
		t.Fatalf("fields %v, row %v", got, o.current())
	}
	m, _ = press(t, m, "left", "left", "up", "enter")
	want := power.Request{Action: power.Reboot, Update: true, OnError: power.GoOnError}
	if len(f.scheduled) != 1 || f.scheduled[0] != want {
		t.Fatalf("scheduled %+v", f.scheduled)
	}
}

// У выключения обновление — по желанию; при сбое — только продолжить.
// С перезагрузки на выключение обновление не переносится.
func TestForcedPoweroff(t *testing.T) {
	f := &fake{}
	m := newForcedModel(f)
	m, _ = press(t, m, "r", "p")
	if m.opts.update || m.opts.current() != fUpdate {
		t.Fatalf("poweroff: update off, cursor on update: %+v", m.opts)
	}
	m, _ = press(t, m, "right", "down", "left", "up", "up", "enter")
	want := power.Request{Action: power.Poweroff, Update: true, OnError: power.GoOnError}
	if len(f.scheduled) != 1 || f.scheduled[0] != want {
		t.Fatalf("scheduled %+v", f.scheduled)
	}
}

// Закрыли — выход через ForcedLogoutIn и отметка для sleep-saver.
func TestForcedClose(t *testing.T) {
	f := &fake{autosleep: power.AutosleepOnce}
	m := closeForced(t, newForcedModel(f))
	want := power.Request{Action: power.Logout, Delay: power.Delay{Mode: power.In, In: ForcedLogoutIn}, Autosleep: power.AutosleepOnce}
	if len(f.scheduled) != 1 || f.scheduled[0] != want {
		t.Fatalf("scheduled %+v", f.scheduled)
	}
	if f.closed != 1 || !m.quit {
		t.Fatalf("mark %d, quit %v", f.closed, m.quit)
	}
}

// То, что сработает раньше таймера выхода или уже идёт, остаётся; позже —
// заменяется выходом.
func TestForcedCloseKeepsSooner(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		p        power.Pending
		schedule bool
	}{
		{power.Pending{Request: power.Request{Action: power.Logout}, Status: power.Waiting, When: now.Add(3 * time.Minute)}, false},
		{power.Pending{Request: power.Request{Action: power.Poweroff, Update: true}, Status: power.Running}, false},
		{power.Pending{Request: power.Request{Action: power.Suspend}, Status: power.Waiting, When: now.Add(3 * time.Hour)}, true},
	} {
		f := &fake{pending: []power.Pending{c.p}}
		m := newForcedModel(f)
		m.pending = f.pending
		m = closeForced(t, m)
		if got := len(f.scheduled) == 1; got != c.schedule || f.closed != 1 || !m.quit {
			t.Errorf("%+v: scheduled %+v, mark %d", c.p, f.scheduled, f.closed)
		}
	}
}

// Обычное меню отметок не оставляет и выхода не ставит.
func TestNormalCloseNoMark(t *testing.T) {
	f := &fake{}
	m, _ := press(t, newModel(f), "q")
	if !m.quit || f.closed != 0 || len(f.scheduled) != 0 {
		t.Fatalf("quit %v, mark %d, scheduled %+v", m.quit, f.closed, f.scheduled)
	}
}

// С --locked таймер выхода ставится неотменяемым, и X его не отменяет —
// ни в принудительном, ни в обычном меню.
func TestForcedCloseLocked(t *testing.T) {
	f := &fake{}
	m := newForcedModel(f)
	m.locked = true
	closeForced(t, m)
	if len(f.scheduled) != 1 || !f.scheduled[0].Locked {
		t.Fatalf("scheduled %+v", f.scheduled)
	}
	p := power.Pending{Request: f.scheduled[0], Status: power.Waiting, Since: time.Now(), When: time.Now().Add(ForcedLogoutIn)}
	for _, m := range []model{newForcedModel(f), newModel(f)} {
		m.pending = []power.Pending{p}
		m, _ = press(t, m, "x", "enter")
		if len(f.canceled) != 0 || m.cancelable() != nil {
			t.Fatalf("locked timer canceled: %+v", f.canceled)
		}
		if v := ansi.Strip(m.View().Content); !strings.Contains(v, "can't be canceled") {
			t.Errorf("no locked mark:\n%s", v)
		}
	}
}
