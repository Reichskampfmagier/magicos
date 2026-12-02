package main

import (
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

// Новый вид меню дня и списков событий календаря:
//
//	┌─ ¹time ─ ²timer ─ ³alarm ─ ⁴calendar ─ ⁵stopwatch ────────────┐
//	│ Tuesday, 24 November 2026     │                               │
//	│ today                         │        21:00 (крупно)         │
//	│                               │                               │
//	│ on   ringing   seen           │                               │
//	├───────────────────────────────┴───────────────────────────────┤
//	│ 00    03    06    09    12    15    18    21    24            │
//	│ ━━━━━━━━━━━━━━━━━━━━▲━━━━━━━━━┃·················▲·······      │
//	├───────────────────────────────────────────────────────────────┤
//	│› лекция   ● 10:00                                             │
//	└──── ↑↓ select · a new · f edit time · … ──────────────────────┘
//
// Сверху слева — дата (в меню дня — выбранный день, в списке — день
// выбранного события) и кнопки состояний события, справа — табло ЧЧ:ММ
// выбранного события (или редактора). Под ними — шкала этого дня во всю
// ширину, как строка недели на экране будильников: прошедшее — тёмной
// линией, сейчас — «┃», события — ▲ цветом своего состояния. Внизу —
// прежний список.

// EventUpper — сколько строк у клетки с датой и табло.
const EventUpper = 6

// Кнопки состояний события.
var (
	eventStatuses = []string{clock.On, clock.Ringing, clock.Seen}
	eventButtons  = []theme.State{theme.Active, theme.Alert, theme.Seen}
)

// eventScreen — экран событий: подпись top, дата и кнопки состояния
// выбранного (sel) из l цветом stateOf, табло, шкала дня day, внизу строки
// items (cur — выбранная). nil — тесно: тогда по-старому.
func (m model) eventScreen(st theme.Styles, w, h int, day time.Time, l []clock.Event, sel *clock.Event,
	stateOf func(clock.Event) theme.State, top string, items []item, cur int) ([]string, []bigText) {
	if h-EventUpper-1-2-1 < 3 || dayHour(w) < 1 || w < 50 {
		return nil, nil
	}
	// Табло: выбранное событие или редактор.
	v, col := [2]int{}, st.Gray[1] // событий нет — тусклые нули
	btn := -1
	if sel != nil {
		t := sel.Time().In(m.now.Location())
		v, col = [2]int{t.Hour(), t.Minute()}, st.Color(stateOf(*sel))
		btn = slices.Index(eventStatuses, sel.Status)
	}
	if m.ed.on {
		btn = -1
	}

	// Слева: подпись, день относительно сегодня, кнопки.
	rel := relDay(dayStart(day), dayStart(m.now))
	if rel == "" {
		rel = strings.ToLower(dayStart(day).Format("Mon 02-01-2006"))
	}
	buttonsRow := buttons(st, eventButtons, eventStatuses, btn)
	left := lipgloss.JoinVertical(lipgloss.Left, top, st.Header.Render(rel), "", buttonsRow)
	leftW := min(max(lipgloss.Width(left)+2, w/2-1), w-20)
	face := strings.Split(lipgloss.Place(leftW, EventUpper, lipgloss.Left, lipgloss.Center,
		" "+strings.ReplaceAll(left, "\n", "\n ")), "\n") // прижато влево, с полем в знак
	for j := range face {
		face[j] = lipgloss.NewStyle().MaxWidth(leftW).Render(face[j])
		face[j] += strings.Repeat(" ", max(leftW-lipgloss.Width(face[j]), 0))
	}
	right := w - leftW - 1
	board := m.board(st, v[:], col)
	s := min(TimeScale, EventUpper-2, (right-2)/len(board.text()))
	var big []bigText
	var boardS string
	if s >= 2 {
		board.scale = s
		boardS = theme.Reserve(0, board.text(), s)
		big = append(big, board)
	} else {
		boardS = board.plain()
	}
	rows := joinCells(st, face, leftW, place(right, EventUpper, boardS), w)

	// Шкала дня и линия под ней.
	rows = append(rows, m.dayStrip(st, w, day, l, stateOf)...)
	rows = append(rows, lipgloss.NewStyle().Foreground(st.Line).Render(strings.Repeat("─", w)))
	bh := h - len(rows)
	if m.gridShown() {
		return append(rows, place(w, bh, lipgloss.JoinVertical(lipgloss.Left, st.HintGrid(m.hints(), w)...))...), big
	}
	return append(rows, m.eventRows(st, w, bh, items, cur)...), big
}

// eventRows — строки списка событий высотой h (с прокруткой), ошибки —
// внизу.
func (m model) eventRows(st theme.Styles, w, h int, items []item, cur int) []string {
	center := func(s string) string { return lipgloss.PlaceHorizontal(w, lipgloss.Center, s) }
	var lines []string
	switch {
	case m.err != "":
		lines = []string{center(st.Error.Render(m.err))}
	case len(items) == 0:
		lines = []string{center(st.Dim.Render("no events"))}
	default:
		lines = m.listRows(st, w, items, cur)
	}
	if m.actErr != "" {
		lines = append(lines, center(st.Error.Render(m.actErr)))
	}
	out := m.scrolled(st, lines, items, cur, h)
	for len(out) < h {
		out = append(out, "")
	}
	return out[:h]
}

// dayStrip — шкала дня day шириной w, две строки: часы через три и сама
// шкала, по k знаков на час, с событиями l этого дня.
func (m model) dayStrip(st theme.Styles, w int, day time.Time, l []clock.Event, stateOf func(clock.Event) theme.State) []string {
	day = dayStart(day)
	k := dayHour(w)
	n := 24 * k
	indent := max((w-n-2)/2, 1)
	pos := func(t time.Time) int { return int(t.Sub(day).Hours() * float64(k)) }

	// Событие в знаке: видно самое важное — сработавшее, потом остальные.
	marks := map[int]*clock.Event{}
	for j := range l {
		e := &l[j]
		t := e.Time().In(m.now.Location())
		if !dayStart(t).Equal(day) {
			continue
		}
		p := pos(t)
		if marks[p] == nil || e.Status == clock.Ringing {
			marks[p] = e
		}
	}
	nowP := -1
	if dayStart(m.now).Equal(day) {
		nowP = pos(m.now)
	}
	row := make([]cell, w)
	hours := make([]cell, w)
	for p := range w {
		row[p], hours[p] = cell{' ', nil, nil}, cell{' ', nil, nil}
	}
	for i := 0; i < n; i++ {
		c := cell{'·', st.Shade(st.Gray[0]), nil}
		if i%(3*k) == 0 {
			c.c = st.Gray[0]
		}
		end := day.Add(time.Duration(float64(i+1) / float64(k) * float64(time.Hour)))
		if end.Before(m.now) {
			c = cell{'━', st.Shade(st.Gray[1]), nil}
		}
		if i == nowP {
			c = cell{'┃', st.Gray[3], nil}
		}
		if e := marks[i]; e != nil {
			c = cell{'▲', st.Color(stateOf(*e)), nil} // сработавшее мигает (st — Pulse)
		}
		row[indent+i] = c
	}
	for hr := 0; hr <= 24; hr += 3 {
		for j, r := range two(hr) {
			if p := indent + hr*k + j; p < w {
				hours[p] = cell{r, st.Gray[0], nil}
			}
		}
	}
	return []string{renderCells(st, hours), renderCells(st, row)}
}

// relDay — день относительно сегодня: today, tomorrow, yesterday; иначе "".
func relDay(day, today time.Time) string {
	switch {
	case day.Equal(today):
		return "today"
	case day.Equal(today.AddDate(0, 0, 1)):
		return "tomorrow"
	case day.Equal(today.AddDate(0, 0, -1)):
		return "yesterday"
	}
	return ""
}

// calPanel — новый вид меню дня и списков событий; nil — это месяц,
// открыты настройки или тесно.
func (m model) calPanel(st theme.Styles, w, h int) ([]string, []bigText) {
	switch {
	case m.cal.list != noList:
		l := m.listEvents()
		i := m.selectedIn(l)
		var sel *clock.Event
		day := m.now
		if i >= 0 {
			sel = &l[i]
			day = sel.Time().In(m.now.Location())
		}
		stateOf, grouped := m.soonState, false
		top := "Today · " + m.now.Format("Monday, 2 January 2006")
		if m.cal.list == listAll {
			stateOf, grouped, top = m.nearState, true, "All events"
		}
		items := m.eventItems(st, l, stateOf, grouped)
		cur := -1
		if sel != nil {
			cur = itemIndex(items, sel.ID)
		}
		return m.eventScreen(st, w, h, day, l, sel, stateOf, st.Selected.Bold(true).Render(top), items, cur)
	case m.cal.menu:
		l := m.dayEvents()
		i := m.selectedIn(l)
		var sel *clock.Event
		if i >= 0 {
			sel = &l[i]
		}
		items := m.eventItems(st, l, dayState, false)
		if m.name.on && m.name.id == 0 {
			i = itemIndex(items, 0) // курсор — на новом
		}
		top := st.Selected.Bold(true).Render(m.cal.day.Format("Monday, 2 January 2006"))
		return m.eventScreen(st, w, h, m.cal.day, l, sel, dayState, top, items, i)
	}
	return nil, nil
}
