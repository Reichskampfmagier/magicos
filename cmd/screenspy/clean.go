package main

import (
	"time"

	"magicos/internal/screenspy"
)

// clean — автоочистка: файлы screenspy старше заданного в каждом разделе
// уходят в корзину. Запускает таймер magicos-screenspy-clean раз в день.
func clean() error {
	s, err := screenspy.Load()
	if err != nil {
		return err
	}
	now := time.Now()
	var first error
	for _, k := range []screenspy.Kind{screenspy.KindShots, screenspy.KindRecord, screenspy.KindReplay} {
		c := s.CleanOf(k)
		if c.Off {
			continue
		}
		if err := screenspy.Trash(screenspy.Old(k, s.Dir(k), c.Days, now)); err != nil && first == nil {
			first = err
		}
	}
	return first
}
