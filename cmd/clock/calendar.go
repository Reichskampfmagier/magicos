package main

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

// Экран календаря: слева сверху крупно — показанный месяц, справа —
// полная текущая дата; ниже — сетка месяца с понедельника, слева номера
// недель. Под числом каждого дня — точки: сколько в нём событий. ↑/↓ листают месяцы, Enter — выбор дня (все стрелки), ещё
// Enter — меню дня (events.go), Backspace или Esc — назад.

// calendar — что показывает экран календаря.
type calendar struct {
	month   time.Time // первое число показанного месяца; нулевое — текущий
	picking bool      // идёт выбор дня
	day     time.Time // выбранный день (полночь)
	picked  time.Time // когда выбрали день: он коротко гаснет (theme.BlinkOn)
	menu    bool      // открыто меню выбранного дня
	list    int       // открыт список событий: listToday (D) или listAll (Shift+D)
}

// MonthScale — размер крупной подписи месяца.
const MonthScale = 2

// dayStart — полночь дня, в котором t.
func dayStart(t time.Time) time.Time {
	y, mo, d := t.Date()
	return time.Date(y, mo, d, 0, 0, 0, 0, t.Location())
}

// monthStart — первое число месяца, в котором t.
func monthStart(t time.Time) time.Time {
	y, mo, _ := t.Date()
	return time.Date(y, mo, 1, 0, 0, 0, 0, t.Location())
}

// shownMonth — первое число показанного месяца.
func (m model) shownMonth() time.Time {
	if m.cal.month.IsZero() {
		return monthStart(m.now)
	}
	return m.cal.month
}

// calendarKey — клавиши экрана календаря (вне выбора дня).
func (m model) calendarKey(k string) (tea.Model, tea.Cmd) {
	month := m.shownMonth()
	switch k {
	case "up":
		m.cal.month = month.AddDate(0, -1, 0)
	case "down":
		m.cal.month = month.AddDate(0, 1, 0)
	case "d":
		m.cal.list, m.eventSel = listToday, 0
	case "shift+d":
		m.cal.list, m.eventSel = listAll, 0
	case "enter":
		// Выбор дня: с сегодняшнего, если показан текущий месяц, иначе с 1-го.
		m.cal.picking, m.cal.month, m.cal.picked = true, month, time.Now()
		m.cal.day = month
		if today := dayStart(m.now); monthStart(today).Equal(month) {
			m.cal.day = today
		}
	default:
		return m, nil
	}
	return m.repaint()
}

// pickKey — клавиши выбора дня: стрелки — соседний день и неделя
// (за краем месяца календарь листается), Backspace/Esc — выйти.
func (m model) pickKey(k string) (tea.Model, tea.Cmd) {
	step := map[string]int{"left": -1, "right": 1, "up": -7, "down": 7}
	if d, ok := step[k]; ok {
		m.cal.day = m.cal.day.AddDate(0, 0, d)
		m.cal.month, m.cal.picked = monthStart(m.cal.day), time.Now()
		return m.repaint()
	}
	switch k {
	case "esc", "backspace":
		m.cal.picking = false
		return m.repaint()
	case "enter":
		m.cal.menu, m.eventSel = true, 0
		return m.repaint()
	}
	return m, nil
}

// calendarView — экран календаря: заголовок сверху, под ним сетка месяца.
// Числа сетки — крупные, насколько позволяет терминал (gridLayout).
func (m model) calendarView(st theme.Styles, w, h int) (string, []bigText) {
	if m.cal.list != noList {
		return m.eventListView(st, w, h)
	}
	if m.cal.menu {
		return m.menuView(st, w, h)
	}
	month := m.shownMonth()
	title := month.Format("January 2006")
	today := m.now.Format("Monday, 2 January 2006")

	big := bigText{scale: MonthScale, bold: true, parts: []bigPart{{title, st.Gray[3]}}}
	head := theme.Reserve(0, title, MonthScale)
	headW := theme.SizedWidth(title, MonthScale) + 2 + lipgloss.Width(today)
	headH := MonthScale + 1 // пустая строка и заголовок
	s, rowGap := gridLayout(w-4, h-headH)
	var grid string
	var days []bigText
	if s >= 2 {
		grid, days = m.bigMonthGrid(st, month, s, rowGap)
	} else {
		grid = m.monthGrid(st, month)
	}
	if headW+2 > w || headH+lipgloss.Height(grid) > h {
		// Тесно для крупного — обычным шрифтом.
		return lipgloss.JoinVertical(lipgloss.Center,
			st.Selected.Render(title), st.Dim.Render(today), "", m.monthGrid(st, month)), nil
	}
	// Месяц — слева, текущая дата — справа, в верхней строке месяца.
	gap := w - 2 - theme.SizedWidth(title, MonthScale) - lipgloss.Width(today) - 2
	top := lipgloss.JoinHorizontal(lipgloss.Top,
		"  "+head, strings.Repeat(" ", gap), st.Row.Render(today), "  ")
	if s < 2 {
		top += "\n" // обычная сетка: пустая строка под заголовком, как раньше
	}
	body := lipgloss.JoinVertical(lipgloss.Left,
		"",
		top,
		lipgloss.PlaceHorizontal(w, lipgloss.Center, grid),
	)
	return lipgloss.PlaceVertical(h, lipgloss.Top, body), append([]bigText{big}, days...)
}

// MaxWeeks — сколько недель бывает в сетке месяца самое большее. Масштаб
// считается под столько недель, чтобы он не менялся от месяца к месяцу.
const MaxWeeks = 6

// MaxScale — самый крупный текст, который умеет терминал (kitty — до 7).
const MaxScale = 7

// WeekColW — ширина колонки номеров недель слева от сетки.
const WeekColW = 4

// cellWidth — ширина клетки дня масштаба s: крупные две цифры и по знаку
// обычного поля с каждой стороны (поля не растут с масштабом, иначе между
// числами были бы большие пустоты).
func cellWidth(s int) int { return 2*s + 2 }

// gridLayout — масштаб чисел сетки, чтобы она заняла w×h: строка дней
// недели и MaxWeeks недель — крупное число и строка точек под ним.
// Между неделями — пустая строка, если на неё хватает места. Масштаб
// меньше 2 — сетка обычная.
func gridLayout(w, h int) (s, rowGap int) {
	s = min(MaxScale, (h-1)/MaxWeeks-1, (w-WeekColW-6-7*2)/(7*2))
	if s < 2 {
		return s, 0
	}
	return s, min((h-1-MaxWeeks*(s+1))/MaxWeeks, 1)
}

// dayCounts — сколько событий в каждом дне (ключ — полночь дня) и в какие
// дни что-то сработало.
func (m model) dayCounts() (counts map[time.Time]int, ringing map[time.Time]bool) {
	counts, ringing = map[time.Time]int{}, map[time.Time]bool{}
	for _, e := range m.events {
		d := dayStart(e.Time().In(m.now.Location()))
		counts[d]++
		if e.Status == clock.Ringing {
			ringing[d] = true
		}
	}
	return counts, ringing
}

// dots — сколько событий в дне, точками: по точке на событие, больше
// трёх — «••+».
func dots(n int) string {
	switch {
	case n <= 0:
		return ""
	case n <= 3:
		return strings.Repeat("•", n)
	}
	return "••+"
}

// dayColor — цвет числа дня: сегодня — самый яркий, выходные — тусклее,
// чужой месяц — совсем тёмный.
func dayColor(st theme.Styles, day, today time.Time, inMonth bool) color.Color {
	switch {
	case !inMonth:
		return st.Shade(st.Gray[0])
	case day.Equal(today):
		return st.Gray[3]
	case clock.DayIndex(day.Weekday()) >= 5:
		return st.Gray[1]
	}
	return st.Gray[2]
}

// dotColor — цвет точек дня: сработавшее — красный (мигает), прошедшие
// дни — тусклые, остальные — серые, чужой месяц — тёмные.
func dotColor(st theme.Styles, day, today time.Time, inMonth, ringing bool) color.Color {
	switch {
	case ringing:
		return st.Color(theme.Alert)
	case !inMonth:
		return st.Shade(st.Gray[0])
	case day.Before(today):
		return st.Gray[0]
	}
	return st.Gray[2]
}

// weekNumber — номер недели по ISO; яркий — у недели, где сегодня.
func weekNumber(st theme.Styles, week, today time.Time) string {
	_, n := week.ISOWeek()
	s := st.Dim
	if !today.Before(week) && today.Before(week.AddDate(0, 0, 7)) {
		s = st.Selected
	}
	return s.Render(fmt.Sprintf("%02d", n))
}

// picked — выбранный при выборе день: на ярком фоне, коротко гаснет.
func (m model) picked(day time.Time) bool { return m.cal.picking && day.Equal(m.cal.day) }

// pickedColors — фон и цвет числа выбранного дня (мигает, как выбранный
// блок цифр).
func (m model) pickedColors(st theme.Styles) (bg, fg color.Color) {
	fg = st.Gray[3]
	if !theme.BlinkOn(m.now, m.cal.picked) {
		fg = st.Gray[0]
	}
	return st.ButtonBgOn[theme.Inactive], fg
}

// bigMonthGrid — сетка месяца крупно, масштаб s: слева номера недель,
// строка дней недели обычным шрифтом, под ней недели — крупные числа (id
// с 1, по порядку дней) и под каждым строка точек — сколько в дне событий.
func (m model) bigMonthGrid(st theme.Styles, month time.Time, s, rowGap int) (string, []bigText) {
	cw := cellWidth(s)
	lines := func(row string) string { return strings.TrimSuffix(strings.Repeat(row+"\n", s), "\n") }
	space := lines(" ")

	names := []string{st.Dim.Width(WeekColW).Render("wk")}
	for i, n := range dayNames {
		name := st.Dim
		if i >= 5 {
			name = lipgloss.NewStyle().Foreground(st.Shade(st.Gray[1]))
		}
		names = append(names, name.Render(lipgloss.PlaceHorizontal(cw, lipgloss.Center, n)))
	}
	rows := []string{strings.Join(names, " ")}

	var big []bigText
	counts, ringing := m.dayCounts()
	today := dayStart(m.now)
	first := month.AddDate(0, 0, -clock.DayIndex(month.Weekday())) // понедельник первой недели
	for week := first; week.Before(month.AddDate(0, 1, 0)); week = week.AddDate(0, 0, 7) {
		for range rowGap {
			rows = append(rows, "")
		}
		wk := make([]string, s)
		wk[(s-1)/2] = weekNumber(st, week, today)
		cells := []string{lipgloss.NewStyle().Width(WeekColW).Render(strings.Join(wk, "\n"))}
		var dotRow []string
		dotRow = append(dotRow, strings.Repeat(" ", WeekColW))
		for i := range 7 {
			day := week.AddDate(0, 0, i)
			in := day.Month() == month.Month()
			text := fmt.Sprintf("%2d", day.Day())
			b := bigText{scale: s, parts: []bigPart{{text, dayColor(st, day, today, in)}}, bold: day.Equal(today)}
			pad := lipgloss.NewStyle()
			if m.picked(day) {
				b.bg, b.parts[0].c = m.pickedColors(st)
				pad = pad.Background(b.bg)
			}
			cells = append(cells, space, lipgloss.JoinHorizontal(lipgloss.Top,
				pad.Render(space), pad.Render(theme.Reserve(len(big)+1, text, s)), pad.Render(space)))
			big = append(big, b)
			d := pad.Foreground(dotColor(st, day, today, in, ringing[day]))
			dotRow = append(dotRow, " "+d.Width(cw).Align(lipgloss.Center).Render(dots(counts[day])))
		}
		rows = append(rows, lipgloss.JoinHorizontal(lipgloss.Top, cells...), strings.Join(dotRow, ""))
	}
	return lipgloss.JoinVertical(lipgloss.Left, rows...), big
}

// monthGrid — сетка месяца обычным шрифтом: то же, что bigMonthGrid.
func (m model) monthGrid(st theme.Styles, month time.Time) string {
	names := []string{st.Dim.Width(WeekColW).Render("wk")}
	for i, n := range dayNames {
		name := st.Dim
		if i >= 5 {
			name = lipgloss.NewStyle().Foreground(st.Shade(st.Gray[1]))
		}
		names = append(names, name.Render(" "+n+" "))
	}
	rows := []string{strings.Join(names, " ")}

	counts, ringing := m.dayCounts()
	today := dayStart(m.now)
	first := month.AddDate(0, 0, -clock.DayIndex(month.Weekday())) // понедельник первой недели
	for week := first; week.Before(month.AddDate(0, 1, 0)); week = week.AddDate(0, 0, 7) {
		cells := []string{lipgloss.NewStyle().Width(WeekColW).Render(weekNumber(st, week, today))}
		dotRow := []string{strings.Repeat(" ", WeekColW)}
		for i := range 7 {
			day := week.AddDate(0, 0, i)
			in := day.Month() == month.Month()
			num := lipgloss.NewStyle().Foreground(dayColor(st, day, today, in)).Bold(day.Equal(today))
			d := lipgloss.NewStyle().Foreground(dotColor(st, day, today, in, ringing[day]))
			if m.picked(day) {
				bg, fg := m.pickedColors(st)
				num, d = num.Background(bg).Foreground(fg), d.Background(bg)
			}
			cells = append(cells, num.Render(fmt.Sprintf(" %2d ", day.Day())))
			dotRow = append(dotRow, d.Width(4).Align(lipgloss.Center).Render(dots(counts[day])))
		}
		rows = append(rows, strings.Join(cells, " "), strings.Join(dotRow, " "))
	}
	return lipgloss.JoinVertical(lipgloss.Left, rows...)
}

// calendarHints — подсказки экрана календаря.
func (m model) calendarHints() []theme.KeyHint {
	if m.cal.picking {
		return []theme.KeyHint{{Key: "←→↑↓", Do: "day"}, {Key: "enter", Do: "events"}, {Key: "esc", Do: "back"}}
	}
	return []theme.KeyHint{{Key: "↑↓", Do: "month"}, {Key: "enter", Do: "pick day"}, {Key: "d", Do: "today"}, {Key: "shift+d", Do: "all events"}}
}
