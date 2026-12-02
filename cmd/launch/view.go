package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Окно лаунчера — рамка во всё окно:
//
//	┌─ / ▏search ────────────────────────┐
//	│› 1 ○ Firefox      6 ○ —            │
//	│  2 ○ Telegram     7 ○ —            │
//	│  …                                 │
//	├────────────────────────────────────┤
//	│  ○ btop++                       app│
//	└─ 100 apps ── ↑↓ move · … ──────────┘
//
// Поиск — в верхней линии рамки: набор текста начинается сразу. При пустом
// запросе сверху — сетка слотов (места не двигаются; пустой — прочерк),
// ниже — все приложения по алфавиту; при наборе — только результаты.
// Выбранное — инверсией. Справа серым — тип: app или full (утилита MagicOS).

// HelpKey — подсказка внизу, когда все подсказки строкой не влезли.
const HelpKey = "alt+h help"

// listHeight — сколько строк списка помещается в окне.
func (m model) listHeight() int {
	h := m.height - 2
	if m.slotsShown() {
		h -= SlotRows + 1
	}
	return h
}

// kind — метка типа приложения справа в строке.
func kind(a app) string {
	if a.Mode != ModeApp {
		return a.Mode
	}
	return "app"
}

func (m model) View() tea.View {
	st := m.sty
	w, h := max(m.width, 20), max(m.height, 3)
	iw := w - 2

	var rows []string
	hints := m.hints()
	bar := theme.HintLine(hints)
	fits := lipgloss.Width(bar) <= iw-lipgloss.Width(m.countLabel())-6
	switch {
	case m.help && !fits:
		for _, l := range st.HintGrid(hints, iw-2) {
			rows = append(rows, " "+l)
		}
	case m.menu.open:
		rows = m.menuRows(st, iw)
	default:
		if m.slotsShown() {
			rows = append(m.slotRows(st, iw), st.FrameLine(iw))
		}
		rows = append(rows, m.listRows(st, iw, max(m.listHeight(), 0))...)
	}
	if !fits {
		bar = HelpKey
	}
	for len(rows) < h-2 {
		rows = append(rows, "")
	}
	rows = rows[:h-2]

	top := m.searchLine(st, iw)
	if m.menu.open {
		top = st.Tabs([]theme.Tab{{Name: "slot · " + m.menu.name}}, 0, iw)
	}
	v := tea.NewView(st.Panel(w, top, rows, m.bottomLine(st, iw, bar)))
	v.AltScreen = true                      // окно — целиком наше
	v.ReportFocus = true                    // показ окна (win+d) — событие фокуса
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}

// hints — подсказки клавиш сейчас.
func (m model) hints() []theme.KeyHint {
	if m.menu.open {
		if m.menu.ask >= 0 {
			return []theme.KeyHint{{Key: "enter", Do: "confirm"}, {Key: "esc", Do: "cancel"}}
		}
		return []theme.KeyHint{{Key: "↑↓←→", Do: "move"}, {Key: "1…0 enter", Do: "pin"}, {Key: "esc", Do: "close"}}
	}
	return []theme.KeyHint{
		{Key: "↑↓←→", Do: "move"}, {Key: "enter", Do: "open"}, {Key: "shift+enter", Do: "new"}, {Key: "alt+1…0", Do: "slot"},
		{Key: "alt+a", Do: "pin"}, {Key: "alt+f", Do: "move slot"}, {Key: "alt+x", Do: "unpin"},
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

// state — состояние приложения: запущено (есть окно) — зелёный ●, нет — серый ○.
func (m model) state(a app) theme.State {
	if a.ID != "" && len(m.running(a)) > 0 {
		return theme.Active
	}
	return theme.Inactive
}

// invGlyph — глиф состояния в выбранной строке: на светлом фоне; цвет
// состояния, а у неактивного — тёмный, как текст строки.
func invGlyph(st theme.Styles, s theme.State) string {
	if s == theme.Inactive {
		return inverse(st).Render(theme.Glyph(s))
	}
	return lipgloss.NewStyle().Foreground(st.Color(s)).Background(st.Gray[3]).Render(theme.Glyph(s))
}

// inverse — стиль выбранного: тёмным по светлому.
func inverse(st theme.Styles) lipgloss.Style {
	return lipgloss.NewStyle().Foreground(st.Bg).Background(st.Gray[3])
}

// slotRows — сетка слотов шириной w: 1…5 слева, 6…0 справа.
func (m model) slotRows(st theme.Styles, w int) []string {
	cw := w / 2
	out := make([]string, SlotRows)
	for r := range SlotRows {
		left := m.slotCell(st, r, cw, m.inSlots && m.slot == r)
		right := m.slotCell(st, r+SlotRows, w-cw, m.inSlots && m.slot == r+SlotRows)
		out[r] = left + right
	}
	return out
}

// slotCell — клетка слота i шириной w: клавиша, глиф, имя или прочерк.
func (m model) slotCell(st theme.Styles, i, w int, cur bool) string {
	a, ok := m.slotApp(i)
	name := "—"
	if ok {
		name = a.Name
	}
	name = ansi.Truncate(name, max(w-7, 1), "…")
	pad := strings.Repeat(" ", max(w-6-lipgloss.Width(name), 0))
	state := m.state(a)
	if cur {
		glyph := invGlyph(st, state)
		if !ok {
			glyph = inverse(st).Render(" ") // у пустого слота глифа нет
		}
		inv := inverse(st)
		return inv.Render(theme.GlyphCursor+" "+slotKey(i)+" ") + glyph + inv.Render(" "+name+pad)
	}
	if !ok {
		return "  " + st.Dim.Render(slotKey(i)) + "   " + st.Dim.Render(name) + pad
	}
	return "  " + st.Dim.Render(slotKey(i)) + " " + st.Glyph(state) + " " + st.Row.Render(name) + pad
}

// listRows — видимые строки списка приложений, не больше h.
func (m model) listRows(st theme.Styles, w, h int) []string {
	if h <= 0 {
		return nil
	}
	if len(m.found) == 0 {
		return []string{st.Dim.Render("  nothing found")}
	}
	var out []string
	for i := m.top; i < len(m.found) && len(out) < h; i++ {
		out = append(out, m.appLine(st, m.apps[m.found[i]], !m.inSlots && i == m.sel, w))
	}
	return out
}

// appLine — строка приложения шириной w; cur — выбранная (инверсией).
func (m model) appLine(st theme.Styles, a app, cur bool, w int) string {
	label := kind(a)
	nameW := max(w-4-lipgloss.Width(label)-2, 1)
	name := ansi.Truncate(a.Name, nameW, "…")
	pad := strings.Repeat(" ", max(w-4-lipgloss.Width(name)-lipgloss.Width(label)-1, 1))
	state := m.state(a)
	if cur {
		inv := inverse(st)
		return inv.Render(theme.GlyphCursor+" ") + invGlyph(st, state) + inv.Render(" "+name+pad+label+" ")
	}
	return "  " + st.Glyph(state) + " " + st.Row.Render(name) + pad + st.Dim.Render(label)
}

// menuRows — меню слотов: все десять, кто сейчас в каком; у занятого
// другим — вопрос «replace?».
func (m model) menuRows(st theme.Styles, w int) []string {
	out := make([]string, 0, NSlots)
	for i := range NSlots {
		a, ok := m.slotApp(i)
		name := "—"
		if ok {
			name = a.Name
		}
		name = ansi.Truncate(name, max(w-16, 1), "…")
		line := slotKey(i) + " " + theme.Glyph(theme.Inactive) + " " + name
		if i == m.menu.sel {
			line = inverse(st).Render(theme.GlyphCursor + " " + line + " ")
		} else if ok {
			line = "  " + st.Header.Render(slotKey(i)) + " " + st.Glyph(theme.Inactive) + " " + st.Row.Render(name)
		} else {
			line = "  " + st.Header.Render(slotKey(i)) + "   " + st.Dim.Render(name)
		}
		if i == m.menu.ask {
			line += " " + st.Chip(theme.Inactive, "replace?")
		}
		out = append(out, line)
	}
	return out
}

// countLabel — сколько приложений в списке.
func (m model) countLabel() string {
	if len(m.query) > 0 {
		return fmt.Sprintf(" %d found ", len(m.found))
	}
	return fmt.Sprintf(" %d apps ", len(m.found))
}

// bottomLine — нутро нижней линии рамки шириной w: слева — сколько
// найдено, по центру — подсказки клавиш (bar) или ошибка.
func (m model) bottomLine(st theme.Styles, w int, bar string) string {
	left := st.FrameLine(1) + st.Hint.Render(m.countLabel())
	label := " " + st.Hint.Render(bar) + " "
	if m.err != "" {
		label = " " + st.Error.Render(theme.GlyphError+" failed · "+m.err) + " "
	}
	return left + st.FrameLabel(w-lipgloss.Width(left), label)
}
