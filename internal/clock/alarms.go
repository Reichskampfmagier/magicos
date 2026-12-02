package clock

import "time"

// alarm — будильник внутри службы.
type alarm struct {
	id           uint32
	status       string
	hour, minute int
	days         Days      // дни повтора; пусто — одноразовый
	at           time.Time // только для on: когда сработает
	name         string
}

// nextAt — ближайший момент hour:minute после now в один из дней days.
// Без дней — сегодня, а если это время уже прошло — завтра. Через
// time.Date, чтобы переход на летнее время не сбивал часы.
func nextAt(now time.Time, hour, minute int, days Days) time.Time {
	y, m, d := now.Date()
	for i := 0; ; i++ {
		at := time.Date(y, m, d+i, hour, minute, 0, 0, now.Location())
		if at.After(now) && (days == 0 || days.Has(at.Weekday())) {
			return at
		}
	}
}

func badTime(hour, minute int, days Days) bool {
	return hour < 0 || hour > 23 || minute < 0 || minute > 59 || days > AllDays
}

// next — когда сработать в следующий раз, считая от текущего момента.
func (s *Store) next(a *alarm) time.Time { return nextAt(s.wall(), a.hour, a.minute, a.days) }

// ListAlarms — все будильники в порядке создания.
func (s *Store) ListAlarms() []Alarm {
	s.mu.Lock()
	defer s.mu.Unlock()
	res := make([]Alarm, 0, len(s.alarms))
	for _, a := range s.alarms {
		res = append(res, a.view())
	}
	return res
}

// view — будильник, как его видят окно и служба.
func (a *alarm) view() Alarm {
	x := Alarm{ID: a.id, Status: a.status, Hour: int32(a.hour), Minute: int32(a.minute), Days: a.days, Name: a.name}
	if a.status == On {
		x.At = a.at.UnixMilli()
	}
	return x
}

// AddAlarm — новый будильник, сразу включённый. days — дни повтора;
// пусто — одноразовый.
func (s *Store) AddAlarm(hour, minute int, days Days) (uint32, error) {
	if badTime(hour, minute, days) {
		return 0, ErrBadTime
	}
	s.mu.Lock()
	s.alarmID++
	id := s.alarmID
	a := &alarm{id: id, status: On, hour: hour, minute: minute, days: days}
	a.at = s.next(a)
	s.alarms = append(s.alarms, a)
	s.schedule()
	s.mu.Unlock()
	s.changed()
	return id, nil
}

// SetAlarm — новое время и дни будильника; после правки он включён.
func (s *Store) SetAlarm(id uint32, hour, minute int, days Days) error {
	if badTime(hour, minute, days) {
		return ErrBadTime
	}
	return s.updateAlarm(id, func(a *alarm) error {
		a.hour, a.minute, a.days = hour, minute, days
		a.status, a.at = On, s.next(a)
		return nil
	})
}

// AlarmOn — включить: сработает в ближайшее своё время.
func (s *Store) AlarmOn(id uint32) error {
	return s.updateAlarm(id, func(a *alarm) error {
		a.status, a.at = On, s.next(a)
		return nil
	})
}

// AlarmOff — выключить (и сработавший тоже, с повтором или без).
func (s *Store) AlarmOff(id uint32) error {
	return s.updateAlarm(id, func(a *alarm) error {
		a.status, a.at = Off, time.Time{}
		return nil
	})
}

// AlarmStop — погасить сработавший. Одноразовый выключается, с днями
// повтора — остаётся включённым до следующего своего дня.
func (s *Store) AlarmStop(id uint32) error {
	return s.updateAlarm(id, func(a *alarm) error {
		if a.status != Ringing {
			return ErrState
		}
		if a.days == 0 {
			a.status, a.at = Off, time.Time{}
		} else {
			a.status, a.at = On, s.next(a)
		}
		return nil
	})
}

// RenameAlarm — новое имя будильника; пустое — убрать имя.
func (s *Store) RenameAlarm(id uint32, name string) error {
	name = cleanName(name)
	return s.updateAlarm(id, func(a *alarm) error {
		a.name = name
		return nil
	})
}

// RemoveAlarm — удалить будильник.
func (s *Store) RemoveAlarm(id uint32) error {
	s.mu.Lock()
	i := s.findAlarm(id)
	if i < 0 {
		s.mu.Unlock()
		return ErrNotFound
	}
	s.alarms = append(s.alarms[:i], s.alarms[i+1:]...)
	s.schedule()
	s.mu.Unlock()
	s.changed()
	return nil
}

// updateAlarm меняет один будильник и перепланирует проверку.
func (s *Store) updateAlarm(id uint32, f func(*alarm) error) error {
	s.mu.Lock()
	i := s.findAlarm(id)
	if i < 0 {
		s.mu.Unlock()
		return ErrNotFound
	}
	if err := f(s.alarms[i]); err != nil {
		s.mu.Unlock()
		return err
	}
	s.schedule()
	s.mu.Unlock()
	s.changed()
	return nil
}

func (s *Store) findAlarm(id uint32) int {
	for i, a := range s.alarms {
		if a.id == id {
			return i
		}
	}
	return -1
}
