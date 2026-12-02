package main

import (
	"testing"
	"time"

	"magicos/internal/clock"
)

func TestNextChange(t *testing.T) {
	base := time.UnixMilli(1_000_000_000_000) // ровно начало секунды
	start := base.Add(300 * time.Millisecond)
	run := clock.Timer{Status: clock.Run, Deadline: start.Add(5 * time.Second).UnixMilli()}

	// Только что запущенный 5-секундный таймер показывает 5, а не 6.
	if v := hms(run.Remaining(start)); v[2] != 5 {
		t.Fatalf("на старте: %v", v)
	}
	// Без таймеров — смена секунды часов.
	if got := nextChange(start, nil); !got.Equal(base.Add(time.Second)) {
		t.Fatalf("без таймеров: %v", got.Sub(base))
	}
	// С таймером: часы сменятся раньше (через 0,7 с), чем таймер (через 1 с).
	if got := nextChange(start, []clock.Timer{run}); !got.Equal(base.Add(time.Second)) {
		t.Fatalf("на старте: %v", got.Sub(base))
	}
	// В 1,0 с осталось 4,3 — цифра таймера сменится в 1,3 с, до часов.
	now := base.Add(time.Second)
	want := start.Add(time.Second)
	if got := nextChange(now, []clock.Timer{run}); !got.Equal(want) {
		t.Fatalf("после первой секунды: %v", got.Sub(base))
	}
	if v := hms(run.Remaining(want)); v[2] != 4 {
		t.Fatalf("в момент смены: %v", v)
	}
	// Таймер на паузе часам не мешает.
	paused := clock.Timer{Status: clock.Pause, Left: 4300}
	if got := nextChange(now, []clock.Timer{paused}); !got.Equal(base.Add(2 * time.Second)) {
		t.Fatalf("пауза: %v", got.Sub(base))
	}
}
