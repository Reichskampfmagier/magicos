package main

import (
	"testing"
	"time"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

// В 11:00 событие в 23:00 — тусклое; в 22:59 — яркое; через сутки — нет.
// Если в клетке и ближнее, и дальнее, горит ближнее.
func TestDialMarks(t *testing.T) {
	m := newModel()
	m.now = time.Date(2026, 11, 24, 11, 0, 5, 0, time.Local)
	at := func(day, h, min int) int64 { return time.Date(2026, 11, 24+day, h, min, 0, 0, time.Local).UnixMilli() }
	bright := func(cell int) (bool, bool) {
		for _, mk := range m.dialMarks(m.st) {
			if mk.cell == cell {
				return mk.bright, true
			}
		}
		return false, false
	}

	m.events = []clock.Event{{Status: clock.On, At: at(0, 23, 0)}}
	if b, ok := bright(55); !ok || b {
		t.Fatal("23:00 at 11:00 must be faint")
	}
	m.events = []clock.Event{{Status: clock.On, At: at(0, 22, 59)}}
	if b, ok := bright(54); !ok || !b {
		t.Fatal("22:59 at 11:00 must be bright")
	}
	m.events = []clock.Event{{Status: clock.On, At: at(1, 11, 30)}}
	if _, ok := bright(57); ok {
		t.Fatal("tomorrow 11:30 must not show")
	}
	m.events = []clock.Event{{Status: clock.On, At: at(0, 23, 0)}, {Status: clock.On, At: at(0, 11, 5)}}
	if b, ok := bright(55); !ok || !b {
		t.Fatal("near one must win")
	}
}

// Будильник и событие в одном месте — фиолетовое «A,N».
func TestDayMarksMerge(t *testing.T) {
	m := newModel()
	m.now = time.Date(2026, 11, 24, 11, 0, 0, 0, time.Local)
	at := time.Date(2026, 11, 24, 18, 0, 0, 0, time.Local).UnixMilli()
	m.alarms = []clock.Alarm{{Status: clock.On, At: at}}
	m.events = []clock.Event{{Status: clock.On, At: at}}
	marks := m.dayMarks(2, 1)
	ks, ok := marks[1+36]
	if !ok || ks.letters() != "A,N" || ks.color(m.st) != m.st.Color(theme.Busy) {
		t.Fatalf("got %v %q", ok, ks.letters())
	}
}
