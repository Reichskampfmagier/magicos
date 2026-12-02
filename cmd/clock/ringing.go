package main

import "magicos/internal/clock"

// Сработавшее и не погашенное: таймер (alert), будильник и событие
// календаря (ringing). Его вкладка мигает красным.

// screenRinging — сработало ли что-нибудь на экране s.
func (m model) screenRinging(s screen) bool {
	switch s {
	case scrTimer:
		return m.timersPulsing()
	case scrAlarm:
		return m.alarmsPulsing()
	case scrCalendar:
		return eventsRinging(m.events)
	}
	return false
}

// anyRinging — сработало ли что-нибудь хоть где-то.
func (m model) anyRinging() bool {
	for s := range nScreens {
		if m.screenRinging(s) {
			return true
		}
	}
	return false
}

// goRinging — перейти к первому сработавшему: на его экран и выбрать его.
// У события — список всех событий (Shift+D), где Enter его гасит.
func (m *model) goRinging() {
	for _, t := range m.timers {
		if t.Status == clock.Alert {
			m.scr, m.sel = scrTimer, t.ID
			return
		}
	}
	for _, a := range m.alarms {
		if a.Status == clock.Ringing {
			m.scr, m.alarmSel = scrAlarm, a.ID
			return
		}
	}
	for _, e := range m.events {
		if e.Status == clock.Ringing {
			m.scr, m.eventSel = scrCalendar, e.ID
			m.cal.list = listAll
			return
		}
	}
}
