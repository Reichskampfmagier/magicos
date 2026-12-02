package clock

import "time"

// stopwatch — секундомер внутри службы. Время идёт по настенным часам:
// сон компьютера тоже засчитывается.
type stopwatch struct {
	id      uint32
	status  string        // Run или Pause
	acc     time.Duration // накоплено до последнего запуска
	started time.Time     // только для run: когда запустили
	name    string
	laps    []time.Duration // круги по порядку: длительность каждого
}

// MaxLaps — больше стольких кругов секундомер не помнит.
const MaxLaps = 999

// ListStopwatches — все секундомеры в порядке создания.
func (s *Store) ListStopwatches() []Stopwatch {
	s.mu.Lock()
	defer s.mu.Unlock()
	res := make([]Stopwatch, 0, len(s.watches))
	for _, w := range s.watches {
		res = append(res, w.view())
	}
	return res
}

// view — секундомер, как его видят окно и служба.
func (w *stopwatch) view() Stopwatch {
	x := Stopwatch{ID: w.id, Status: w.status, Acc: w.acc.Milliseconds(), Name: w.name}
	for _, l := range w.laps {
		x.Laps = append(x.Laps, l.Milliseconds())
	}
	if w.status == Run {
		x.Started = w.started.UnixMilli()
	}
	return x
}

// AddStopwatch — новый секундомер, сразу запущенный.
func (s *Store) AddStopwatch() uint32 {
	s.mu.Lock()
	s.watchID++
	id := s.watchID
	s.watches = append(s.watches, &stopwatch{id: id, status: Run, started: s.wall()})
	s.mu.Unlock()
	s.changed()
	return id
}

// StopwatchStart — продолжить с паузы.
func (s *Store) StopwatchStart(id uint32) error {
	return s.updateWatch(id, func(w *stopwatch) error {
		if w.status != Pause {
			return ErrState
		}
		w.status, w.started = Run, s.wall()
		return nil
	})
}

// StopwatchPause — поставить идущий на паузу.
func (s *Store) StopwatchPause(id uint32) error {
	return s.updateWatch(id, func(w *stopwatch) error {
		if w.status != Run {
			return ErrState
		}
		w.acc += max(s.wall().Sub(w.started), 0)
		w.status, w.started = Pause, time.Time{}
		return nil
	})
}

// StopwatchReset — в ноль и на паузу, круги стираются. Работает из любого
// статуса.
func (s *Store) StopwatchReset(id uint32) error {
	return s.updateWatch(id, func(w *stopwatch) error {
		w.status, w.acc, w.started, w.laps = Pause, 0, time.Time{}, nil
		return nil
	})
}

// StopwatchLap — закончить круг у идущего секундомера: круг — время с
// конца прошлого круга (или с начала).
func (s *Store) StopwatchLap(id uint32) error {
	return s.updateWatch(id, func(w *stopwatch) error {
		if w.status != Run || len(w.laps) >= MaxLaps {
			return ErrState
		}
		total := w.acc + max(s.wall().Sub(w.started), 0)
		for _, l := range w.laps {
			total -= l
		}
		w.laps = append(w.laps, max(total, 0))
		return nil
	})
}

// RenameStopwatch — новое имя секундомера; пустое — убрать имя.
func (s *Store) RenameStopwatch(id uint32, name string) error {
	name = cleanName(name)
	return s.updateWatch(id, func(w *stopwatch) error {
		w.name = name
		return nil
	})
}

// RemoveStopwatch — удалить секундомер.
func (s *Store) RemoveStopwatch(id uint32) error {
	s.mu.Lock()
	i := s.findWatch(id)
	if i < 0 {
		s.mu.Unlock()
		return ErrNotFound
	}
	s.watches = append(s.watches[:i], s.watches[i+1:]...)
	s.mu.Unlock()
	s.changed()
	return nil
}

// updateWatch меняет один секундомер. Срабатывать секундомеру нечему,
// поэтому проверку по часам он не планирует.
func (s *Store) updateWatch(id uint32, f func(*stopwatch) error) error {
	s.mu.Lock()
	i := s.findWatch(id)
	if i < 0 {
		s.mu.Unlock()
		return ErrNotFound
	}
	if err := f(s.watches[i]); err != nil {
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()
	s.changed()
	return nil
}

func (s *Store) findWatch(id uint32) int {
	for i, w := range s.watches {
		if w.id == id {
			return i
		}
	}
	return -1
}
