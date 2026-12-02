package clock

import (
	"testing"
	"time"
)

func eventStatus(t *testing.T, s *Store, id uint32) Event {
	t.Helper()
	for _, e := range s.ListEvents() {
		if e.ID == id {
			return e
		}
	}
	t.Fatalf("event %d not found", id)
	return Event{}
}

// Часы в тестах стоят на 23.11.2026 12:00 (fakeStore).
func TestEventLifecycle(t *testing.T) {
	s, now, _ := fakeStore(t)
	at := now.Add(time.Hour)
	id, err := s.AddEvent(at, "  врач  ")
	if err != nil {
		t.Fatal(err)
	}
	if e := eventStatus(t, s, id); e.Status != On || e.Name != "врач" || e.At != at.UnixMilli() {
		t.Fatalf("after add: %+v", e)
	}
	if err := s.EventSeen(id); err != ErrState {
		t.Fatalf("seen before ringing: %v", err)
	}
	*now = at
	s.check()
	if e := eventStatus(t, s, id); e.Status != Ringing {
		t.Fatalf("should ring: %+v", e)
	}
	must(t, s.EventSeen(id))
	if e := eventStatus(t, s, id); e.Status != Seen {
		t.Fatalf("after seen: %+v", e)
	}
	// Замеченное остаётся, пока его не удалят.
	*now = now.Add(48 * time.Hour)
	s.check()
	if e := eventStatus(t, s, id); e.Status != Seen {
		t.Fatalf("later: %+v", e)
	}
	must(t, s.RemoveEvent(id))
	if len(s.ListEvents()) != 0 {
		t.Fatal("not removed")
	}
}

func TestEventRules(t *testing.T) {
	s, now, _ := fakeStore(t)
	if _, err := s.AddEvent(now.Add(time.Hour), "   "); err != ErrNoName {
		t.Fatalf("empty name: %v", err)
	}
	if _, err := s.AddEvent(*now, "x"); err != ErrPast {
		t.Fatalf("now: %v", err)
	}
	if _, err := s.AddEvent(now.Add(-time.Minute), "x"); err != ErrPast {
		t.Fatalf("past: %v", err)
	}
	id, _ := s.AddEvent(now.Add(time.Hour), "x")
	if err := s.RenameEvent(id, ""); err != ErrNoName {
		t.Fatalf("rename empty: %v", err)
	}
	if err := s.SetEvent(id, now.Add(-time.Hour)); err != ErrPast {
		t.Fatalf("set past: %v", err)
	}
	// Перенос сработавшего — оно снова ждёт.
	*now = now.Add(time.Hour)
	s.check()
	must(t, s.SetEvent(id, now.Add(time.Hour)))
	if e := eventStatus(t, s, id); e.Status != On {
		t.Fatalf("after set: %+v", e)
	}
}

// Список — от ближайшего к дальнему, а не в порядке добавления.
func TestEventsSorted(t *testing.T) {
	s, now, _ := fakeStore(t)
	far, _ := s.AddEvent(now.Add(72*time.Hour), "far")
	near, _ := s.AddEvent(now.Add(time.Hour), "near")
	mid, _ := s.AddEvent(now.Add(24*time.Hour), "mid")
	l := s.ListEvents()
	if l[0].ID != near || l[1].ID != mid || l[2].ID != far {
		t.Fatalf("order: %+v", l)
	}
}

// После сна компьютера проспанное событие срабатывает при первой проверке.
func TestEventAfterSleep(t *testing.T) {
	s, now, _ := fakeStore(t)
	id, _ := s.AddEvent(now.Add(time.Hour), "x")
	*now = now.Add(10 * time.Hour)
	s.check()
	if e := eventStatus(t, s, id); e.Status != Ringing {
		t.Fatalf("after sleep: %+v", e)
	}
}
