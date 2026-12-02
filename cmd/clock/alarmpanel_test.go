package main

import (
	"testing"
	"time"

	"magicos/internal/clock"
)

// В среду в 13:00 будильник по будням в 07:30: пн–ср — прошёл, чт–пт —
// ещё сработает; выключенный по выходным — △; одноразовый сегодня в 18:00
// — ещё сработает; звенящий — сегодня в своём часу.
func TestWeekMarks(t *testing.T) {
	m := newModel()
	m.now = time.Date(2026, 11, 25, 13, 0, 0, 0, time.Local) // среда
	m.alarms = []clock.Alarm{
		{Status: clock.On, Hour: 7, Minute: 30, Days: 0b0011111},
		{Status: clock.Off, Hour: 9, Days: 0b1100000},
		{Status: clock.On, Hour: 18, At: time.Date(2026, 11, 25, 18, 0, 0, 0, time.Local).UnixMilli()},
		{Status: clock.Ringing, Hour: 12},
	}
	w := m.weekMarks()
	want := map[[2]int]int{
		{0, 7}: weekPast, {2, 7}: weekPast, {3, 7}: weekOn, {4, 7}: weekOn, {5, 7}: weekNone,
		{5, 9}: weekOff, {6, 9}: weekOff, {2, 18}: weekOn, {2, 12}: weekRing,
	}
	for at, k := range want {
		if w[at[0]][at[1]] != k {
			t.Fatalf("day %d hour %d: %d, want %d", at[0], at[1], w[at[0]][at[1]], k)
		}
	}
}

func TestUntilShort(t *testing.T) {
	for d, want := range map[time.Duration]string{
		26*time.Hour + 5*time.Minute:   "1d 02h",
		5*time.Hour + 3*time.Minute:    "5h 03m",
		12*time.Minute + 5*time.Second: "12m 05s",
	} {
		if got := untilShort(d); got != want {
			t.Fatalf("%v: %q, want %q", d, got, want)
		}
	}
}
