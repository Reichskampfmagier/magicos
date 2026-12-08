package main

// model.go — модель сводки superfetch: столбик «ключ: значение» по центру,
// справа временный столбик конфигурации пк (потом — миниатюра, этап 3),
// слева заглушка лого (кружок). Данные собираются из системы (info.go):
// статические значения — один раз при старте, динамические обновляются
// каждый Refresh. Пустые строки отсекаются: нет данных — нет строки.
// Планки памяти читаются автоматически при старте (dimm.go): pkexec
// без пароля, вывод помощника — в кэш ~/.cache/superfetch.

import (
	"fmt"
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Refresh — как часто обновлять динамические значения (аптайм, нагрузка,
// частота, температура…).
const Refresh = time.Second

// logoH — высота заглушки лого в строках: столько же, сколько строк у
// будущего логотипа MagicOS (internal/logo — пять рядов клеток).
const logoH = 7

// colGap — просвет между центральным и правым столбиками, в клетках.
const colGap = 4

// rightAt — с какой колонки начинается правый столбик: фиксированный
// отступ (решение автора). Длинные строки левого столбика обрезаются,
// чтобы освободить место: правый столбик стоит на одном месте при любом
// размере терминала.
const rightAt = 56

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
	quit  bool
	err   string    // ошибка помощника под сводкой
	errAt time.Time // когда она появилась (показ errFor секунд)
}

func newModel() model {
	m := model{st: theme.New(true)}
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

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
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

	// Заглушка лого слева, по вертикали — против середины столбика.
	art := circle(min(len(center), logoH))
	aw := 0
	for _, l := range art {
		aw = max(aw, lipgloss.Width(l))
	}
	pad := max((len(center)-len(art))/2, 0)

	var b strings.Builder
	for i, line := range center {
		// Одинаковый отступ у всех строк: ключи столбика — в одной
		// колонке. Кружок занимает часть отступа, остальные строки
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

// circle — заглушка лого: кружок высотой h строк. Клетка терминала примерно
// вдвое выше своей ширины, поэтому кружок шириной 2h клеток — в терминале
// он выглядит круглым.
func circle(h int) []string {
	if h <= 0 {
		return nil
	}
	w := h * 2
	rows := make([]string, h)
	for y := 0; y < h; y++ {
		// Полуполовина ширины кружка в этой строке: уравнение эллипса.
		dy := (2*float64(y) - float64(h-1)) / float64(h)
		half := float64(w) / 2 * math.Sqrt(max(0, 1-dy*dy))
		var b strings.Builder
		for x := 0; x < w; x++ {
			if math.Abs(float64(x)-(float64(w)-1)/2) <= half {
				b.WriteString("█")
			} else {
				b.WriteString(" ")
			}
		}
		rows[y] = strings.TrimRight(b.String(), " ")
	}
	return rows
}
