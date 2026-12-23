package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/unix"

	"magicos/internal/theme"
)

// Дерево базы слева. Обычные папки базы; скрытые (с точкой в начале), а
// с ними .lagezentrum/, не показываются. Папки — как в ex: синие, с «/»
// в конце; заметка .md — без расширения; .brht — журнал, пока открывается
// как текст; прочие файлы — серые и в редакторе не открываются.
//
// Папки читаются в фоне (treeReadMsg): интерфейс не ждёт диска. Раскрытые
// папки, место курсора и вкладки хранятся в базе (TreeFile) — в них имена из базы,
// поэтому не в настройках.

// TreeFile — состояние дерева и вкладок, от корня базы.
const TreeFile = MarkerDir + "/tree.json"

// TreeJump — на сколько строк Ctrl+↑/↓ (как в ex).
const TreeJump = 5

// DoubleClick — сколько может пройти между кликами двойного клика.
const DoubleClick = 400 * time.Millisecond

// kind — что за файл.
type kind int

const (
	kindOther kind = iota // серый, не открывается
	kindNote              // .md
	kindText              // .brht — журнал, пока как обычный текст
)

// entry — строка папки. size у папки — -1: папки не обходим ради цифры.
type entry struct {
	name  string
	dir   bool
	kind  kind
	size  int64
	mtime time.Time
	btime time.Time // создан; нуль — файловая система не знает
}

// opens — открывается в редакторе.
func (e entry) opens() bool { return !e.dir && e.kind != kindOther }

// treeRow — видимая строка дерева: путь от корня базы и глубина.
type treeRow struct {
	path  string
	depth int
	e     entry
	layer bool // слой файла выше (layers.go)
}

// treeState — дерево. Карты общие у копий модели: меняет их только
// Update.
type treeState struct {
	kids  map[string][]entry // папка (от корня, "" — корень) → прочитанное
	errs  map[string]string  // папка → ошибка чтения
	open  map[string]bool    // раскрытые папки
	cur   string             // путь под курсором; строки нет (ещё не прочитана) — курсор у ближайшего родителя
	top   int                // первая видимая строка
	rows  []treeRow
	lays  []string  // видимые папки-спутники (layers.go): за ними тоже следить
	click time.Time // последний клик: двойной клик (DoubleClick)
	crow  string    // по какой строке
	keep  int       // перечитывают из-за изменений снаружи: курсор был на этой строке (-1 — нет)
	menu  bool      // меню сортировки (Ctrl+S, sort.go) открыто
	sel   int       // подсвеченный пункт меню (сортировки или создания)

	// Операции (treeops.go).
	create  bool     // меню создания (Ctrl+A) открыто
	field   *field   // поле имени; nil — его нет
	confirm string   // путь, у строки которого вопрос «delete?»
	ask     string   // сам вопрос: «delete?», «delete 3?»
	pend    []string // что удалит Enter
	cut     []string // вырезанные пути (Ctrl+X)

	// Выделение (select.go).
	marked map[string]bool // выделенные пути
	anchor string          // последняя выделенная строка: от неё — Shift+Space

	press string // строка, на которой нажали кнопку мыши
	drag  bool   // строку тащат мышью
	alt   bool   // при этом зажат Alt: вложить слоем
	drop  int    // над какой строкой её сейчас держат (-1 — ниже строк)
}

// treeSaved — то, что хранится в TreeFile: дерево и открытые вкладки
// (без пустых; Tab — какая из них текущая).
type treeSaved struct {
	Open   []string   `json:"open,omitempty"`
	Cursor string     `json:"cursor,omitempty"`
	Tabs   []savedTab `json:"tabs,omitempty"`
	Tab    int        `json:"tab,omitempty"`
}

type savedTab struct {
	File string `json:"file"`
	Num  int    `json:"num"`
}

// loadTabs — вкладки прошлого запуска. Файлы, которых больше нет, и
// записи с негодным номером пропускаются; номера — по возрастанию, как
// были. Нет вкладок — nil.
func loadTabs(base string) (tabs []string, nums []int, tab int) {
	var s treeSaved
	data, err := os.ReadFile(filepath.Join(base, TreeFile))
	if err != nil || json.Unmarshal(data, &s) != nil {
		return nil, nil, 0
	}
	for i, t := range s.Tabs {
		if !clean(t.File) || t.Num < 1 || t.Num > 9 || (len(nums) > 0 && t.Num <= nums[len(nums)-1]) || slices.Contains(tabs, t.File) {
			continue
		}
		if st, err := os.Stat(filepath.Join(base, t.File)); err != nil || !st.Mode().IsRegular() {
			continue
		}
		if i <= s.Tab {
			tab = len(tabs) // текущая пропала — ближайшая левее
		}
		tabs, nums = append(tabs, t.File), append(nums, t.Num)
	}
	return tabs, nums, tab
}

// loadTree — состояние дерева из базы. Нет файла или он битый — всё
// свёрнуто, курсор сверху.
func loadTree(base string) treeState {
	t := treeState{kids: map[string][]entry{}, errs: map[string]string{}, open: map[string]bool{}, keep: -1}
	var s treeSaved
	if data, err := os.ReadFile(filepath.Join(base, TreeFile)); err == nil && json.Unmarshal(data, &s) == nil {
		for _, p := range s.Open {
			if clean(p) {
				t.open[p] = true
			}
		}
		if clean(s.Cursor) {
			t.cur = s.Cursor
		}
	}
	return t
}

// clean — путь от корня базы, который не выходит за неё.
func clean(p string) bool {
	return p != "" && !filepath.IsAbs(p) && filepath.Clean(p) == p && p != ".." && !strings.HasPrefix(p, "../")
}

// saveTree — записать состояние дерева в базу (в фоне).
func (m model) saveTree() tea.Cmd {
	if !m.open || m.base == "" || m.tree.open == nil {
		return nil
	}
	s := treeSaved{Cursor: m.tree.cur}
	for p := range m.tree.open {
		s.Open = append(s.Open, p)
	}
	slices.Sort(s.Open)
	for i, f := range m.tabs {
		if f == "" {
			continue // пустая вкладка живёт, пока выбрана
		}
		if i <= m.tab {
			s.Tab = len(s.Tabs)
		}
		s.Tabs = append(s.Tabs, savedTab{f, m.nums[i]})
	}
	path := filepath.Join(m.base, TreeFile)
	return func() tea.Msg {
		data, err := json.Marshal(s)
		if err == nil {
			err = writeFileMode(path, data, 0o600)
		}
		return treeSavedMsg{err}
	}
}

type treeSavedMsg struct{ err error }

// treeReadMsg — папки прочитаны.
type treeReadMsg struct {
	base string
	kids map[string][]entry
	errs map[string]string
}

// readTree — прочитать папки dirs базы (в фоне).
func readTree(base string, dirs ...string) tea.Cmd {
	return func() tea.Msg {
		msg := treeReadMsg{base: base, kids: map[string][]entry{}, errs: map[string]string{}}
		for _, d := range dirs {
			list, err := readDir(filepath.Join(base, d))
			if err != nil {
				msg.errs[d] = err.Error()
				continue
			}
			msg.kids[d] = list
			for c := range companions(list) { // слои — вместе с папкой
				if l, err := readDir(filepath.Join(base, d, c)); err == nil {
					msg.kids[filepath.Join(d, c)] = l
				}
			}
		}
		return msg
	}
}

// readDir — видимое в папке: без скрытых, папки сверху, по имени.
// Ссылка на папку — папка.
func readDir(dir string) ([]entry, error) {
	list, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := make([]entry, 0, len(list))
	for _, d := range list {
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		e := entry{name: name, dir: d.IsDir()}
		if d.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(dir, name)); err == nil && st.IsDir() {
				e.dir = true
			}
		}
		statEntry(filepath.Join(dir, name), &e) // ошибка stat не убирает строку
		if !e.dir {
			switch lower := strings.ToLower(name); {
			case strings.HasSuffix(lower, ".md"):
				e.kind = kindNote
			case strings.HasSuffix(lower, ".brht"):
				e.kind = kindText
			}
		}
		out = append(out, e)
	}
	return out, nil
}

// statEntry — размер и даты (у ссылки — её собственные, как в ex).
func statEntry(path string, e *entry) {
	e.size = -1
	var st unix.Statx_t
	if unix.Statx(unix.AT_FDCWD, path, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_MTIME|unix.STATX_BTIME|unix.STATX_SIZE, &st) != nil {
		return
	}
	if !e.dir {
		e.size = int64(st.Size)
	}
	e.mtime = time.Unix(st.Mtime.Sec, int64(st.Mtime.Nsec))
	if st.Mask&unix.STATX_BTIME != 0 {
		e.btime = time.Unix(st.Btime.Sec, int64(st.Btime.Nsec))
	}
}

// treeRead — папки прочитаны: в дерево. Исчезнувшая папка больше не
// раскрыта.
func (m model) treeRead(msg treeReadMsg) model {
	if !m.open || msg.base != m.base || m.tree.kids == nil {
		return m // старый ответ: базу закрыли или сменили
	}
	for d, list := range msg.kids {
		sortEntries(list, m.set.TreeSort, m.sortAsc())
		m.tree.kids[d] = list
		delete(m.tree.errs, d)
	}
	for d, err := range msg.errs {
		delete(m.tree.kids, d)
		if d == "" {
			m.tree.errs[d] = err
		} else {
			delete(m.tree.open, d)
		}
	}
	m.tree.build()
	// Изменение снаружи убрало строку курсора — курсор на её месте.
	if t := &m.tree; t.keep >= 0 {
		if !slices.ContainsFunc(t.rows, func(r treeRow) bool { return r.path == t.cur }) {
			t.moveTo(t.keep)
		}
		t.keep = -1
	}
	m.syncWatch()
	return m
}

// watched — за какими папками следить: корень и раскрытые, которые видны
// (их родители тоже раскрыты) и прочитаны.
func (t *treeState) watched() []string {
	dirs := []string{""}
	for _, r := range t.rows {
		if r.e.dir && t.open[r.path] && t.kids[r.path] != nil {
			dirs = append(dirs, r.path)
		}
	}
	for _, d := range t.lays {
		if t.kids[d] != nil {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

// syncWatch — inotify следит ровно за видимыми папками.
func (m model) syncWatch() { m.watch.set(m.tree.watched()) }

// treeChanged — папки изменились снаружи: перечитать те, что видны;
// курсор остаётся на своём файле, а пропал файл — на его месте.
func (m model) treeChanged(msg treeChangedMsg) (model, tea.Cmd) {
	if !m.open || msg.base != m.base || m.tree.kids == nil {
		return m, nil
	}
	var dirs []string
	for _, d := range msg.dirs {
		if _, ok := m.tree.kids[d]; ok || d == "" {
			dirs = append(dirs, d)
		}
	}
	if len(dirs) == 0 {
		return m, nil
	}
	m.tree.keep = m.tree.index()
	return m, readTree(m.base, dirs...)
}

// build — видимые строки: корень и раскрытые папки; под файлом — его
// слои (из папки-спутника, сама она не видна).
func (t *treeState) build() {
	t.rows, t.lays = t.rows[:0], t.lays[:0]
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		comp := companions(t.kids[dir])
		for _, e := range t.kids[dir] {
			if comp[e.name] {
				continue
			}
			p := filepath.Join(dir, e.name)
			t.rows = append(t.rows, treeRow{path: p, depth: depth, e: e})
			if e.dir && t.open[p] {
				walk(p, depth+1)
			}
			if lp := p + LayersExt; comp[e.name+LayersExt] {
				t.lays = append(t.lays, lp)
				for _, l := range t.kids[lp] {
					if !l.dir { // у слоя своих слоёв нет: папки внутри не видны
						t.rows = append(t.rows, treeRow{path: filepath.Join(lp, l.name), depth: depth + 1, e: l, layer: true})
					}
				}
			}
		}
	}
	walk("", 0)
	t.pruneMarks() // select.go
}

// index — строка курсора: его путь или ближайший видимый родитель; -1 —
// строк нет.
func (t *treeState) index() int {
	if len(t.rows) == 0 {
		return -1
	}
	for p := t.cur; p != "" && p != "."; p = filepath.Dir(p) {
		for i, r := range t.rows {
			if r.path == p || r.path+LayersExt == p { // слой пропал — курсор у родителя
				return i
			}
		}
	}
	return 0
}

// moveTo — курсор на строку i (в пределах).
func (t *treeState) moveTo(i int) {
	if len(t.rows) == 0 {
		return
	}
	t.cur = t.rows[max(min(i, len(t.rows)-1), 0)].path
}

// scroll — первая видимая строка такая, чтобы курсор был виден.
func (t *treeState) scroll(h int) {
	i := t.index()
	if i < t.top {
		t.top = i
	}
	if i >= t.top+h {
		t.top = i - h + 1
	}
	t.top = max(min(t.top, len(t.rows)-h), 0)
}

// treeKey — клавиша дерева.
func (m model) treeKey(msg tea.KeyPressMsg) (model, tea.Cmd) {
	k := theme.Key(msg)
	t := &m.tree
	if t.kids == nil {
		return m, nil
	}
	if t.menu {
		return m.sortKey(k) // sort.go
	}
	if mm, cmd, ok := m.opsKey(msg, k); ok { // treeops.go
		return mm, cmd
	}
	t = &m.tree
	i, h := t.index(), m.layout().h
	if i < 0 && k != "ctrl+s" {
		return m, nil
	}
	var cmd tea.Cmd
	switch k {
	case "ctrl+s": // курсор меню — на текущей сортировке
		t.menu, t.sel = true, 0
		for i, it := range sortItems {
			if it.key == m.set.TreeSort {
				t.sel = i
			}
		}
	case "up":
		t.moveTo(i - 1)
	case "down":
		t.moveTo(i + 1)
	case "ctrl+up":
		t.moveTo(i - TreeJump)
	case "ctrl+down":
		t.moveTo(i + TreeJump)
	case "shift+up", "home":
		t.moveTo(0)
	case "shift+down", "end":
		t.moveTo(len(t.rows) - 1)
	case "pgup":
		t.moveTo(i - h)
	case "pgdown":
		t.moveTo(i + h)
	case "left": // раскрытая — свернуть, иначе — к родителю
		r := t.rows[i]
		if r.e.dir && t.open[r.path] {
			return m.fold(r.path, false)
		}
		if r.layer {
			t.cur = layerParent(r.path)
		} else if p := filepath.Dir(r.path); p != "." {
			t.cur = p
		}
	case "right": // свёрнутая — раскрыть, раскрытая — к первому внутри
		r := t.rows[i]
		if !r.e.dir {
			break
		}
		if !t.open[r.path] {
			return m.fold(r.path, true)
		}
		if i+1 < len(t.rows) && t.rows[i+1].depth > r.depth {
			t.moveTo(i + 1)
		}
	case "enter":
		return m.treeEnter(i)
	}
	t.scroll(h)
	return m, cmd
}

// fold — раскрыть или свернуть папку p. Раскрытая перечитывается.
func (m model) fold(p string, open bool) (model, tea.Cmd) {
	t := &m.tree
	if open {
		t.open[p] = true
	} else {
		delete(t.open, p)
	}
	t.cur = p
	t.build()
	t.scroll(m.layout().h)
	m.syncWatch() // свернули — следить больше не надо; раскрыли — после чтения
	cmd := m.saveTree()
	if open {
		cmd = tea.Batch(cmd, readTree(m.base, p))
	}
	return m, cmd
}

// treeEnter — Enter или двойной клик на строке i: папку раскрыть или
// свернуть, файл открыть в редакторе и перевести туда фокус.
func (m model) treeEnter(i int) (model, tea.Cmd) {
	r := m.tree.rows[i]
	m.tree.cur = r.path
	if r.e.dir {
		return m.fold(r.path, !m.tree.open[r.path])
	}
	if !r.e.opens() || m.ed == nil || m.nvimDown {
		return m, nil
	}
	m = m.openFile(r.path) // в текущей вкладке (tabs.go)
	m.focus = focusEditor
	return m, m.saveTree()
}

// openLua — открыть файл. Ошибка — сообщением Neovim (в нижней линии),
// а не исключением.
const openLua = `
local ok, err = pcall(vim.cmd.edit, vim.fn.fnameescape(...))
if not ok then
	vim.api.nvim_echo({{tostring(err):gsub('^Vim%(%a+%):', ''), 'ErrorMsg'}}, true, {})
end`

// inTree — мышь над деревом (внутри рамки).
func (m model) inTree(x, y int) bool {
	l := m.layout()
	return l.tree && !m.menu && !m.help && x >= 1 && x <= l.treeW && y >= 1 && y <= l.h
}

// treeAt — строка дерева под мышью; ok — мышь над строкой.
func (m model) treeAt(x, y int) (i int, ok bool) {
	if !m.inTree(x, y) || m.tree.menu || m.tree.create {
		return 0, false
	}
	i = m.tree.top + y - 1
	return i, i < len(m.tree.rows)
}

// treeClick — клик по дереву: выбрать строку, второй клик по ней —
// открыть (как Enter).
func (m model) treeClick(i int) (model, tea.Cmd) {
	t := &m.tree
	if t.field != nil || t.create || t.confirm != "" { // клик снимает поле, меню и вопрос
		t.field, t.create, t.confirm = nil, false, ""
		return m, nil
	}
	now := time.Now()
	p := t.rows[i].path
	t.press, t.drag = p, false
	if t.crow == p && now.Sub(t.click) <= DoubleClick {
		t.click = time.Time{} // третий клик — снова первый
		return m.treeEnter(i)
	}
	t.click, t.crow, t.cur = now, p, p
	return m, nil
}

// treeHover — мышь над деревом с фокусом: курсор — на строке под ней. Пока
// открыто меню, поле имени или вопрос, курсор стоит: они — про его строку.
func (m model) treeHover(x, y int) model {
	t := &m.tree
	if m.focus != focusTree || t.field != nil || t.confirm != "" {
		return m
	}
	if i, ok := m.treeAt(x, y); ok {
		t.cur = t.rows[i].path
	}
	return m
}

// treeWheel — колесо над деревом листает его; курсор остаётся в видимом.
func (m model) treeWheel(up bool) model {
	t := &m.tree
	h := m.layout().h
	if up {
		t.top = max(t.top-3, 0)
	} else {
		t.top = max(min(t.top+3, len(t.rows)-h), 0)
	}
	if i := t.index(); i >= 0 {
		t.moveTo(max(min(i, t.top+h-1), t.top))
	}
	return m
}

// treeRows — дерево: l.h строк по l.treeW знаков. Меню сортировки и
// создания — окном поверх, как в map.
func (m model) treeRows(st theme.Styles, l layout) []string {
	if !l.tree {
		return nil
	}
	rows := m.treeBody(st, l)
	var box []string
	switch {
	case m.tree.menu:
		box = m.sortBox(st) // sort.go
	case m.tree.create:
		box = m.createBox(st) // treeops.go
	case m.tree.field != nil:
		box = m.fieldBox(st, l.treeW) // treeops.go
	}
	if box != nil {
		x, y := m.menuAt(lipgloss.Width(box[0]), len(box), l)
		rows = overlay(rows, box, x, y, l.treeW)
	}
	return rows
}

// menuAt — где окно меню или поля имени w×h в дереве: под строкой курсора (курсора нет —
// под строкой открытого файла), с отступом её имени; снизу не влезает —
// над строкой; ни одной из них не видно — сверху.
func (m model) menuAt(w, h int, l layout) (x, y int) {
	t := &m.tree
	i := -1
	if t.cur != "" {
		i = t.index()
	}
	if i < 0 && m.file != "" {
		for j, r := range t.rows {
			if r.path == m.file {
				i = j
			}
		}
	}
	sy := i - t.top // строка на экране
	if i < 0 || sy < 0 || sy >= l.h {
		return TreeGutter, 0
	}
	x = min(TreeGutter+2*t.rows[i].depth, max(l.treeW-w, 0)) // как имя строки, но в пределах дерева
	y = sy + 1
	if y+h > l.h {
		y = sy - h
	}
	if y < 0 {
		y = max(l.h-h, 0)
	}
	return x, y
}

// treeBody — строки дерева.
func (m model) treeBody(st theme.Styles, l layout) []string {
	t := &m.tree
	switch {
	case t.errs[""] != "":
		return fitRows([]string{" " + st.Error.Render(ansi.Truncate(safeName(t.errs[""]), l.treeW-1, "…"))}, l.treeW, l.h)
	case t.kids[""] == nil:
		return fitRows(nil, l.treeW, l.h) // ещё читается
	case len(t.rows) == 0:
		return fitRows([]string{" " + st.Dim.Render("empty")}, l.treeW, l.h)
	}
	t.scroll(l.h)
	cur := -1 // без фокуса курсора нет
	if m.focus == focusTree {
		cur = t.index()
	}
	out := make([]string, 0, l.h)
	for i := t.top; i < len(t.rows) && len(out) < l.h; i++ {
		line := m.treeLine(st, t.rows[i], l.treeW, i == cur)
		if d := m.dropTo(); d.kind == dropGap && d.gap == i+1 && !m.graphics() {
			line = underlined(line) // граница без картинок
		}
		out = append(out, line)
	}
	return fitRows(out, l.treeW, l.h)
}

// underlined — вся строка подчёркнута: каждый кусок своего стиля заново.
func underlined(line string) string {
	return "\x1b[4m" + strings.ReplaceAll(line, "\x1b[m", "\x1b[m\x1b[4m") + "\x1b[24m"
}

// treeLine — строка дерева шириной w: метки (treemarks.go) и имя. Папка —
// того же цвета, что и файлы; у файлов на месте треугольника пусто — имена
// на одной глубине стоят ровно. Строка курсора, открытый файл и место, куда
// отпустят перетаскиваемое, — яркие на тусклом фоне.
func (m model) treeLine(st theme.Styles, r treeRow, w int, cursor bool) string {
	name := safeName(r.e.name)
	if r.e.kind == kindNote {
		name = name[:len(name)-len(".md")]
	}
	room := max(w-TreeGutter-2*r.depth-2, 1) // 2 — метка перед именем
	chip := ""
	if m.tree.confirm == r.path { // вопрос виден и без курсора
		chip = " " + st.Chip(theme.Alert, m.tree.ask) // как в ex
		room = max(room-ansi.StringWidth(chip), 1)
	}
	name = ansi.Truncate(name, room, "…")
	pad := strings.Repeat(" ", max(room-ansi.StringWidth(name), 0))
	d := m.dropTo()
	s := st.List.File
	switch {
	case cursor, d.kind == dropInto && d.path == r.path:
		s = m.cursorStyle(st)
	case slices.Contains(m.tree.cut, r.path): // вырезано — подложка, как в ex
		s = s.Background(st.MarkBg[theme.Seen])
	case m.isOpen(r) && !m.tree.marked[r.path]:
		s = m.cursorStyle(st)
	default:
		switch {
		case r.e.kind == kindOther && !r.e.dir: // папки — как заметки
			s = st.Dim
		case r.layer: // слой — на ступень тусклее
			s = st.Row
		}
		if m.tree.marked[r.path] { // выделено — серая подложка, как в ex
			s = s.Background(st.ListSelBg)
		}
	}
	return m.treeMarks(r, s, cursor) + s.Render(name+pad) + chip
}

// cursorStyle — строка курсора и открытого файла: яркий текст на сером
// фоне (без инверсии).
func (m model) cursorStyle(st theme.Styles) lipgloss.Style {
	return st.Highlight(theme.Inactive)
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// safeName — имя для кадра: управляющие знаки и битые байты — «?», как
// в ex. Иначе имя с \n разбило бы строку, а ESC в имени стал бы командой
// терминалу.
func safeName(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if (r == utf8.RuneError && n <= 1) || r < 0x20 || (r >= 0x7f && r < 0xa0) {
			b.WriteByte('?')
		} else {
			b.WriteString(s[i : i+n])
		}
		i += n
	}
	return b.String()
}

// treeDrag — мышь с нажатой кнопкой над деревом: ушла с нажатой строки —
// её тащат.
func (m model) treeDrag(x, y int, alt bool) model {
	t := &m.tree
	t.alt = alt
	if !m.inTree(x, y) {
		t.drop = -2 // вне дерева: отпустят — ничего
		return m
	}
	i := t.top + y - 1
	if i >= len(t.rows) {
		i = -1
	}
	if i < 0 || t.rows[i].path != t.press {
		t.drag = true
	}
	t.drop = i
	return m
}

// treeDrop — кнопку отпустили: перетаскиваемое — в папку под мышью (над
// файлом — в его папку, ниже строк — в корень); с Alt — слоем в файл под
// мышью.
func (m model) treeDrop(alt bool) (model, tea.Cmd) {
	t := &m.tree
	from, drag, drop := t.dragged(), t.drag, t.drop
	home := drop >= 0 && drop < len(t.rows) && t.isDragged(t.rows[drop].path)
	t.press, t.drag = "", false
	if !drag || drop == -2 || home {
		return m, nil // вне дерева или вернули на место
	}
	t.click = time.Time{} // перетаскивание — не половина двойного клика
	if alt && drop >= 0 {
		return m.treeNest(from, drop) // с Alt — вложить слоем (layers.go)
	}
	dir := ""
	if drop >= 0 {
		dir = m.targetDir(drop)
	}
	return m.moveOp(from, dir)
}
