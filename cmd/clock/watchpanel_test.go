package main

import (
	"testing"
	"time"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

func TestLapDelta(t *testing.T) {
	for d, want := range map[time.Duration]string{
		3400 * time.Millisecond:  "+00:03.4",
		-1800 * time.Millisecond: "−00:01.8",
		0:                        "±00:00.0",
	} {
		if got := lapDelta(d); got != want {
			t.Fatalf("%v: %q, want %q", d, got, want)
		}
	}
}

// Сброшенный — idle; с кругами или временем на паузе — pause.
func TestWatchStatus(t *testing.T) {
	now := time.Now()
	if s, l := watchStatus(clock.Stopwatch{Status: clock.Pause}, now); s != theme.Inactive || l != "idle" {
		t.Fatalf("reset: %v %q", s, l)
	}
	if s, _ := watchStatus(clock.Stopwatch{Status: clock.Pause, Acc: 1}, now); s != theme.Paused {
		t.Fatalf("paused: %v", s)
	}
	if s, _ := watchStatus(clock.Stopwatch{Status: clock.Run, Started: now.UnixMilli()}, now); s != theme.Active {
		t.Fatalf("running: %v", s)
	}
}

// R — вопрос «reset?», Enter — сброс; F — круг только у идущего.
func TestWatchResetLap(t *testing.T) {
	m := newModel()
	m.client = &clock.Client{}
	m.scr = scrStopwatch
	m.now = time.Now()
	m.watches = []clock.Stopwatch{{ID: 4, Status: clock.Pause, Acc: 5000}}
	m.watchSel = 4
	mm, _ := m.update(press('r'))
	if m2 := mm.(model); !m2.asking(4) || m2.confirmAsk != "reset?" {
		t.Fatal("r did not ask reset?")
	}
	if _, cmd := m.watchKey("f"); cmd != nil {
		t.Fatal("lap on pause")
	}
	m.watches[0] = clock.Stopwatch{ID: 4, Status: clock.Run, Started: m.now.UnixMilli()}
	if _, cmd := m.watchKey("f"); cmd == nil {
		t.Fatal("no lap while running")
	}
}
