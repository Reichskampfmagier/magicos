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
	width     int
	st        theme.Styles
	pics      *theme.Pics // серафим у терминала (kitty-заполнители)
	miniPics  *theme.Pics // миниатюра конфигурации у терминала
	tab       int         // вкладка: 0 — system, 1 — hardware
	quit      bool
	err       string     // ошибка помощника под сводкой (обе вкладки)
	errAt     time.Time  // когда она появилась (показ errFor секунд)
	mini      MiniConfig // конфигурация миниатюры: флаг -md или кэш помощника
	miniGiven bool       // флаг задан: сводка кэша её не перекрывает
}

func newModel(mini MiniConfig, miniGiven bool) model {
	m := model{st: theme.New(true), pics: theme.NewPics(seraphimID), miniPics: theme.NewPics(miniID), mini: mini, miniGiven: miniGiven}
	// Железо миниатюры — из системы: видеокарты и накопители. Сокёты, слоты
	// и планки — из флага -md, а без флага — из кэша помощника (на сокет).
	m.mini.GPUs = len(gpus())
	m.mini.Drives = driveKinds()
	if !miniGiven {
		m.mini.Sockets, m.mini.Slots, m.mini.Sticks = perSocket(cacheSummary())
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
		return m, m.refresh()

	case dimmMsg:
		if msg.err == nil {
			m.err, m.errAt = "", time.Time{} // вышло — старая ошибка уходит
			if !m.miniGiven {
				m.mini.Sockets, m.mini.Slots, m.mini.Sticks = perSocket(cacheSummary())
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

	// Верхняя строка: имя утилиты и вкладки, выбранная — инверсией.
	// Одинакова на обеих вкладках: переключение видно там, где стоишь.
	top := st.Dim.Render("superfetch · ") +
		st.TabName("system", m.tab == 0) + " " + st.TabName("hardware", m.tab == 1)
	if m.width > 0 {
		top = ansi.Truncate(top, m.width, "…")
	}

	var b strings.Builder
	b.WriteString(top + "\n")

	// Ключ столбика — акцентом, значение ярче: одинаково на обеих
	// вкладках (system — сводка, hardware — конфигурация пк).
	keyStyle := lipgloss.NewStyle().Foreground(st.Accent)
	// Левый блок (серафим) и его ширина aw — отступ столбиков обеих
	// вкладок: строки железа встают на тот же отступ, что и строки
	// сводки (aw + два пробела).
	art, aw := m.seraphimLines()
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
			if m.width > 0 {
				s = ansi.Truncate(s, m.width, "…")
			}
			b.WriteString(s + "\n")
		}
	} else {
		// Вкладка hardware: миниатюра по центру пустого места слева
		// (место [0, aw) — ширина серафима первой вкладки), столбик
		// конфигурации пк — на том же отступе, что и строки сводки
		// (aw + два пробела). Узкое окно — миниатюра прячется (то же
		// правило, что у сводки: область заполнителей не должна выходить
		// рваной, иначе kitty рисует картинку распадком).
		lines, cols := m.miniBlock()
		pad := max((aw-cols)/2, 0) // миниатюра в центре места [0, aw)
		var right []string
		for _, r := range m.rows {
			if r.tab != 1 {
				continue
			}
			for i, v := range r.vals {
				key := r.keys[min(i, len(r.keys)-1)]
				right = append(right, keyStyle.Render(key+":")+" "+st.Row.Render(v))
			}
		}
		for i := 0; i < max(len(lines), len(right)); i++ {
			// Левый отступ — как у строк system: место [0, aw) занимает
			// миниатюра (если она есть), ключи столбика начинаются с
			// aw+2 на обеих вкладках.
			var left string
			if i < len(lines) {
				left = strings.Repeat(" ", pad) + lines[i]
				left += strings.Repeat(" ", max(aw-lipgloss.Width(left), 0))
			} else {
				left = strings.Repeat(" ", aw)
			}
			s := left + "  "
			if i < len(right) {
				s += right[i]
			}
			if m.width > 0 {
				s = ansi.Truncate(s, m.width, "…")
			}
			b.WriteString(s + "\n")
		}
	}

	// Ошибка помощника и подсказка клавиш — под сводкой, на одном
	// отступе с ключами столбика обеих вкладок (aw + два пробела).
	indent := strings.Repeat(" ", aw) + "  "
	if m.err != "" && time.Since(m.errAt) < errFor {
		b.WriteString(indent + st.Error.Render(theme.GlyphError+" "+m.err) + "\n")
	}
	hints := []theme.KeyHint{{Key: "←→", Do: "tabs"}, {Key: "q", Do: "quit"}}
	b.WriteString(indent + st.Hint.Render(theme.HintLine(hints)))
	b.WriteString(theme.Gap()) // окно чуть выше низа терминала

	v := tea.NewView(b.String())
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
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

	// Первое значение каждого ряда — для адресной строки и блока пар.
	first := map[string]string{}
	for _, r := range m.rows {
		if r.tab == 0 && len(r.vals) > 0 {
			first[r.keys[0]] = r.vals[0]
		}
	}
	var out []string

	// Блок пар: две пары в строке. Левая ячейка («ключ: значение»)
	// выровнена целиком по самой широкой — правая колонка встала в
	// одну линию (как показания wifi, только значение тоже в колонке).
	// Пары без значения нет.
	pad := func(s string, n int) string {
		return s + strings.Repeat(" ", max(n-lipgloss.Width(s), 0))
	}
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
	var pairLines [][2]string
	lw := 0
	for _, p := range pairs {
		l, r := cell(p[0]), cell(p[1])
		if l == "" && r == "" {
			continue // нет данных — нет строки
		}
		lw = max(lw, lipgloss.Width(l))
		pairLines = append(pairLines, [2]string{l, r})
	}
	// Черта — по ширине блока пар, а не терминала: она ограничивает
	// содержимое, а не уходит до правого края окна. Правый текст
	// адресной строки («система · архитектура») заканчивается там же.
	// Ширина строки блока — lw+2+правая ячейка: левая ячейка в строке
	// добита до lw, а не своей настоящей ширины.
	ruleW := 0
	for _, p := range pairLines {
		ruleW = max(ruleW, lw+2+lipgloss.Width(p[1]))
	}
	if who := whoami(); who != "" {
		user, host, _ := strings.Cut(who, "@")
		left := keyStyle.Render(user) + st.Row.Render("@") + keyStyle.Render(host)
		var where []string
		for _, k := range []string{"os", "arch"} {
			if v := first[k]; v != "" {
				where = append(where, v)
			}
		}
		right := st.Row.Render(strings.Join(where, " · "))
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
	if prevBlock >= 0 {
		out = append(out, rule)
	}
	return out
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

// miniSpec — картинка миниатюры под нынешнюю конфигурацию: холст ровно
// cols*cw × rows*ch (масштаб 1:1 с областью заполнителей). ok — терминал
// умеет картинки.
func (m model) miniSpec() (theme.PicSpec, bool) {
	if !theme.GraphicsOK() {
		return theme.PicSpec{}, false
	}
	cw, ch := theme.CellSize()
	if cw <= 0 || ch <= 0 {
		cw, ch = 1, 2
	}
	W, H := miniSize(m.mini)
	if W <= 0 || H <= 0 {
		return theme.PicSpec{}, false
	}
	cols := (W + cw - 1) / cw
	rows := (H + ch - 1) / ch
	key := fmt.Sprintf("%dx%d@%dx%d", cols, rows, cw, ch)
	return theme.PicSpec{Key: key, Cols: cols, Rows: rows, Draw: func() []byte {
		return miniPNG(m.mini, m.st.Palette, cols*cw, rows*ch)
	}}, true
}

// miniBlock — блок миниатюры с учётом ширины окна: в узком окне она
// прячется. Иначе область заполнителей миниатюры выходит рваной (строки
// обрезаются по-разному) и kitty рисует картинку распадком.
func (m model) miniBlock() ([]string, int) {
	lines, cols := m.miniLines()
	if m.width > 0 && cols > 0 && m.width < cols {
		return nil, 0
	}
	return lines, cols
}

// miniLines — блок миниатюры: строки ячеек-заполнителей картинки миниатюры
// (kitty) или пусто. miniCols — ширина в клетках; 0 — блока нет.
func (m model) miniLines() ([]string, int) {
	if !theme.GraphicsOK() {
		return nil, 0
	}
	cw, ch := theme.CellSize()
	if cw <= 0 || ch <= 0 {
		cw, ch = 1, 2
	}
	W, H := miniSize(m.mini)
	if W <= 0 || H <= 0 {
		return nil, 0
	}
	cols := (W + cw - 1) / cw
	rows := (H + ch - 1) / ch
	id := m.miniPics.View(fmt.Sprintf("%dx%d@%dx%d", cols, rows, cw, ch))
	lines := make([]string, rows)
	for r := range lines {
		if id != 0 {
			lines[r] = theme.PlaceholderRow(id, r, cols)
		}
	}
	return lines, cols
}
