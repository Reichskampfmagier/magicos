package main

import (
	"fmt"
	"image/color"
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
		{Key: "ctrl+↑↓", Do: "5 rows"},
		{Key: "shift+↑↓", Do: "top/end"},
		{Key: "←", Do: "up"},
		{Key: "→", Do: "open"},
		{Key: "enter", Do: "cd"},
		{Key: "esc", Do: "quit"},
		{Key: "s", Do: "sort"},
		{Key: "v", Do: "columns"},
		{Key: "ctrl+f", Do: "find"},
		{Key: "space", Do: "select"},
		{Key: "ctrl+space", Do: "add"},
		{Key: "shift+space", Do: "range"},
		{Key: "x", Do: "trash"},
		{Key: "n", Do: "rename"},
		{Key: "f", Do: "open"},
		{Key: "ctrl+c", Do: "copy"},
		{Key: "ctrl+x", Do: "cut"},
		{Key: "ctrl+v", Do: "paste"},
		{Key: "alt+c", Do: "copy name"},
		{Key: "ctrl+z", Do: "undo"},
	}
}

// menuHints — подсказки при открытом меню S/V.
func (m model) menuHints() []theme.KeyHint {
	var keys, names []string
	switch m.menu {
	case menuSort:
		keys, names = []string{"n", "s", "c", "m"}, []string{"name", "size", "created", "modified"}
	case menuColumns:
		keys, names = []string{"s", "c", "m"}, []string{"size", "created", "modified"}
	case menuCollide:
		keys, names = []string{"r", "s", "k"}, []string{"replace", "skip", "keep both"}
	case menuCopyText:
		keys, names = []string{"n", "p"}, []string{"name", "path"}
	}
	esc := "close"
	if m.menu == menuCollide {
		esc = "cancel" // совпавшие не вставляются
	}
	h := []theme.KeyHint{{Key: "esc", Do: esc}, {Key: "space", Do: "pick"}} // Enter — то же, что пробел
	for i := range keys {
		h = append(h, theme.KeyHint{Key: keys[i], Do: names[i]})
	}
	return h
}

// blockW — ширина окна, если терминал шире: строки не тянутся до края
// (как у volume).
const blockW = 92

// Вид — строки под командой, без боковых линий: сверху путь и позиция,
// снизу подсказки внутри линии (как у superfetch в строчной форме).
func (m model) View() tea.View {
	if m.quit {
		v := tea.NewView("") // пустой кадр — меню стирается
		v.KeyboardEnhancements = theme.Keyboard
		return v
	}
	st := m.st
	w := blockW
	if m.width > 0 {
		w = min(m.width, blockW) // в узком терминале — уже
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
	frame := b.String()
	m.frame.Drawn(theme.FrameLines(frame)) // кадр мог поднять окно — для мыши
	v := tea.NewView(frame)
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	v.MouseMode = tea.MouseModeCellMotion   // колесо и клики
	return v
}

// topLine — верхняя линия: путь (~ вместо дома, длинный путь обрезается
// слева), справа — индикатор сортировки и позиция; между ними — линия «─». Слева черта «─» и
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
		left = st.Dim.Render("find") + " " + safeRunes(m.filterText[:m.filterPos]) + caret + safeRunes(m.filterText[m.filterPos:])
	case m.filter != "":
		left = st.Dim.Render("find") + " " + safeRunes(m.filterText)
	default:
		left = safe(displayPath(m.dir))
	}
	// Справа — индикатор сортировки и, через черту, позиция. В очень узком
	// терминале индикатор уступает место пути: позиция важнее.
	right := m.sortIndicator(st) + " " + st.FrameLine(1) + " " + pos
	if w-7-ansi.StringWidth(right) < 6 {
		right = pos
	}
	rw := ansi.StringWidth(right)
	maxPath := max(w-7-rw, 1) // две крайние черты, пробелы, путь и средняя «─»
	if n := ansi.StringWidth(left) - maxPath + 1; n > 0 {
		left = ansi.TruncateLeft(left, n, "…")
	}
	gap := max(w-6-ansi.StringWidth(left)-rw, 0)
	return st.FrameLine(1) + " " + left + " " + st.FrameLine(gap) + " " + right + " " + st.FrameLine(1)
}

// sortIndicator — индикатор сортировки в верхней линии: ключ и стрелка
// направления (sortArrow: в kitty — картинкой). Ключ имени — «A-z», размера и
// дат — как в меню S (size, created, modified). Оранжевый — роль SortKey.
func (m model) sortIndicator(st theme.Styles) string {
	key := map[string]string{"name": "A-z", "btime": "created", "mtime": "modified"}[m.sortKey]
	if key == "" {
		key = m.sortKey
	}
	return st.SortKey.Render(key+" ") + m.sortArrow(st)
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
	case m.gone:
		rows = append(rows, indent+st.Error.Render("folder gone"))
	case m.noAccess:
		rows = append(rows, indent+st.Error.Render("no access"))
	case len(m.view) == 0:
		rows = append(rows, indent+st.Dim.Render("empty"))
	}
	if m.err != "" { // причина — целиком в ширину окна, конец не уходит за край
		rows = append(rows, indent+st.Error.Render(ansi.Truncate(safe(m.err), max(w-len(indent), 1), "…")))
	}
	return rows
}

// menuBody — варианты открытого меню (вместо списка): буква и имя;
// выбранная строка — с фоном. Над вариантами меню совпадения — что
// совпало («x.txt exists» или «3 exist»).
func (m model) menuBody(st theme.Styles, w int) []string {
	items := m.menuItems()
	rows := make([]string, 0, len(items)+1)
	if m.menu == menuCollide {
		head := fmt.Sprintf("%d exist", len(m.pendingCollide))
		if len(m.pendingCollide) == 1 {
			head = safe(filepath.Base(m.pendingCollide[0])) + " exists"
		}
		rows = append(rows, "  "+st.Header.Render(ansi.Truncate(head, max(w-2, 1), "…")))
	}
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
			{key: "c", name: "created", on: m.sortKey == "btime"},
			{key: "m", name: "modified", on: m.sortKey == "mtime"},
		}
	case menuColumns:
		shown := m.shownCols() // колонка сортировки видна всегда — и в меню включена
		return []menuOption{
			{key: "s", name: "size", on: shown.size},
			{key: "c", name: "created", on: shown.created},
			{key: "m", name: "modified", on: shown.modified},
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

// menuRow — строка варианта меню: буква и имя. Глиф (● вкл / ○ нет) —
// только в меню колонок V: там варианты включаются и выключаются; в
// остальных меню вариант — действие, состояния у него нет.
func (m model) menuRow(st theme.Styles, w int, it menuOption, sel bool) string {
	text := it.key + " " + it.name
	if m.menu == menuColumns {
		glyph := theme.GlyphInactive
		if it.on {
			glyph = theme.GlyphActive
		}
		text = it.key + " " + glyph + " " + it.name
	}
	if sel {
		hl := st.Highlight(theme.Inactive)
		pad := max(w-2-ansi.StringWidth(text), 0)
		return "  " + hl.Render(text+strings.Repeat(" ", pad))
	}
	return "  " + st.Row.Render(text)
}

// rowLine — строка списка. Признаки разнесены по разным средствам:
//   - тип — «/» в конце имени папки, жирный (List.Dir); само имя папки
//     синее (List.DirName); имя файла — самый яркий серый (List.File);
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
	// Пока вводится поиск, курсор — в поле: строку списка не отмечаем,
	// иначе кажется, что курсор в двух местах. ↓ возвращает его в список.
	cursor := i == m.cursor && !m.filterInput
	if m.renameInput && cursor {
		// Переименование: в строке только имя — поле ввода с кареткой
		// на месте ввода (←/→ двигают её).
		caret := lipgloss.NewStyle().Foreground(st.Blink(m.now, m.picked)).Render(theme.GlyphCaret)
		before, after := fitField(safeRunes(m.renameText[:m.renamePos]), safeRunes(m.renameText[m.renamePos:]), w-len(indent)-1)
		return indent + before + caret + after
	}
	in := indent
	var name, cols string
	if m.shownCols().any() {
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
			chip = " " + st.Chip(theme.Alert, m.confirm) // «trash?», «delete forever?» — красный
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
	dir := st.List.DirName // имя папки — синее
	// Подложка строки: в буфере — цвет буфера (скопировано — зелёный,
	// вырезано — красный, MarkBg), иначе выделение — серая.
	// Выделение в буфере видно по глифу.
	var bg color.Color
	switch {
	case m.inBuf(e) && m.bufCut:
		bg = st.MarkBg[theme.Seen]
	case m.inBuf(e):
		bg = st.MarkBg[theme.Active]
	case selected:
		bg = st.ListSelBg
	}
	if bg != nil {
		glyph = lipgloss.NewStyle().Background(bg).Render(indent)
		if selected {
			glyph = st.List.SelectMark.Background(bg).Render(theme.GlyphSelect)
		}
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
		return ansi.Truncate(safe(e.name), max(n, 1), "…")
	}
	return ansi.Truncate(safe(e.name), max(n-1, 1), "…") + "/"
}

// fitField — текст поля до и после каретки в ширину n (без каретки):
// каретка видна всегда. Не влезает — после каретки остаётся до половины
// места, текст до неё обрезается слева, после — справа, обрезанное — «…».
func fitField(before, after string, n int) (string, string) {
	n = max(n, 2)
	bw, aw := ansi.StringWidth(before), ansi.StringWidth(after)
	if bw+aw <= n {
		return before, after
	}
	if aw > n-min(bw, n/2) {
		after = ansi.Truncate(after, max(n-min(bw, n/2), 1), "…")
		aw = ansi.StringWidth(after)
	}
	if over := bw + aw - n; over > 0 {
		before = ansi.TruncateLeft(before, over+1, "…")
	}
	return before, after
}

// colWidths — ширины видимых колонок: максимумы по всей view, чтобы
// колонки стояли столбиком.
type colWidths struct{ size, created, modified int }

// colWidths — максимумы ширин видимых колонок (shownCols) по строкам
// view. Не меньше знака «—», которым показано отсутствие значения.
func (m model) colWidths() colWidths {
	c := m.shownCols()
	cw := colWidths{size: 1, created: 1, modified: 1}
	now := timeNow()
	for _, e := range m.view {
		if c.size && !e.dir && e.size >= 0 {
			cw.size = max(cw.size, ansi.StringWidth(fmtSize(e.size)))
		}
		if c.created {
			cw.created = max(cw.created, ansi.StringWidth(fmtDate(e.btime, now)))
		}
		if c.modified {
			cw.modified = max(cw.modified, ansi.StringWidth(fmtDate(e.mtime, now)))
		}
	}
	return cw
}

// columnLine — строка с колонками: имя слева (дополнено пробелами до
// своей ширины) и колонки размера и даты справа, выровненные по правому
// краю окна (ширины — colWidths). Перед каждой колонкой — разделитель в
// два пробела; он входит в ширину колонок, поэтому строка ровно в ширину
// окна и колонки не обрезаются. Имя папки обрезается так же, как у
// файлов, «/» остаётся. Имя и колонки — отдельно: rowLine красит их
// по-разному.
func (m model) columnLine(e entry, w int, cw colWidths) (name, cols string) {
	const sep = "  "
	c := m.shownCols()
	var b strings.Builder
	if c.size {
		size := "—"
		if !e.dir && e.size >= 0 {
			size = fmtSize(e.size)
		}
		b.WriteString(sep + strings.Repeat(" ", max(cw.size-ansi.StringWidth(size), 0)) + size)
	}
	col := func(text string, width int) {
		b.WriteString(sep + strings.Repeat(" ", max(width-ansi.StringWidth(text), 0)) + text)
	}
	if c.created { // нет даты создания (файловая система не хранит) — «—»
		col(fmtDate(e.btime, timeNow()), cw.created)
	}
	if c.modified {
		col(fmtDate(e.mtime, timeNow()), cw.modified)
	}
	cols = b.String()
	nameW := max(w-len(indent)-ansi.StringWidth(cols), 1)
	name = fitName(e, nameW)
	name += strings.Repeat(" ", max(nameW-ansi.StringWidth(name), 0))
	return name, cols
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
