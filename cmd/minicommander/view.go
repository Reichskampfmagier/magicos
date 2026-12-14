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
		{Key: "ctrl+f", Do: "find"},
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
	case m.filterInput:
		h = []theme.KeyHint{{Key: "↓", Do: "files"}, {Key: "esc", Do: "clear"}}
	case m.menu != menuNone:
		h = m.menuHints()
	}
	// Справа внизу — счётчик выделения («N sel») и метка буфера
	// («N copied»/«N cut»): только когда есть что показать, нейтральным
	// серым (оранжевый — только сортировка и фоновые операции). Забирают у
	// подсказок столько места, сколько нужно.
	var tailParts []string
	if n := len(m.sel); n > 0 {
		tailParts = append(tailParts, st.Row.Render(fmt.Sprintf("%d sel", n)))
	}
	if m.bufCount > 0 {
		mark := fmt.Sprintf("%d copied", m.bufCount)
		if m.bufCut {
			mark = fmt.Sprintf("%d cut", m.bufCount)
		}
		tailParts = append(tailParts, st.Row.Render(mark))
	}
	tail, tailW := "", 0
	if len(tailParts) > 0 {
		joined := strings.Join(tailParts, " · ")
		tail = " " + joined
		tailW = ansi.StringWidth(joined) + 1
	}
	trailing := 0
	if tailW > 0 {
		trailing = 1 // линия замыкается чертой у правого края, как начинается
	}
	bar, fits := theme.HintBar(h, max(w-3-tailW-trailing, 0))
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
	// Подсказки — строка слева, как в mnt; после них та же линия «─»,
	// что наверху: строка начинается и кончается чертой у краёв, вокруг
	// текста и хвоста — по одному пробелу.
	hintText := st.FrameLine(1) + " " + st.Hint.Render(bar)
	sep := ""
	if trailing == 1 {
		sep = tail + " " + st.FrameLine(1)
	}
	b.WriteString(hintText + " " + st.FrameLine(max(w-ansi.StringWidth(hintText)-2-tailW-trailing, 0)) + sep + "\n")
	b.WriteString(theme.Gap()) // окно чуть выше низа терминала
	v := tea.NewView(b.String())
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}

// topLine — верхняя линия: путь (~ вместо дома, длинный путь обрезается
// слева) и позиция справа; между ними — линия «─». Слева черта «─» и
// пробел, справа от текста — тоже пробел: отступы симметричны (как у
// superfetch: «─ путь ─»). Пока поиск не снят, вместо пути — поле
// поиска: «find» и текст; с кареткой, пока фокус в поле, без неё — когда
// фокус в списке. Имя при переименовании рисуется в строке файла.
func (m model) topLine(st theme.Styles, w int) string {
	pos := fmt.Sprintf("%d/%d", m.cursor+1, len(m.view))
	var left string
	switch {
	case m.filterInput:
		caret := lipgloss.NewStyle().Foreground(st.Blink(m.now, m.picked)).Render(theme.GlyphCaret)
		left = st.Dim.Render("find") + " " + string(m.filterText[:m.filterPos]) + caret + string(m.filterText[m.filterPos:])
	case m.filter != "":
		left = st.Dim.Render("find") + " " + string(m.filterText)
	default:
		left = displayPath(m.dir)
	}
	maxPath := max(w-7-ansi.StringWidth(pos), 1) // две крайние черты, пробелы, путь и средняя «─»
	if n := ansi.StringWidth(left) - maxPath + 1; n > 0 {
		left = ansi.TruncateLeft(left, n, "…")
	}
	gap := max(w-6-ansi.StringWidth(left)-ansi.StringWidth(pos), 0)
	return st.FrameLine(1) + " " + left + " " + st.FrameLine(gap) + " " + pos + " " + st.FrameLine(1)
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
	cw := m.colWidths()
	rows := make([]string, 0, hi-lo+2)
	for i := lo; i < hi; i++ {
		rows = append(rows, m.rowLine(st, w, i, cw))
	}
	if lo > 0 {
		rows = append([]string{moreLine(st, "↑", lo)}, rows...)
	}
	if hi < len(m.view) {
		rows = append(rows, moreLine(st, "↓", len(m.view)-hi))
	}
	switch {
	case m.err != "":
		rows = append(rows, indent+st.Error.Render(m.err))
	case len(m.view) == 0:
		rows = append(rows, indent+st.Dim.Render("empty"))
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

// rowLine — строка списка. Признаки разнесены по разным средствам:
//   - тип — «/» в конце имени папки, жирный (List.Dir); само имя папки
//     цветом текста терминала, как путь в верхней линии; имя файла — на
//     ступень тусклее (List.File);
//   - выделение — глиф GlyphSelect в колонке глифа и подложка на всю
//     ширину строки (List.Selected); стиль имени не меняется;
//   - курсор — инверсия на всю ширину рамки (List.Cursor); у выделенной
//     строки глиф виден внутри инверсии.
//
// Слева у каждой строки колонка глифа в один знак (indent), у
// невыделенных — пробел. Имена не сдвигаются ни от курсора, ни от
// выделения. При переименовании строка
// показывает только поле имени.
// Колонки (V): имя слева, размер и дата справа, выровнены по ширине
// всей view (colWidths).
func (m model) rowLine(st theme.Styles, w int, i int, cw colWidths) string {
	e := m.view[i]
	cursor := i == m.cursor
	if m.renameInput && cursor {
		// Переименование: в строке только имя — поле ввода с кареткой
		// на месте ввода (←/→ двигают её).
		caret := lipgloss.NewStyle().Foreground(st.Blink(m.now, m.picked)).Render(theme.GlyphCaret)
		field := string(m.renameText[:m.renamePos]) + caret + string(m.renameText[m.renamePos:])
		in := indent
		if n := ansi.StringWidth(field) - (w - len(in)); n > 0 {
			field = ansi.TruncateLeft(field, w-len(in), "…")
		}
		return in + field
	}
	in := indent
	var name, cols string
	if m.cols.size || m.cols.created || m.cols.modified {
		name, cols = m.columnLine(e, w, cw)
	} else {
		name = fitName(e, w-len(in))
	}
	selected := m.sel[e.name]
	glyph := in // колонка глифа
	if selected {
		glyph = theme.GlyphSelect
	}
	if cursor {
		s := st.List.Cursor
		chip := ""
		if m.confirm != "" {
			chip = " " + st.Chip(theme.Alert, m.confirm) // «delete?» — красный
		}
		room := max(w-ansi.StringWidth(chip), 1)
		text := ansi.Truncate(glyph+name+cols, room, "…")
		text += strings.Repeat(" ", max(room-ansi.StringWidth(text), 0))
		if !e.dir {
			return s.Render(text) + chip
		}
		pre, post := splitSlash(text, ansi.StringWidth(glyph+name))
		return renderName(s, s.Inherit(st.List.Dir), pre, post) + chip
	}
	colStyle := st.Row
	pad := strings.Repeat(" ", max(w-len(in)-ansi.StringWidth(name+cols), 0))
	file := st.List.File
	dir := lipgloss.NewStyle() // имя папки — цвет текста терминала
	if selected {
		bg := st.ListSelBg
		glyph = st.List.SelectMark.Background(bg).Render(theme.GlyphSelect)
		file = file.Background(bg)
		dir = dir.Background(bg)
		colStyle = colStyle.Background(bg)
		cols += pad
	}
	if cols != "" {
		cols = colStyle.Render(cols)
	}
	if !e.dir {
		return glyph + file.Render(name) + cols
	}
	pre, post := splitSlash(name, ansi.StringWidth(name))
	return glyph + renderName(dir, dir.Inherit(st.List.Dir), pre, post) + cols
}

// splitSlash — текст строки папки до и после её «/»: «/» — последний
// знак имени, которое кончается на ширине end (дальше — пробелы и
// колонки). post начинается с «/».
func splitSlash(text string, end int) (pre, post string) {
	head := ansi.Truncate(text, end, "")
	i := strings.LastIndex(head, "/")
	if i < 0 {
		return text, ""
	}
	return text[:i], text[i:]
}

// renderName — строка папки: всё обычным стилем base, только «/» в конце
// имени — стилем dir (List.Dir: жирно).
func renderName(base, dir lipgloss.Style, pre, post string) string {
	if post == "" {
		return base.Render(pre)
	}
	out := dir.Render("/")
	if pre != "" {
		out = base.Render(pre) + out
	}
	if rest := post[1:]; rest != "" {
		out += base.Render(rest)
	}
	return out
}

// Отступ слева у строк списка — колонка глифа в один знак: у выделенной
// строки в ней GlyphSelect, у остальных пробел. Указатели «↑ N more»,
// «empty» и ошибка стоят с тем же отступом.
const indent = " "

// fitName — имя строки шириной не больше n: у папки «/» в конце, он не
// обрезается.
func fitName(e entry, n int) string {
	if !e.dir {
		return ansi.Truncate(e.name, max(n, 1), "…")
	}
	return ansi.Truncate(e.name, max(n-1, 1), "…") + "/"
}

// colWidths — ширины включённых колонок: максимумы по всей view, чтобы
// колонки стояли столбиком.
type colWidths struct{ size, date int }

// colWidths — максимумы ширин включённых колонок по строкам view.
func (m model) colWidths() colWidths {
	var cw colWidths
	for _, e := range m.view {
		if m.cols.size && !e.dir && e.size >= 0 {
			if n := ansi.StringWidth(fmt.Sprintf("%d", e.size)); n > cw.size {
				cw.size = n
			}
		}
		if m.cols.created || m.cols.modified {
			if n := ansi.StringWidth(fmtDate(e.mtime, timeNow())); n > cw.date {
				cw.date = n
			}
		}
	}
	return cw
}

// columnLine — строка с колонками: имя слева (дополнено пробелами до
// своей ширины) и колонки размера и даты справа, выровненные по правому
// краю окна (ширины — colWidths, выключенные — пусто). Имя папки
// обрезается так же, как у файлов, «/» остаётся. Имя и колонки — отдельно:
// rowLine красит их по-разному.
func (m model) columnLine(e entry, w int, cw colWidths) (name, cols string) {
	size := "—"
	if !e.dir && e.size >= 0 {
		size = fmt.Sprintf("%d", e.size)
	}
	date := ""
	if m.cols.created || m.cols.modified {
		date = fmtDate(e.mtime, timeNow())
	}
	colsW := 0
	if m.cols.size {
		colsW += cw.size
	}
	if m.cols.created || m.cols.modified {
		colsW += 2 + cw.date // разделитель между колонками
	}
	nameW := max(w-len(indent)-colsW, 1)
	name = fitName(e, nameW)
	name += strings.Repeat(" ", max(nameW-ansi.StringWidth(name), 0))
	var b strings.Builder
	if m.cols.size {
		b.WriteString("  " + strings.Repeat(" ", cw.size-ansi.StringWidth(size)) + size)
	}
	if m.cols.created || m.cols.modified {
		b.WriteString("  " + strings.Repeat(" ", cw.date-ansi.StringWidth(date)) + date)
	}
	return name, b.String()
}

// moreLine — указатель скрытых строк: «↑ 3 more» (как в clock).
func moreLine(st theme.Styles, arrow string, n int) string {
	return indent + st.Dim.Render(fmt.Sprintf("%s %d more", arrow, n))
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
