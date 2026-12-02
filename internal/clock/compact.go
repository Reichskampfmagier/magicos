package clock

// Компактный режим окна часов: остаются только время и дата. Служба помнит,
// открывать ли окно сразу в нём (настройка «compact mode»).

// DefaultCompact — открывать ли окно в компактном режиме, пока это не
// меняли.
const DefaultCompact = false

// Compact — открывать ли окно в компактном режиме.
func (s *Store) Compact() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.compact
}

// SetCompact — открывать ли окно в компактном режиме.
func (s *Store) SetCompact(on bool) {
	s.mu.Lock()
	s.compact = on
	s.mu.Unlock()
	s.changed()
}
