package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

// Новый вид экрана секундомеров (по схеме clock_stopwatch_screen_v1):
//
//	┌─ ¹time ─ ²timer ─ ³alarm ─ ⁴calendar ─ ⁵stopwatch ────────────┐
//	│  циферблат  │ clockd service: ● active                        │
//	│ секундомера │ best lap:       00:01:01.2 · lap 3              │
//	│             │ slowest lap:    00:01:09.8 · lap 1              │
//	│             │ average lap:    00:01:04.6                      │
//	│             ├─────────────────────────────────────────────────┤
//	│             │           stopwatch 1 · elapsed                 │
//	│             │           00:04:22.3 (крупно)                   │
//	│             │              pause   run                        │
//	│             │           lap 5 · 00:00:23.4                    │
//	├─────────────┼─────────────────────────────────────────────────┤
//	│› 1 ● run    │ 5   00:00:23.4   —           00:04:22.3   now   │
//	│  2 ◉ pause  │ 4   00:01:04.6   +00:03.4    00:03:58.9         │
//	└─────────────┴──── enter pause · f lap · … ─────────────────────┘
//
// Слева внизу — все секундомеры, справа — круги выбранного: сначала
// идущий, потом прошедшие от последнего. F — круг, R — сброс (с вопросом
// «reset?», Enter подтверждает).

// watchStatus — состояние секундомера для цвета и подписи: идёт, на паузе
// или сброшен (на паузе с нулём и без кругов).
func watchStatus(w clock.Stopwatch, now time.Time) (theme.State, string) {
	switch {
	case w.Status == clock.Run:
		return theme.Active, "run"
	case w.Elapsed(now) == 0 && len(w.Laps) == 0:
		return theme.Inactive, "idle"
	}
	return theme.Paused, "pause"
}

// watchLayout — раскладка экрана секундомеров в нутре w×h: высота верха,
// ширина клетки циферблата (0 — его нет), сторона картинки и где внизу
// кончается список секундомеров (split). false — тесно.
type watchLayout struct {
	upper, faceW, side, rows, cols, split int
}

// WatchListW — ширина списка секундомеров внизу, если циферблата нет;
// WatchListMin — не уже этого и под циферблатом.
const (
	WatchListW   = 30
	WatchListMin = 28
)

func (m model) watchLayout(w, h int) (watchLayout, bool) {
	l := watchLayout{upper: min(TimerUpper, h-1-TimerTableMin)}
	if l.upper < 9 || w < 60 {
		return l, false
	}
	l.split = WatchListW
	if m.gfx && m.cellW > 0 && m.cellH > 0 {
		maxW := min(w/2, w-1-(labelW+30))
		l.side = min(l.upper*m.cellH, (maxW-2)*m.cellW)
		l.rows, l.cols = (l.side+m.cellH-1)/m.cellH, (l.side+m.cellW-1)/m.cellW
		if l.rows >= DialMinRows {
			l.faceW = l.cols + 2
			l.split = max(l.faceW, WatchListMin)
		}
	}
	return l, true
}

// watchPanel — нутро экрана секундомеров шириной w и высотой h. Тесно —
// nil: тогда экран рисуется по-старому (watchView).
func (m model) watchPanel(st theme.Styles, w, h int) ([]string, []bigText) {
	l, ok := m.watchLayout(w, h)
	if !ok {
		return nil, nil
	}
	i := m.selectedWatch()

	var face []string
	var big []bigText
	faceW := l.faceW
	if faceW > 0 && i >= 0 {
		x := m.watches[i]
		state, _ := watchStatus(x, m.now)
		f := watchFace{tenths: int64(x.Elapsed(m.now) / (100 * time.Millisecond)), state: state}
		face = place(faceW, l.upper, theme.ReserveBox(0, l.cols, l.rows))
		big = append(big, bigText{dial: &dialSpec{size: l.side, st: st, watch: &f}})
	} else if faceW > 0 {
		face = place(faceW, l.upper, "")
	}
	right := w
	if faceW > 0 {
		right = w - faceW - 1
	}

	var rightRows []string
	lowH := l.upper
	if l.upper-WatchInfoRows-1 >= 4 {
		rightRows = append(m.watchInfo(st, right, i), strings.Repeat("─", right))
		lowH = l.upper - WatchInfoRows - 1
	}
	cell, b := m.watchCell(st, right, lowH, i, len(big))
	big = append(big, b...)
	rightRows = append(rightRows, cell...)

	rows := joinCells(st, face, faceW, rightRows, w)
	rows = rows[:len(rows)-1] // линию под верхом рисуем сами: со стыком списка
	bh := h - len(rows) - 1
	if m.gridShown() {
		sep := strings.Repeat("─", w)
		if faceW > 0 {
			sep = strings.Repeat("─", faceW) + "┴" + strings.Repeat("─", w-faceW-1)
		}
		rows = append(rows, lipgloss.NewStyle().Foreground(st.Line).Render(sep))
		return append(rows, place(w, bh, lipgloss.JoinVertical(lipgloss.Left, st.HintGrid(m.hints(), w)...))...), big
	}
	sep := []rune(strings.Repeat("─", w))
	if faceW > 0 {
		sep[faceW] = '┴'
	}
	sep[l.split] = '┬'
	if faceW == l.split {
		sep[l.split] = '┼'
	}
	line := lipgloss.NewStyle().Foreground(st.Line)
	rows = append(rows, line.Render(string(sep)))
	list := m.watchList(st, l.split, bh, i)
	laps := m.lapTable(st, w-l.split-1, bh, i)
	for j := range bh {
		rows = append(rows, list[j]+line.Render("│")+laps[j])
	}
	return rows, big
}

// WatchInfoRows — строк в клетке сведений экрана секундомеров.
const WatchInfoRows = 4

// watchInfo — сведения: служба, лучший, самый медленный и средний круг
// выбранного секундомера (i).
func (m model) watchInfo(st theme.Styles, w, i int) []string {
	val := lipgloss.NewStyle().Foreground(st.Gray[3])
	none := st.Header.Render("—")
	best, slow, avg := none, none, none
	if i >= 0 {
		if laps := m.watches[i].Laps; len(laps) > 0 {
			lo, hi := lapExtremes(laps)
			var sum int64
			for _, l := range laps {
				sum += l
			}
			lap := func(j int) string {
				return val.Render(hmsdString(ms(laps[j]))) + st.Header.Render(fmt.Sprintf(" · lap %d", j+1))
			}
			best, slow, avg = lap(lo), lap(hi), val.Render(hmsdString(ms(sum/int64(len(laps)))))
		}
	}
	return fitRows([]string{
		m.serviceRow(st),
		infoLabel(st, "best lap:") + best,
		infoLabel(st, "slowest lap:") + slow,
		infoLabel(st, "average lap:") + avg,
	}, w)
}

// lapExtremes — номера самого быстрого и самого медленного круга.
func lapExtremes(laps []int64) (lo, hi int) {
	for j, l := range laps {
		if l < laps[lo] {
			lo = j
		}
		if l > laps[hi] {
			hi = j
		}
	}
	return lo, hi
}

func ms(n int64) time.Duration { return time.Duration(n) * time.Millisecond }

// lapSum — сколько вместе прошло на кругах.
func lapSum(laps []int64) time.Duration {
	var s int64
	for _, l := range laps {
		s += l
	}
	return ms(s)
}

// watchCell — клетка выбранного секундомера (i): подпись, крупное время с
// десятыми, кнопки состояний (идущая мигает, как Running), текущий круг.
// id — номер места под крупное время.
func (m model) watchCell(st theme.Styles, w, h, i, id int) ([]string, []bigText) {
	var d time.Duration
	col := st.Gray[1] // нет секундомеров — тусклые нули
	caption, lapLine := "no stopwatches", ""
	cur := -1
	if i >= 0 {
		x := m.watches[i]
		state, _ := watchStatus(x, m.now)
		d = x.Elapsed(m.now)
		col = st.Color(state)
		if state == theme.Inactive {
			col = st.Gray[1]
		}
		name := x.Name
		if name == "" {
			name = fmt.Sprintf("stopwatch %d", i+1)
		}
		caption = name + " · elapsed"
		val := lipgloss.NewStyle().Foreground(st.Gray[3])
		lapLine = st.Header.Render("not started")
		if state != theme.Inactive {
			lapLine = st.Header.Render(fmt.Sprintf("lap %d · ", len(x.Laps)+1)) + val.Render(hmsdString(d-lapSum(x.Laps)))
		}
		cur = slices.Index(watchStatuses, x.Status)
	}
	v, tenth := hmsd(d)
	board := m.board(st, v[:], col)
	board.parts = append(board.parts, bigPart{fmt.Sprintf(".%d", tenth), col})
	scale := min(TimeScale, h-3, (w-2)/len(board.text())) // подпись, кнопки, круг
	parts := []string{st.Header.Render(caption)}
	var big []bigText
	if scale >= 2 {
		board.scale = scale
		parts = append(parts, theme.Reserve(id, board.text(), scale))
		big = append(big, board)
	} else {
		parts = append(parts, board.plain())
	}
	parts = append(parts, m.watchButtons(st, cur))
	if lapLine != "" {
		parts = append(parts, lapLine)
	}
	return place(w, h, lipgloss.JoinVertical(lipgloss.Center, parts...)), big
}

// Кнопки состояний секундомера.
var (
	watchStatuses = []string{clock.Pause, clock.Run}
	watchButtons  = []theme.State{theme.Paused, theme.Active}
)

// watchButtons — кнопки pause и run; у идущего run спокойно мигает.
func (m model) watchButtons(st theme.Styles, cur int) string {
	parts := make([]string, len(watchStatuses))
	for j, s := range watchStatuses {
		var fg = st.Color(watchButtons[j])
		if j != cur {
			fg = nil
		} else if s == clock.Run {
			fg = st.SlowBlink(m.now, fg)
		}
		parts[j] = st.TallButton(watchButtons[j], s, j == cur, 1, fg)[0]
	}
	return strings.Join(parts, " ")
}

// watchList — все секундомеры шириной w и высотой h: курсор, номер (или
// имя), состояние, время. Выбранная строка — на фоне цвета состояния.
func (m model) watchList(st theme.Styles, w, h, sel int) []string {
	center := func(s string) string { return lipgloss.PlaceHorizontal(w, lipgloss.Center, s) }
	switch {
	case m.err != "":
		return place(w, h, center(st.Error.Render(m.err)))
	case len(m.watches) == 0:
		return place(w, h, center(st.Dim.Render("no stopwatches")))
	}
	items := make([]item, len(m.watches))
	lines := make([]string, len(m.watches))
	for j, x := range m.watches {
		items[j] = item{id: x.ID}
		state, label := watchStatus(x, m.now)
		on := j == sel
		text, glyph, dim := st.Row, lipgloss.NewStyle().Foreground(st.Color(state)), st.Header
		if on {
			bg := st.Tint[state]
			text, glyph, dim = st.Highlight(state), glyph.Background(bg), st.Header.Background(bg)
		}
		cursor := " "
		if on {
			cursor = theme.GlyphCursor
		}
		id := fmt.Sprint(j + 1)
		if x.Name != "" {
			id = x.Name
		}
		if m.name.on && m.name.id == x.ID {
			id = string(m.name.text) + theme.GlyphCaret
		}
		var b strings.Builder
		b.WriteString(text.Width(2).Render(cursor))
		idW := max(w-1-2-8-11, 3) // поле справа, курсор, состояние, время
		b.WriteString(dim.Width(idW).Render(truncate(id, idW-1)))
		if m.asking(x.ID) {
			chip := m.deleteChip()
			b.WriteString(chip + text.Render(strings.Repeat(" ", max(8-lipgloss.Width(chip), 0))))
		} else {
			b.WriteString(glyph.Render(theme.Glyph(state)) + text.Width(7).Render(" "+label))
		}
		elapsed := text
		if state == theme.Inactive {
			elapsed = dim
		}
		b.WriteString(elapsed.Render(" " + hmsdString(x.Elapsed(m.now))))
		row := lipgloss.NewStyle().MaxWidth(w).Render(b.String())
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
	for j := range out {
		out[j] += strings.Repeat(" ", max(w-lipgloss.Width(out[j]), 0))
	}
	return out[:h]
}

// truncate обрезает строку до n знаков с «…».
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:max(n-1, 0)]) + "…"
}

// lapTable — круги выбранного секундомера (i) шириной w и высотой h:
// номер, время круга, разница с прошлым кругом, общее время на конце
// круга, отметка (now — идущий, best, slowest). Сначала идущий круг,
// потом прошедшие от последнего.
func (m model) lapTable(st theme.Styles, w, h, i int) []string {
	blank := func() []string {
		out := make([]string, h)
		for j := range out {
			out[j] = strings.Repeat(" ", w)
		}
		return out
	}
	out := blank()
	if i < 0 {
		return out
	}
	x := m.watches[i]
	state, _ := watchStatus(x, m.now)
	if state == theme.Inactive {
		return place(w, h, st.Header.Render("no laps"))
	}
	elapsed := x.Elapsed(m.now)
	type lap struct {
		n        int
		t, split time.Duration
		delta    string
		mark     string
		current  bool
	}
	mark := ""
	if x.Status == clock.Run {
		mark = "now"
	}
	rows := []lap{{n: len(x.Laps) + 1, t: elapsed - lapSum(x.Laps), split: elapsed, delta: "—", mark: mark, current: true}}
	lo, hi := lapExtremes(x.Laps)
	var acc time.Duration
	var done []lap
	for j, l := range x.Laps {
		acc += ms(l)
		r := lap{n: j + 1, t: ms(l), split: acc, delta: "—"}
		if j > 0 {
			r.delta = lapDelta(ms(l) - ms(x.Laps[j-1]))
		}
		if len(x.Laps) > 1 {
			switch j {
			case lo:
				r.mark = "best"
			case hi:
				r.mark = "slowest"
			}
		}
		done = append(done, r)
	}
	slices.Reverse(done)
	rows = append(rows, done...)

	val := lipgloss.NewStyle().Foreground(st.Gray[3])
	old := lipgloss.NewStyle().Foreground(st.Gray[2])
	for j, r := range rows[:min(len(rows), h)] {
		s := old
		if r.current {
			s = val
		}
		markS := st.Header
		if r.mark == "best" {
			markS = val
		}
		deltaS := old
		if r.delta == "—" {
			deltaS = st.Header
		}
		line := " " + st.Header.Width(4).Render(fmt.Sprint(r.n)) + s.Width(12).Render(hmsdString(r.t)) +
			deltaS.Width(11).Render(r.delta) + s.Width(12).Render(hmsdString(r.split)) + markS.Render(r.mark)
		line = lipgloss.NewStyle().MaxWidth(w).Render(line)
		out[j] = line + strings.Repeat(" ", max(w-lipgloss.Width(line), 0))
	}
	return out
}

// lapDelta — разница кругов: «+00:03.4», «−00:01.2», «±00:00.0».
func lapDelta(d time.Duration) string {
	sign := "±"
	switch {
	case d > 0:
		sign = "+"
	case d < 0:
		sign, d = "−", -d
	}
	t := int(d / (100 * time.Millisecond))
	s := t / 10
	return fmt.Sprintf("%s%02d:%02d.%d", sign, s/60, s%60, t%10)
}
