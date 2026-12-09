package theme

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Новый вид окна (пока только у экрана времени в clock): рамка с прямыми
// углами, вкладки — слева в верхней линии, подсказки клавиш — по центру
// нижней, как в старой рамке.
//
//	┌─ ¹time ─ ²timer ─ ³alarm ─ ⁴calendar ─ ⁵stopwatch ───────────┐
//	│ …                                                            │
//	└──────────── ←→ 1-5 screens · v volume · q quit ──────────────┘

// Panel рисует рамку шириной w. top и bottom — нутро верхней и нижней
// линии (ширина w-2, см. Tabs, FrameLabel), rows — строки внутри.
// Строка, которая начинается или кончается линией «─», стыкуется с рамкой:
// ├───┴───┤.
func (s Styles) Panel(w int, top string, rows []string, bottom string) string {
	line := s.frame()
	inner := w - 2
	fit := func(r string) string {
		r = ansi.Truncate(r, inner, "")
		return r + strings.Repeat(" ", max(inner-lipgloss.Width(r), 0))
	}
	out := make([]string, 0, len(rows)+2)
	out = append(out, line.Render("┌")+fit(top)+line.Render("┐"))
	for _, r := range rows {
		plain := []rune(ansi.Strip(r))
		l, rt := "│", "│"
		if len(plain) > 0 && plain[0] == '─' {
			l = "├"
		}
		if len(plain) > 0 && lipgloss.Width(r) >= inner && plain[len(plain)-1] == '─' {
			rt = "┤"
		}
		out = append(out, line.Render(l)+fit(r)+line.Render(rt))
	}
	out = append(out, line.Render("└")+fit(bottom)+line.Render("┘"))
	return strings.Join(out, "\n")
}

// Tab — вкладка в верхней линии: клавиша, которая её открывает (цифра-
// степень, Superscript), и имя.
// State — Alert, если там что-то сработало (имя мигает красным); иначе
// Inactive.
type Tab struct {
	Key, Name string
	State     State
}

// Tabs — нутро верхней линии шириной w: вкладки слева, через «─»,
// текущая (cur) — тёмным по светлому. Клавиши — самым тусклым серым.
// Не влезают все — только текущая.
func (s Styles) Tabs(tabs []Tab, cur, w int) string {
	b := s.FrameLine(1) + s.TabRow(tabs, cur)
	if lipgloss.Width(b)+1 > w && cur >= 0 && cur < len(tabs) {
		b = s.FrameLine(1) + s.tab(tabs[cur], true)
	}
	return b + s.FrameLine(w-lipgloss.Width(b))
}

// TabRow — вкладки подряд через «─», без линии по краям: так в одной
// линии рамки помещаются несколько рядов вкладок (у карты — режим и
// акцент) или подпись панели. Текущая (cur) — тёмным по светлому; cur < 0 —
// текущей нет.
func (s Styles) TabRow(tabs []Tab, cur int) string {
	var b string
	for i := range tabs {
		if i > 0 {
			b += s.FrameLine(1)
		}
		b += s.tab(tabs[i], i == cur)
	}
	return b
}

// TabName — имя вкладки для строк без рамки: текущая — тёмным по
// светлому, остальные — серым. Без полей: пробелы вокруг ставит тот,
// кто строит строку (superfetch).
func (s Styles) TabName(name string, current bool) string {
	if current {
		return lipgloss.NewStyle().Foreground(s.Bg).Background(s.Gray[3]).Render(name)
	}
	return lipgloss.NewStyle().Foreground(s.Gray[1]).Render(name)
}

// tab — одна вкладка: текущая — тёмным по светлому, клавиша — самым
// тусклым серым, имя — серым или цветом состояния.
func (s Styles) tab(t Tab, current bool) string {
	if current {
		return lipgloss.NewStyle().Foreground(s.Bg).Background(s.Gray[3]).Render(" " + t.Key + t.Name + " ")
	}
	n := lipgloss.NewStyle().Foreground(s.Gray[1])
	if t.State != Inactive {
		n = lipgloss.NewStyle().Foreground(s.Color(t.State))
	}
	return lipgloss.NewStyle().Foreground(s.Gray[0]).Render(" "+t.Key) + n.Render(t.Name+" ")
}

// FrameLabelJoint — то же, что FrameLabel, но со стыком «┴» в знаке at
// (снизу кончается вертикальная линия клетки). at не должен попадать
// на подпись.
func (s Styles) FrameLabelJoint(w int, label string, at int) string {
	line := []rune(ansi.Strip(s.FrameLabel(w, label)))
	if at < 0 || at >= len(line) || line[at] != '─' {
		return s.FrameLabel(w, label)
	}
	label = ansi.Truncate(label, w, "…")
	left := (w - lipgloss.Width(label)) / 2
	if at < left {
		return s.FrameLine(at) + s.frame().Render("┴") + s.FrameLine(left-at-1) + label +
			s.FrameLine(w-left-lipgloss.Width(label))
	}
	right := w - left - lipgloss.Width(label)
	off := at - left - lipgloss.Width(label)
	return s.FrameLine(left) + label + s.FrameLine(off) + s.frame().Render("┴") + s.FrameLine(right-off-1)
}

// FrameLabel — нутро нижней линии шириной w с подписью по центру
// (подсказки клавиш или «h help»; пробелы вокруг ставит тот, кто передаёт).
func (s Styles) FrameLabel(w int, label string) string {
	label = ansi.Truncate(label, w, "…")
	left := (w - lipgloss.Width(label)) / 2
	return s.FrameLine(left) + label + s.FrameLine(w-left-lipgloss.Width(label))
}
