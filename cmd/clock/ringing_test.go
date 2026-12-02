package main

import (
	"testing"

	"magicos/internal/clock"
)

// Окно открылось, а сработали будильник и событие — сразу к будильнику;
// событие — в списке всех событий, выбрано.
func TestGoRinging(t *testing.T) {
	m := newModel()
	m.alarms = []clock.Alarm{{ID: 1, Status: clock.On}, {ID: 2, Status: clock.Ringing}}
	m.events = []clock.Event{{ID: 5, Status: clock.Ringing}}
	if !m.screenRinging(scrAlarm) || !m.screenRinging(scrCalendar) || m.screenRinging(scrTimer) {
		t.Fatal("wrong ringing tabs")
	}
	m.goRinging()
	if m.scr != scrAlarm || m.alarmSel != 2 {
		t.Fatalf("went to %v, alarm %d", m.scr, m.alarmSel)
	}
	m.alarms[1].Status = clock.On
	m.goRinging()
	if m.scr != scrCalendar || m.cal.list != listAll || m.eventSel != 5 {
		t.Fatalf("went to %v, list %d, event %d", m.scr, m.cal.list, m.eventSel)
	}

	// Ничего не звенит — остаёмся где были.
	m = newModel()
	m.goRinging()
	if m.scr != scrTime || m.anyRinging() {
		t.Fatal("moved with nothing ringing")
	}
}
