package clock

import "errors"

// Время сна: когда человек встаёт и когда ложится. Окно часов закрашивает
// это время на шкале суток. Хранится в службе вместе с громкостью, чтобы
// пережить окно и перезапуск.

// Sleep — время сна. Wake и Bed — минуты от полуночи (0–1439); On —
// показывать ли его вообще.
type Sleep struct {
	On   bool
	Wake int32 // подъём
	Bed  int32 // отбой
}

// DefaultSleep — время сна, пока его не меняли.
var DefaultSleep = Sleep{On: true, Wake: 7 * 60, Bed: 23 * 60}

// ErrBadSleep — время сна вне суток или подъём совпадает с отбоем.
var ErrBadSleep = errors.New("bad sleep time")

// valid — время сна имеет смысл.
func (x Sleep) valid() bool {
	in := func(m int32) bool { return m >= 0 && m < 24*60 }
	return in(x.Wake) && in(x.Bed) && x.Wake != x.Bed
}

// Sleep — время сна.
func (s *Store) Sleep() Sleep {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sleep
}

// SetSleep — новое время сна.
func (s *Store) SetSleep(x Sleep) error {
	if !x.valid() {
		return ErrBadSleep
	}
	s.mu.Lock()
	s.sleep = x
	s.mu.Unlock()
	s.changed()
	return nil
}
