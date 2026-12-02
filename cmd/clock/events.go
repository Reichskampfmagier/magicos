package main

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

// События календаря. Меню дня (Enter на выбранном дне): сверху дата дня,
// табло ЧЧ:ММ выбранного события, под ним список событий этого дня.
// A — новое: сначала время на табло, потом обязательное имя. Срабатывает
// как будильник: Enter на сработавшем — «замечено». Backspace/Esc — назад
// к выбору дня.

// nearState, soonState — eventState и todayState на текущий момент окна.
func (m model) nearState(e clock.Event) theme.State { return eventState(e, m.now) }
func (m model) soonState(e clock.Event) theme.State { return todayState(e, m.now) }

// dayState — цвет события в меню дня: ждущее — зелёное, сработавшее и
// замеченное — как везде.
func dayState(e clock.Event) theme.State {
	switch e.Status {
	case clock.Ringing:
		return theme.Alert
	case clock.Seen:
		return theme.Seen
	}
	return theme.Active
}

// SoonWithin — событие сегодня, до которого меньше этого, — оранжевое
// (в списке на сегодня, D).
const SoonWithin = 2 * time.Hour

// todayState — цвет события в списке на сегодня (D): сработавшее и
// замеченное — как везде; ждущее — оранжевое, если до него меньше
// SoonWithin, иначе зелёное.
func todayState(e clock.Event, now time.Time) theme.State {
	switch e.Status {
	case clock.Ringing:
		return theme.Alert
	case clock.Seen:
		return theme.Seen
	}
	if e.Time().Sub(now) < SoonWithin {
		return theme.Paused
	}
	return theme.Active
}

// eventState — цвет события: сработавшее — красный мигающий, замеченное —
// красный ровно; ждущее — по близости: сегодня — оранжевый, в ближайшие
// 7 дней — зелёный, дальше — серый.
func eventState(e clock.Event, now time.Time) theme.State {
	switch e.Status {
	case clock.Ringing:
		return theme.Alert
	case clock.Seen:
		return theme.Seen
	}
	days := int(dayStart(e.Time().In(now.Location())).Sub(dayStart(now)).Hours()+12) / 24
	switch {
	case days <= 0:
		return theme.Paused
	case days <= 7:
		return theme.Active
	}
	return theme.Inactive
}

// dayEvents — события выбранного в календаре дня, по времени.
func (m model) dayEvents() []clock.Event {
	var res []clock.Event
	for _, e := range m.events {
		if dayStart(e.Time().In(m.now.Location())).Equal(m.cal.day) {
			res = append(res, e)
		}
	}
	return res
}

// selectedIn — индекс выбранного события в списке l: m.eventSel, а если
// его там нет — первое. -1 — список пуст.
func (m model) selectedIn(l []clock.Event) int {
	if len(l) == 0 {
		return -1
	}
	for i, e := range l {
		if e.ID == m.eventSel {
			return i
		}
	}
	return 0
}

func eventIDs(l []clock.Event) []uint32 {
	ids := make([]uint32, len(l))
	for i, e := range l {
		ids[i] = e.ID
	}
	return ids
}

// eventEditor — табло события: часы и минуты, мигают минуты.
func eventEditor(id uint32, hour, minute int) editor {
	return newEditor(id, []int{hour, minute}, []int{23, 59}, 1)
}

// at — момент hour:minute в день day (по местному времени).
func at(day time.Time, hour, minute int) time.Time {
	y, mo, d := day.Date()
	return time.Date(y, mo, d, hour, minute, 0, 0, day.Location())
}

// shownEvents — события, которые сейчас на экране: открытого списка
// (D, Shift+D) или меню дня.
func (m model) shownEvents() []clock.Event {
	if m.cal.list != noList {
		return m.listEvents()
	}
	return m.dayEvents()
}

// menuKey — клавиши меню дня (не в редакторе и не в имени). Ими же
// пользуется список событий (listKey) для Enter, F, N, X.
func (m model) menuKey(k string) (tea.Model, tea.Cmd) {
	l := m.shownEvents()
	i := m.selectedIn(l)
	switch k {
	case "esc", "backspace":
		m.cal.menu = false
		return m.repaint()
	case "up", "down":
		if i >= 0 {
			m.eventSel = moveSel(eventIDs(l), l[i].ID, k)
		}
		return m.repaint()
	case "a":
		if !m.canAdd() {
			return m, nil
		}
		// Сегодня — со следующего часа, в другие дни — с девяти утра.
		h := 9
		if m.cal.day.Equal(dayStart(m.now)) {
			h = min(m.now.Hour()+1, 23)
		}
		m.ed = eventEditor(0, h, 0)
		return m.repaint()
	}
	if i < 0 {
		return m, nil
	}
	e := l[i]
	switch k {
	case "enter":
		if e.Status == clock.Ringing {
			return m, m.act(func(c *clock.Client) (uint32, error) { return 0, c.EventSeen(e.ID) })
		}
	case "f":
		t := e.Time().In(m.now.Location())
		m.ed = eventEditor(e.ID, t.Hour(), t.Minute())
		return m.repaint()
	case "n":
		m.name = naming{on: true, id: e.ID, text: []rune(e.Name), picked: time.Now()}
		return m.repaint()
	case "x":
		return m.askDelete(e.ID, func(c *clock.Client) error { return c.RemoveEvent(e.ID) })
	}
	return m, nil
}

// saveEventTime — Enter в редакторе времени события. У нового дальше —
// ввод имени (без имени событие не создаётся); у старого — перенос.
// Прошедшее время не принимается: редактор остаётся открытым.
func (m model) saveEventTime() (tea.Model, tea.Cmd) {
	v, _ := m.ed.digits()
	day := m.cal.day
	for _, e := range m.events {
		if e.ID == m.ed.id {
			day = dayStart(e.Time().In(m.now.Location())) // переносим в его же дне
		}
	}
	when, id := at(day, v[0], v[1]), m.ed.id
	if !when.After(time.Now()) {
		m.actErr = clock.ErrPast.Error()
		return m.repaint()
	}
	m.ed, m.actErr = editor{}, ""
	if id == 0 {
		m.name = naming{on: true, at: when, picked: time.Now()}
		return m.repaint()
	}
	mm, cmd := m.repaint()
	return mm, tea.Batch(cmd, m.act(func(c *clock.Client) (uint32, error) { return id, c.SetEvent(id, when) }))
}

// saveEventName — Enter в имени события. Имя обязательно: пустое не
// сохраняется. Новое событие только теперь уходит в службу.
func (m model) saveEventName() (tea.Model, tea.Cmd) {
	name := strings.TrimSpace(string(m.name.text))
	if name == "" {
		return m.repaint()
	}
	id, when := m.name.id, m.name.at
	m.name = naming{}
	mm, cmd := m.repaint()
	if id == 0 {
		return mm, tea.Batch(cmd, m.act(func(c *clock.Client) (uint32, error) { return c.AddEvent(when, name) }))
	}
	return mm, tea.Batch(cmd, m.act(func(c *clock.Client) (uint32, error) { return 0, c.RenameEvent(id, name) }))
}

// eventItems — строки списка событий l, цвет — stateOf. grouped — делить
// по дням заголовками (Today, Tomorrow, In 4 days · 28 November 2026).
// Новое событие, которому сейчас вводят имя, — тоже строка.
func (m model) eventItems(st theme.Styles, l []clock.Event, stateOf func(clock.Event) theme.State, grouped bool) []item {
	if m.name.on && m.name.id == 0 && !m.name.at.IsZero() {
		l = append(slices.Clone(l), clock.Event{At: m.name.at.UnixMilli(), Status: clock.On})
		slices.SortStableFunc(l, func(a, b clock.Event) int { return cmp.Compare(a.At, b.At) })
	}
	var items []item
	var day time.Time
	for _, e := range l {
		t := e.Time().In(m.now.Location())
		if d := dayStart(t); grouped && !d.Equal(day) {
			if len(items) > 0 {
				items = append(items, item{header: " "})
			}
			items = append(items, item{header: dayLabel(d, dayStart(m.now))})
			day = d
		}
		info := t.Format("15:04")
		if e.Status != clock.On {
			info += "  " + e.Status
		}
		state := stateOf(e)
		items = append(items, item{id: e.ID, name: e.Name, state: state, color: st.Color(state), info: info})
	}
	return items
}

// dayLabel — заголовок дня в списке событий относительно today.
func dayLabel(day, today time.Time) string {
	n := int(day.Sub(today).Hours()+12) / 24
	if day.Before(today) {
		n = -int(today.Sub(day).Hours()+12) / 24
	}
	date := day.Format("2 January 2006")
	switch {
	case n == 0:
		return "Today"
	case n == 1:
		return "Tomorrow"
	case n == -1:
		return "Yesterday"
	case n > 1:
		return "In " + strconv.Itoa(n) + " days · " + date
	}
	return strconv.Itoa(-n) + " days ago · " + date
}

// itemIndex — где в строках списка событие id (-1 — нет).
func itemIndex(items []item, id uint32) int {
	return slices.IndexFunc(items, func(it item) bool { return it.header == "" && it.id == id })
}

// eventPanel — верх экрана события: строка сверху и табло ЧЧ:ММ выбранного
// события (или редактора), цветом stateOf. Кнопок состояний у событий
// нет: состояние видно по цвету.
func (m model) eventPanel(st theme.Styles, top string, sel *clock.Event, stateOf func(clock.Event) theme.State) panel {
	v, col := [2]int{}, st.Gray[1] // событий нет — тусклые нули
	if sel != nil {
		t := sel.Time().In(m.now.Location())
		v, col = [2]int{t.Hour(), t.Minute()}, st.Color(stateOf(*sel))
	}
	return panel{top: top, board: m.board(st, v[:], col)}
}

// menuView — меню дня.
func (m model) menuView(st theme.Styles, w, h int) (string, []bigText) {
	l := m.dayEvents()
	i := m.selectedIn(l)
	var sel *clock.Event
	if i >= 0 {
		sel = &l[i]
	}
	top := st.Selected.Bold(true).Render(m.cal.day.Format("Monday, 2 January 2006"))
	stateOf := dayState
	items := m.eventItems(st, l, stateOf, false)
	if m.name.on && m.name.id == 0 {
		i = itemIndex(items, 0) // курсор — на новом
	}
	return m.listScreen(st, w, h, m.eventPanel(st, top, sel, stateOf), items, i, "no events")
}

// menuHints — подсказки меню дня (вне редактора и ввода имени).
func (m model) menuHints() []theme.KeyHint {
	var h []theme.KeyHint
	l := m.dayEvents()
	i := m.selectedIn(l)
	if i >= 0 && l[i].Status == clock.Ringing {
		h = append(h, theme.KeyHint{Key: "enter", Do: "seen"})
	}
	if i >= 0 {
		h = append(h, theme.KeyHint{Key: "↑↓", Do: "select"})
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
	return append(h, theme.KeyHint{Key: "esc", Do: "back"})
}

// eventsRinging — есть ли среди l сработавшее (оно мигает).
func eventsRinging(l []clock.Event) bool {
	for _, e := range l {
		if e.Status == clock.Ringing {
			return true
		}
	}
	return false
}

// Списки событий на экране календаря: D — на сегодня, Shift+D — все,
// по дням.
const (
	noList    = iota
	listToday // D
	listAll   // Shift+D
)

// listEvents — события открытого списка.
func (m model) listEvents() []clock.Event {
	if m.cal.list == listAll {
		return m.events
	}
	var res []clock.Event
	today := dayStart(m.now)
	for _, e := range m.events {
		if dayStart(e.Time().In(m.now.Location())).Equal(today) {
			res = append(res, e)
		}
	}
	return res
}

// listKey — клавиши списка событий (D, Shift+D): ↑↓ — выбор, Enter —
// «замечено» у сработавшего, F — время, N — имя, X — удалить,
// Backspace/Esc — назад к календарю.
func (m model) listKey(k string) (tea.Model, tea.Cmd) {
	l := m.listEvents()
	i := m.selectedIn(l)
	switch k {
	case "esc", "backspace":
		m.cal.list = noList
		return m.repaint()
	case "up", "down":
		if i >= 0 {
			m.eventSel = moveSel(eventIDs(l), l[i].ID, k)
		}
		return m.repaint()
	case "a":
		return m, nil // новое — из меню дня: там понятно, на какой день
	}
	return m.menuKey(k) // остальное — как в меню дня
}

// eventListView — список событий: на сегодня (D) или все по дням (Shift+D).
func (m model) eventListView(st theme.Styles, w, h int) (string, []bigText) {
	l := m.listEvents()
	i := m.selectedIn(l)
	var sel *clock.Event
	if i >= 0 {
		sel = &l[i]
	}
	stateOf, grouped := m.soonState, false
	top := "Today · " + m.now.Format("Monday, 2 January 2006")
	if m.cal.list == listAll {
		stateOf, grouped, top = m.nearState, true, "All events"
		if sel != nil {
			top = sel.Time().In(m.now.Location()).Format("Monday, 2 January 2006")
		}
	}
	items := m.eventItems(st, l, stateOf, grouped)
	cur := -1
	if sel != nil {
		cur = itemIndex(items, sel.ID)
	}
	panel := m.eventPanel(st, st.Selected.Bold(true).Render(top), sel, stateOf)
	return m.listScreen(st, w, h, panel, items, cur, "no events")
}

// listHints — подсказки списка событий (вне редактора и ввода имени).
func (m model) listHints() []theme.KeyHint {
	var h []theme.KeyHint
	l := m.listEvents()
	i := m.selectedIn(l)
	if i >= 0 && l[i].Status == clock.Ringing {
		h = append(h, theme.KeyHint{Key: "enter", Do: "seen"})
	}
	if i >= 0 {
		h = append(h,
			theme.KeyHint{Key: "↑↓", Do: "select"},
			theme.KeyHint{Key: "f", Do: "edit time"},
			theme.KeyHint{Key: "n", Do: "name"},
			theme.KeyHint{Key: "x", Do: "delete"},
		)
	}
	return append(h, theme.KeyHint{Key: "esc", Do: "back"})
}
