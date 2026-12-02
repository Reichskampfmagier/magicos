package clock

// Громкость сигнала — в процентах, как у pactl: 0 — тишина, 100 — полная
// громкость потока. Сигнал звучит через PipeWire и вдобавок зависит от
// общей громкости системы.

// DefaultVolume — громкость сигнала, пока её не меняли. Невысокая: общий
// звук системы у человека может быть громким.
const DefaultVolume = 30

// Volume — громкость сигнала, в процентах.
func (s *Store) Volume() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.volume
}

// SetVolume — новая громкость сигнала, 0–100.
func (s *Store) SetVolume(p int) error {
	if p < 0 || p > 100 {
		return ErrBadVolume
	}
	s.mu.Lock()
	s.volume = p
	s.mu.Unlock()
	s.changed()
	return nil
}

// Ringing — сколько сработало и ещё не замечено: таймеров, будильников
// и событий вместе. Пока больше нуля, звучит сигнал.
func (s *Store) Ringing() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, e := range s.timers {
		if e.status == Alert {
			n++
		}
	}
	for _, a := range s.alarms {
		if a.status == Ringing {
			n++
		}
	}
	for _, e := range s.events {
		if e.status == Ringing {
			n++
		}
	}
	return n
}
