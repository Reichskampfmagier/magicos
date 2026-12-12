package main

import (
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// maxRows — максимум строк списка; на низком терминале меньше
// (WindowSizeMsg: min(15, высота−3) — рамка 2 строки, подсказки 1).
const maxRows = 15

type model struct {
	st       theme.Styles
	entries  []entry
	cursor   int    // −1 — список пуст или не читается
	start    int    // первая видимая строка (окно прокрутки)
	dir      string // текущая папка, абсолютный путь
	outPath  string // файл, куда Enter пишет путь
	rows     int    // видимых строк списка
	width    int    // ширина терминала
	releases bool   // терминал сообщает об отпускании клавиш
	help     bool   // h зажата — сетка подсказок вместо содержимого
	quit     bool
	err      string // «no access» — папка не читается
}

func newModel(st theme.Styles, dir, outPath string) model {
	m := model{st: st, dir: filepath.Clean(dir), outPath: outPath, cursor: -1, rows: maxRows}
	m.load()
	return m
}

// load читает текущую папку. Не читается — ошибка видна, список пуст.
func (m *model) load() {
	entries, err := readEntries(m.dir)
	if err != nil {
		m.err, m.entries, m.cursor, m.start = "no access", nil, -1, 0
		return
	}
	m.err = ""
	m.entries = entries
	m.cursor, m.start = -1, 0
	if len(entries) > 0 {
		m.cursor = 0
	}
}

// gotoDir переходит в папку: курсор — на landedOn (если она есть в
// списке), иначе на первую строку.
func (m *model) gotoDir(dir, landedOn string) {
	m.dir = filepath.Clean(dir)
	m.load()
	if landedOn != "" {
		for i, e := range m.entries {
			if e.name == landedOn {
				m.cursor = i
				break
			}
		}
	}
	m.scroll()
}

// enterDir — →: войти в папку под курсором. На файле — ничего.
func (m *model) enterDir() {
	if m.cursor < 0 || !m.entries[m.cursor].dir {
		return
	}
	name := m.entries[m.cursor].name
	m.gotoDir(filepath.Join(m.dir, name), "")
}

// upDir — ←: на уровень вверх, курсор встаёт на папку, из которой
// вышли. В корне — ничего.
func (m *model) upDir() {
	parent := filepath.Dir(m.dir)
	if parent == m.dir {
		return
	}
	m.gotoDir(parent, filepath.Base(m.dir))
}

// move двигает курсор на d строк, у краёв — не выходит.
func (m *model) move(d int) {
	n := len(m.entries)
	if n == 0 {
		return
	}
	m.cursor = clamp(m.cursor+d, 0, n-1)
	m.scroll()
}

// page — PgUp/PgDn: страница (размер окна).
func (m *model) page(d int) { m.move(d * m.rows) }

// home/end — первая и последняя строка.
func (m *model) home() { m.move(-len(m.entries)) }
func (m *model) end()  { m.move(+len(m.entries)) }

// size — сколько строк списка показать: когда список длиннее окна, две
// строки отдаётся указателям «↑ N more» / «↓ N more» сверху и снизу
// (как в clock).
func (m model) size() int {
	if len(m.entries) > m.rows {
		return max(m.rows-2, 1)
	}
	return m.rows
}

// scroll — окно следует за курсором минимально: сдвигается только когда
// курсор ушёл за край.
func (m *model) scroll() {
	n := len(m.entries)
	size := m.size()
	if n == 0 || m.rows <= 0 || m.cursor < 0 {
		m.start = 0
		return
	}
	if m.cursor < m.start {
		m.start = m.cursor
	}
	if m.cursor >= m.start+size {
		m.start = m.cursor - size + 1
	}
	m.start = clamp(m.start, 0, max(0, n-size))
}

// window — диапазон видимых записей [lo, hi).
func (m model) window() (int, int) {
	return m.start, min(m.start+m.size(), len(m.entries))
}

// finish — Enter: записать текущую папку в файл результата и выйти.
func (m *model) finish() {
	m.quit = true
	_ = os.WriteFile(m.outPath, []byte(m.dir+"\n"), 0o644)
}

func clamp(v, lo, hi int) int { return min(max(v, lo), hi) }

func (m model) Init() tea.Cmd { return nil }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.rows = min(maxRows, max(1, msg.Height-3))
		m.scroll()

	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()

	case tea.KeyReleaseMsg: // отпустили h — сетка подсказок снята
		if m.help && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
		}

	case tea.KeyPressMsg:
		k := theme.Key(msg)
		if k == "backspace" {
			k = "esc" // Backspace вне текстовых полей — то же, что Esc
		}
		switch k {
		case "esc", "q", "ctrl+c":
			m.quit = true
			return m, tea.Quit
		case "up":
			m.move(-1)
		case "down":
			m.move(+1)
		case "pgup":
			m.page(-1)
		case "pgdown":
			m.page(+1)
		case "home":
			m.home()
		case "end":
			m.end()
		case "left":
			m.upDir()
		case "right":
			m.enterDir()
		case "enter":
			m.finish()
			return m, tea.Quit
		case "h":
			m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
		}
	}
	return m, nil
}
