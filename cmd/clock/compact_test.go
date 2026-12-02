package main

import (
	"testing"

	"magicos/internal/clock"
)

// D на экране времени — компактный режим; в нём работает только D;
// сработавшее выключает его и открывает вкладку тревоги.
func TestCompact(t *testing.T) {
	m := newModel()
	m.listed = true
	mm, _ := m.update(press('d'))
	m = mm.(model)
	if !m.compact {
		t.Fatal("d did not enter compact")
	}
	for _, r := range []rune{'2', 'f', 'x'} {
		if mm, _ := m.update(press(r)); !mm.(model).compact || mm.(model).scr != scrTime {
			t.Fatalf("%c worked in compact", r)
		}
	}
	if _, cmd := m.update(press('q')); cmd == nil || !isQuit(cmd) {
		t.Fatal("q did not quit compact")
	}
	if mm, _ := m.update(press('d')); mm.(model).compact {
		t.Fatal("d did not leave compact")
	}
	mm, _ = m.update(listsMsg{timers: []clock.Timer{{ID: 1, Status: clock.Alert, Total: 1000}}})
	if m2 := mm.(model); m2.compact || m2.scr != scrTimer {
		t.Fatalf("alert: compact %v, screen %v", m2.compact, m2.scr)
	}
}
