package main

import (
	"image/color"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Окно — строчное, без рамки, как mnt и wifi:
//
//	  active layout:  ● Ru  Russian
//	› radial menu      off  on
//	─ available layouts ───────────────────────────
//	  ● Ru  Russian
//	  ○ Eu  EurKEY (US)
//	  enter switch · a add · x remove · q quit
const (
	BlockW  = 56 // ширина окна, если терминал шире
	labelIn = 2  // отступ подписей
	valCol  = 18 // начало значений
)

// labelW — ширина короткой подписи («En») в списках.
func labelW(ls []layout) int {
	w := 2
	for _, l := range ls {
		w = max(w, lipgloss.Width(l.label()))
	}
	return w
}

func (m model) View() tea.View {
	if m.quit {
		v := tea.NewView("") // пустой кадр — окно стирается
		v.KeyboardEnhancements = theme.Keyboard
		return v
	}
	v := tea.NewView(m.render())
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}

func (m model) render() string {
	st := m.st.Pulse(m.now)
	w := BlockW
	if m.width > 0 {
		w = min(m.width, BlockW)
	}
	fg := func(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }
	pad := func(s string, n int) string {
		s = ansi.Truncate(s, n, "…")
		return s + strings.Repeat(" ", max(n-lipgloss.Width(s), 0))
	}
	var out []string
	add := func(s string) { out = append(out, ansi.Truncate(s, w, "…")) }
	indent := strings.Repeat(" ", labelIn)
	lw := labelW(m.ls)

	// Включённая раскладка.
	val := fg(st.Gray[1]).Render("—")
	if m.active >= 0 {
		l := m.ls[m.active]
		val = st.Glyph(theme.Active) + " " + fg(st.Gray[3]).Render(l.label()) + "  " + fg(st.Gray[1]).Render(l.Desc)
	}
	if m.busy {
		val = fg(st.Progress).Render(theme.GlyphProgress + " switching…")
	}
	add(indent + fg(st.Gray[1]).Render(pad("active layout:", valCol-labelIn)) + val)

	// Настройки: кнопки off и on, как переключатели в настройках clock.
	toggle := func(row int, name string, on bool) {
		buttons := st.Button(theme.Inactive, "off", !on) + " " + st.Button(theme.Active, "on", on)
		if m.cursor == row && m.add == nil {
			hl := st.Highlight(theme.Inactive)
			r := st.Cursor.Render(theme.GlyphCursor) + hl.Render(" "+pad(name, valCol-labelIn)) + buttons
			add(r + hl.Render(strings.Repeat(" ", max(w-lipgloss.Width(r), 0))))
		} else {
			add(indent + fg(st.Gray[1]).Render(pad(name, valCol-labelIn)) + buttons)
		}
	}
	toggle(rowRadial, "radial menu", m.radial)
	toggle(rowInfield, "in-field hint", m.infield)

	// Линия с подписью.
	title := "available layouts"
	if m.add != nil {
		title = "add layout"
	}
	t := fg(st.Gray[2]).Render(" " + title + " ")
	add(st.FrameLine(1) + t + st.FrameLine(w-1-lipgloss.Width(t)))

	hints := m.hints()
	bar, fits := theme.HintBar(hints, w-labelIn)
	switch {
	case m.help && !fits:
		for _, r := range st.HintGrid(hints, w-labelIn) {
			add(indent + r)
		}
	case m.add != nil:
		for _, r := range m.pickLines(st, w) {
			add(r)
		}
	default:
		for _, r := range m.listLines(st, w, lw) {
			add(r)
		}
	}

	if m.status != "" {
		s := st.Dim
		if m.isErr {
			s = st.Error
		}
		add(indent + s.Render(m.status))
	}
	if fits {
		add(indent + hintLine(st, hints))
	} else {
		add(indent + st.Hint.Render(bar))
	}
	return strings.Join(out, "\n") + theme.Gap() // окно чуть выше низа терминала
}

// row — строка раскладки: глиф состояния, короткая подпись и имя.
// Под курсором — фон до конца окна.
func row(st theme.Styles, l layout, state theme.State, lw, w int, cursor bool) string {
	label := l.label() + strings.Repeat(" ", max(lw-lipgloss.Width(l.label()), 0))
	if !cursor {
		return "  " + st.Glyph(state) + " " + st.Row.Render(label) + "  " + st.Header.Render(l.Desc)
	}
	hl := st.Highlight(state)
	r := st.Cursor.Render(theme.GlyphCursor) + hl.Render(" ") + st.GlyphOn(state) +
		hl.Render(" "+label+"  ") + hl.Foreground(st.Gray[1]).Render(l.Desc)
	r = ansi.Truncate(r, w, "…")
	return r + hl.Render(strings.Repeat(" ", max(w-lipgloss.Width(r), 0)))
}

// listLines — свои раскладки; у строки с вопросом — «remove?».
func (m model) listLines(st theme.Styles, w, lw int) []string {
	if len(m.ls) == 0 {
		return []string{"  " + st.Dim.Render("no layouts")}
	}
	out := make([]string, len(m.ls))
	for i, l := range m.ls {
		state := theme.Inactive
		if i == m.active {
			state = theme.Active
		}
		if m.ask == i {
			// Вопрос — у строки, справа; строка короче, чтобы он влез.
			q := " " + m.st.Chip(theme.Error, "remove?")
			r := row(st, l, state, lw, w-lipgloss.Width(q), i == m.cursor)
			out[i] = r + q
			continue
		}
		out[i] = row(st, l, state, lw, w, i == m.cursor)
	}
	return out
}

// pickLines — поиск раскладки для добавления: поле и найденное.
func (m model) pickLines(st theme.Styles, w int) []string {
	p := m.add
	caret := lipgloss.NewStyle().Foreground(st.Blink(m.now, p.picked)).Render(theme.GlyphCaret)
	out := []string{"  " + st.Header.Render("find: ") + st.Selected.Render(string(p.query)) + caret}
	found := m.candidates()
	if len(found) == 0 {
		return append(out, "  "+st.Dim.Render("nothing found"))
	}
	lw := labelW(found)
	end := min(p.off+PickRows, len(found))
	for i := p.off; i < end; i++ {
		if i == p.sel {
			out = append(out, row(st, found[i], theme.Inactive, lw, w, true))
			continue
		}
		label := found[i].label() + strings.Repeat(" ", max(lw-lipgloss.Width(found[i].label()), 0))
		out = append(out, "    "+st.Row.Render(label)+"  "+st.Header.Render(found[i].Desc))
	}
	if more := len(found) - end; more > 0 {
		out = append(out, "    "+st.Dim.Render("+"+strconv.Itoa(more)+" more"))
	}
	return out
}

// hints — подсказки клавиш для того, что сейчас на экране.
func (m model) hints() []theme.KeyHint {
	quit := theme.KeyHint{Key: "q", Do: "quit"}
	switch {
	case m.add != nil:
		return []theme.KeyHint{{Key: "↑↓", Do: "select"}, {Key: "enter", Do: "add"}, {Key: "esc", Do: "cancel"}}
	case m.ask >= 0:
		return []theme.KeyHint{{Key: "enter", Do: "remove"}, {Key: "esc", Do: "cancel"}}
	case m.cursor < 0:
		do := "turn on"
		if (m.cursor == rowRadial && m.radial) || (m.cursor == rowInfield && m.infield) {
			do = "turn off"
		}
		h := []theme.KeyHint{{Key: "enter", Do: do}, {Key: "←→", Do: "off/on"}}
		if m.canAdd() {
			h = append(h, theme.KeyHint{Key: "a", Do: "add"})
		}
		return append(h, quit)
	}
	var h []theme.KeyHint
	if m.cursor != m.active {
		h = append(h, theme.KeyHint{Key: "enter", Do: "switch"})
	}
	if m.canAdd() {
		h = append(h, theme.KeyHint{Key: "a", Do: "add"})
	}
	if len(m.ls) > 1 {
		h = append(h, theme.KeyHint{Key: "x", Do: "remove"}, theme.KeyHint{Key: "alt+↑↓", Do: "order"})
	}
	return append(h, quit)
}

// hintLine — подсказки строкой: клавиши ярче, чем пояснения (как в wifi).
func hintLine(st theme.Styles, hints []theme.KeyHint) string {
	key := lipgloss.NewStyle().Foreground(st.Gray[2])
	do := lipgloss.NewStyle().Foreground(st.Gray[1])
	sep := lipgloss.NewStyle().Foreground(st.Gray[0])
	var b strings.Builder
	for i, h := range hints {
		if i > 0 {
			b.WriteString(sep.Render(" · "))
		}
		b.WriteString(key.Render(h.Key) + do.Render(" "+h.Do))
	}
	return b.String()
}

// canAdd — можно ли добавить раскладку: на круговом меню мест не больше
// MaxRadial.
func (m model) canAdd() bool { return !m.radial || len(m.ls) < MaxRadial }
