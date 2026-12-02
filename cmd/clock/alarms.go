package main

import (
	"image/color"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

// Экран будильников: над табло дни недели, табло ЧЧ:ММ выбранного
// будильника, под ним список. Без дней будильник одноразовый: сработал
// (ringing) — Enter гасит его в off. С днями — звонит каждую неделю в эти
// дни: Enter гасит звонок, будильник остаётся on.

// selectedAlarm — индекс выбранного будильника; -1, если их нет.
func (m model) selectedAlarm() int {
	for i, a := range m.alarms {
		if a.ID == m.alarmSel {
			return i
		}
	}
	return -1
}

func alarmIDs(l []clock.Alarm) []uint32 {
	ids := make([]uint32, len(l))
	for i, a := range l {
		ids[i] = a.ID
	}
	return ids
}

// dayNames — дни недели над табло будильника, с понедельника.
var dayNames = [7]string{"Mo", "Tu", "We", "Th", "Fr", "Sa", "Su"}

// alarmEditor — табло будильника: семь дней недели (переключатели), потом
// часы и минуты. Мигают минуты.
func alarmEditor(id uint32, hour, minute int, days clock.Days) editor {
	v, lim := make([]int, 0, 9), make([]int, 0, 9)
	for i := range dayNames {
		on := 0
		if days&(1<<i) != 0 {
			on = 1
		}
		v, lim = append(v, on), append(lim, 1)
	}
	e := newEditor(id, append(v, hour, minute), append(lim, 23, 59), 8)
	e.switches = len(dayNames)
	return e
}

// editorDays — дни, выбранные в редакторе будильника.
func editorDays(e editor) clock.Days {
	var d clock.Days
	for i := range dayNames {
		if e.v[i] != 0 {
			d |= 1 << i
		}
	}
	return d
}

// daysRow — дни недели кнопками: включённые — зелёные. sel — день,
// выбранный в редакторе (-1 — никакой): он мигает.
func (m model) daysRow(st theme.Styles, days clock.Days, sel int) string {
	parts := make([]string, len(dayNames))
	for i, name := range dayNames {
		state, on := theme.Inactive, days&(1<<i) != 0
		if on {
			state = theme.Active
		}
		button := st.Button
		if i == sel && !theme.BlinkOn(m.now, m.ed.picked) {
			button = st.ButtonFaded
		}
		parts[i] = button(state, name, on)
	}
	return strings.Join(parts, " ")
}

// daysShort — дни повтора для строки списка: «Mo We Fr»; без дней — "".
func daysShort(days clock.Days) string {
	var names []string
	for i, name := range dayNames {
		if days&(1<<i) != 0 {
			names = append(names, name)
		}
	}
	return strings.Join(names, " ")
}

// alarmKey — клавиши экрана будильников (не в редакторе).
func (m model) alarmKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "up", "down":
		m.alarmSel = moveSel(alarmIDs(m.alarms), m.alarmSel, k)
		return m.repaint()
	case "a":
		if !m.canAdd() {
			return m, nil
		}
		now := time.Now()
		m.ed = alarmEditor(0, now.Hour(), now.Minute(), 0)
		return m.repaint()
	}
	i := m.selectedAlarm()
	if i < 0 {
		return m, nil
	}
	a := m.alarms[i]
	switch k {
	case "enter":
		// on → off, off → on, ringing → погасить (одноразовый станет off,
		// с днями повтора — будет ждать следующего своего дня).
		return m, m.act(func(c *clock.Client) (uint32, error) {
			switch a.Status {
			case clock.Off:
				return 0, c.AlarmOn(a.ID)
			case clock.Ringing:
				return 0, c.AlarmStop(a.ID)
			default:
				return 0, c.AlarmOff(a.ID)
			}
		})
	case "f":
		m.ed = alarmEditor(a.ID, int(a.Hour), int(a.Minute), a.Days)
		return m.repaint()
	case "n":
		m.name = naming{on: true, id: a.ID, text: []rune(a.Name), picked: time.Now()}
		return m.repaint()
	case "x":
		return m.askDelete(a.ID, func(c *clock.Client) error { return c.RemoveAlarm(a.ID) })
	}
	return m, nil
}

// saveAlarm — что сделать по Enter в редакторе: создать будильник или
// изменить время и дни (после правки он включён).
func (m model) saveAlarm(e editor) func(*clock.Client) (uint32, error) {
	t, _ := e.digits()
	hour, minute, days, id := t[0], t[1], editorDays(e), e.id
	return func(c *clock.Client) (uint32, error) {
		if id == 0 {
			return c.AddAlarm(hour, minute, days)
		}
		return id, c.SetAlarm(id, hour, minute, days)
	}
}

// alarmState — состояние для цвета: on — зелёный, off — серый,
// ringing — красный мигающий (требует внимания).
func alarmState(status string) theme.State {
	switch status {
	case clock.On:
		return theme.Active
	case clock.Ringing:
		return theme.Alert
	default:
		return theme.Inactive
	}
}

// alarmView — экран будильников: сверху табло, снизу список.
func (m model) alarmView(st theme.Styles, w, h int) (string, []bigText) {
	v, col := [2]int{}, color.Color(st.Gray[1]) // нет будильников — тусклые нули
	i := m.selectedAlarm()
	if i >= 0 {
		a := m.alarms[i]
		v, col = [2]int{int(a.Hour), int(a.Minute)}, st.Color(alarmState(a.Status))
	}
	items := make([]item, len(m.alarms))
	for j, a := range m.alarms {
		state := alarmState(a.Status)
		info := two(int(a.Hour)) + ":" + two(int(a.Minute)) + "  " + a.Status
		if a.Days != 0 {
			info += strings.Repeat(" ", len(clock.Ringing)-len(a.Status)+2) + daysShort(a.Days)
		}
		items[j] = item{id: a.ID, name: a.Name, state: state, color: st.Color(state), info: info}
	}
	cur := -1
	if i >= 0 {
		cur = slices.Index(alarmStatuses, m.alarms[i].Status)
	}
	// Дни над табло: в редакторе — из него, иначе — выбранного будильника.
	days, daySel := clock.Days(0), -1
	switch {
	case m.ed.on:
		days = editorDays(m.ed)
		if m.ed.onSwitch() {
			daySel = m.ed.block
		}
	case i >= 0:
		days = m.alarms[i].Days
	}
	p := panel{
		top:   m.daysRow(st, days, daySel),
		board: m.board(st, v[:], col),
		below: buttons(st, alarmButtons, alarmStatuses, cur),
	}
	return m.listScreen(st, w, h, p, items, i, "no alarms")
}

// Кнопки состояний будильника под табло.
var (
	alarmStatuses = []string{clock.Off, clock.On, clock.Ringing}
	alarmButtons  = []theme.State{theme.Inactive, theme.Active, theme.Alert}
)

// alarmHints — подсказки экрана будильников (вне редактора и ввода имени).
func (m model) alarmHints() []theme.KeyHint {
	var h []theme.KeyHint
	i := m.selectedAlarm()
	if i >= 0 {
		enter := "off"
		switch m.alarms[i].Status {
		case clock.Off:
			enter = "on"
		case clock.Ringing:
			enter = "stop"
		}
		h = append(h, theme.KeyHint{Key: "enter", Do: enter}, theme.KeyHint{Key: "↑↓", Do: "select"})
	}
	if m.canAdd() {
		h = append(h, theme.KeyHint{Key: "a", Do: "new"})
	}
	if i >= 0 {
		h = append(h,
			theme.KeyHint{Key: "f", Do: "edit time"},
			theme.KeyHint{Key: "n", Do: "name"},
			theme.KeyHint{Key: "x", Do: "delete"},
		)
	}
	return h
}

// alarmsPulsing — есть ли сработавший будильник (он мигает).
func (m model) alarmsPulsing() bool {
	for _, a := range m.alarms {
		if a.Status == clock.Ringing {
			return true
		}
	}
	return false
}
