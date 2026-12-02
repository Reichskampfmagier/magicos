package clock

import (
	"slices"
	"testing"
	"time"
)

func TestShift(t *testing.T) {
	for _, c := range []struct {
		i, d int
		want []int
	}{
		{0, 1, []int{2, 1, 3, 4}},
		{3, -1, []int{1, 2, 4, 3}},
		{0, -1, []int{1, 2, 3, 4}}, // выше первого некуда
		{3, 1, []int{1, 2, 3, 4}},  // ниже последнего некуда
		{1, 5, []int{1, 3, 4, 2}},  // упор в край
	} {
		l := []int{1, 2, 3, 4}
		shift(l, c.i, c.d)
		if !slices.Equal(l, c.want) {
			t.Errorf("shift(%d, %d) = %v, want %v", c.i, c.d, l, c.want)
		}
	}
}

func TestMoveInStore(t *testing.T) {
	s, _, changes := fakeStore(t)
	a, _ := s.Add(time.Minute)
	b, _ := s.Add(time.Minute)
	before := *changes
	must(t, s.MoveTimer(b, -1))
	if l := s.List(); l[0].ID != b || l[1].ID != a {
		t.Fatalf("timers: %v", timerOrder(l))
	}
	if *changes != before+1 {
		t.Fatal("no Changed on move")
	}
	x, _ := s.AddAlarm(7, 0, 0)
	y, _ := s.AddAlarm(8, 0, 0)
	must(t, s.MoveAlarm(x, 1))
	if l := s.ListAlarms(); l[0].ID != y {
		t.Fatalf("alarms: %+v", l)
	}
	p := s.AddStopwatch()
	q := s.AddStopwatch()
	must(t, s.MoveStopwatch(q, -1))
	if l := s.ListStopwatches(); l[0].ID != q || l[1].ID != p {
		t.Fatalf("stopwatches: %+v", l)
	}
	if err := s.MoveTimer(99, 1); err != ErrNotFound {
		t.Fatalf("move missing: %v", err)
	}
}

func timerOrder(l []Timer) []uint32 {
	ids := make([]uint32, len(l))
	for i, t := range l {
		ids[i] = t.ID
	}
	return ids
}
