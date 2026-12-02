package main

import (
	"fmt"
	"image/color"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

// Новый вид экрана будильников (по схеме clock_alarm_screen_v1):
//
//	┌─ ¹time ─ ²timer ─ ³alarm ─ ⁴calendar ─ ⁵stopwatch ────────────┐
//	│ week                      │ clockd service: ● active          │
//	│                           │ alert volume:   [▮▮▮▮▮▮▮▮▮▮] 30%  │
//	│    00    06    12    18   │ alarms on:      2 of 3            │
//	│ Mo ━━━━━━━▲━━━━━━━━━━━━━━ ├───────────────────────────────────┤
//	│ Tu ━━━━━━━▲━━┃··········· │            next alarm             │
//	│ We ·······▲·············· │            07:30 (крупно)         │
//	│ …                         │         off   on   ringing        │
//	│ Su ·········△············ │      wed 26-11 · in 18h 03m       │
//	├───────────────────────────┴───────────────────────────────────┤
//	│› 1  ● on       07:30   Mo Tu We Th Fr Sa Su   wed 26-11  18h 03m │
//	└──── enter off · ↑↓ select · a new · f edit · … ───────────────┘
//
// Неделя слева — расписание целиком: в каждом часу каждого дня отметка
// будильника. Зелёный ▲ — ещё сработает, серый ▲ — уже прошёл на этой
// неделе, △ — будильник выключен, красный мигающий ▲ — звенит.
// Справа — выбранный будильник: дни недели, время, кнопки состояний,
// когда сработает; в редакторе — то же из редактора. Выбранная строка таблицы — на фоне
// цвета своего состояния, как раньше.

// alarmPanel — нутро экрана будильников шириной w и высотой h. Тесно —
// nil: тогда экран рисуется по-старому (alarmView).
func (m model) alarmPanel(st theme.Styles, w, h int) ([]string, []bigText) {
	upper := min(TimerUpper, h-1-TimerTableMin)
	if upper < 9 || w < 40 {
		return nil, nil
	}
	i := m.selectedAlarm()

	// Слева неделя, если справа остаётся место под сведения.
	week := m.weekGrid(st)
	faceW := lipgloss.Width(week) + 2
	var face []string
	if w-faceW-1 >= labelW+meterCols+4 && lipgloss.Height(week) <= upper {
		face = place(faceW, upper, week)
	} else {
		faceW = 0
	}
	right := w
	if faceW > 0 {
		right = w - faceW - 1
	}

	var rightRows []string
	var big []bigText
	lowH := upper
	if upper-TimerInfoRows-1 >= 5 && right >= labelW+meterCols+4 {
		info, b := m.alarmInfo(st, right, len(big))
		big = append(big, b...)
		rightRows = append(info, strings.Repeat("─", right))
		lowH = upper - TimerInfoRows - 1
	}
	cell, b := m.alarmCell(st, right, lowH, i, len(big))
	big = append(big, b...)
	rightRows = append(rightRows, cell...)

	rows := joinCells(st, face, faceW, rightRows, w)
	return append(rows, m.alarmTable(st, w, h-len(rows), i)...), big
}

// alarmInfo — сведения: служба, громкость, сколько будильников включено.
func (m model) alarmInfo(st theme.Styles, w, id int) ([]string, []bigText) {
	on := 0
	for _, a := range m.alarms {
		if a.Status != clock.Off {
			on++
		}
	}
	vol, big := m.volumeRow(st, id)
	val := lipgloss.NewStyle().Foreground(st.Gray[3])
	return fitRows([]string{
		m.serviceRow(st),
		vol,
		infoLabel(st, "alarms on:") + val.Render(fmt.Sprintf("%d of %d", on, len(m.alarms))),
	}, w), big
}

// Отметки на неделе, по старшинству: в одном часу видна самая важная.
const (
	weekNone = iota
	weekOff  // △ — выключен
	weekPast // серый ▲ — уже прошёл на этой неделе
	weekOn   // зелёный ▲ — ещё сработает
	weekRing // красный мигающий ▲ — звенит
)

// weekMarks — отметки будильников на этой неделе: [день с понедельника][час].
func (m model) weekMarks() [7][24]int {
	var marks [7][24]int
	now := m.now
	y, mo, d := now.Date()
	start := time.Date(y, mo, d-clock.DayIndex(now.Weekday()), 0, 0, 0, 0, now.Location())
	put := func(day, hour, k int) {
		if day >= 0 && day < 7 && hour >= 0 && hour < 24 {
			marks[day][hour] = max(marks[day][hour], k)
		}
	}
	for _, a := range m.alarms {
		h := int(a.Hour)
		switch {
		case a.Status == clock.Ringing:
			put(clock.DayIndex(now.Weekday()), h, weekRing)
		case a.Days != 0:
			for day := range 7 {
				if a.Days&(1<<day) == 0 {
					continue
				}
				at := time.Date(start.Year(), start.Month(), start.Day()+day, h, int(a.Minute), 0, 0, now.Location())
				k := weekOn
				switch {
				case a.Status == clock.Off:
					k = weekOff
				case !at.After(now):
					k = weekPast
				}
				put(day, h, k)
			}
		case a.Status == clock.On:
			at := time.UnixMilli(a.At).In(now.Location())
			if day := int(at.Sub(start).Hours() / 24); at.After(now) && day < 7 {
				put(clock.DayIndex(at.Weekday()), at.Hour(), weekOn)
			}
		}
	}
	return marks
}

// weekGrid — неделя: подпись, часы через шесть, по строке на день; в
// каждой — 24 часа. Прошедшее — тёмной толстой линией, сейчас — «┃».
func (m model) weekGrid(st theme.Styles) string {
	marks := m.weekMarks()
	today, hour := clock.DayIndex(m.now.Weekday()), m.now.Hour()
	lines := []string{st.Header.Render("week"), ""}
	var hours strings.Builder
	hours.WriteString("   ")
	for h := 0; h < 24; h += 6 {
		hours.WriteString(fmt.Sprintf("%-6s", fmt.Sprintf("%02d", h)))
	}
	lines = append(lines, st.Dim.Render(strings.TrimRight(hours.String(), " ")))
	for day, name := range dayNames {
		row := make([]cell, 24)
		for h := range 24 {
			c := cell{'·', st.Shade(st.Gray[0]), nil}
			if h%6 == 0 {
				c.c = st.Gray[0]
			}
			if day < today || (day == today && h < hour) {
				c = cell{'━', st.Shade(st.Gray[1]), nil}
			}
			if day == today && h == hour {
				c = cell{'┃', st.Gray[3], nil}
			}
			switch marks[day][h] {
			case weekOff:
				c = cell{'△', st.Gray[1], nil}
			case weekPast:
				c = cell{'▲', st.Gray[1], nil}
			case weekOn:
				c = cell{'▲', st.Color(theme.Active), nil}
			case weekRing:
				c = cell{'▲', st.Color(theme.Alert), nil} // st мигает (Pulse)
			}
			row[h] = c
		}
		label := st.Header
		if day == today {
			label = st.Selected
		}
		lines = append(lines, label.Render(name)+" "+renderCells(st, row))
	}
	return lipgloss.JoinVertical(lipgloss.Left, lines...)
}

// alarmCell — клетка справа — выбранный будильник: сверху дни недели,
// крупное время, кнопки состояний, когда он сработает. В редакторе — дни
// и табло редактора. id — номер места под крупное время.
func (m model) alarmCell(st theme.Styles, w, h, sel, id int) ([]string, []bigText) {
	v, col := [2]int{}, color.Color(st.Gray[1]) // нет будильников — тусклые нули
	days, daySel, cur := clock.Days(0), -1, -1
	when := st.Header.Render("no alarms")
	if sel >= 0 {
		a := m.alarms[sel]
		v, col, days = [2]int{int(a.Hour), int(a.Minute)}, st.Color(alarmState(a.Status)), a.Days
		cur = slices.Index(alarmStatuses, a.Status)
		val := lipgloss.NewStyle().Foreground(st.Gray[3])
		switch a.Status {
		case clock.Ringing:
			when = lipgloss.NewStyle().Foreground(st.Color(theme.Alert)).Render("ringing") +
				st.Header.Render(" since ") + val.Render(fmt.Sprintf("%02d:%02d", a.Hour, a.Minute))
		case clock.On:
			at := time.UnixMilli(a.At).In(m.now.Location())
			when = val.Render(dayDate(at)) + st.Header.Render(" · in ") + val.Render(untilShort(at.Sub(m.now)))
		default:
			when = st.Header.Render("off")
		}
	}
	if m.ed.on {
		days = editorDays(m.ed)
		if m.ed.onSwitch() {
			daySel = m.ed.block
		}
		when = st.Header.Render("new alarm")
		if m.ed.id != 0 {
			when = st.Header.Render("edit alarm")
		}
		cur = -1
	}
	board := m.board(st, v[:], col)
	scale := min(TimeScale, h-3, (w-2)/len(board.text())) // дни, кнопки, когда
	parts := []string{m.daysRow(st, days, daySel)}
	var big []bigText
	if scale >= 2 {
		board.scale = scale
		parts = append(parts, theme.Reserve(id, board.text(), scale))
		big = append(big, board)
	} else {
		parts = append(parts, board.plain())
	}
	parts = append(parts, buttons(st, alarmButtons, alarmStatuses, cur), when)
	return place(w, h, lipgloss.JoinVertical(lipgloss.Center, parts...)), big
}

// dayDate — день недели и дата: «wed 26-11».
func dayDate(t time.Time) string { return strings.ToLower(t.Format("Mon 02-01")) }

// untilShort — сколько осталось, коротко: «1d 03h», «5h 03m», «12m 05s».
func untilShort(d time.Duration) string {
	s := max(int(d/time.Second), 0)
	switch {
	case s >= 86400:
		return fmt.Sprintf("%dd %02dh", s/86400, s%86400/3600)
	case s >= 3600:
		return fmt.Sprintf("%dh %02dm", s/3600, s%3600/60)
	}
	return fmt.Sprintf("%dm %02ds", s/60, s%60)
}

// alarmTable — строки всех будильников высотой h, без заголовка: номер,
// имя, состояние, время, дни повтора (или once), когда сработает и через
// сколько. Пока зажата h — подсказки сеткой на месте таблицы.
func (m model) alarmTable(st theme.Styles, w, h, sel int) []string {
	center := func(s string) string { return lipgloss.PlaceHorizontal(w, lipgloss.Center, s) }
	switch {
	case m.gridShown():
		return place(w, h, lipgloss.JoinVertical(lipgloss.Left, st.HintGrid(m.hints(), w)...))
	case m.err != "":
		return place(w, h, center(st.Error.Render(m.err)))
	case len(m.alarms) == 0:
		return place(w, h, center(st.Dim.Render("no alarms")))
	}
	nameW := 0
	for _, a := range m.alarms {
		nameW = max(nameW, lipgloss.Width(a.Name))
		if m.name.on && m.name.id == a.ID {
			nameW = max(nameW, len(m.name.text)+1)
		}
	}
	items := make([]item, len(m.alarms))
	lines := make([]string, len(m.alarms))
	for j, a := range m.alarms {
		items[j] = item{id: a.ID}
		on := j == sel && !m.ed.on
		state := alarmState(a.Status)
		off := a.Status == clock.Off
		text, glyph, dim := st.Row, lipgloss.NewStyle().Foreground(st.Color(state)), st.Header
		if on {
			bg := st.Tint[state]
			text, glyph, dim = st.Highlight(state), glyph.Background(bg), st.Header.Background(bg)
		}
		val := text
		if off {
			val = dim // у выключенного время и дни тусклее
		}
		cellW := func(s lipgloss.Style, w int, v string) string { return s.Width(w).Render(v) }
		var b strings.Builder
		cursor := " "
		if on {
			cursor = theme.GlyphCursor
		}
		b.WriteString(cellW(text, 2, cursor))
		b.WriteString(cellW(dim, 3, fmt.Sprint(j+1)))
		if nameW > 0 {
			nw := max(nameW, 4) + 2
			if m.name.on && m.name.id == a.ID {
				caret := text.Foreground(st.Blink(m.now, m.name.picked)).Render(theme.GlyphCaret)
				b.WriteString(text.Render(string(m.name.text)) + caret + text.Render(strings.Repeat(" ", max(nw-len(m.name.text)-1, 0))))
			} else {
				b.WriteString(cellW(text, nw, a.Name))
			}
		}
		if m.asking(a.ID) {
			chip := m.deleteChip()
			b.WriteString(chip + text.Render(strings.Repeat(" ", max(10-lipgloss.Width(chip), 0))))
		} else {
			b.WriteString(glyph.Render(theme.Glyph(state)) + cellW(text, 9, " "+a.Status))
		}
		b.WriteString(cellW(val, 8, fmt.Sprintf("%02d:%02d", a.Hour, a.Minute)))
		// Дни повтора: включённые — ярче, остальные — тёмные; без дней — once.
		if a.Days == 0 {
			b.WriteString(cellW(val, 23, "once"))
		} else {
			for d, name := range dayNames {
				s := text.Foreground(st.Shade(st.Gray[1]))
				if a.Days&(1<<d) != 0 {
					s = val
				}
				b.WriteString(s.Render(name) + text.Render(" "))
			}
			b.WriteString(text.Render("  "))
		}
		next, in := "—", "—"
		switch a.Status {
		case clock.Ringing:
			next = "now"
		case clock.On:
			at := time.UnixMilli(a.At).In(m.now.Location())
			next, in = dayDate(at), untilShort(at.Sub(m.now))
		}
		nextS, inS := text, text
		if next == "—" {
			nextS, inS = dim, dim
		}
		b.WriteString(cellW(nextS, 13, next))
		b.WriteString(inS.Render(in))
		row := b.String()
		if pad := w - lipgloss.Width(row); pad > 0 {
			if on {
				row += text.Render(strings.Repeat(" ", pad))
			} else {
				row += strings.Repeat(" ", pad)
			}
		}
		lines[j] = lipgloss.NewStyle().MaxWidth(w).Render(row)
	}
	if m.actErr != "" {
		lines = append(lines, center(st.Error.Render(m.actErr)))
	}
	out := m.scrolled(st, lines, items, sel, h)
	for len(out) < h {
		out = append(out, "")
	}
	return out[:h]
}
