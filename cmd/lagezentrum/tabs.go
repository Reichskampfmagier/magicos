package main

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Вкладки — места под файлы в верхней линии рамки над редактором, не
// больше девяти. У вкладки есть файл (путь от корня базы) или она пустая.
// Одна вкладка — текущая (m.tab): её файл показывает редактор.
//
//   - Выбрали файл (в дереве, :e) — он открывается в текущей вкладке, на
//     месте её файла. Уже открыт в другой вкладке — переход на неё: один
//     файл — одна вкладка.
//   - У вкладки свой постоянный номер 1…9 (цифра-степень перед именем):
//     закрыли вкладку — номера остальных не меняются. Ctrl+1…Ctrl+9 —
//     переход на вкладку с этим номером; такой нет — новая пустая вкладка
//     с этим номером (на своём месте по порядку номеров), она и становится
//     текущей. Клик по вкладке —
//     переход. Пустая вкладка живёт, только пока она текущая: перешли на
//     другую, ничего в ней не открыв, — она пропадает.
//   - Ctrl+W, средняя кнопка мыши по вкладке, :q — закрыть вкладку.
//     Правки уже сохранены автосохранением; закрылась текущая — текущей
//     становится соседняя (справа, у крайней правой — слева).
//
// Файл живёт в Neovim буфером и остаётся им, когда вкладка переходит на
// другой файл: курсор и прокрутку каждого файла хранит Neovim, вернулись к
// файлу — всё на месте. Пустая вкладка — пустой буфер Neovim («no file»).
//
// Не влезают все — имена укорачиваются (не короче TabNameMin), дальше
// видны только вкладки вокруг текущей.

// TabNameMin — короче имя вкладки не становится, когда места мало.
const TabNameMin = 6

// tabsKey — сочетание вкладок: работает при любом фокусе.
func tabsKey(k string) bool {
	return k == "ctrl+w" || len(k) == len("ctrl+1") && strings.HasPrefix(k, "ctrl+") && k[5] >= '1' && k[5] <= '9'
}

// tabName — подпись вкладки: имя файла, заметка — без «.md»; пустая — «—».
func tabName(p string) string {
	if p == "" {
		return "—"
	}
	n := filepath.Base(p)
	if strings.HasSuffix(strings.ToLower(n), ".md") {
		n = n[:len(n)-len(".md")]
	}
	return safeName(n)
}

// tabAt — номер вкладки файла p; -1 — нет.
func (m model) tabAt(p string) int {
	for i, t := range m.tabs {
		if t == p && p != "" {
			return i
		}
	}
	return -1
}

// curTab — номер текущей вкладки; -1 — вкладок нет.
func (m model) curTab() int {
	if len(m.tabs) == 0 {
		return -1
	}
	return min(max(m.tab, 0), len(m.tabs)-1)
}

// tabFile — Neovim показывает файл p после запроса вкладок req: он в своей
// вкладке (переход на неё) или в текущей. Сообщение о старом запросе
// (Neovim ещё не дошёл до последнего) вкладки не трогает: иначе быстрые
// переходы путались бы. "" — пустой буфер: вкладки как были.
func (m model) tabFile(p string, req int) model {
	if p == "" || req != m.req {
		return m
	}
	if i := m.tabAt(p); i >= 0 {
		m, m.tab = m.leaveEmpty(i)
		return m
	}
	m.tabs = append([]string(nil), m.tabs...)
	if len(m.tabs) == 0 {
		m.tabs, m.nums, m.tab = []string{p}, []int{1}, 0
		return m
	}
	m.tab = m.curTab()
	m.tabs[m.tab] = p
	return m
}

// openFile — открыть файл p (от корня базы): уже открыт — переход на его
// вкладку, иначе — в текущей вкладке.
func (m model) openFile(p string) model {
	if m.ed == nil || m.nvimDown {
		return m
	}
	if i := m.tabAt(p); i >= 0 {
		return m.openTab(i)
	}
	if len(m.tabs) == 0 {
		m.tabs, m.nums, m.tab = []string{p}, []int{1}, 0
	} else {
		m.tabs = append([]string(nil), m.tabs...)
		m.tab = m.curTab()
		m.tabs[m.tab] = p
	}
	m = m.ask(openLua, m.fullPath(p))
	return m
}

// ask — запрос вкладок к Neovim: со своим номером (tabFile). После него —
// позиция курсора: вернувшись к файлу, Neovim ставит курсор на прежнее
// место уже после BufEnter, и CursorMoved тогда бывает не приходит.
func (m model) ask(code string, args ...any) model {
	m.req++
	m.ed.lua(fmt.Sprintf("vim.g.lagezentrum_req = %d\n(function(...)\n%s\nend)(...)\n", m.req, code)+
		"vim.rpcnotify(0, 'lagezentrum', 'cursor', vim.fn.line('.'), vim.fn.charcol('.'))", args...)
	return m
}

// openTab — перейти на вкладку i: её файл в редакторе, пустая — пустой
// буфер.
func (m model) openTab(i int) model {
	if i < 0 || i >= len(m.tabs) || m.ed == nil || m.nvimDown {
		return m
	}
	m, m.tab = m.leaveEmpty(i)
	i = m.tab
	if m.tabs[i] == "" {
		m = m.ask(emptyLua)
	} else {
		m = m.ask(openLua, m.fullPath(m.tabs[i]))
	}
	return m
}

// leaveEmpty — уходим с текущей вкладки на вкладку to: текущая пустая —
// она пропадает. Возвращает, каким номером to стала.
func (m model) leaveEmpty(to int) (model, int) {
	cur := m.curTab()
	if cur < 0 || cur == to || m.tabs[cur] != "" {
		return m, to
	}
	m = m.tabRemove(cur)
	if to > cur {
		to--
	}
	return m, to
}

// tabRemove — убрать вкладку i из списка (с её номером).
func (m model) tabRemove(i int) model {
	m.tabs = slices.Delete(slices.Clone(m.tabs), i, i+1)
	m.nums = slices.Delete(slices.Clone(m.nums), i, i+1)
	return m
}

// emptyLua — пустой буфер для пустой вкладки; уходя с него, Neovim его
// стирает.
const emptyLua = `
if vim.api.nvim_buf_get_name(0) ~= '' or vim.bo.modified then
	vim.cmd('enew')
	vim.bo.bufhidden = 'wipe'
end`

// fullPath — полный путь файла вкладки.
func (m model) fullPath(p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(m.base, p)
}

// dropTab — убрать вкладку i; была текущей — текущей становится та, что
// встала на её место (у крайней правой — слева). Редактор не трогает.
func (m model) dropTab(i int) model {
	if i < 0 || i >= len(m.tabs) {
		return m
	}
	cur := m.curTab()
	m = m.tabRemove(i)
	if i < cur {
		cur--
	}
	m.tab = min(cur, len(m.tabs)-1)
	return m
}

// closeTab — закрыть вкладку i. Её файл Neovim сохраняет и закрывает;
// закрылась текущая — редактор показывает новую текущую.
func (m model) closeTab(i int) model {
	if i < 0 || i >= len(m.tabs) || m.ed == nil || m.nvimDown {
		return m
	}
	wasCur := i == m.curTab()
	file := m.tabs[i]
	m = m.dropTab(i).forget(file) // закрыли — своя версия записана (closeTabLua)
	next := ""                    // что показать вместо закрытого файла, "" — пустой буфер
	if wasCur && len(m.tabs) > 0 && m.tabs[m.tab] != "" {
		next = m.fullPath(m.tabs[m.tab])
	}
	switch {
	case file != "":
		m = m.ask(closeTabLua, m.fullPath(file), next, wasCur)
	case wasCur && next != "":
		m = m.ask(openLua, next)
	}
	return m
}

// closedFile — Neovim закрыл файл (:q): его вкладка закрывается, текущая —
// соседняя.
func (m model) closedFile(p string) model {
	i := m.tabAt(p)
	if i < 0 {
		return m
	}
	wasCur := i == m.curTab()
	m = m.dropTab(i)
	if wasCur && len(m.tabs) > 0 {
		m = m.openTab(m.tab)
	}
	return m
}

// tabsFollow — файлы переехали (moves) или пропали (gone) после операции в
// дереве: вкладка идёт за своим файлом (и за папкой, где он лежит), вкладка
// пропавшего закрывается. Буферы Neovim уже переименованы и закрыты
// (followLua); закрылась текущая — показать новую текущую.
func (m model) tabsFollow(moves [][2]string, gone []string) model {
	under := func(f, p string) bool { return f == p || strings.HasPrefix(f, p+"/") }
	m.tabs = slices.Clone(m.tabs)
	for i, f := range m.tabs {
		for _, mv := range moves {
			if f != "" && under(f, mv[0]) {
				m.tabs[i] = mv[1] + f[len(mv[0]):]
				break
			}
		}
	}
	for p := range m.conflicts {
		for _, mv := range moves {
			if under(p, mv[0]) {
				m = m.forget(p)
				m.conflicts = maps.Clone(m.conflicts)
				m.conflicts[mv[1]+p[len(mv[0]):]] = true
				break
			}
		}
		for _, g := range gone {
			if under(p, g) {
				m = m.forget(p)
			}
		}
	}
	closedCur := false
	for i := len(m.tabs) - 1; i >= 0; i-- {
		for _, p := range gone {
			if m.tabs[i] != "" && under(m.tabs[i], p) {
				closedCur = closedCur || i == m.curTab()
				m = m.dropTab(i)
				break
			}
		}
	}
	if closedCur && len(m.tabs) > 0 {
		m = m.openTab(m.tab)
	}
	return m
}

// tabKey — сочетание вкладок.
func (m model) tabKey(k string) (model, tea.Cmd) {
	if k == "ctrl+w" {
		return m.closeTab(m.curTab()), nil
	}
	n := int(k[5] - '0')
	i := slices.Index(m.nums, n)
	if i < 0 { // такой нет — новая пустая на своём месте по порядку номеров
		if m.ed == nil || m.nvimDown {
			return m, nil
		}
		i = 0
		for i < len(m.nums) && m.nums[i] < n {
			i++
		}
		if len(m.tabs) > 0 && i <= m.curTab() {
			m.tab = m.curTab() + 1 // текущая сдвинулась вправо
		}
		m.tabs = slices.Insert(slices.Clone(m.tabs), i, "")
		m.nums = slices.Insert(slices.Clone(m.nums), i, n)
	}
	m = m.openTab(i)
	m.focus = focusEditor
	return m, nil
}

// closeTabLua — закрыть файл (полный путь); был показан (cur) — показать
// next ("" — пустой буфер). Несохранённые правки сначала сохраняются; не
// сохранились — файл остаётся открытым, ошибка в нижней линии (E37).
const closeTabLua = `
local path, next, cur = ...
local want = vim.fn.resolve(path)
for _, b in ipairs(vim.api.nvim_list_bufs()) do
	local name = vim.api.nvim_buf_get_name(b)
	if name ~= '' and vim.fn.resolve(name) == want then
		if vim.bo[b].modified then
			pcall(vim.api.nvim_buf_call, b, function() vim.cmd('silent write') end)
		end
		if vim.bo[b].modified then
			vim.api.nvim_echo({{'E37: No write since last change'}}, true, {err = true})
			return
		end
		if b == vim.api.nvim_get_current_buf() then
			local ok = next ~= '' and pcall(vim.cmd.edit, vim.fn.fnameescape(next))
			if not ok then
				vim.cmd('enew')
				vim.bo.bufhidden = 'wipe'
			end
		end
		vim.api.nvim_buf_delete(b, {force = true})
		return
	end
end
-- Буфера нет (Neovim перезапускали) — показать next.
if cur and next ~= '' then pcall(vim.cmd.edit, vim.fn.fnameescape(next)) end`

// wordLua — стереть слово назад: Ctrl+Backspace (Ctrl+W забрали вкладки).
const wordLua = `
vim.keymap.set({'i', 'c'}, '<C-BS>', '<C-w>')
`

// tabSpan — где вкладка в линии: столбцы [x0, x1) от начала линии.
type tabSpan struct{ i, x0, x1 int }

// tabsLine — вкладки открытых файлов в линии шириной w и где каждая.
// Вкладок нет — прочерк.
func (m model) tabsLine(st theme.Styles, w int) (string, []tabSpan) {
	cur := m.curTab()
	if len(m.tabs) == 0 || m.scr == nil {
		return fillLine(st, st.Tabs([]theme.Tab{{Name: "—"}}, 0, w), w), nil
	}
	tab := func(i, room int) theme.Tab {
		t := theme.Tab{Name: ansi.Truncate(tabName(m.tabs[i]), room, "…")}
		t.Key = theme.Superscript(m.nums[i])
		if m.conflicts[m.tabs[i]] {
			t.State = theme.Paused // changed on disk (conflict.go)
		}
		return t
	}
	// width — ширина вкладок from..to с именами не длиннее room: «─» перед
	// каждой и хотя бы один «─» после.
	width := func(from, to, room int) int {
		n := 1
		for i := from; i <= to; i++ {
			n += 1 + lipgloss.Width(st.TabRow([]theme.Tab{tab(i, room)}, -1))
		}
		return n
	}
	from, to, room := 0, len(m.tabs)-1, w
	for room > TabNameMin && width(from, to, room) > w {
		room--
	}
	for width(from, to, room) > w && from < to { // всё равно не влезают — убирать дальние от текущей
		if cur < 0 || cur-from > to-cur {
			from++
		} else {
			to--
		}
	}
	var b strings.Builder
	var spans []tabSpan
	x := 0
	for i := from; i <= to; i++ {
		s := st.TabRow([]theme.Tab{tab(i, room)}, map[bool]int{true: 0, false: -1}[i == cur])
		b.WriteString(st.FrameLine(1))
		x++
		spans = append(spans, tabSpan{i, x, x + lipgloss.Width(s)})
		b.WriteString(s)
		x += lipgloss.Width(s)
	}
	return fillLine(st, b.String()+st.FrameLine(max(w-x, 0)), w), spans
}

// tabClick — клик по верхней линии над редактором (x — столбец от начала
// вкладок): левая кнопка — перейти, средняя — закрыть.
func (m model) tabClick(ms tea.Mouse, x int) (model, bool) {
	_, spans := m.tabsLine(m.st, m.layout().editW)
	for _, s := range spans {
		if x >= s.x0 && x < s.x1 {
			if ms.Button == tea.MouseMiddle {
				return m.closeTab(s.i), true
			}
			m = m.openTab(s.i)
			m.focus = focusEditor
			return m, true
		}
	}
	return m, false
}
