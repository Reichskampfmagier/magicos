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
	v.ReportFocus = true // уход фокуса из окна — автосохранение (BlurMsg)
	v.Cursor = m.cursor()
	return v
}

// cursor — курсор терминала там, где курсор Neovim, и его вида: блок в
// normal, черта в insert. Не мигает: мигание в MagicOS — перерисовка, а
// не атрибут терминала. Фокус не в редакторе, поверх меню или подсказки,
// Neovim занят — курсора нет.
func (m model) cursor() *tea.Cursor {
	l := m.layout()
	s := m.scr
	if l.small || m.focus != focusEditor || m.menu || m.format.open || m.help || s == nil || s.busy || (m.file == "" && !s.cmdLineOn()) {
		return nil
	}
	var c *tea.Cursor
	if cl, ok := s.cmdActive(); ok { // в командной строке — в нижней линии
		_, x := s.cmdLine(m.st, cl, l.editW)
		c = tea.NewCursor(l.editX+x, l.h+1)
	} else {
		if s.row < 0 || s.row >= l.h || s.col < 0 || s.col >= l.textW {
			return nil
		}
		row, col := m.headCell(l, s.row, s.col)
		c = tea.NewCursor(l.textX+min(col, l.textW-1), 1+row)
	}
	c.Blink = false
	switch s.cursorShape() {
	case "vertical":
		c.Shape = tea.CursorBar
	case "horizontal":
		c.Shape = tea.CursorUnderline
	}
	return c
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
	if !m.open {
		switch {
		case m.locked:
			return m.lockedView(st) // нет доступа к архиву (closed.go)
		case m.setup.shown:
			return m.setupView(st) // экран первого входа (setup.go)
		}
		return "" // база ещё не проверена: экран пуст, ничего не мелькает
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
	tabs, _ := m.tabsLine(st, l.editW) // tabs.go
	if !l.tree {
		return tabs
	}
	return m.treeTitle(st, l.treeW) + joint(st, "┬") + tabs
}

// bottomLine — нутро нижней линии: под деревом — линия, под редактором —
// открытый файл, режим Neovim, строка и столбец курсора; справа —
// короткое сообщение Neovim или ошибка. Неизвестное — прочерк. Открыта
// командная строка — она на всю ширину под редактором (cmdview.go).
func (m model) bottomLine(st theme.Styles, l layout) string {
	var tree string
	if l.tree {
		tree = items(st, nil, m.treeCounts(st), l.treeW) + joint(st, "┴")
	}
	if m.scr != nil {
		if c, ok := m.scr.cmdActive(); ok {
			line, _ := m.scr.cmdLine(st, c, l.editW)
			return tree + line
		}
	}
	left, right := m.statusItems(st)
	return tree + items(st, left, right, l.editW)
}

// statusItems — подписи нижней линии: слева — файл, режим, позиция;
// справа — сообщение (если влезает в строку) или ошибка.
func (m model) statusItems(st theme.Styles) (left, right []string) {
	item := func(s string) string { return " " + st.Row.Render(s) + " " }
	file, mode, pos := "—", "—", "—"
	if m.scr != nil {
		if m.file != "" {
			file = m.file
		}
		mode = m.modeLabel()
		if m.pos[0] > 0 {
			pos = posText(m.pos[0], m.pos[1])
		}
	}
	// Короткий режим добирается линией после подписи, а не пробелами в ней:
	// отступы у всех подписей одинаковые, а позиция не прыгает.
	fill := ""
	if mode != "—" {
		fill = st.FrameLine(max(ModeW-ansi.StringWidth(mode), 0))
	}
	left = []string{item(file), item(mode) + fill, item(pos)}
	if msg, ok := m.msgInLine(st, left); ok {
		return left, []string{msg}
	}
	if m.err != "" {
		right = []string{" " + st.Error.Render(theme.GlyphError+" "+m.err) + " "}
	}
	if m.inConflict() {
		right = append(right, " "+st.Chip(theme.Paused, "changed on disk")+" ")
	}
	return left, right
}

// msgInLine — сообщение Neovim для нижней линии, если оно одно, в одну
// строку и влезает справа от подписей left; иначе оно — окошком.
func (m model) msgInLine(st theme.Styles, left []string) (string, bool) {
	if m.scr == nil {
		return "", false
	}
	msg, ok := m.scr.msgItem(st)
	if !ok {
		return "", false
	}
	used := 1 + len(left) - 1 // линия слева и «─» между подписями
	for _, s := range left {
		used += lipgloss.Width(s)
	}
	return msg, used+1+lipgloss.Width(msg)+1 <= m.layout().editW
}

// ModeW — ширина слова режима: соседние подписи не прыгают.
const ModeW = len("command")

// modeWord — режим Neovim (mode_change) коротким словом.
// word — режим Neovim словом (modeWord), select — по слову Neovim
// (nvimSelectMsg).
func (s *screen) word() string {
	if w := modeWord(s.mode); w != "visual" || !s.selecting {
		return w
	}
	return "select"
}

func modeWord(mode string) string {
	switch {
	case mode == "":
		return "—"
	case strings.Contains(mode, "select"):
		return "select"
	case strings.HasPrefix(mode, "insert"):
		return "insert"
	case strings.HasPrefix(mode, "replace"):
		return "replace"
	case strings.HasPrefix(mode, "visual"):
		return "visual"
	case strings.HasPrefix(mode, "cmdline"):
		return "command"
	case mode == "terminal":
		return "terminal"
	}
	return "normal" // normal, operator и служебные (more, showmatch…)
}

// posText — строка и столбец курсора. Без пробелов для ровной ширины:
// позиция — последняя подпись слева, после неё только линия, двигать
// нечего.
func posText(line, col int) string { return fmt.Sprintf("%d:%d", line, col) }

// editorRows — редактор: l.h строк по l.editW знаков — экран Neovim
// колонкой посередине (layout.go).
// Поверх — меню Alt+V или подсказки сеткой. Файла нет — серое «no file».
func (m model) editorRows(st theme.Styles, l layout) []string {
	var rows []string
	if m.help {
		rows = append([]string{""}, st.HintGrid(m.hints(), l.editW-2)...)
		for i := range rows {
			rows[i] = " " + rows[i]
		}
		rows = fitRows(rows, l.editW, l.h)
	} else if m.scr != nil && m.file != "" {
		rows = m.scr.rows(l.textW, l.h)
		m.drawHeads(l, rows) // крупные заголовки (heads.go)
		left := strings.Repeat(" ", l.textX-l.editX)
		right := strings.Repeat(" ", l.editX+l.editW-l.textX-l.textW)
		for i := range rows {
			rows[i] = left + rows[i] + right
		}
	} else {
		body := lipgloss.Place(l.editW, l.h, lipgloss.Center, lipgloss.Center, st.Header.Render("no file"))
		rows = fitRows(strings.Split(body, "\n"), l.editW, l.h)
	}
	if !m.help {
		left, _ := m.statusItems(st)
		_, inLine := m.msgInLine(st, left)
		rows = m.cmdOverlays(st, l, rows, inLine)
	}
	if m.inConflict() && !m.help {
		rows = overlay(rows, m.conflictBox(st), 1, 0, l.editW) // conflict.go
	}
	if m.format.open && !m.help {
		rows = m.formatOverlay(st, l, rows) // format.go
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
