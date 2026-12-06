package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Окно clip — рамка во всё окно, как у launch:
//
//	┌─ / ▏search ────────────────────────┐
//	│› ● адрес для писем            text │  закрепы
//	├────────────────────────────────────┤
//	│  ○ git checkout PKGBUILD      text │  история, новые сверху
//	│  ○ png 996×95 · 18 KiB       image │
//	└─ 750 items ── ↑↓ move · … ─────────┘
//
// Поиск — в верхней линии рамки: набор текста начинается сразу. То, что
// сейчас в буфере, — зелёный ●, остальное — серый ○. Выбранное — инверсией.

// HelpKey — подсказка внизу, когда все подсказки строкой не влезли.
const HelpKey = "alt+h help"

// listHeight — сколько строк списка помещается в окне (с линией между
// закрепами и историей).
func (m model) listHeight() int { return m.height - 2 }

func (m model) View() tea.View {
	st := m.sty
	w, h := max(m.width, 20), max(m.height, 3)
	iw := w - 2

	hints := m.hints()
	bar := theme.HintLine(hints)
	fits := lipgloss.Width(bar) <= iw-lipgloss.Width(m.countLabel())-6
	var rows []string
	if m.help && !fits {
		for _, l := range st.HintGrid(hints, iw-2) {
			rows = append(rows, " "+l)
		}
	} else {
		rows = m.listRows(st, iw, h-2)
	}
	if !fits {
		bar = HelpKey
	}
	for len(rows) < h-2 {
		rows = append(rows, "")
	}
	rows = rows[:h-2]

	v := tea.NewView(st.Panel(w, m.searchLine(st, iw), rows, m.bottomLine(st, iw, bar)))
	v.AltScreen = true                      // окно — целиком наше
	v.ReportFocus = true                    // показ окна (win+v) — событие фокуса
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}

// hints — подсказки клавиш сейчас.
func (m model) hints() []theme.KeyHint {
	if m.ask != askNone {
		return []theme.KeyHint{{Key: "enter", Do: "confirm"}, {Key: "esc", Do: "cancel"}}
	}
	return []theme.KeyHint{
		{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "copy"}, {Key: "alt+f", Do: "pin"},
		{Key: "alt+↑↓", Do: "order pins"}, {Key: "alt+x", Do: "delete"}, {Key: "alt+r", Do: "clear"},
		{Key: "esc", Do: "hide"},
	}
}

// searchLine — нутро верхней линии рамки шириной w: поле поиска.
func (m model) searchLine(st theme.Styles, w int) string {
	caret := lipgloss.NewStyle().Foreground(st.Blink(m.now, m.picked)).Render(theme.GlyphCaret)
	field := " " + st.Header.Render("/ ") + st.Selected.Render(string(m.query)) + caret
	if len(m.query) == 0 {
		field += st.Dim.Render("search")
	}
	field += " "
	field = ansi.Truncate(field, w-2, "…")
	return st.FrameLine(1) + field + st.FrameLine(w-1-lipgloss.Width(field))
}

// inverse — стиль выбранного: тёмным по светлому.
func inverse(st theme.Styles) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(st.Bg).Background(st.Gray[3])
}

// invGlyph — глиф состояния в выбранной строке: на светлом фоне.
func invGlyph(st theme.Styles, s theme.State) string {
	if s == theme.Inactive {
		return inverse(st).Render(theme.Glyph(s))
	}
	return lipgloss.NewStyle().Foreground(st.Color(s)).Background(st.Gray[3]).Render(theme.Glyph(s))
}

// listRows — видимые строки, не больше h: закрепы, линия, история.
func (m model) listRows(st theme.Styles, w, h int) []string {
	if h <= 0 {
		return nil
	}
	if len(m.rows) == 0 {
		if len(m.query) > 0 {
			return []string{st.Dim.Render("  nothing found")}
		}
		return []string{st.Dim.Render("  clipboard history is empty")}
	}
	var out []string
	for i := m.top; i < len(m.rows) && len(out) < h; i++ {
		if i == m.npins && i > 0 {
			out = append(out, st.FrameLine(w))
			if len(out) >= h {
				break
			}
		}
		out = append(out, m.line(st, i, w))
	}
	return out
}

// line — строка i шириной w: глиф, превью, справа серым — тип; у выбранной
// с вопросом — «delete?».
func (m model) line(st theme.Styles, i, w int) string {
	r := m.rows[i]
	text, label := m.preview(r)
	state := theme.Inactive
	if m.isCurrent(r) {
		state = theme.Active
	}
	cur := i == m.sel
	chip := ""
	if cur && m.ask == askDelete {
		chip = " " + st.Chip(theme.Inactive, "delete?")
	}
	textW := max(w-4-lipgloss.Width(label)-2-lipgloss.Width(chip), 1)
	text = ansi.Truncate(text, textW, "…")
	pad := strings.Repeat(" ", max(w-4-lipgloss.Width(text)-lipgloss.Width(label)-1-lipgloss.Width(chip), 1))
	if cur {
		inv := inverse(st)
		return inv.Render(theme.GlyphCursor+" ") + invGlyph(st, state) + inv.Render(" "+text) + chip + inv.Render(pad+label+" ")
	}
	return "  " + st.Glyph(state) + " " + st.Row.Render(text) + pad + st.Dim.Render(label)
}

// preview — текст строки и её тип.
func (m model) preview(r row) (text, label string) {
	if r.pin >= 0 {
		p := m.st.Pins[r.pin]
		if p.Data != nil {
			return p.Preview, "image"
		}
		return p.Preview, "text"
	}
	e := m.hist[r.hist]
	if e.Image {
		return e.Preview, "image"
	}
	return e.Preview, "text"
}

// countLabel — сколько записей.
func (m model) countLabel() string {
	if len(m.query) > 0 {
		return fmt.Sprintf(" %d found ", len(m.rows))
	}
	return fmt.Sprintf(" %d items ", len(m.rows))
}

// bottomLine — нутро нижней линии рамки шириной w: слева — сколько
// записей, по центру — подсказки клавиш (bar), вопрос «clear?» или ошибка.
func (m model) bottomLine(st theme.Styles, w int, bar string) string {
	left := st.FrameLine(1) + st.Hint.Render(m.countLabel())
	label := " " + st.Hint.Render(bar) + " "
	switch {
	case m.ask == askClear:
		label = " " + st.Chip(theme.Inactive, "clear?") + " " + st.Hint.Render(bar) + " "
	case m.err != "":
		label = " " + st.Error.Render(theme.GlyphError+" failed · "+m.err) + " "
	}
	return left + st.FrameLabel(w-lipgloss.Width(left), label)
}
