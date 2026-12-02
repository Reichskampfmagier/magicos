package clock

// Световой день: окно часов закрашивает время от восхода до заката на
// шкале суток. Служба помнит только, показывать ли его; восход и закат
// окно считает само по часовому поясу системы.

// DefaultDaylight — показывать световой день, пока это не меняли.
const DefaultDaylight = true

// Daylight — показывать ли световой день.
func (s *Store) Daylight() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.daylight
}

// SetDaylight — показывать ли световой день.
func (s *Store) SetDaylight(on bool) {
	s.mu.Lock()
	s.daylight = on
	s.mu.Unlock()
	s.changed()
}
