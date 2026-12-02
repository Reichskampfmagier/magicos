package clock

import (
	"testing"
	"time"
)

func watchStatus(t *testing.T, s *Store, id uint32) Stopwatch {
	t.Helper()
	for _, w := range s.ListStopwatches() {
		if w.ID == id {
			return w
		}
	}
	t.Fatalf("stopwatch %d not found", id)
	return Stopwatch{}
}

func TestStopwatchLifecycle(t *testing.T) {
	s, now, _ := fakeStore(t)
	id := s.AddStopwatch() // сразу идёт
	elapsed := func() time.Duration { return watchStatus(t, s, id).Elapsed(*now) }

	*now = now.Add(1500 * time.Millisecond)
	if w := watchStatus(t, s, id); w.Status != Run || elapsed() != 1500*time.Millisecond {
		t.Fatalf("running: %+v, %v", w, elapsed())
	}
	must(t, s.StopwatchPause(id))
	*now = now.Add(time.Hour) // на паузе время не идёт
	if w := watchStatus(t, s, id); w.Status != Pause || elapsed() != 1500*time.Millisecond {
		t.Fatalf("paused: %+v, %v", w, elapsed())
	}
	if err := s.StopwatchPause(id); err != ErrState {
		t.Fatalf("pause twice: %v", err)
	}
	must(t, s.StopwatchStart(id))
	*now = now.Add(2 * time.Second) // продолжает с накопленного
	if got := elapsed(); got != 3500*time.Millisecond {
		t.Fatalf("resumed: %v", got)
	}
	if err := s.StopwatchStart(id); err != ErrState {
		t.Fatalf("start twice: %v", err)
	}
	must(t, s.StopwatchReset(id)) // в ноль и на паузу
	*now = now.Add(time.Minute)
	if w := watchStatus(t, s, id); w.Status != Pause || elapsed() != 0 {
		t.Fatalf("reset: %+v, %v", w, elapsed())
	}
}

// Время идёт по настенным часам: сон компьютера засчитывается.
func TestStopwatchCountsSleep(t *testing.T) {
	s, now, _ := fakeStore(t)
	id := s.AddStopwatch()
	*now = now.Add(8 * time.Hour)
	if got := watchStatus(t, s, id).Elapsed(*now); got != 8*time.Hour {
		t.Fatalf("after sleep: %v", got)
	}
}

func TestStopwatchRenameRemove(t *testing.T) {
	s, _, changes := fakeStore(t)
	id := s.AddStopwatch()
	if *changes != 1 {
		t.Fatalf("no Changed on add")
	}
	must(t, s.RenameStopwatch(id, " бег "))
	if w := watchStatus(t, s, id); w.Name != "бег" {
		t.Fatalf("name = %q", w.Name)
	}
	aid, _ := s.AddAlarm(7, 0, 0) // у всех свои номера
	if aid != id {
		t.Fatalf("ids: alarm %d, stopwatch %d", aid, id)
	}
	must(t, s.RemoveStopwatch(id))
	if len(s.ListStopwatches()) != 0 || len(s.ListAlarms()) != 1 {
		t.Fatalf("remove stopwatch touched alarms")
	}
	if err := s.StopwatchReset(id); err != ErrNotFound {
		t.Fatalf("reset removed: %v", err)
	}
}

// Круг — время с конца прошлого круга; на паузе кругов нет; сброс
// стирает круги; круги переживают перезапуск.
func TestStopwatchLaps(t *testing.T) {
	s, now, _ := fakeStore(t)
	id := s.AddStopwatch()
	*now = now.Add(70 * time.Second)
	must(t, s.StopwatchLap(id))
	*now = now.Add(61 * time.Second)
	must(t, s.StopwatchLap(id))
	if l := watchStatus(t, s, id).Laps; len(l) != 2 || l[0] != 70000 || l[1] != 61000 {
		t.Fatalf("laps %v", l)
	}
	r := NewStore(func() {})
	r.Restore(s.State())
	if l := watchStatus(t, r, id).Laps; len(l) != 2 {
		t.Fatalf("restored laps %v", l)
	}
	must(t, s.StopwatchPause(id))
	if s.StopwatchLap(id) == nil {
		t.Fatal("lap on pause")
	}
	must(t, s.StopwatchReset(id))
	if l := watchStatus(t, s, id).Laps; len(l) != 0 {
		t.Fatalf("laps after reset %v", l)
	}
}
