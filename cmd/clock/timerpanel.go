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

// Новый вид экрана таймеров (по схеме clock_timer_screen_v1):
//
//	┌─ ¹time ─ ²timer ─ ³alarm ─ ⁴calendar ─ ⁵stopwatch ────────────┐
//	│  циферблат  │ clockd service: ● active                        │
//	│  таймера    │ alert volume:   [▮▮▮▮▮▮▮▮▮▮▮▮▮▮▮▮▮▮▮▮] 30%      │
//	│             │ running:        2 of 3                          │
//	│             ├─────────────────────────────────────────────────┤
//	│             │             timer 1 · remaining                 │
//	│             │             00:14:45 (крупно)                   │
//	│             │          wait  run  pause  alert                │
//	│             │             ends at 13:42:10                    │
//	├─────────────┴─────────────────────────────────────────────────┤
//	│› 1  ● run     00:14:45    00:25:00   13:42:10   ━━━━━───────  │
//	│  2  ◉ pause   00:03:12    00:05:00   —          ━━━━━━━━────  │
//	└──── enter pause · ↑↓ select · a new · f edit time · … ────────┘
//
// Выбранная строка — на фоне цвета своего состояния, как раньше.

// TimerUpper — сколько строк сверху отдаётся циферблату и клеткам справа.
const TimerUpper = 11

// TimerTableMin — меньше стольких строк таблице не дать.
const TimerTableMin = 3

// timerPanel — нутро экрана таймеров шириной w и высотой h. Тесно — nil:
// тогда экран рисуется по-старому (timerView).
func (m model) timerPanel(st theme.Styles, w, h int) ([]string, []bigText) {
	upper := min(TimerUpper, h-1-TimerTableMin)
	if upper < 6 || w < 40 {
		return nil, nil
	}
	i := m.selected()

	// Слева циферблат выбранного таймера (только картинкой).
	face, faceW, big := m.timerDial(st, w, upper, i)
	right := w
	if faceW > 0 {
		right = w - faceW - 1
	}

	// Справа: сведения, под ними остаток, кнопки состояний, конец.
	var rightRows []string
	lowH := upper
	if upper-TimerInfoRows-1 >= 5 && right >= labelW+meterCols+4 {
		info, b := m.timerInfo(st, right, len(big))
		big = append(big, b...)
		rightRows = append(info, strings.Repeat("─", right))
		lowH = upper - TimerInfoRows - 1
	}
	cell, b := m.timerCell(st, right, lowH, i, len(big))
	big = append(big, b...)
	rightRows = append(rightRows, cell...)

	rows := joinCells(st, face, faceW, rightRows, w)
	return append(rows, m.timerTable(st, w, h-len(rows), i)...), big
}

// joinCells — верх экрана со списком: левая клетка face (шириной faceW,
// 0 — её нет) и правая rightRows через «│», внизу — линия во всю ширину w
// со стыком «┴». Строки правой клетки из одной линии «───» стыкуются: «├».
func joinCells(st theme.Styles, face []string, faceW int, rightRows []string, w int) []string {
	line := lipgloss.NewStyle().Foreground(st.Line)
	rows := make([]string, 0, len(rightRows)+1)
	for j, r := range rightRows {
		if faceW == 0 {
			rows = append(rows, styleRule(line, r))
			continue
		}
		bar := "│"
		if strings.HasPrefix(r, "─") {
			bar = "├"
		}
		rows = append(rows, face[j]+line.Render(bar)+styleRule(line, r))
	}
	sep := strings.Repeat("─", w)
	if faceW > 0 {
		sep = strings.Repeat("─", faceW) + "┴" + strings.Repeat("─", w-faceW-1)
	}
	return append(rows, line.Render(sep))
}

// TimerInfoRows — строк в клетке сведений экрана таймеров.
const TimerInfoRows = 3

// timerInfo — сведения: служба, громкость, сколько таймеров идёт.
func (m model) timerInfo(st theme.Styles, w, id int) ([]string, []bigText) {
	run := 0
	for _, t := range m.timers {
		if t.Status == clock.Run {
			run++
		}
	}
	vol, big := m.volumeRow(st, id)
	val := lipgloss.NewStyle().Foreground(st.Gray[3])
	return fitRows([]string{
		m.serviceRow(st),
		vol,
		infoLabel(st, "running:") + val.Render(fmt.Sprintf("%d of %d", run, len(m.timers))),
	}, w), big
}

// timerDial — циферблат выбранного таймера (i) слева высотой h: строки
// шириной faceW (0 — нет места, нет картинок или нет таймера).
func (m model) timerDial(st theme.Styles, w, h, i int) ([]string, int, []bigText) {
	if !m.gfx || m.cellW <= 0 || m.cellH <= 0 || (i < 0 && !m.ed.on) {
		return nil, 0, nil
	}
	maxW := min(w/2, w-1-(labelW+meterCols+5))
	side := min(h*m.cellH, (maxW-2)*m.cellW)
	rows, cols := (side+m.cellH-1)/m.cellH, (side+m.cellW-1)/m.cellW
	if rows < DialMinRows {
		return nil, 0, nil
	}
	var f timerFace
	if m.ed.on {
		f.total = m.ed.total()
		f.left = int64(f.total.Seconds()) // в редакторе — ещё не шёл
	} else {
		t := m.timers[i]
		left := int64((t.Remaining(m.now) + time.Second - 1) / time.Second) // как на табло: вверх
		f = timerFace{total: t.TotalDuration(), left: left, paused: t.Status == clock.Pause}
	}
	if f.total <= 0 {
		return nil, 0, nil
	}
	face := theme.ReserveBox(0, cols, rows)
	faceW := cols + 2
	return place(faceW, h, face), faceW, []bigText{{dial: &dialSpec{size: side, st: st, timer: &f}}}
}

// timerCell — клетка выбранного таймера: подпись, крупный остаток (или
// табло редактора), кнопки состояний, когда сработает. id — номер места
// под крупный остаток.
func (m model) timerCell(st theme.Styles, w, h, i, id int) ([]string, []bigText) {
	v, col := [3]int{}, color.Color(st.Gray[1]) // нет таймеров — тусклые нули
	caption, ends := "no timers", ""
	cur := -1
	if i >= 0 {
		t := m.timers[i]
		v, col = hms(t.Remaining(m.now)), timerColor(st, t.Status)
		name := t.Name
		if name == "" {
			name = fmt.Sprintf("timer %d", i+1)
		}
		caption = name + " · remaining"
		cur = slices.Index(timerStatuses, t.Status)
		ends = "ends at " + timerEnds(m, t)
		if t.Status == clock.Alert {
			ends = "ended"
		}
	}
	if m.ed.on {
		caption = "new timer"
		if m.ed.id != 0 {
			caption = "edit timer"
		}
	}
	board := m.board(st, v[:], col)
	scale := min(TimeScale, h-3, (w-2)/len(board.text())) // подпись, кнопки, конец
	parts := []string{st.Header.Render(caption)}
	var big []bigText
	if scale >= 2 {
		board.scale = scale
		parts = append(parts, theme.Reserve(id, board.text(), scale))
		big = append(big, board)
	} else {
		parts = append(parts, board.plain())
	}
	parts = append(parts, buttons(st, timerButtons, timerStatuses, cur))
	if ends != "" {
		parts = append(parts, st.Header.Render(ends))
	}
	return place(w, h, lipgloss.JoinVertical(lipgloss.Center, parts...)), big
}

// timerEnds — когда таймер сработает: у идущего — время на часах, у
// сработавшего — «ended», у остальных — «—».
func timerEnds(m model, t clock.Timer) string {
	switch t.Status {
	case clock.Run:
		return m.now.Add(t.Remaining(m.now)).Format("15:04:05")
	case clock.Alert:
		return "ended"
	}
	return "—"
}

// Колонки таблицы таймеров: курсор, номер, имя (по самому длинному, если
// имена есть), состояние, остаток, длительность, конец, прогресс (сколько
// останется, но не больше TimerBarMax).
const TimerBarMax = 30

// timerTable — строки всех таймеров высотой h, без заголовка. Пока зажата h —
// подсказки сеткой на месте таблицы.
func (m model) timerTable(st theme.Styles, w, h, sel int) []string {
	center := func(s string) string { return lipgloss.PlaceHorizontal(w, lipgloss.Center, s) }
	var rows []string
	switch {
	case m.gridShown():
		return place(w, h, lipgloss.JoinVertical(lipgloss.Left, st.HintGrid(m.hints(), w)...))
	case m.err != "":
		rows = append(rows, center(st.Error.Render(m.err)))
	case len(m.timers) == 0:
		rows = append(rows, center(st.Dim.Render("no timers")))
	}
	if rows != nil {
		return place(w, h, lipgloss.JoinVertical(lipgloss.Left, rows...))
	}

	nameW := 0
	for _, t := range m.timers {
		nameW = max(nameW, lipgloss.Width(t.Name))
		if m.name.on && m.name.id == t.ID {
			nameW = max(nameW, len(m.name.text)+1)
		}
	}
	type col struct{ w int } // ширина колонки
	cols := []col{{2}, {3}}  // курсор, номер
	if nameW > 0 {
		cols = append(cols, col{max(nameW, 4) + 2})
	}
	cols = append(cols, col{10}, col{12}, col{11}, col{11}) // состояние, остаток, длительность, конец
	used := 0
	for _, c := range cols {
		used += c.w
	}
	barW := min(TimerBarMax, w-used-1)
	if barW >= 5 {
		cols = append(cols, col{barW}) // прогресс
	}

	items := make([]item, len(m.timers))
	lines := make([]string, len(m.timers))
	for j, t := range m.timers {
		items[j] = item{id: t.ID}
		on := j == sel && !m.ed.on
		state := timerState(t.Status)
		text, glyph := st.Row, lipgloss.NewStyle().Foreground(timerColor(st, t.Status))
		dim := st.Header
		if on {
			bg := st.Tint[state]
			text, glyph, dim = st.Highlight(state), glyph.Background(bg), st.Header.Background(bg)
		}
		cell := func(s lipgloss.Style, c col, v string) string { return s.Width(c.w).Render(v) }
		var b strings.Builder
		k := 0
		next := func() col { c := cols[k]; k++; return c }
		cursor := " "
		if on {
			cursor = theme.GlyphCursor
		}
		b.WriteString(cell(text, next(), cursor))
		b.WriteString(cell(dim, next(), fmt.Sprint(j+1)))
		if nameW > 0 {
			c := next()
			if m.name.on && m.name.id == t.ID {
				typed := string(m.name.text)
				caret := text.Foreground(st.Blink(m.now, m.name.picked)).Render(theme.GlyphCaret)
				b.WriteString(text.Render(typed) + caret + text.Render(strings.Repeat(" ", max(c.w-len(m.name.text)-1, 0))))
			} else {
				b.WriteString(cell(text, c, t.Name))
			}
		}
		c := next()
		if m.asking(t.ID) {
			chip := m.deleteChip()
			b.WriteString(chip + text.Render(strings.Repeat(" ", max(c.w-lipgloss.Width(chip), 0))))
		} else {
			b.WriteString(glyph.Render(theme.Glyph(state)) + cell(text, col{w: c.w - 1}, " "+t.Status))
		}
		left := t.Remaining(m.now)
		b.WriteString(cell(text, next(), hmsString(left)))
		b.WriteString(cell(dim, next(), hmsString(t.TotalDuration())))
		b.WriteString(cell(text, next(), timerEnds(m, t)))
		if k < len(cols) {
			c := next()
			done := 0
			if total := t.TotalDuration(); total > 0 {
				done = int(float64(total-left) / float64(total) * float64(c.w))
			}
			done = min(max(done, 0), c.w)
			sc := timerColor(st, t.Status) // прошедшее — цветом состояния, остальное — его тёмным
			bar := text.Foreground(sc)
			rest := text.Foreground(st.Shade(sc))
			b.WriteString(bar.Render(strings.Repeat("━", done)) + rest.Render(strings.Repeat("─", c.w-done)))
		}
		row := b.String()
		if pad := w - lipgloss.Width(row); pad > 0 {
			if on {
				row += text.Render(strings.Repeat(" ", pad))
			} else {
				row += strings.Repeat(" ", pad)
			}
		}
		lines[j] = row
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
