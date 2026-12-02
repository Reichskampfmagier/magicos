package main

import (
	"testing"
	"time"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

func TestEventState(t *testing.T) {
	now := time.Date(2026, 11, 24, 23, 0, 0, 0, time.Local) // вторник, поздний вечер
	ev := func(day, hour int, status string) clock.Event {
		return clock.Event{At: time.Date(2026, 11, day, hour, 0, 0, 0, time.Local).UnixMilli(), Status: status}
	}
	for _, c := range []struct {
		name string
		e    clock.Event
		want theme.State
	}{
		{"сегодня — оранжевый", ev(24, 23, clock.On), theme.Paused},
		{"завтра рано утром — зелёный", ev(25, 1, clock.On), theme.Active},
		{"через 7 дней — ещё зелёный", ev(31, 9, clock.On), theme.Active},
		{"через 8 дней — серый", ev(32, 9, clock.On), theme.Inactive},
		{"сработало — красный мигающий", ev(24, 22, clock.Ringing), theme.Alert},
		{"замечено — красный ровно", ev(20, 9, clock.Seen), theme.Seen},
	} {
		if got := eventState(c.e, now); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestTodayState(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.Local)
	ev := func(d time.Duration, status string) clock.Event {
		return clock.Event{At: now.Add(d).UnixMilli(), Status: status}
	}
	for _, c := range []struct {
		name string
		e    clock.Event
		want theme.State
	}{
		{"через час — оранжевый", ev(time.Hour, clock.On), theme.Paused},
		{"через 1:59 — оранжевый", ev(119*time.Minute, clock.On), theme.Paused},
		{"через 2 часа — зелёный", ev(2*time.Hour, clock.On), theme.Active},
		{"сработало — красный мигающий", ev(-time.Hour, clock.Ringing), theme.Alert},
		{"замечено — красный ровно", ev(-time.Hour, clock.Seen), theme.Seen},
	} {
		if got := todayState(c.e, now); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDayLabel(t *testing.T) {
	today := time.Date(2026, 11, 24, 0, 0, 0, 0, time.Local)
	day := func(d int) time.Time { return today.AddDate(0, 0, d) }
	for _, c := range []struct {
		d    int
		want string
	}{
		{0, "Today"},
		{1, "Tomorrow"},
		{4, "In 4 days · 28 November 2026"},
		{-1, "Yesterday"},
		{-3, "3 days ago · 21 November 2026"},
	} {
		if got := dayLabel(day(c.d), today); got != c.want {
			t.Errorf("%d: %q, want %q", c.d, got, c.want)
		}
	}
}
