package clock

import (
	"strings"
	"testing"
	"time"
)

// fakeStore — Store с подставными часами: время двигает тест,
// проверку срабатывания тест вызывает сам.
func fakeStore(t *testing.T) (*Store, *time.Time, *int) {
	t.Helper()
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	changes := 0
	s := NewStore(func() { changes++ })
	s.now = func() time.Time { return now }
	s.after = func(time.Duration, func()) func() bool { return func() bool { return true } }
	return s, &now, &changes
}

func status(t *testing.T, s *Store, id uint32) Timer {
	t.Helper()
	for _, x := range s.List() {
		if x.ID == id {
			return x
		}
	}
	t.Fatalf("timer %d not found", id)
	return Timer{}
}

func TestLifecycle(t *testing.T) {
	s, now, changes := fakeStore(t)

	id, err := s.Add(90 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if x := status(t, s, id); x.Status != Wait || x.Left != 90_000 || x.Total != 90_000 {
		t.Fatalf("after add: %+v", x)
	}

	must(t, s.Start(id))
	*now = now.Add(30 * time.Second)
	if x := status(t, s, id); x.Status != Run || x.Left != 60_000 || x.Remaining(*now) != 60*time.Second {
		t.Fatalf("running: %+v", x)
	}

	must(t, s.Pause(id))
	*now = now.Add(time.Hour) // на паузе время не идёт
	if x := status(t, s, id); x.Status != Pause || x.Left != 60_000 {
		t.Fatalf("paused: %+v", x)
	}

	must(t, s.Start(id))
	*now = now.Add(59 * time.Second)
	s.check()
	if x := status(t, s, id); x.Status != Run {
		t.Fatalf("fired too early: %+v", x)
	}
	*now = now.Add(time.Second)
	s.check()
	if x := status(t, s, id); x.Status != Alert || x.Left != 0 {
		t.Fatalf("not fired: %+v", x)
	}

	if err := s.Start(id); err != ErrState {
		t.Fatalf("start from alert: %v", err)
	}
	must(t, s.Reset(id))
	if x := status(t, s, id); x.Status != Wait || x.Left != 90_000 {
		t.Fatalf("after reset: %+v", x)
	}
	if *changes != 6 { // add, start, pause, start, fire, reset
		t.Fatalf("changes = %d", *changes)
	}
}

func TestSetAndRemove(t *testing.T) {
	s, _, _ := fakeStore(t)
	a, _ := s.Add(time.Minute)
	b, _ := s.Add(time.Hour)
	must(t, s.Start(a))
	must(t, s.Set(a, 5*time.Minute))
	if x := status(t, s, a); x.Status != Wait || x.Total != 300_000 || x.Left != 300_000 {
		t.Fatalf("after set: %+v", x)
	}
	must(t, s.Remove(a))
	if l := s.List(); len(l) != 1 || l[0].ID != b {
		t.Fatalf("after remove: %+v", l)
	}
	if err := s.Remove(a); err != ErrNotFound {
		t.Fatalf("remove twice: %v", err)
	}
}

func TestRename(t *testing.T) {
	s, _, _ := fakeStore(t)
	id, _ := s.Add(time.Minute)
	must(t, s.Rename(id, "  чай  "))
	if x := status(t, s, id); x.Name != "чай" {
		t.Fatalf("name = %q", x.Name)
	}
	must(t, s.Rename(id, strings.Repeat("я", MaxName+5)))
	if x := status(t, s, id); len([]rune(x.Name)) != MaxName {
		t.Fatalf("long name = %q", x.Name)
	}
	must(t, s.Rename(id, ""))
	if x := status(t, s, id); x.Name != "" {
		t.Fatalf("cleared name = %q", x.Name)
	}
	if err := s.Rename(id+1, "x"); err != ErrNotFound {
		t.Fatalf("rename missing: %v", err)
	}
}

func TestBadTotal(t *testing.T) {
	s, _, _ := fakeStore(t)
	for _, d := range []time.Duration{0, -time.Second, MaxTotal + time.Second} {
		if _, err := s.Add(d); err != ErrBadTotal {
			t.Errorf("Add(%v) = %v", d, err)
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
