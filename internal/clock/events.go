package clock

import (
	"cmp"
	"slices"
	"time"
)

// event — событие календаря внутри службы. Срабатывает как будильник:
// в свой момент становится ringing; Enter делает его seen. Удаляется
// только явно.
type event struct {
	id     uint32
	at     time.Time
	name   string // обязательно
	status string // On, Ringing или Seen
}

// ListEvents — все события, от ближайшего к дальнему.
func (s *Store) ListEvents() []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	res := make([]Event, 0, len(s.events))
	for _, e := range s.events {
		res = append(res, e.view())
	}
	slices.SortStableFunc(res, func(a, b Event) int { return cmp.Compare(a.At, b.At) })
	return res
}

// view — событие, как его видят окно и служба.
func (e *event) view() Event {
	return Event{ID: e.id, At: e.at.UnixMilli(), Name: e.name, Status: e.status}
}

// AddEvent — новое событие в момент at с именем name (обязательно).
// Момент должен быть ещё впереди.
func (s *Store) AddEvent(at time.Time, name string) (uint32, error) {
	name = cleanName(name)
	if name == "" {
		return 0, ErrNoName
	}
	s.mu.Lock()
	if !at.After(s.wall()) {
		s.mu.Unlock()
		return 0, ErrPast
	}
	s.eventID++
	id := s.eventID
	s.events = append(s.events, &event{id: id, at: at, name: name, status: On})
	s.schedule()
	s.mu.Unlock()
	s.changed()
	return id, nil
}

// SetEvent — новый момент события (тоже впереди); оно снова ждёт.
func (s *Store) SetEvent(id uint32, at time.Time) error {
	return s.updateEvent(id, func(e *event) error {
		if !at.After(s.wall()) {
			return ErrPast
		}
		e.at, e.status = at, On
		return nil
	})
}

// RenameEvent — новое имя события; пустое нельзя.
func (s *Store) RenameEvent(id uint32, name string) error {
	name = cleanName(name)
	if name == "" {
		return ErrNoName
	}
	return s.updateEvent(id, func(e *event) error {
		e.name = name
		return nil
	})
}

// EventSeen — сработавшее событие заметили: оно остаётся, но не зовёт.
func (s *Store) EventSeen(id uint32) error {
	return s.updateEvent(id, func(e *event) error {
		if e.status != Ringing {
			return ErrState
		}
		e.status = Seen
		return nil
	})
}

// RemoveEvent — удалить событие.
func (s *Store) RemoveEvent(id uint32) error {
	s.mu.Lock()
	i := s.findEvent(id)
	if i < 0 {
		s.mu.Unlock()
		return ErrNotFound
	}
	s.events = append(s.events[:i], s.events[i+1:]...)
	s.schedule()
	s.mu.Unlock()
	s.changed()
	return nil
}

// updateEvent меняет одно событие и перепланирует проверку.
func (s *Store) updateEvent(id uint32, f func(*event) error) error {
	s.mu.Lock()
	i := s.findEvent(id)
	if i < 0 {
		s.mu.Unlock()
		return ErrNotFound
	}
	if err := f(s.events[i]); err != nil {
		s.mu.Unlock()
		return err
	}
	s.schedule()
	s.mu.Unlock()
	s.changed()
	return nil
}

func (s *Store) findEvent(id uint32) int {
	for i, e := range s.events {
		if e.id == id {
			return i
		}
	}
	return -1
}
