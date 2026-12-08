package main

// model.go — модель сводки superfetch: столбик «ключ: значение» по центру,
// справа временный столбик конфигурации пк (потом — миниатюра, этап 3),
// слева серафим (internal/logo — картинка как есть; без картинок терминала
// блок пуст). Данные собираются из системы (info.go):
// статические значения — один раз при старте, динамические обновляются
// каждый Refresh. Пустые строки отсекаются: нет данных — нет строки.
// Планки памяти читаются автоматически при старте (dimm.go): pkexec
// без пароля, вывод помощника — в кэш ~/.cache/superfetch.

import (
	"bytes"
	"fmt"
	"image/png"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/logo"
	"magicos/internal/theme"
)

// Refresh — как часто обновлять динамические значения (аптайм, нагрузка,
// частота, температура…).
const Refresh = time.Second

// seraphimID — база номеров картинки серафима: картинка одна, номер у неё
// первый. У буквенного логотипа свои номера (logo.ID) — superfetch живёт в
// своём процессе, но номера не пересекаются и здесь.
const seraphimID = 0x10C400

// colGap — просвет между центральным и правым столбиками, в клетках.
const colGap = 4

// rightAt — с какой колонки начинается правый столбик: фиксированный
// отступ (решение автора). Длинные строки левого столбика обрезаются,
// чтобы освободить место: правый столбик стоит на одном месте при любом
// размере терминала.
const rightAt = 75

type (
	tickMsg time.Time // пора обновить динамические значения
	dataMsg struct {
		vals [][]string // значения динамических коллекторов, в порядке cols
	}
	// dimmMsg — помощник прочитал планки: nil — кэш записан.
	dimmMsg struct{ err error }
)

// row — одна строка сводки: ключ и значения. Значений несколько — когда
// вещь их несколько (диски, мониторы, сетевые интерфейсы): у каждой
// значения своя строка с тем же ключом. right — строка конфигурации пк:
// она рисуется в правом столбике.
type row struct {
	key   string
	vals  []string
	right bool
}

type model struct {
	cols  []collector
	rows  []row
	width int
	st    theme.Styles
	pics  *theme.Pics // серафим у терминала (kitty-заполнители)
	quit  bool
	err   string    // ошибка помощника под сводкой
	errAt time.Time // когда она появилась (показ errFor секунд)
}

func newModel() model {
	m := model{st: theme.New(true), pics: theme.NewPics(seraphimID)}
	m.cols = collectors()
	m.rows = make([]row, len(m.cols))
	for i, c := range m.cols {
		m.rows[i] = row{key: c.key, right: c.right}
		if c.static {
			m.rows[i].vals = collapse(c.fn()) // не меняется за сеанс — один раз
		}
	}
	return m
}

// collapse схлопывает одинаковые значения в одно с числом: несколько
// одинаковых планок (или видеокарт, дисков) — это «Nx значение», число
// видно сразу. Порядок сохраняется: значение остаётся на месте своего
// первого появления. Одинаковые значения могут стоять не рядом — считаем
// все вхождения, а не только соседние.
func collapse(vals []string) []string {
	if len(vals) < 2 {
		return vals
	}
	count := make(map[string]int, len(vals))
	for _, v := range vals {
		count[v]++
	}
	out := make([]string, 0, len(vals))
	seen := make(map[string]bool, len(vals))
	for _, v := range vals {
		if seen[v] {
			continue
		}
		seen[v] = true
		if n := count[v]; n > 1 {
			out = append(out, fmt.Sprintf("%dx %s", n, v))
		} else {
			out = append(out, v)
		}
	}
	return out
}

func (m model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.refresh(), fetchDimm())
}

// refresh ставит следующий тик обновления.
func (m model) refresh() tea.Cmd {
	return tea.Tick(Refresh, func(time.Time) tea.Msg { return tickMsg(time.Now()) })
}

// collect собирает динамические значения в фоне: у каждого коллектора свои
// файлы, D-Bus и внешние команды — всё это не должно ждать кадр.
func (m model) collect() tea.Cmd {
	return func() tea.Msg {
		vals := make([][]string, len(m.cols))
		for i, c := range m.cols {
			if !c.static {
				vals[i] = c.fn()
			}
		}
		return dataMsg{vals: vals}
	}
}

// Update — обработка сообщения и, если картинка серафима устарела
// (изменился размер блока или клетки), передача новой терминалу.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	mm, cmd := m.update(msg)
	m = mm.(model)
	if spec, ok := m.seraphimSpec(); ok {
		cmd = tea.Batch(cmd, m.pics.Sync([]theme.PicSpec{spec}))
	}
	return m, cmd
}

func (m model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.IsDark(), msg.Color)

	case tea.WindowSizeMsg:
		m.width = msg.Width

	case tickMsg:
		return m, m.collect()

	case dataMsg:
		for i, vals := range msg.vals {
			if !m.cols[i].static {
				m.rows[i].vals = collapse(vals) // пусто — строки нет: нет данных, нет строки
			}
		}
		return m, m.refresh()

	case dimmMsg:
		if msg.err == nil {
			m.err, m.errAt = "", time.Time{} // вышло — старая ошибка уходит
			return m, m.collect()            // строку планок обновляем сразу
		}
		m.err, m.errAt = msg.err.Error(), time.Now()

	case tea.RawMsg:
		m.pics.Delivered(msg) // картинка серафима у терминала

	case tea.KeyPressMsg:
		switch theme.Key(msg) {
		case "q", "esc", "backspace", "ctrl+c":
			m.quit = true
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m model) View() tea.View {
	if m.quit {
		v := tea.NewView("") // пустой кадр — меню стирается
		v.KeyboardEnhancements = theme.Keyboard
		return v
	}
	st := m.st

	// Два столбика: система — по центру, конфигурация пк — справа.
	// Строки обоих строятся одинаково: «ключ: значение», ключ тусклый,
	// значение ярче.
	var center, right []string
	for _, r := range m.rows {
		for _, v := range r.vals {
			line := st.Dim.Render(r.key+":") + " " + st.Row.Render(v)
			if r.right {
				right = append(right, line)
			} else {
				center = append(center, line)
			}
		}
	}

	// Левый блок — серафим: в kitty картинка (kitty-заполнители), без
	// поддержки картинок пусто (решение автора). Ширина блока резервируется
	// и до того, как картинка пришла: центральный столбик не сдвигается.
	art, aw := m.seraphimLines()
	pad := max((len(center)-len(art))/2, 0)

	var b strings.Builder
	for i, line := range center {
		// Одинаковый отступ у всех строк: ключи столбика — в одной
		// колонке. Серафим занимает часть отступа, остальные строки
		// просто пустеют на его ширину.
		var left string
		if j := i - pad; j >= 0 && j < len(art) {
			left = art[j] + strings.Repeat(" ", aw-lipgloss.Width(art[j]))
		} else {
			left = strings.Repeat(" ", aw)
		}
		s := left + "  " + line
		if i < len(right) {
			// Правый столбик — с фиксированной колонки rightAt: строку
			// левого столбика обрезаем до rightAt-colGap, потом просвет
			// colGap и строка правого.
			head := ansi.Truncate(s, rightAt-colGap, "…")
			s = head + strings.Repeat(" ", rightAt-lipgloss.Width(head)) + strings.Repeat(" ", colGap) + right[i]
		}
		if m.width > 0 {
			s = ansi.Truncate(s, m.width, "…")
		}
		b.WriteString(s + "\n")
	}

	// Ошибка помощника и подсказка клавиш — под сводкой, на ширине
	// левого отступа (как строки сводки).
	if m.err != "" && time.Since(m.errAt) < errFor {
		b.WriteString(strings.Repeat(" ", aw) + "  " + st.Error.Render(theme.GlyphError+" "+m.err) + "\n")
	}
	b.WriteString(strings.Repeat(" ", aw) + "  " + st.Hint.Render("q quit"))
	b.WriteString(theme.Gap()) // окно чуть выше низа терминала

	v := tea.NewView(b.String())
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}

// seraphimRows — строк в левом блоке: ровно столько же, сколько строк
// центрального столбика — серафим встаёт в рост сводки.
func (m model) seraphimRows() int {
	n := 0
	for _, r := range m.rows {
		if !r.right {
			n += len(r.vals)
		}
	}
	return n
}

// seraphimSpec — картинка серафима под нынешний блок: cols клеток в
// ширину (без растяжения: холст серафима пропорционален блоку), rows
// строк. ok — блок ненулевой и терминал умеет картинки.
func (m model) seraphimSpec() (theme.PicSpec, bool) {
	rows := m.seraphimRows()
	if rows <= 0 || !theme.GraphicsOK() {
		return theme.PicSpec{}, false
	}
	cw, ch := theme.CellSize()
	if cw <= 0 || ch <= 0 {
		cw, ch = 1, 2 // клетка примерно вдвое выше ширины
	}
	cols := logo.SeraphimCols(rows, cw, ch)
	key := fmt.Sprintf("%dx%d@%dx%d", cols, rows, cw, ch)
	return theme.PicSpec{Key: key, Cols: cols, Rows: rows, Draw: func() []byte {
		var b bytes.Buffer
		png.Encode(&b, logo.Seraphim(cols, cw, rows, ch))
		return b.Bytes()
	}}, true
}

// seraphimLines — левый блок: строки ячеек-заполнителей картинки (kitty)
// или пустые строки (картинок нет). Ширина aw резервируется всегда, когда
// терминал умеет картинки: центральный столбик стоит на месте.
func (m model) seraphimLines() ([]string, int) {
	rows := m.seraphimRows()
	if rows <= 0 || !theme.GraphicsOK() {
		return nil, 0
	}
	cw, ch := theme.CellSize()
	if cw <= 0 || ch <= 0 {
		cw, ch = 1, 2
	}
	cols := logo.SeraphimCols(rows, cw, ch)
	id := m.pics.View(fmt.Sprintf("%dx%d@%dx%d", cols, rows, cw, ch))
	lines := make([]string, rows)
	for r := range lines {
		if id != 0 {
			lines[r] = theme.PlaceholderRow(id, r, cols)
		}
	}
	return lines, cols
}
