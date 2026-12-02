package main

import (
	"testing"
	"time"
)

// Цифры — в порядке вкладок: time, timer, alarm, calendar, stopwatch.
func TestScreenKeys(t *testing.T) {
	want := []screen{scrTime, scrTimer, scrAlarm, scrCalendar, scrStopwatch}
	for i, s := range want {
		k := string(rune('1' + i))
		if got, ok := keyScreen(k); !ok || got != s {
			t.Fatalf("key %s → %v, want %v", k, got, s)
		}
		if screenKey(s) != i+1 {
			t.Fatalf("screen %v → key %d, want %d", s, screenKey(s), i+1)
		}
	}
	for _, k := range []string{"0", "6", "a", "12"} {
		if _, ok := keyScreen(k); ok {
			t.Fatalf("%q opens a screen", k)
		}
	}

	m := newModel()
	mm, _ := m.update(press('2'))
	if mm.(model).scr != scrTimer {
		t.Fatal("2 did not open timer")
	}
	m.ed = timerEditor(0, 0)
	m.scr = scrTimer
	mm, _ = m.update(press('1'))
	if mm.(model).scr != scrTimer {
		t.Fatal("digit in the editor switched the screen")
	}
}

func TestDateLine(t *testing.T) {
	if got := dateLine(time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)); got != "⁴Tue 24 ¹¹Nov 2026" {
		t.Fatalf("got %q", got)
	}
}
