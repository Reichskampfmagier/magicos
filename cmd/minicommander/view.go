package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// timeNow — текущее время (для относительных дат); в тестах подменяется.
var timeNow = time.Now

// hints — подсказки клавиш (этап 2). «h help» здесь нет: theme.HintBar
// сам подставит его, когда строка не влезет. Подсказки меню (s/v) — в
// menuHints, когда меню открыто.
func hints() []theme.KeyHint {
	return []theme.KeyHint{
		{Key: "↑↓", Do: "move"},
		{Key: "←", Do: "up"},
		{Key: "→", Do: "open"},
		{Key: "enter", Do: "cd"},
		{Key: "esc", Do: "quit"},
		{Key: "s", Do: "sort"},
		{Key: "v", Do: "columns"},
		{Key: "ctrl+f", Do: "filter"},
		{Key: "space", Do: "select"},
		{Key: "x", Do: "trash"},
		{Key: "r", Do: "rename"},
		{Key: "f", Do: "open"},
		{Key: "ctrl+c", Do: "copy"},
		{Key: "ctrl+x", Do: "cut"},
		{Key: "ctrl+v", Do: "paste"},
		{Key: "ctrl+z", Do: "undo"},
	}
}

// menuHints — подсказки при открытом меню S/V.
func (m model) menuHints() []theme.KeyHint {
	var keys, names []string
	switch m.menu {
	case menuSort:
		keys, names = []string{"n", "s", "c"}, []string{"name", "size", "mtime"}
	case menuColumns:
		keys, names = []string{"s", "c", "m"}, []string{"size", "created", "modified"}
	case menuCollide:
		keys, names = []string{"r", "s", "k"}, []string{"replace", "skip", "keep both"}
	case menuCopyText:
		keys, names = []string{"n", "p"}, []string{"name", "path"}
	}
	h := []theme.KeyHint{
		{Key: "esc", Do: "close"},
		{Key: "enter", Do: "close"},
	}
	for i := range keys {
		h = append(h, theme.KeyHint{Key: keys[i], Do: names[i]})
	}
	return h
}

// Вид — строки под командой, без боковых линий: сверху путь и позиция,
// снизу подсказки внутри линии (как у superfetch в строчной форме).
func (m model) View() tea.View {
	if m.quit {
		v := tea.NewView("") // пустой кадр — меню стирается
		v.KeyboardEnhancements = theme.Keyboard
		return v
	}
	st := m.st
	w := m.width
	if w <= 0 {
		w = 80
	}

	h := hints()
	switch {
	case m.confirm != "":
		h = []theme.KeyHint{{Key: "enter", Do: "confirm"}, {Key: "esc", Do: "cancel"}}
	case m.menu != menuNone:
		h = m.menuHints()
	}
	// Справа внизу — счётчик выделения («N sel») и метка буфера
	// («N copied»/«N cut»): только когда есть что показать. Забирают у
	// подсказок столько места, сколько нужно.
	var tailParts []string
	if n := len(m.sel); n > 0 {
		tailParts = append(tailParts, st.SortKey.Render(fmt.Sprintf("%d sel", n)))
	}
	if m.bufCount > 0 {
		mark := fmt.Sprintf("%d copied", m.bufCount)
		if m.bufCut {
			mark = fmt.Sprintf("%d cut", m.bufCount)
		}
		tailParts = append(tailParts, st.SortKey.Render(mark))
	}
	tail, tailW := "", 0
	if len(tailParts) > 0 {
		joined := strings.Join(tailParts, " · ")
		tail = " " + joined
		tailW = ansi.StringWidth(joined) + 1
	}
	bar, fits := theme.HintBar(h, max(w-4-tailW, 0))
	body := m.body(st, w)
	if m.help && !fits {
		body = nil
		for _, g := range st.HintGrid(h, w-2) {
			body = append(body, "  "+g)
		}
	}

	var b strings.Builder
	b.WriteString(m.topLine(st, w))
	b.WriteString("\n")
	for _, r := range body {
		b.WriteString(r + "\n")
	}
	// Прогресс-строка — пока идёт фоновая операция: глиф процесса
	// (оранжевый ◌) и текст (проценты, если всего известно; иначе байты).
	if m.prog.active {
		txt := lipgloss.NewStyle().Foreground(st.Color(theme.Progress)).Render(ansi.Truncate(m.prog.text(), max(w-6, 1), "…"))
		b.WriteString("  " + st.Glyph(theme.Progress) + " " + txt + "\n")
	}
	// Подсказки — строка слева с отступом, как в mnt; после них та же
	// линия «─», что наверху; отступ по два пробела с обеих сторон —
	// надписи не касаются краёв терминала.
	hintText := "  " + st.Hint.Render(bar)
	b.WriteString(hintText + " " + st.FrameLine(max(w-ansi.StringWidth(hintText)-3-tailW, 0)) + tail + "  " + "\n")
	b.WriteString(theme.Gap()) // окно чуть выше низа терминала
	v := tea.NewView(b.String())
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}

// topLine — верхняя линия: путь (~ вместо дома, длинный путь обрезается
// слева) и позиция справа; между ними — линия «─». Отступ по два пробела
// с обеих сторон: надписи не касаются краёв терминала (как в других
// утилитах). Пока фильтр вводится, вместо пути — сам фильтр (с кареткой);
// то же для нового имени при переименовании.
func (m model) topLine(st theme.Styles, w int) string {
	pos := fmt.Sprintf("%d/%d", m.cursor+1, len(m.entries))
	var left string
	switch {
	case m.filterInput:
		left = string(m.filterText) + theme.GlyphCaret
	case m.renameInput:
		left = string(m.renameText) + theme.GlyphCaret
	default:
		left = displayPath(m.dir)
	}
	maxPath := max(w-4-ansi.StringWidth(pos)-3, 1) // отступы, путь, две прослойки и хотя бы одна «─»
	if n := ansi.StringWidth(left) - maxPath + 1; n > 0 {
		left = ansi.TruncateLeft(left, n, "…")
	}
	gap := max(w-4-ansi.StringWidth(left)-ansi.StringWidth(pos)-2, 0)
	return "  " + left + " " + st.FrameLine(gap) + " " + pos + "  "
}

// body — строки содержимого. При открытом меню S/V — варианты меню вместо
// списка. Иначе: список; когда он длиннее окна, сверху и снизу указатели
// «↑ N more» / «↓ N more» (как в clock); пустая папка — «empty»; не
// читается — «no access».
func (m model) body(st theme.Styles, w int) []string {
	if m.menu != menuNone {
		return m.menuBody(st, w)
	}
	lo, hi := m.window()
	rows := make([]string, 0, hi-lo+2)
	for i := lo; i < hi; i++ {
		rows = append(rows, m.rowLine(st, w, i))
	}
	if lo > 0 {
		rows = append([]string{moreLine(st, "↑", lo)}, rows...)
	}
	if hi < len(m.entries) {
		rows = append(rows, moreLine(st, "↓", len(m.entries)-hi))
	}
	switch {
	case m.err != "":
		rows = append(rows, "  "+st.Error.Render(m.err))
	case len(m.entries) == 0:
		rows = append(rows, "  "+st.Dim.Render("empty"))
	}
	return rows
}

// menuBody — варианты открытого меню S/V (вместо списка): буква, глиф
// (● вкл / ○ нет), имя; выбранная строка — с фоном.
func (m model) menuBody(st theme.Styles, w int) []string {
	items := m.menuItems()
	rows := make([]string, 0, len(items))
	for i, it := range items {
		rows = append(rows, m.menuRow(st, w, it, i == m.menuSel))
	}
	return rows
}

// menuOption — вариант меню: буква, имя, состояние (вкл/выкл).
type menuOption struct {
	key, name string
	on        bool
}

// menuItems — варианты открытого меню.
func (m model) menuItems() []menuOption {
	switch m.menu {
	case menuSort:
		return []menuOption{
			{key: "n", name: "name", on: m.sortKey == "name"},
			{key: "s", name: "size", on: m.sortKey == "size"},
			{key: "c", name: "mtime", on: m.sortKey == "mtime"},
		}
	case menuColumns:
		return []menuOption{
			{key: "s", name: "size", on: m.cols.size},
			{key: "c", name: "created", on: m.cols.created},
			{key: "m", name: "modified", on: m.cols.modified},
		}
	case menuCollide:
		return []menuOption{
			{key: "r", name: "replace"},
			{key: "s", name: "skip"},
			{key: "k", name: "keep both"},
		}
	case menuCopyText:
		return []menuOption{
			{key: "n", name: "name"},
			{key: "p", name: "path"},
		}
	}
	return nil
}

// menuRow — строка варианта меню.
func (m model) menuRow(st theme.Styles, w int, it menuOption, sel bool) string {
	glyph := theme.GlyphInactive
	if it.on {
		glyph = theme.GlyphActive
	}
	text := it.key + " " + glyph + " " + it.name
	if sel {
		hl := st.Highlight(theme.Inactive)
		pad := max(w-2-ansi.StringWidth(text), 0)
		return "  " + hl.Render(text+strings.Repeat(" ", pad))
	}
	return "  " + st.Row.Render(text)
}

// rowLine — строка списка: имя; папки — синим; выделенные — ▌ и оранжевый
// фон; строка под курсором — с фоном (как в mnt), фон до правого края.
// Колонки (V): имя, размер, дата — выровнены по máxima ширине.
func (m model) rowLine(st theme.Styles, w int, i int) string {
	e := m.entries[i]
	name := e.name
	if m.cols.size || m.cols.created || m.cols.modified {
		name = m.columnLine(st, e)
	} else {
		name = ansi.Truncate(name, w-2, "…")
	}
	sel := m.sel[e.name]
	cursor := i == m.cursor
	text := name
	if sel {
		text = "▌" + name // глиф дублирует выделение без цвета
	}
	switch {
	case sel:
		return m.padRow(st.SelBg, text, w) // выделенная: ▌ + оранжевый фон
	case cursor:
		hl := st.Highlight(theme.Inactive)
		if e.dir {
			hl = hl.Foreground(st.Notice)
		}
		l := m.padRow(hl, name, w)
		if m.confirm != "" {
			l += " " + st.Chip(theme.Alert, m.confirm) // «delete?» — красный
		}
		return l
	case e.dir:
		return "  " + st.Row.Foreground(st.Notice).Render(name)
	}
	return "  " + st.Row.Render(name)
}

// columnLine — строка с колонками: имя, размер, дата (выключенные — пусто).
// Имя папки обрезается так же, как у файлов; цвет (синий) применит rowLine.
func (m model) columnLine(st theme.Styles, e entry) string {
	name := ansi.Truncate(e.name, 24, "…")
	size := "—"
	if !e.dir && e.size >= 0 {
		size = fmt.Sprintf("%d", e.size)
	}
	date := ""
	if m.cols.created || m.cols.modified {
		date = fmtDate(e.mtime, timeNow())
	}
	parts := []string{name}
	if m.cols.size {
		parts = append(parts, size)
	}
	if m.cols.created || m.cols.modified {
		parts = append(parts, date)
	}
	return strings.Join(parts, "  ")
}

// padRow — строка с фоном до правого края окна.
func (m model) padRow(style lipgloss.Style, text string, w int) string {
	pad := max(w-2-ansi.StringWidth(text), 0)
	return "  " + style.Render(text+strings.Repeat(" ", pad))
}

// moreLine — указатель скрытых строк: «↑ 3 more» (как в clock).
func moreLine(st theme.Styles, arrow string, n int) string {
	return "  " + st.Dim.Render(fmt.Sprintf("%s %d more", arrow, n))
}

// displayPath — путь для верхней строки: дом показывается как ~/,
// вложенная папка — ~/имя.
func displayPath(dir string) string {
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		if dir == home {
			return "~/"
		}
		if rest, ok := strings.CutPrefix(dir, home+string(filepath.Separator)); ok {
			return "~" + string(filepath.Separator) + rest
		}
	}
	return dir
}
