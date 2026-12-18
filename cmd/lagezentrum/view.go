package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// WindowTitle — заголовок окна. Без имени файла: заголовки окон видны
// Sway и панелям.
const WindowTitle = "Lagezentrum"

// HelpKey — подпись внизу вместо строки подсказок, которая не влезла
// (theme.HintsKey, но помощь здесь — Ctrl+H: буквы принадлежат тексту).
const HelpKey = "ctrl+h help"

// View — кадр.
func (m model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true                      // полноэкранная: в базе задерживаешься
	v.KeyboardEnhancements = theme.Keyboard // протокол kitty: Ctrl+H — не Backspace, клавиши на любой раскладке
	v.MouseMode = tea.MouseModeAllMotion    // и движение без кнопки: фокус идёт за мышью
	v.WindowTitle = WindowTitle
	return v
}

// render — весь кадр.
func (m model) render() string {
	if m.width <= 0 || m.height <= 0 {
		return ""
	}
	st := m.st
	l := m.layout()
	if l.small {
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center,
			lipgloss.JoinVertical(lipgloss.Center,
				st.Row.Render("window too small"),
				st.Dim.Render(fmt.Sprintf("needs %d×%d", MinW, MinH))))
	}
	return m.frame(st, l) + "\n" + m.hintRow(st)
}

// frame — рамка с содержимым: дерево слева, через границу — редактор.
func (m model) frame(st theme.Styles, l layout) string {
	tree := m.treeRows(st, l)
	edit := m.editorRows(st, l)
	var b strings.Builder
	b.WriteString(joint(st, "┌") + m.topLine(st, l) + joint(st, "┐") + "\n")
	for i := range l.h {
		b.WriteString(joint(st, "│"))
		if l.tree {
			b.WriteString(tree[i] + m.borderBar(st))
		}
		b.WriteString(edit[i] + joint(st, "│") + "\n")
	}
	b.WriteString(joint(st, "└") + m.bottomLine(st, l) + joint(st, "┘"))
	return b.String()
}

// borderBar — граница между деревом и редактором; пока её тянут — ярче.
func (m model) borderBar(st theme.Styles) string {
	if m.drag {
		return ansi.Style{}.ForegroundColor(st.Gray[2]).Styled("│")
	}
	return joint(st, "│")
}

// topLine — нутро верхней линии: над деревом — его подпись (у дерева с
// фокусом — тёмным по светлому, как в map), над редактором — вкладки.
func (m model) topLine(st theme.Styles, l layout) string {
	tabs := m.tabsLine(st, l.editW)
	if !l.tree {
		return tabs
	}
	return title(st, "files", m.focus == focusTree, l.treeW) + joint(st, "┬") + tabs
}

// tabsLine — вкладки открытых файлов в линии шириной w. Пока заглушка:
// одна вкладка-прочерк.
func (m model) tabsLine(st theme.Styles, w int) string {
	return fillLine(st, st.Tabs([]theme.Tab{{Name: "—"}}, 0, w), w)
}

// bottomLine — нутро нижней линии: под деревом — линия, под редактором —
// открытый файл, режим Neovim, строка и столбец курсора; справа — ошибка.
// Пока заглушки — прочерки.
func (m model) bottomLine(st theme.Styles, l layout) string {
	dash := " " + st.Row.Render("—") + " "
	var right []string
	if m.err != "" {
		right = []string{" " + st.Error.Render(theme.GlyphError+" "+m.err) + " "}
	}
	ed := items(st, []string{dash, dash, dash}, right, l.editW)
	if !l.tree {
		return ed
	}
	return st.FrameLine(l.treeW) + joint(st, "┴") + ed
}

// treeRows — дерево: l.h строк по l.treeW знаков. Пока заглушка — прочерк.
func (m model) treeRows(st theme.Styles, l layout) []string {
	if !l.tree {
		return nil
	}
	return fitRows([]string{" " + st.Row.Render("—")}, l.treeW, l.h)
}

// editorRows — редактор: l.h строк по l.editW знаков. Поверх — меню
// Alt+V или подсказки сеткой. Пока файлов нет — серое «no file».
func (m model) editorRows(st theme.Styles, l layout) []string {
	var rows []string
	if m.help {
		rows = append([]string{""}, st.HintGrid(m.hints(), l.editW-2)...)
		for i := range rows {
			rows[i] = " " + rows[i]
		}
		rows = fitRows(rows, l.editW, l.h)
	} else {
		body := lipgloss.Place(l.editW, l.h, lipgloss.Center, lipgloss.Center, st.Header.Render("no file"))
		rows = fitRows(strings.Split(body, "\n"), l.editW, l.h)
	}
	if m.menu {
		rows = overlay(rows, m.menuBox(st), 1, 0, l.editW)
	}
	return rows
}

// hintRow — строка под рамкой: подсказки клавиш или, если не влезли,
// HelpKey.
func (m model) hintRow(st theme.Styles) string {
	bar, fits := theme.HintBar(m.hints(), m.width-4)
	if !fits {
		bar = HelpKey
	}
	return ansi.Truncate("  "+st.Hint.Render(bar), m.width, "…")
}

// title — подпись панели в линии рамки шириной w; у панели с фокусом —
// тёмным по светлому, как текущая вкладка.
func title(st theme.Styles, name string, focused bool, w int) string {
	cur := -1
	if focused {
		cur = 0
	}
	return fillLine(st, st.FrameLine(1)+st.TabRow([]theme.Tab{{Name: name}}, cur), w)
}

// joint — знак рамки цветом рамки: стык ┬ ┴ или вертикальная линия.
func joint(st theme.Styles, r string) string {
	return ansi.Style{}.ForegroundColor(st.Line).Styled(r)
}

// fillLine — s, добитая линией рамки до ширины w (длинная — обрезается).
func fillLine(st theme.Styles, s string, w int) string {
	if lipgloss.Width(s) > w {
		return ansi.Truncate(s, w, "")
	}
	return s + st.FrameLine(w-lipgloss.Width(s))
}

// pad — s, добитая пробелами до ширины w (длинная — обрезается).
func pad(s string, w int) string {
	s = ansi.Truncate(s, w, "")
	return s + strings.Repeat(" ", max(w-lipgloss.Width(s), 0))
}

// fitRows — ровно h строк ширины w.
func fitRows(rows []string, w, h int) []string {
	out := make([]string, h)
	for i := range out {
		if i < len(rows) {
			out[i] = pad(rows[i], w)
		} else {
			out[i] = strings.Repeat(" ", w)
		}
	}
	return out
}

// overlay кладёт box поверх rows ширины w: левый верхний угол — в знаке x
// строки y. Что не влезло — обрезается.
func overlay(rows, box []string, x, y, w int) []string {
	out := append([]string(nil), rows...)
	for i, b := range box {
		r := y + i
		if r < 0 || r >= len(out) {
			continue
		}
		base := out[r]
		bw := min(lipgloss.Width(b), max(w-x, 0))
		out[r] = ansi.Truncate(base, x, "") + ansi.Truncate(b, bw, "") + ansi.TruncateLeft(base, x+bw, "")
	}
	return out
}

// items — линия рамки шириной w: left — слева, right — справа, через «─».
// Не влезают — сначала убираются левые из right, потом последние из left.
func items(st theme.Styles, left, right []string, w int) string {
	join := func(it []string) string {
		var b string
		for i, s := range it {
			if i > 0 {
				b += st.FrameLine(1)
			}
			b += s
		}
		return b
	}
	for {
		l, r := join(left), join(right)
		gap := w - lipgloss.Width(l) - lipgloss.Width(r) - 2
		if gap >= 0 || (len(left) == 0 && len(right) == 0) {
			return fillLine(st, st.FrameLine(1)+l+st.FrameLine(gap)+r+st.FrameLine(1), w)
		}
		if len(right) > 0 {
			right = right[1:]
		} else if len(left) > 1 {
			left = left[:len(left)-1]
		} else {
			return fillLine(st, st.FrameLine(1)+l, w)
		}
	}
}
