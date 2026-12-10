package main

// model.go — модель сводки superfetch. Две вкладки (←→): system — серафим
// (internal/logo — картинка как есть; без картинок терминала блок пуст) и
// столбик сводки блоками через черту (адресная строка, блок пар, остальные
// строки — systemLines), hardware — миниатюра конфигурации по центру
// пустого места слева и столбик железа на том же отступе, что и сводка.
// Сверху — строка «superfetch · system hardware», выбранная вкладка —
// инверсией.
// Данные собираются из системы (info.go):
// статические значения — один раз при старте, динамические обновляются
// каждый Refresh. Пустые строки отсекаются: нет данных — нет строки.
// Планки памяти читаются автоматически при старте (dimm.go): pkexec
// без пароля, вывод помощника — в кэш ~/.cache/superfetch.

import (
	"bytes"
	"fmt"
	"image/png"
	"slices"
	"strconv"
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

// miniID — база номеров миниатюры конфигурации: своя, дальше seraphimID.
// Ключ картинки — размер в клетках и клетки, как у серафима.
const miniID = 0x10C500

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
// значения своя строка с тем же ключом. keys — подпись каждой строки
// значения: display1, display2 при нескольких значениях, disk(/),
// disk(/home) у диска (см. rowKeys). tab — вкладка: 0 — system,
// 1 — hardware (столбик конфигурации пк).
type row struct {
	keys []string
	vals []string
	tab  int
}

type model struct {
	cols      []collector
	rows      []row
	width     int // ширина терминала в клетках
	height    int // высота терминала в клетках: второе ограничение миниатюры
	st        theme.Styles
	pics      *theme.Pics // серафим у терминала (kitty-заполнители)
	miniPics  *theme.Pics // миниатюра конфигурации у терминала
	tab       int         // вкладка: 0 — system, 1 — hardware
	quit      bool
	err       string     // ошибка помощника под сводкой (обе вкладки)
	errAt     time.Time  // когда она появилась (показ errFor секунд)
	mini      MiniConfig // конфигурация миниатюры: флаг -md или кэш помощника
	miniGiven bool       // флаг задан: сводка кэша её не перекрывает
	window    bool       // своё окно (--window): рамка, вкладки в её линии
	span      int        // высота места тела в окне: миниатюра — по его середине
	fitted    bool       // окно уже подогнано под сводку (fitWindow)
}

func newModel(mini MiniConfig, miniGiven bool) model {
	m := model{st: theme.New(true), pics: theme.NewPics(seraphimID), miniPics: theme.NewPics(miniID), mini: mini, miniGiven: miniGiven}
	// Железо миниатюры — из системы: накопители, дискретные видеокарты и
	// встроенные (встроенная — не карта на плате, решение автора: только
	// подпись, линия которой указывает на процессор). Сокёты, слоты,
	// планки и их типы — из флага -md (типы тогда одинаковые), а без
	// флага — из кэша помощника (на сокет). Железо в конфиге перекрывает
	// систему: случайная сборка (-md без значения) приносит своё.
	if len(m.mini.GPUs) == 0 {
		m.mini.GPUs = discreteGPUs()
	}
	if len(m.mini.Drives) == 0 {
		m.mini.Drives = driveKinds()
	}
	if m.mini.IGPUs == nil {
		m.mini.IGPUs = integratedGPUs()
	}
	if !miniGiven {
		m.mini.Sockets, m.mini.Slots, m.mini.Sticks = perSocket(cacheSummary())
		m.mini.RAM = cacheStickTypes()
	}
	m.cols = collectors()
	m.rows = make([]row, len(m.cols))
	for i, c := range m.cols {
		m.rows[i] = row{keys: rowKeys(c, 0), tab: c.tab}
		if c.static {
			vals := collapse(c.fn()) // не меняется за сеанс — один раз
			m.rows[i].vals = vals
			m.rows[i].keys = rowKeys(c, len(vals))
		}
	}
	return m
}

// rowKeys — подписи строк значения. Значений несколько — нумерация:
// display1, display2 (одинаковые объекты различимы). У диска подписи
// даёт коллектор: disk(/), disk(/home) — по точкам монтирования.
func rowKeys(c collector, n int) []string {
	if c.keysFn != nil {
		if ks := c.keysFn(); len(ks) == n && n > 0 {
			return ks
		}
	}
	if n > 1 {
		ks := make([]string, n)
		for i := range ks {
			ks[i] = fmt.Sprintf("%s%d", c.key, i+1)
		}
		return ks
	}
	return []string{c.key}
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
	if spec, ok := m.miniSpec(); ok {
		cmd = tea.Batch(cmd, m.miniPics.Sync([]theme.PicSpec{spec}))
	}
	return m, cmd
}

func (m model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.IsDark(), msg.Color)

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height

	case tickMsg:
		return m, m.collect()

	case dataMsg:
		for i, vals := range msg.vals {
			if !m.cols[i].static {
				vals = collapse(vals) // пусто — строки нет: нет данных, нет строки
				m.rows[i].vals = vals
				m.rows[i].keys = rowKeys(m.cols[i], len(vals))
			}
		}
		// Окно — по размеру сводки, один раз, когда данные пришли:
		// дальше значения меняются, но окно не дёргается.
		if m.window && !m.fitted && m.width > 0 {
			m.fitted = true
			return m, tea.Batch(m.refresh(), m.fitWindow())
		}
		return m, m.refresh()

	case dimmMsg:
		if msg.err == nil {
			m.err, m.errAt = "", time.Time{} // вышло — старая ошибка уходит
			if !m.miniGiven {
				m.mini.Sockets, m.mini.Slots, m.mini.Sticks = perSocket(cacheSummary())
				m.mini.RAM = cacheStickTypes()
			}
			return m, m.collect() // строку планок обновляем сразу
		}
		m.err, m.errAt = msg.err.Error(), time.Now()

	case tea.RawMsg:
		m.pics.Delivered(msg)     // картинка серафима у терминала
		m.miniPics.Delivered(msg) // миниатюра у терминала

	case tea.KeyPressMsg:
		switch theme.Key(msg) {
		case "q", "esc", "backspace", "ctrl+c":
			m.quit = true
			// картинки — из памяти терминала (как в install и wifi).
			return m, tea.Sequence(tea.Raw(m.pics.Forget()+m.miniPics.Forget()), tea.Quit)
		case "left", "right":
			m.tab = (m.tab + 1) % 2 // ←→ — вкладки, по кругу
		case "1", "2":
			m.tab = int(theme.Key(msg)[0] - '1') // цифра вкладки: в окне она видна в её имени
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
	var v tea.View
	if m.window {
		v = tea.NewView(m.windowView())
		v.AltScreen = true // окно — целиком наше
	} else {
		v = tea.NewView(m.inlineView())
	}
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}

// hints — подсказки клавиш: одинаковы в строчной форме и в окне.
func (m model) hints() []theme.KeyHint {
	return []theme.KeyHint{{Key: "←→", Do: "tabs"}, {Key: "q", Do: "quit"}}
}

// inlineView — строчная форма: верхняя линия с именем и вкладками, тело,
// нижняя линия с подсказками, отступ снизу.
func (m model) inlineView() string {
	st := m.st

	// Левый блок (серафим) и его ширина aw — отступ столбиков обеих
	// вкладок: строки железа встают на тот же отступ, что и строки
	// сводки (aw + два пробела). Ширина резервируется и до того, как
	// картинка пришла: центральный столбик не сдвигается.
	_, aw := m.seraphimLines()
	// Отступ столбика: линии (заголовок, подсказки, черты) начинаются
	// там, где начинается текст, и не лезут до левой границы
	// терминала — конец у них там, где заканчивается основной текст.
	indent := strings.Repeat(" ", aw) + "  "

	// Верхняя линия: имя утилиты и вкладки внутри линии (решение
	// автора): «superfetch» — белый (самый яркий серый theme), линия —
	// по ширине блока пар (ruleWidth), заканчивается там, где
	// заканчивается основной текст. Одинакова на обеих вкладках:
	// переключение видно там, где стоишь.
	title := lipgloss.NewStyle().Foreground(st.Gray[3]).Render("superfetch") +
		st.Dim.Render(" · ") +
		st.TabName("system", m.tab == 0) + " " + st.TabName("hardware", m.tab == 1)
	ruleW := m.ruleWidth()
	topLine := title
	if ruleW > 0 {
		// Пробелы вокруг текста — как в остальных утилитах («─ текст ─»):
		// текст отделён от черт линии, добор справа считает оба пробела.
		topLine = st.FrameLine(1) + " " + title + " " + st.FrameLine(max(ruleW-3-lipgloss.Width(title), 0))
	}
	top := indent + topLine
	if m.width > 0 {
		top = ansi.Truncate(top, m.width, "…")
	}

	var b strings.Builder
	b.WriteString(top + "\n")
	for _, l := range m.bodyLines(m.width) {
		b.WriteString(l + "\n")
	}
	// Нижняя линия: подсказки клавиш внутри линии, как верхняя с
	// заголовком, на том же отступе; она занимает место черты, что
	// закрывала последний блок (иначе внизу были бы две черты подряд).
	// Подстановка — как у верхней: сначала содержимое линии, отступ
	// последним, иначе ширина считалась бы вместе с отступом и линия
	// заканчивалась бы раньше остальных на aw+2.
	hintText := st.Hint.Render(theme.HintLine(m.hints()))
	// Пробелы вокруг текста — как у верхней линии и как в остальных
	// утилитах («─ текст ─»): текст отделён от черт линии.
	hintContent := st.FrameLine(1) + " " + hintText + " "
	if ruleW > 0 {
		hintContent += st.FrameLine(max(ruleW-3-lipgloss.Width(hintText), 0))
	}
	hintLine := indent + hintContent
	if m.width > 0 {
		hintLine = ansi.Truncate(hintLine, m.width, "…")
	}
	b.WriteString(hintLine)
	b.WriteString(theme.Gap()) // окно чуть выше низа терминала

	return b.String()
}

// bodyLines — тело сводки без верхней и нижней линий: вкладка system
// (серафим и столбик сводки) или hardware (миниатюра и столбик железа),
// ниже — ошибка помощника. limit — ширина, по которую строки обрезаются
// (0 — не обрезать). Одно и то же в строчной форме и в окне.
func (m model) bodyLines(limit int) []string {
	st := m.st
	art, aw := m.seraphimLines()
	ruleW := m.ruleWidth()
	var out []string

	// Ключ столбика — акцентом, значение ярче: одинаково на обеих
	// вкладках (system — сводка, hardware — конфигурация пк).
	keyStyle := lipgloss.NewStyle().Foreground(st.Accent)
	if m.tab == 0 {
		// Вкладка system: серафим слева, столбик сводки справа.
		// Столбик — блоками через черту (systemLines): адрес
		// «кто и где», блок пар, остальные строки.
		center := m.systemLines(aw)

		// Левый блок — серафим: в kitty картинка (kitty-заполнители), без
		// поддержки картинок пусто (решение автора). Ширина блока резервируется
		// и до того, как картинка пришла: центральный столбик не сдвигается.
		pad := max((len(center)-len(art))/2, 0)
		for i := 0; i < len(center); i++ {
			// Одинаковый отступ у всех строк: ключи столбика — в одной
			// колонке. Серафим занимает часть отступа, остальные строки
			// просто пустеют на его ширину.
			var left string
			if j := i - pad; j >= 0 && j < len(art) {
				left = art[j] + strings.Repeat(" ", aw-lipgloss.Width(art[j]))
			} else {
				left = strings.Repeat(" ", aw)
			}
			s := left + "  " + center[i]
			if limit > 0 {
				s = ansi.Truncate(s, limit, "…")
			}
			out = append(out, s)
		}
	} else {
		// Вкладка hardware: миниатюра по центру пустого места слева
		// (место [0, aw) — ширина серафима первой вкладки), столбик
		// конфигурации пк — на том же отступе, что и строки сводки
		// (aw + два пробела). Плата растёт — картинка сжимается до
		// места маленькой платы на один сокет и не липнет к краям
		// окна (отступы, решение автора 2026-12-10); область
		// заполнителей всегда ровная и помещается.
		lines, cols := m.miniLines()
		pad := max((aw-cols)/2, 0) // миниатюра в центре места [0, aw)
		var right []string
		// Черты между блоками — как в systemLines: на смене блока,
		// не в начале и не в конце (конец занимает нижняя линия).
		prevBlock := -1
		for _, r := range m.rows {
			if r.tab != 1 || len(r.vals) == 0 {
				continue
			}
			if blk := hwBlock(r.keys[0]); blk != prevBlock {
				if prevBlock >= 0 {
					right = append(right, st.FrameLine(ruleW))
				}
				prevBlock = blk
			}
			for i, v := range r.vals {
				key := r.keys[min(i, len(r.keys)-1)]
				right = append(right, keyStyle.Render(key+":")+" "+st.Row.Render(v))
			}
		}
		// Миниатюра — по центру правых строк (решение автора): столбик
		// выше миниатюры — миниатюру опускаем на половину разницы;
		// миниатюра выше (или её нет — узкое окно, нет картинок) —
		// столбик с верха, как раньше.
		// В окне миниатюра — посередине места тела (span) по вертикали
		// (решение автора 2026-12-11): столбик бывает ниже места, и
		// тогда она не съезжает вверх вслед за ним.
		top, h := 0, len(right)
		if m.window {
			h = max(h, m.span)
		}
		if len(lines) > 0 {
			top = max((h-len(lines))/2, 0)
		}
		for i := 0; i < max(len(right), len(lines)+top); i++ {
			// Левый отступ — как у строк system: место [0, aw) занимает
			// миниатюра (если она есть), ключи столбика начинаются с
			// aw+2 на обеих вкладках.
			var left string
			if j := i - top; j >= 0 && j < len(lines) {
				left = strings.Repeat(" ", pad) + lines[j]
				left += strings.Repeat(" ", max(aw-lipgloss.Width(left), 0))
			} else {
				left = strings.Repeat(" ", aw)
			}
			s := left + "  "
			if i < len(right) {
				s += right[i]
			}
			if limit > 0 {
				s = ansi.Truncate(s, limit, "…")
			}
			out = append(out, s)
		}
	}

	// Ошибка помощника — под сводкой, на одном отступе с ключами
	// столбика обеих вкладок.
	if m.err != "" && time.Since(m.errAt) < errFor {
		out = append(out, strings.Repeat(" ", aw)+"  "+st.Error.Render(theme.GlyphError+" "+m.err))
	}
	return out
}

// systemLines — столбик первой вкладки, блоками через черту (решение
// автора): адресная строка («кто и где» слева, система · архитектура
// справа), черта, блок пар (две пары в строке, колонки выровнены),
// черта, остальные строки («ключ: значение»), разделённые чертами на
// блоки: диски, сеть (wifi и ethernet), остальное (display, battery).
// И черта, и правый текст ограничены шириной блока пар — до края
// терминала не уходят. aw — отступ серафима; на содержимое не влияет,
// серафим встаёт в рост столбика.
func (m model) systemLines(aw int) []string {
	st := m.st
	keyStyle := lipgloss.NewStyle().Foreground(st.Accent)

	// Первое значение каждого ряда — для адресной строки.
	first := m.firstValues()
	var out []string

	// Блок пар: две пары в строке, левая ячейка выровнена целиком по
	// самой широкой (pairBlock). Черта — по ширине блока, а не
	// терминала: она ограничивает содержимое, а не уходит до правого
	// края окна. Правый текст адресной строки («система · архитектура»)
	// заканчивается там же.
	pad := func(s string, n int) string {
		return s + strings.Repeat(" ", max(n-lipgloss.Width(s), 0))
	}
	pairLines, lw := m.pairBlock()
	ruleW := m.ruleWidth()
	if who := whoami(); who != "" {
		user, host, _ := strings.Cut(who, "@")
		left := keyStyle.Render(user) + st.Row.Render("@") + keyStyle.Render(host)
		var where []string
		for _, k := range []string{"os", "arch"} {
			if v := first[k]; v != "" {
				where = append(where, v)
			}
		}
		// Справа — ключ «operating system:», как у строк столбика, и
		// система · архитектура (решение автора 2026-12-11).
		right := ""
		if len(where) > 0 {
			right = keyStyle.Render("operating system:") + " " + st.Row.Render(strings.Join(where, " · "))
		}
		switch {
		case right == "":
			out = append(out, left)
		case ruleW > 0:
			gap := max(ruleW-lipgloss.Width(left)-lipgloss.Width(right), 0)
			out = append(out, left+strings.Repeat(" ", gap)+right)
		default:
			out = append(out, left+"  "+right)
		}
	}
	rule := st.FrameLine(ruleW)
	if len(pairLines) > 0 {
		out = append(out, rule)
		for _, p := range pairLines {
			out = append(out, pad(p[0], lw)+"  "+p[1])
		}
		out = append(out, rule)
	}

	// Остальные строки: «ключ: значение», как раньше. os и arch ушли
	// в адресную строку, парные ключи — в блок пар. Блоки разделены
	// чертами: диски, сеть (wifi, ethernet), остальное (display,
	// battery). Черта ставится на смене блока, но не в самом начале —
	// её роль уже играет черта под блоком пар.
	inPair := map[string]bool{
		"os": true, "arch": true,
		"kernel": true, "shell": true,
		"uptime": true, "terminal": true,
		"packages": true, "wm": true,
		"layout": true, "timezone": true,
	}
	blockOf := func(key string) int {
		switch {
		case strings.HasPrefix(key, "disk("):
			return 0 // диски
		case key == "wifi", key == "ethernet":
			return 1 // сеть
		default:
			return 2 // display, battery
		}
	}
	prevBlock := -1
	for _, r := range m.rows {
		if r.tab != 0 || len(r.vals) == 0 || inPair[r.keys[0]] {
			continue
		}
		if b := blockOf(r.keys[0]); b != prevBlock {
			if prevBlock >= 0 {
				out = append(out, rule)
			}
			prevBlock = b
		}
		for i, v := range r.vals {
			key := r.keys[min(i, len(r.keys)-1)]
			val := st.Row.Render(v)
			switch {
			case strings.HasPrefix(key, "disk("):
				val = diskValue(st, v)
			case key == "wifi", key == "ethernet":
				val = netValue(st, v)
			}
			out = append(out, keyStyle.Render(key+":")+" "+val)
		}
	}
	// Конечная черта столбика не рисуется: её место занимает линия
	// подсказок (View) — иначе внизу были бы две черты подряд.
	return out
}

// hwBlock — номер блока строки железа: черта ставится на смене блока
// (решение автора). Блоки: 0 — плата (board, bios), 1 — cpu (cpu, cpu
// freq, cpu temp), 2 — gpu, 3 — память (memory, dimm), 4 — диски
// (drives). Неизвестный ключ — блок 0: черта перед первым блоком не
// ставится, лишний разрыв не появится.
func hwBlock(key string) int {
	switch key {
	case "cpu", "cpu freq", "cpu temp":
		return 1
	case "gpu":
		return 2
	case "memory", "dimm":
		return 3
	case "drives":
		return 4
	default:
		return 0
	}
}

// firstValues — первое значение каждого ряда вкладки system, по ключу.
func (m model) firstValues() map[string]string {
	first := map[string]string{}
	for _, r := range m.rows {
		if r.tab == 0 && len(r.vals) > 0 {
			first[r.keys[0]] = r.vals[0]
		}
	}
	return first
}

// pairBlock — блок пар сводки: две пары в строке, левая ячейка
// («ключ: значение») выровнена целиком по самой широкой — правая колонка
// встаёт в одну линию. Пары без значения нет. Возвращает строки блока
// (левая, правая) и ширину левой ячейки lw.
func (m model) pairBlock() (rows [][2]string, lw int) {
	st := m.st
	keyStyle := lipgloss.NewStyle().Foreground(st.Accent)
	first := m.firstValues()
	cell := func(k string) string {
		v := first[k]
		if v == "" {
			return ""
		}
		return keyStyle.Render(k+":") + " " + st.Row.Render(v)
	}
	pairs := [][2]string{
		{"kernel", "shell"},
		{"uptime", "terminal"},
		{"packages", "wm"},
		{"layout", "timezone"},
	}
	for _, p := range pairs {
		l, r := cell(p[0]), cell(p[1])
		if l == "" && r == "" {
			continue // нет данных — нет строки
		}
		lw = max(lw, lipgloss.Width(l))
		rows = append(rows, [2]string{l, r})
	}
	return rows, lw
}

// ruleWidth — ширина черт: блока пар. Левая ячейка блока выровнена по
// самой широкой, поэтому черта — lw+2+самая широкая правая ячейка; она
// ограничивает содержимое, а не уходит до края терминала. 0 — блок пар
// пуст. Ею пользуются верхняя линия с заголовком и нижняя с подсказками.
func (m model) ruleWidth() int {
	rows, lw := m.pairBlock()
	ruleW := 0
	for _, p := range rows {
		ruleW = max(ruleW, lw+2+lipgloss.Width(p[1]))
	}
	return ruleW
}

// netState — состояние сети по слову-состоянию в значении: подключено
// или есть носитель — зелёный (Active), выключено осознанно — красный
// (Off), остальное (idle, down, неизвестное) — неактивно (Inactive).
func netState(word string) theme.State {
	switch word {
	case "connected", "up":
		return theme.Active
	case "off":
		return theme.Off
	default:
		return theme.Inactive
	}
}

// netValue — значение строки сети: «слово-состояние остаток» превращается
// в глиф состояния цветом плюс остаток текстом («● MyWiFi», «×», «○»).
// Слов-состояния из info.go: connected/idle/off (Wi-Fi через iwd),
// up/down (проводные интерфейсы).
func netValue(st theme.Styles, v string) string {
	word, rest, _ := strings.Cut(v, " ")
	s := netState(word)
	glyph := lipgloss.NewStyle().Foreground(st.Color(s)).Render(theme.Glyph(s))
	if rest == "" {
		return glyph
	}
	return glyph + " " + st.Row.Render(rest)
}

// diskValue — значение диска «61G / 76G»: текст объёма плюс шкала — 10
// ячеек 🬋 (GlyphMeter): полоса посередине высоты знака, kitty рисует её
// сама, поэтому шкала стоит ровно по центру строки. Заполнено по проценту
// (meterLit), цвет — по порогам занятого (diskZone: зелёный ниже 75 %,
// оранжевый от 75, красный от 90). Пустые ячейки — MeterOff. Значение
// без «(NN%)» — как было, просто текст.
func diskValue(st theme.Styles, v string) string {
	i := strings.LastIndex(v, "(")
	if i < 0 || !strings.HasSuffix(v, "%)") {
		return st.Row.Render(v)
	}
	pct, err := strconv.Atoi(v[i+1 : len(v)-2])
	if err != nil || pct < 0 || pct > 100 {
		return st.Row.Render(v)
	}
	lit := meterLit(pct)
	on := lipgloss.NewStyle().Foreground(st.Color(diskZone(pct)))
	off := lipgloss.NewStyle().Foreground(st.MeterOff)
	meter := on.Render(strings.Repeat(theme.GlyphMeter, lit)) +
		off.Render(strings.Repeat(theme.GlyphMeter, meterDiv-lit))
	return st.Row.Render(v[:i]) + " " + meter
}

// meterLit — сколько ячеек шкалы занято при pct процентах: по одной за
// каждые 100/meterDiv процентов, начатая ячейка уже считается занятой
// (как cloudCells в map). Округление вверх, в целых.
func meterLit(pct int) int {
	if pct <= 0 {
		return 0
	}
	return min((pct*meterDiv+99)/100, meterDiv)
}

// diskZone — состояние диска по занятому месту: пороги 75/90 — зелёный
// (Active) ниже 75 %, оранжевый (Paused) от 75, красный (Alert) от 90.
// Свои пороги, не Level: у диска «много» — от 75 %.
func diskZone(pct int) theme.State {
	switch {
	case pct >= 90:
		return theme.Alert
	case pct >= 75:
		return theme.Paused
	default:
		return theme.Active
	}
}

// meterDiv — делений в шкале занятого места.
const meterDiv = 10

// seraphimRows — строк в левом блоке: ровно столько же, сколько строк
// столбика system — серафим встаёт в рост сводки. Железо (tab: 1) не
// считается: оно на вкладке hardware.
func (m model) seraphimRows() int {
	return len(m.systemLines(0))
}

// seraphimSpec — картинка серафима под нынешний блок: cols клеток в
// ширину (без растяжения: холст серафима пропорционален блоку), rows
// строк. ok — блок ненулевой и терминал умеет картинки.
func (m model) seraphimSpec() (theme.PicSpec, bool) {
	rows := m.seraphimRows()
	if rows <= 0 || !theme.GraphicsOK() {
		return theme.PicSpec{}, false
	}
	cw, ch := cellSize()
	cols := logo.SeraphimCols(rows, cw, ch)
	key := fmt.Sprintf("%dx%d@%dx%d", cols, rows, cw, ch)
	return theme.PicSpec{Key: key, Cols: cols, Rows: rows, Draw: func() []byte {
		var b bytes.Buffer
		png.Encode(&b, logo.Seraphim(cols, cw, rows, ch))
		return b.Bytes()
	}}, true
}

// cellSize — размер клетки терминала в пикселях; терминал не сообщил —
// клетка примерно вдвое выше ширины (1×2). Переменная — чтобы тесты
// считали картинки с настоящей клеткой: под go test размера нет.
var cellSize = func() (int, int) {
	cw, ch := theme.CellSize()
	if cw <= 0 || ch <= 0 {
		return 1, 2
	}
	return cw, ch
}

// seraphimLines — левый блок: строки ячеек-заполнителей картинки (kitty)
// или пустые строки (картинок нет). Ширина aw резервируется всегда, когда
// терминал умеет картинки: центральный столбик стоит на месте.
func (m model) seraphimLines() ([]string, int) {
	rows := m.seraphimRows()
	if rows <= 0 || !theme.GraphicsOK() {
		return nil, 0
	}
	cw, ch := cellSize()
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

// miniGeom — геометрия миниатюры (miniGeomFor) в нынешнем окне: место —
// ширина серафима aw (миниатюра стоит в [0, aw), шире — столбик справа
// сдвинулся бы на её строках) и окно минус отступы miniMARG от краёв.
// Масштаб и конфигурация в ключе: два масштаба с одинаковым числом
// клеток — разные картинки.
func (m model) miniGeom() (p miniPlaced, s float64, key string) {
	cw, ch := cellSize()
	maxCols := logo.SeraphimCols(m.seraphimRows(), cw, ch)
	// Место — терминал минус отступы miniMARG от краёв, а в окне — место
	// внутри рамки: отступы там уже есть (рамка, воздух, windowPad).
	w, h := m.area()
	if !m.window {
		w, h = w-2*miniMARG, h-2*miniMARG
	} else {
		// В окне миниатюра не выше сводки: окно — по высоте вкладки
		// system, и на ней не остаётся пустот сверху и снизу.
		h = min(h, m.seraphimRows())
	}
	if m.width > 0 {
		maxCols = min(maxCols, w)
	}
	p, s = miniGeomFor(m.mini, maxCols, h, cw, ch)
	if p.cols <= 0 {
		return miniPlaced{}, 0, ""
	}
	key = fmt.Sprintf("%dx%d@%dx%d@%.4f@%v", p.cols, p.rows, cw, ch, s, m.mini)
	return p, s, key
}

// miniGeomFor — масштаб и область заполнителей с полями подписей
// (miniPlace) для места maxCols×maxRows клеток (не больше нуля — сторона
// не ограничена). Два ограничения масштаба (решение автора 2026-12-10):
// след маленькой платы на один сокет — большая плата (больше сокетов или
// комплектующих) сжимается примерно до её места; и место минус поля
// подписей. Плате остаётся меньше miniMinCols клеток — подписи прячутся.
func miniGeomFor(c MiniConfig, maxCols, maxRows, cw, ch int) (miniPlaced, float64) {
	W, H := miniSize(c)
	if W <= 0 || H <= 0 {
		return miniPlaced{}, 0
	}
	// Маленькая плата: эта же конфигурация, но на один сокет — цель
	// по месту; комплектующие остаются, меняется только число сокетов.
	ref := c
	ref.Sockets = 1
	refW, refH := miniSize(ref)
	s := miniScale(W, H, refW, refH)
	labels := miniLabels(c)
	lc, rc := miniMargins(labels)
	availW := maxCols - lc - rc
	if maxCols > 0 && availW < miniMinCols {
		labels, availW = nil, maxCols
	}
	s = min(s, miniScale(W, H, availW*cw, maxRows*ch))
	return miniPlace(c, labels, s, cw, ch), s
}

// miniSpec — картинка миниатюры под нынешнюю конфигурацию: холст ровно
// cols*cw × rows*ch (масштаб 1:1 с областью заполнителей), миниатюра
// нарисована в масштабе из miniGeom, с линиями подписей. ok — терминал
// умеет картинки.
func (m model) miniSpec() (theme.PicSpec, bool) {
	if !theme.GraphicsOK() {
		return theme.PicSpec{}, false
	}
	p, s, key := m.miniGeom()
	if p.cols <= 0 || p.rows <= 0 {
		return theme.PicSpec{}, false
	}
	cw, ch := cellSize()
	return theme.PicSpec{Key: key, Cols: p.cols, Rows: p.rows, Draw: func() []byte {
		return miniPNG(m.mini, m.st.Palette, p, cw, ch, s)
	}}, true
}

// miniLines — блок миниатюры: строки ячеек-заполнителей картинки
// миниатюры (kitty), а в клетках подписей — текст подписи; или пусто.
// Ширина — в клетках; 0 — блока нет. Пока картинка не пришла, строки
// пустые: подписи без линий не показываются.
func (m model) miniLines() ([]string, int) {
	if !theme.GraphicsOK() {
		return nil, 0
	}
	p, _, key := m.miniGeom()
	if p.cols <= 0 || p.rows <= 0 {
		return nil, 0
	}
	id := m.miniPics.View(key)
	text := lipgloss.NewStyle().Foreground(m.st.Gray[2])
	lines := make([]string, p.rows)
	if id == 0 {
		return lines, p.cols
	}
	for r := range lines {
		lines[r] = miniRow(id, r, p, text)
	}
	return lines, p.cols
}

// miniRow — строка r области миниатюры: заполнители картинки id, а в
// клетках подписей этой строки — их текст стилем text.
func miniRow(id uint32, r int, p miniPlaced, text lipgloss.Style) string {
	var row []placedLabel
	for _, l := range p.labels {
		if l.row == r {
			row = append(row, l)
		}
	}
	slices.SortFunc(row, func(a, b placedLabel) int { return a.col - b.col })
	var b strings.Builder
	at := 0
	for _, l := range row {
		b.WriteString(theme.PlaceholderCells(id, r, at, l.col))
		b.WriteString(text.Render(l.text))
		at = l.col + len(l.text)
	}
	b.WriteString(theme.PlaceholderCells(id, r, at, p.cols))
	return b.String()
}
