package clock

// Порядок в списках задаёт человек: строку можно сдвинуть вверх или вниз
// (в окне — alt+↑/↓). Порядок живёт в службе, как и всё остальное.

// shift сдвигает элемент i списка l на d мест, с упором в края.
func shift[E any](l []E, i, d int) {
	for ; d > 0 && i < len(l)-1; d-- {
		l[i], l[i+1] = l[i+1], l[i]
		i++
	}
	for ; d < 0 && i > 0; d++ {
		l[i], l[i-1] = l[i-1], l[i]
		i--
	}
}

// reorder сдвигает в списке элемент, который нашёл find, на d мест.
func (s *Store) reorder(find func() int, move func(i int)) error {
	s.mu.Lock()
	i := find()
	if i < 0 {
		s.mu.Unlock()
		return ErrNotFound
	}
	move(i)
	s.mu.Unlock()
	s.changed()
	return nil
}

// MoveTimer сдвигает таймер на d мест (меньше нуля — вверх).
func (s *Store) MoveTimer(id uint32, d int) error {
	return s.reorder(func() int { return s.find(id) }, func(i int) { shift(s.timers, i, d) })
}

// MoveAlarm сдвигает будильник на d мест (меньше нуля — вверх).
func (s *Store) MoveAlarm(id uint32, d int) error {
	return s.reorder(func() int { return s.findAlarm(id) }, func(i int) { shift(s.alarms, i, d) })
}

// MoveStopwatch сдвигает секундомер на d мест (меньше нуля — вверх).
func (s *Store) MoveStopwatch(id uint32, d int) error {
	return s.reorder(func() int { return s.findWatch(id) }, func(i int) { shift(s.watches, i, d) })
}
