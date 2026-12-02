package clock

import (
	"slices"
	"time"
)

// Служба помнит всё между запусками: после каждого изменения clockd
// записывает State в файл, а при старте читает его обратно. Все моменты
// хранятся по настенным часам, поэтому то, что должно было сработать,
// пока компьютер спал или был выключен, сработает сразу после старта.

// State — всё, что служба помнит между запусками.
type State struct {
	Version     int
	Timers      []Timer
	Alarms      []Alarm
	Stopwatches []Stopwatch
	Events      []Event
	Volume      int    // громкость сигнала, % (с версии 2)
	Sleep       *Sleep // время сна; нет в старых файлах — тогда DefaultSleep
	Daylight    *bool  // показывать ли световой день; нет — DefaultDaylight
	Compact     *bool  // окно сразу в компактном режиме; нет — DefaultCompact
}

// StateVersion — версия формата State. Растёт, когда формат меняется так,
// что старый файл надо переводить в новый.
const StateVersion = 2

// State — снимок всего состояния разом.
func (s *Store) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.wall()
	sleep, daylight, compact := s.sleep, s.daylight, s.compact
	st := State{Version: StateVersion, Volume: s.volume, Sleep: &sleep, Daylight: &daylight, Compact: &compact}
	for _, e := range s.timers {
		st.Timers = append(st.Timers, e.view(now))
	}
	for _, a := range s.alarms {
		st.Alarms = append(st.Alarms, a.view())
	}
	for _, w := range s.watches {
		st.Stopwatches = append(st.Stopwatches, w.view())
	}
	for _, e := range s.events {
		st.Events = append(st.Events, e.view())
	}
	return st
}

// Restore заменяет всё состояние сохранённым. Записи, которые не имеют
// смысла (неизвестный статус, время вне границ), пропускаются. Что
// просрочено, сработает при ближайшей проверке — сразу же.
func (s *Store) Restore(st State) {
	s.mu.Lock()
	s.timers, s.alarms, s.watches, s.events = nil, nil, nil, nil
	s.lastID, s.alarmID, s.watchID, s.eventID = 0, 0, 0, 0
	s.volume = DefaultVolume
	if st.Version >= 2 && st.Volume >= 0 && st.Volume <= 100 {
		s.volume = st.Volume
	}
	s.sleep = DefaultSleep
	if st.Sleep != nil && st.Sleep.valid() {
		s.sleep = *st.Sleep
	}
	s.daylight = DefaultDaylight
	if st.Daylight != nil {
		s.daylight = *st.Daylight
	}
	s.compact = DefaultCompact
	if st.Compact != nil {
		s.compact = *st.Compact
	}

	for _, t := range st.Timers {
		total := ms(t.Total)
		if t.ID == 0 || total <= 0 || total > MaxTotal || !slices.Contains([]string{Wait, Run, Pause, Alert}, t.Status) {
			continue
		}
		e := &entry{id: t.ID, status: t.Status, total: total, left: min(max(ms(t.Left), 0), total), name: cleanName(t.Name)}
		switch t.Status {
		case Run:
			e.deadline = time.UnixMilli(t.Deadline)
		case Pause:
			e.left = max(e.left, time.Millisecond)
		case Wait:
			e.left = total
		case Alert:
			e.left = 0
		}
		s.timers = append(s.timers, e)
		s.lastID = max(s.lastID, t.ID)
	}

	for _, x := range st.Alarms {
		h, m := int(x.Hour), int(x.Minute)
		if x.ID == 0 || badTime(h, m, x.Days) || !slices.Contains([]string{On, Off, Ringing}, x.Status) {
			continue
		}
		a := &alarm{id: x.ID, status: x.Status, hour: h, minute: m, days: x.Days, name: cleanName(x.Name)}
		if a.status == On {
			a.at = time.UnixMilli(x.At)
		}
		s.alarms = append(s.alarms, a)
		s.alarmID = max(s.alarmID, x.ID)
	}

	for _, x := range st.Stopwatches {
		if x.ID == 0 || (x.Status != Run && x.Status != Pause) {
			continue
		}
		w := &stopwatch{id: x.ID, status: x.Status, acc: max(ms(x.Acc), 0), name: cleanName(x.Name)}
		for _, l := range x.Laps[:min(len(x.Laps), MaxLaps)] {
			w.laps = append(w.laps, max(ms(l), 0))
		}
		if w.status == Run {
			w.started = time.UnixMilli(x.Started)
		}
		s.watches = append(s.watches, w)
		s.watchID = max(s.watchID, x.ID)
	}

	for _, x := range st.Events {
		name := cleanName(x.Name)
		if x.ID == 0 || name == "" || !slices.Contains([]string{On, Ringing, Seen}, x.Status) {
			continue
		}
		s.events = append(s.events, &event{id: x.ID, at: time.UnixMilli(x.At), name: name, status: x.Status})
		s.eventID = max(s.eventID, x.ID)
	}

	s.schedule()
	s.mu.Unlock()
	s.changed()
}

func ms(n int64) time.Duration { return time.Duration(n) * time.Millisecond }
