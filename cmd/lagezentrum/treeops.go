package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/neovim/go-client/nvim"

	"magicos/internal/theme"
)

// Операции в дереве — как в ex, все с модификаторами:
//   - Ctrl+A — меню создания (типы файлов, icons.go, и папка), имя — полем прямо в дереве;
//   - Ctrl+N — переименовать (поле на месте строки);
//   - Alt+X — удалить: у строки «delete?», подтверждает Enter;
//   - Ctrl+X, Ctrl+V — вырезать и вставить (перенос); мышью — перетащить;
//   - Space — выделить: удаление и перенос берут всё выделенное (select.go);
//   - Ctrl+Z — отменить, Ctrl+Shift+Z — вернуть отменённое.
//
// Эти сочетания работают и из редактора: фокус переходит на дерево.
//
// Каждое действие — запись журнала (journal.go), удалённое — в корзине
// базы (trash.go). Новое место — папка под курсором, а если курсор на
// файле — папка этого файла.
//
// Открытый в Neovim файл идёт за операцией: переименовали или перенесли —
// буфер получает новое имя, удалили — буфер закрывается. Поэтому операция
// выполняется в очереди запросов Neovim: сначала сохраняются правки, потом
// меняется диск, потом буферы — автосохранение не запишет старый путь.

// field — поле имени в дереве: новая заметка, новая папка или новое имя.
type field struct {
	what   string // тип файла (icons.go), "folder" или "rename"
	dir    string // папка, где имя (от корня базы; "" — корень)
	old    string // переименование: прежний путь
	ext    string // окончание, которое не показывается и дописывается само («.md»)
	text   []rune
	pos    int
	picked time.Time
}

// createItems — пункты меню создания: все типы файлов и папка.
var createItems = func() []sortItem {
	var out []sortItem
	for _, t := range fileTypes {
		out = append(out, sortItem{t.letter, t.name, t.name})
	}
	return append(out, sortItem{"f", "folder", "folder"})
}()

// treeOpMsg — операция выполнена.
type treeOpMsg struct {
	err    error
	cursor string      // курсор — сюда ("" — не трогать)
	open   string      // открыть в редакторе (от корня базы)
	expand string      // раскрыть папку
	moves  [][2]string // что переехало (от корня базы): вкладки идут следом
	gone   []string    // что пропало: вкладки закрываются
}

// opsKey — клавиши операций; ok — клавиша была для них.
func (m model) opsKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd, bool) {
	t := &m.tree
	switch {
	case t.field != nil:
		mm, cmd := m.fieldKey(msg, k)
		return mm, cmd, true
	case t.create:
		mm, cmd := m.createKey(k)
		return mm, cmd, true
	case t.confirm != "":
		if k == "alt+x" {
			return m, nil, true // повторное нажатие ничего не меняет
		}
		paths := t.pend
		t.confirm, t.pend = "", nil
		if k == "enter" {
			mm, cmd := m.trashOp(paths)
			return mm, cmd, true
		}
		return m, nil, true // любая другая клавиша только снимает вопрос (как в ex)
	}
	i := t.index()
	cur := treeRow{}
	if i >= 0 {
		cur = t.rows[i]
	}
	switch k {
	case "ctrl+a":
		t.create, t.sel = true, 0
	case "ctrl+n":
		if i < 0 {
			return m, nil, true
		}
		name := cur.e.name
		ext := ""
		if cur.e.kind == kindNote {
			ext = ".md"
			name = name[:len(name)-len(ext)]
		}
		m.err = ""
		t.field = &field{what: "rename", dir: parentOf(cur.path), old: cur.path, ext: ext,
			text: []rune(name), pos: len([]rune(name)), picked: time.Now()}
		return m, m.startTick(), true
	case "alt+x":
		t.askDelete(i) // select.go
	case "ctrl+x":
		t.cut = t.targets(i)
	case "ctrl+v":
		if len(t.cut) == 0 {
			return m, nil, true
		}
		from := t.cut
		t.cut = nil
		mm, cmd := m.moveOp(from, m.targetDir(i))
		return mm, cmd, true
	case "ctrl+z":
		mm, cmd := m.undoOp()
		return mm, cmd, true
	case "ctrl+shift+z":
		mm, cmd := m.redoOp()
		return mm, cmd, true
	case "esc", "backspace":
		switch { // по одному: сначала вырезанное, потом выделение
		case len(t.cut) > 0:
			t.cut = nil
		case len(t.marked) > 0:
			t.marked, t.anchor = nil, ""
		default:
			return m, nil, false
		}
	default:
		ok := t.selectKey(k, i) // select.go
		return m, nil, ok
	}
	return m, nil, true
}

// parentOf — папка пути от корня базы ("" — корень).
func parentOf(p string) string {
	if d := filepath.Dir(p); d != "." {
		return d
	}
	return ""
}

// targetDir — куда класть новое: папка под курсором (строка i) или папка
// файла под курсором; строк нет — корень.
func (m model) targetDir(i int) string {
	if i < 0 || i >= len(m.tree.rows) {
		return ""
	}
	r := m.tree.rows[i]
	if r.e.dir {
		return r.path
	}
	if r.layer { // на слое — в папку родителя, не в папку-спутник
		return parentOf(layerParent(r.path))
	}
	return parentOf(r.path)
}

// createKey — клавиша при открытом меню создания.
func (m model) createKey(k string) (model, tea.Cmd) {
	t := &m.tree
	what := ""
	switch k {
	case "esc", "backspace":
		t.create = false
		return m, nil
	case "up":
		t.sel = max(t.sel-1, 0)
	case "down":
		t.sel = min(t.sel+1, len(createItems)-1)
	case "enter", "space":
		what = createItems[t.sel].key
	default:
		for _, it := range createItems {
			if k == it.letter {
				what = it.key
			}
		}
	}
	if what == "" {
		return m, nil
	}
	t.create = false
	dir := m.targetDir(t.index())
	m.err = ""
	ft, _ := typeNamed(what) // у папки окончания нет
	t.field = &field{what: what, dir: dir, ext: ft.ext, picked: time.Now()}
	var cmd tea.Cmd
	if dir != "" && !t.open[dir] { // новое — видно внутри раскрытой папки
		m, cmd = m.fold(dir, true)
	}
	return m, tea.Batch(cmd, m.startTick())
}

// fieldKey — клавиша в поле имени: буквы — просто буквы; Enter — готово,
// Esc — отмена.
func (m model) fieldKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd) {
	f := m.tree.field
	text, pos, ok := theme.EditCaret(msg, f.text, f.pos, maxName)
	if ok {
		f.text, f.pos, f.picked = text, pos, time.Now()
		return m, nil
	}
	switch k {
	case "esc":
		m.tree.field = nil
	case "enter":
		name := strings.TrimSpace(string(f.text))
		if name != "" && !strings.HasSuffix(strings.ToLower(name), f.ext) {
			name += f.ext
		}
		if f.what == "rename" {
			if name == "" || name == filepath.Base(f.old) {
				m.tree.field = nil // пустое или то же имя — ничего (как в ex)
				return m, nil
			}
		}
		if err := checkName(name); err != nil {
			m.err = err.Error()
			return m, nil
		}
		m.tree.field = nil
		to := filepath.Join(f.dir, name)
		switch f.what {
		case "rename":
			return m, m.runOp(func(base string) (treeOpMsg, []step, [][2]string, []string) {
				steps, moves, err := moveWithLayers(base, f.old, to) // слои — следом (layers.go)
				if err != nil {
					return treeOpMsg{err: err}, nil, nil, nil
				}
				return treeOpMsg{cursor: to}, steps, moves, nil
			})
		default:
			dir := f.what == "folder"
			return m, m.runOp(func(base string) (treeOpMsg, []step, [][2]string, []string) {
				if err := createIn(base, to, dir); err != nil {
					return treeOpMsg{err: err}, nil, nil, nil
				}
				r := treeOpMsg{cursor: to}
				if !dir {
					r.open = to
				}
				return r, []step{{Op: opCreate, To: to, Dir: dir}}, nil, nil
			})
		}
	}
	return m, nil
}

// checkName — имя годится: без «/», не скрытое (в дереве его не было бы
// видно), не длиннее предела.
func checkName(name string) error {
	switch {
	case name == "":
		return errors.New("empty name")
	case strings.ContainsRune(name, '/'):
		return errors.New("no / in names")
	case strings.HasPrefix(name, "."):
		return errors.New("no . at start")
	case strings.ContainsRune(name, 0):
		return errors.New("bad name")
	case len(name) > maxName:
		return errors.New("name too long")
	}
	return nil
}

// createIn — создать пустой файл или папку rel; там что-то есть — отказ.
func createIn(base, rel string, dir bool) error {
	p, err := basePath(base, rel)
	if err != nil {
		return err
	}
	if dir {
		err = os.Mkdir(p, 0o700)
	} else {
		var f *os.File
		if f, err = os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err == nil {
			err = f.Close()
		}
	}
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("%s: %w", filepath.Base(rel), errExists)
	}
	return err
}

// eachOp — одно действие над несколькими путями: one — над каждым, в
// журнале — одна запись. С одним не вышло — остальные всё равно делаются
// (как в ex), первая ошибка — словом, со счётом остальных. r — ответ; без
// своего курсора он — на первом переехавшем.
func (m model) eachOp(paths []string, one func(base, p string) ([]step, [][2]string, []string, error), r treeOpMsg) (model, tea.Cmd) {
	if len(paths) == 0 {
		return m, nil
	}
	return m, m.runOp(func(base string) (treeOpMsg, []step, [][2]string, []string) {
		var steps []step
		var moves [][2]string
		var gone []string
		failed := 0
		for _, p := range paths {
			s, mv, g, err := one(base, p)
			if err != nil {
				if failed++; failed == 1 {
					r.err = err
				}
				continue
			}
			steps, moves, gone = append(steps, s...), append(moves, mv...), append(gone, g...)
		}
		if failed > 1 {
			r.err = fmt.Errorf("%w (+%d more)", r.err, failed-1)
		}
		switch {
		case len(steps) == 0:
			r.cursor, r.expand = "", ""
		case r.cursor == "" && len(moves) > 0:
			r.cursor = moves[0][1]
		}
		return r, steps, moves, gone
	})
}

// trashOp — удалить paths в корзину базы вместе со слоями. Курсор — на
// соседнюю строку, которая остаётся.
func (m model) trashOp(paths []string) (model, tea.Cmd) {
	next := ""
	stays := func(r treeRow) bool {
		return !slices.ContainsFunc(paths, func(p string) bool { return goesWith(r.path, p) })
	}
	if i := m.tree.index(); i >= 0 {
		rows := m.tree.rows
		if j := slices.IndexFunc(rows[i:], stays); j >= 0 {
			next = rows[i+j].path
		} else {
			for j := i - 1; j >= 0 && next == ""; j-- {
				if stays(rows[j]) {
					next = rows[j].path
				}
			}
		}
	}
	return m.eachOp(paths, func(base, p string) ([]step, [][2]string, []string, error) {
		steps, gone, err := trashWithLayers(base, p) // layers.go
		return steps, nil, gone, err
	}, treeOpMsg{cursor: next})
}

// moveOp — перенести from в папку dir (имена те же). Кто уже там —
// остаётся. Папку — в неё же саму — отказ, и не переносится ничего.
func (m model) moveOp(from []string, dir string) (model, tea.Cmd) {
	from = slices.DeleteFunc(slices.Clone(from), func(f string) bool { return parentOf(f) == dir })
	for _, f := range from {
		if under(dir, f) {
			m.err = filepath.Base(f) + ": into itself"
			return m, nil
		}
	}
	return m.eachOp(from, func(base, f string) ([]step, [][2]string, []string, error) {
		steps, moves, err := moveWithLayers(base, f, filepath.Join(dir, filepath.Base(f)))
		return steps, moves, nil, err
	}, treeOpMsg{expand: dir})
}

// undoOp — Ctrl+Z: отменить последнее действие журнала.
func (m model) undoOp() (model, tea.Cmd) {
	m.err = ""
	return m, m.runOp(func(base string) (treeOpMsg, []step, [][2]string, []string) {
		done, err := journalUndo(base)
		var moves [][2]string
		var gone []string
		r := treeOpMsg{err: err}
		for _, s := range done {
			switch s.Op {
			case opMove:
				moves = append(moves, [2]string{s.To, s.From})
				r.cursor = s.From
			case opCreate:
				gone = append(gone, s.To)
			case opTrash:
				r.cursor = s.From
			}
		}
		return r, nil, moves, gone
	})
}

// redoOp — Ctrl+Shift+Z: вернуть отменённое.
func (m model) redoOp() (model, tea.Cmd) {
	m.err = ""
	return m, m.runOp(func(base string) (treeOpMsg, []step, [][2]string, []string) {
		done, err := journalRedo(base)
		var moves [][2]string
		var gone []string
		r := treeOpMsg{err: err}
		for _, s := range done {
			switch s.Op {
			case opMove:
				moves = append(moves, [2]string{s.From, s.To})
				r.cursor = s.To
			case opCreate:
				r.cursor = s.To
			case opTrash:
				gone = append(gone, s.From)
			}
		}
		return r, nil, moves, gone
	})
}

// treeKeys — сочетания дерева, которые работают и из редактора (фокус
// переходит на дерево). Открыт файл — часть из них достаётся тексту
// (textKeys).
var treeKeys = map[string]bool{
	"ctrl+a": true, "ctrl+n": true, "alt+x": true, "ctrl+s": true,
	"ctrl+x": true, "ctrl+v": true, "ctrl+z": true, "ctrl+shift+z": true,
}

// opFunc — сама операция над базой: ответ модели, шаги для журнала (nil —
// не писать), что переехало и что пропало (для буферов Neovim).
type opFunc func(base string) (treeOpMsg, []step, [][2]string, []string)

// runOp — выполнить операцию в фоне. С Neovim — в его очереди: сначала
// сохранить правки, после — переименовать и закрыть буферы.
func (m model) runOp(op opFunc) tea.Cmd {
	base, ed, req := m.base, m.ed, m.req
	if base == "" {
		return nil
	}
	do := func(v *nvim.Nvim) treeOpMsg {
		if v != nil {
			// Пока идёт операция, сообщения Neovim о файлах вкладки не
			// трогают (номер запроса -1, tabFile): вкладки обновит opDone.
			v.ExecLua("vim.g.lagezentrum_req = -1; lagezentrum_save()", nil)
			defer v.ExecLua(fmt.Sprintf("vim.g.lagezentrum_req = %d", req), nil)
		}
		r, steps, moves, gone := op(base)
		r.moves, r.gone = moves, gone
		left := slices.Clone(gone) // откуда ушли: пустая папка-спутник удаляется сама
		for _, mv := range moves {
			left = append(left, mv[0])
		}
		pruneLayers(base, left)
		if len(steps) > 0 { // и когда вышло не всё: что сделано, то можно отменить
			if err := journalPush(base, steps...); err != nil && r.err == nil {
				r.err = fmt.Errorf("journal: %w", err)
			}
		}
		if v != nil && (len(moves) > 0 || len(gone) > 0) {
			if err := v.ExecLua(followLua, nil, bufPairs(base, moves), bufPaths(base, gone)); err != nil && r.err == nil {
				r.err = fmt.Errorf("nvim: %w", err)
			}
		}
		return r
	}
	if ed == nil || m.nvimDown {
		return func() tea.Msg { return do(nil) }
	}
	return func() tea.Msg {
		ch := make(chan treeOpMsg, 1)
		if !ed.request(func(v *nvim.Nvim) error { ch <- do(v); return nil }) {
			return treeOpMsg{err: errLost}
		}
		select {
		case r := <-ch:
			return r
		case <-ed.done: // Neovim завершился, не дойдя до операции
			select {
			case r := <-ch:
				return r
			default:
				return do(nil)
			}
		}
	}
}

// bufNames — как Neovim может звать путь rel: через путь базы и через
// настоящий (база — ссылка у arkancrypt).
func bufNames(base, rel string) []string {
	out := []string{filepath.Join(base, rel)}
	if real, err := realBase(base); err == nil {
		if p := filepath.Join(real, rel); p != out[0] {
			out = append(out, p)
		}
	}
	return out
}

func bufPairs(base string, moves [][2]string) [][]string {
	var out [][]string
	for _, mv := range moves {
		from, to := bufNames(base, mv[0]), bufNames(base, mv[1])
		for i := range from {
			out = append(out, []string{from[i], to[min(i, len(to)-1)]})
		}
	}
	return out
}

func bufPaths(base string, rels []string) []string {
	var out []string
	for _, r := range rels {
		out = append(out, bufNames(base, r)...)
	}
	return out
}

// followLua — буферы идут за файлами: переехавший (или лежащий в
// переехавшей папке) получает новое имя и перечитывается (правки уже
// сохранены), пропавший закрывается без записи.
const followLua = `
local moves, gone = ...
if type(moves) ~= 'table' then moves = {} end -- пустой список приходит как vim.NIL
if type(gone) ~= 'table' then gone = {} end
local function under(n, p) return n == p or n:sub(1, #p + 1) == p .. '/' end
for _, b in ipairs(vim.api.nvim_list_bufs()) do
	local n = vim.api.nvim_buf_get_name(b)
	if n ~= '' and vim.api.nvim_buf_is_valid(b) then
		local done = false
		for _, p in ipairs(gone) do
			if not done and under(n, p) then
				if b == vim.api.nvim_get_current_buf() then -- вместо него — пустой, а не чужой файл
					vim.cmd('enew')
					vim.bo.bufhidden = 'wipe'
				end
				vim.api.nvim_buf_delete(b, {force = true})
				done = true
			end
		end
		for _, mv in ipairs(moves) do
			if not done and under(n, mv[1]) then
				vim.api.nvim_buf_set_name(b, mv[2] .. n:sub(#mv[1] + 1))
				for _, o in ipairs(vim.api.nvim_list_bufs()) do -- прежнее имя остаётся пустым буфером
					if o ~= b and vim.api.nvim_buf_get_name(o) == n then
						pcall(vim.api.nvim_buf_delete, o, {force = true})
					end
				end
				vim.api.nvim_buf_call(b, function() vim.cmd('silent! edit!') end)
				done = true
			end
		end
	end
end
-- Пока буфер перечитывается, Neovim на миг считает текущим его и сообщает
-- о нём (BufEnter) — какой файл открыт на самом деле, сказать ещё раз.
local cur = vim.api.nvim_get_current_buf()
vim.rpcnotify(0, 'lagezentrum', 'file', vim.bo[cur].buftype == '' and vim.api.nvim_buf_get_name(cur) or '', -1)`

// opDone — операция выполнена: ошибка — словом; дерево перечитывается,
// курсор — на новое место; новая заметка открывается в редакторе.
func (m model) opDone(msg treeOpMsg) (model, tea.Cmd) {
	if !m.open || m.tree.kids == nil {
		return m, nil
	}
	if msg.err != nil {
		m.err = msg.err.Error()
	} else {
		m.err = ""
	}
	m = m.tabsFollow(msg.moves, msg.gone) // tabs.go
	t := &m.tree
	if msg.expand != "" {
		t.open[msg.expand] = true
	}
	if msg.cursor != "" {
		t.cur = msg.cursor
		for p := parentOf(msg.cursor); p != ""; p = parentOf(p) {
			if !strings.HasSuffix(p, LayersExt) {
				t.open[p] = true // новое место видно (слои видны и так)
			}
		}
	}
	dirs := []string{""}
	for d := range t.open {
		dirs = append(dirs, d)
	}
	cmds := []tea.Cmd{readTree(m.base, dirs...), m.saveTree()}
	if msg.open != "" && m.ed != nil && !m.nvimDown {
		m = m.openFile(msg.open) // в текущей вкладке (tabs.go)
		m.focus = focusEditor
	}
	return m, tea.Batch(cmds...)
}

// fieldBox — поле имени окном у строки (как меню): заголовок — что
// вводится (note, folder, rename), в окне — текст и мигающая каретка.
// Дописываемое окончание не показывается; перед именем — значок.
func (m model) fieldBox(st theme.Styles, treeW int) []string {
	f := m.tree.field
	title := f.what
	icon := ""
	if f.what == "folder" {
		icon = m.markCells(markFolded, m.foldStyle(st.List.File))
	} else if t, ok := typeOf(f.old + f.ext); ok { // новое — по окончанию, прежнее — по имени
		icon = m.markCells(t.mark, m.iconStyle(t, st.List.File))
	}
	inner := max(min(FieldW, treeW-2), len(title)+4)
	room := max(inner-3-2*btoi(icon != ""), 2) // пробелы по краям, каретка, значок
	before, after := safeName(string(f.text[:f.pos])), safeName(string(f.text[f.pos:]))
	keep := min(ansi.StringWidth(after), room/2) // после каретки — не больше половины
	if w := ansi.StringWidth(before); w > room-keep {
		before = ansi.TruncateLeft(before, w-(room-keep)+1, "…")
	}
	after = ansi.Truncate(after, max(room-ansi.StringWidth(before), 0), "…")
	caret := lipgloss.NewStyle().Foreground(st.Blink(m.now, f.picked)).Render(theme.GlyphCaret)
	line := " " + icon
	line += st.List.File.Render(before) + caret + st.List.File.Render(after)
	line += strings.Repeat(" ", max(inner-lipgloss.Width(line), 0))
	top := st.Tabs([]theme.Tab{{Name: title}}, -1, inner)
	return strings.Split(st.Panel(inner+2, top, []string{line}, st.FrameLine(inner)), "\n")
}

// FieldW — ширина поля имени внутри рамки (на узком дереве — уже).
const FieldW = 28

// createBox — меню создания окном, как в map.
func (m model) createBox(st theme.Styles) []string {
	items := make([]winItem, len(createItems))
	for i, it := range createItems {
		items[i] = winItem{key: it.letter, name: it.name, plain: true}
	}
	return winBox(st, "new", items, m.tree.sel)
}

// opsHints — подсказки дерева в поле, меню создания и с вопросом.
func (m model) opsHints() ([]theme.KeyHint, bool) {
	t := m.tree
	switch {
	case t.field != nil:
		return []theme.KeyHint{{Key: "enter", Do: "save"}, {Key: "esc", Do: "cancel"}}, true
	case t.create:
		h := []theme.KeyHint{{Key: "esc", Do: "close"}, {Key: "space", Do: "pick"}}
		for _, it := range createItems {
			h = append(h, theme.KeyHint{Key: it.letter, Do: it.name})
		}
		return h, true
	case t.confirm != "":
		return []theme.KeyHint{{Key: "enter", Do: "delete"}, {Key: "esc", Do: "cancel"}}, true
	}
	return nil, false
}
