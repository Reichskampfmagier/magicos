package main

import (
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// row — одна строка списка: раздел (или флешка без разделов).
type row struct {
	depth int
	dev   device
	disk  device // диск целиком, на котором лежит раздел (для извлечения)
}

// buildRows раскладывает дерево устройств в плоский список строк.
// В список попадают только съёмные диски и на них — только то, что можно
// смонтировать. Заголовков дисков нет: строка — это сама флешка.
func buildRows(devs []device) []row {
	var rows []row
	var disk device
	var walk func(d device, depth int)
	walk = func(d device, depth int) {
		if d.mountable() {
			rows = append(rows, row{depth: depth, dev: d, disk: disk})
		}
		for _, c := range d.Children {
			walk(c, depth+1)
		}
	}
	for _, d := range devs {
		disk = d
		if !d.external() {
			continue // встроенные диски — не задача mnt
		}
		walk(d, 0)
	}
	return rows
}

// action — что делаем с устройством.
type action int

const (
	actNone   action = iota
	actToggle        // F: смонтировать или отмонтировать раздел
	actEject         // X: безопасно извлечь диск целиком
)

// question — вопрос, ждущий подтверждения у строки.
type question struct {
	path string
	act  action
}

// Сообщения от фоновых действий.
type (
	opDoneMsg struct {
		target  string   // строка, на которой нажали
		paths   []string // строки, к которым относилось действие
		act     action
		mounted bool   // для actToggle: true — монтировали
		where   string // куда смонтировано
		err     error
		devs    []device // свежий список устройств после действия
		loadErr error
	}
	pulseMsg time.Time
	usageMsg map[string][]string // точка монтирования → процессы
	scanMsg  struct{}
	listMsg  struct{}
	devsMsg  struct {
		devs []device
		err  error
	}
)

const (
	// UsageEvery — как часто проверять, не занята ли флешка процессами.
	UsageEvery = time.Second
	// ListEvery — как часто перечитывать список устройств, чтобы
	// вставленная флешка появилась, а вынутая исчезла.
	ListEvery = 2 * time.Second
)

// refresh перечитывает список устройств в фоне.
func refresh() tea.Cmd {
	return tea.Tick(ListEvery, func(time.Time) tea.Msg { return listMsg{} })
}

type model struct {
	rows   []row
	cursor int // индекс в rows; -1 — выбрать нечего
	width  int
	st     theme.Styles
	quit   bool

	running map[string]bool        // устройства, с которыми идёт действие
	failed  map[string]theme.State // устройства, где действие не удалось
	status  string                 // строка под списком
	statusS theme.State            // её состояние (цвет)
	confirm question               // вопрос «mount?» / «eject?» у строки
	users   map[string][]string    // устройство → процессы, которые его держат
	ticking bool                   // идёт ли таймер мигания
	now     time.Time
}

func newModel(devs []device) model {
	m := model{
		rows:    buildRows(devs),
		cursor:  -1,
		st:      theme.New(true),
		running: map[string]bool{},
		failed:  map[string]theme.State{},
	}
	m.cursor = m.next(-1, +1)
	return m
}

// next — соседняя строка в направлении dir. У края списка курсор
// остаётся на месте; если список пуст — -1.
func (m model) next(from, dir int) int {
	if len(m.rows) == 0 {
		return -1
	}
	return min(max(from+dir, 0), len(m.rows)-1)
}

// diskRows — пути всех строк-разделов на том же диске, что и строка r.
func (m model) diskRows(r row) []string {
	var res []string
	for _, x := range m.rows {
		if x.disk.Path == r.disk.Path {
			res = append(res, x.dev.Path)
		}
	}
	return res
}

// diskMounted — смонтирован ли хоть один раздел на диске строки r.
func diskMounted(d device) bool {
	if d.mounted() {
		return true
	}
	for _, c := range d.Children {
		if diskMounted(c) {
			return true
		}
	}
	return false
}

// canEject — извлечь можно только флешку, на которой ничего не смонтировано
// и с которой сейчас ничего не происходит.
func (m model) canEject(r row) bool {
	return !diskMounted(r.disk) && !m.blocked(m.diskRows(r))
}

// blocked — с устройством нельзя ничего делать: действие уже идёт
// или его держат процессы.
func (m model) blocked(paths []string) bool {
	for _, p := range paths {
		if m.running[p] || len(m.users[p]) > 0 {
			return true
		}
	}
	return false
}

// state — состояние строки: идёт действие, ошибка или смонтировано/нет.
func (m model) state(d device) theme.State {
	switch {
	case m.running[d.Path]:
		return theme.Progress
	case m.failed[d.Path] != theme.Inactive:
		return m.failed[d.Path]
	case len(m.users[d.Path]) > 0:
		return theme.Busy
	case d.mounted():
		return theme.Active
	default:
		return theme.Inactive
	}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.scan(), refresh())
}

// scan проверяет в фоне, какие процессы держат смонтированные флешки.
func (m model) scan() tea.Cmd {
	var mounts []string
	for _, r := range m.rows {
		mounts = append(mounts, r.dev.mounts()...)
	}
	return func() tea.Msg { return usageMsg(usage(mounts)) }
}

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) }) // по часам: переключения мигания — ровно в кадр
}

// run выполняет действие в фоне.
func run(act action, r row, paths []string) tea.Cmd {
	return func() tea.Msg {
		msg := opDoneMsg{target: r.dev.Path, paths: paths, act: act}
		switch act {
		case actToggle:
			msg.mounted = !r.dev.mounted()
			if msg.mounted {
				msg.where, msg.err = mount(r.dev.Path)
			} else {
				msg.err = unmount(r.dev.Path)
			}
		case actEject:
			msg.err = eject(r.disk)
		}
		msg.devs, msg.loadErr = loadDevices()
		return msg
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.IsDark(), msg.Color)

	case tea.WindowSizeMsg:
		m.width = msg.Width

	case pulseMsg:
		m.now = time.Time(msg)
		if len(m.running) == 0 {
			m.ticking = false
			return m, nil
		}
		return m, pulse()

	case usageMsg:
		m.users = map[string][]string{}
		for _, r := range m.rows {
			for _, mp := range r.dev.mounts() {
				m.users[r.dev.Path] = append(m.users[r.dev.Path], msg[mp]...)
			}
		}
		if m.confirm.act != actNone && m.cursor >= 0 && m.blocked(m.confirmPaths()) {
			m.confirm = question{} // пока спрашивали, флешку заняли
		}
		return m, tea.Tick(UsageEvery, func(time.Time) tea.Msg { return scanMsg{} })

	case scanMsg:
		return m, m.scan()

	case listMsg:
		return m, func() tea.Msg {
			devs, err := loadDevices()
			return devsMsg{devs, err}
		}

	case devsMsg:
		if msg.err == nil {
			m.reload(msg.devs)
		}
		return m, refresh()

	case opDoneMsg:
		for _, p := range msg.paths {
			delete(m.running, p)
			delete(m.failed, p)
		}
		switch {
		case msg.err != nil:
			m.statusS, m.status = describe(msg.err)
			for _, p := range msg.paths {
				m.failed[p] = m.statusS
			}
		case msg.act == actEject:
			m.statusS, m.status = theme.Inactive, "ejected · safe to remove"
		case msg.mounted:
			m.statusS, m.status = theme.Active, "mounted · "+msg.where
		default:
			m.statusS, m.status = theme.Inactive, "unmounted"
		}
		if msg.loadErr == nil {
			m.reload(msg.devs)
		}
		// Итог показываем, только если курсор всё ещё на этой флешке
		// или её уже нет (извлечена). Ушли на другую — итог не нужен.
		if m.cursor >= 0 && m.rows[m.cursor].dev.Path != msg.target && m.has(msg.target) {
			m.status = ""
		}

	case tea.KeyPressMsg:
		k := theme.Key(msg)
		if k == "backspace" {
			k = "esc" // Backspace — то же, что Esc
		}
		switch k {
		case "esc":
			if m.confirm.act != actNone {
				m.confirm = question{} // Esc сначала отменяет вопрос
				break
			}
			m.quit = true
			return m, tea.Quit
		case "q", "ctrl+c":
			m.quit = true
			return m, tea.Quit
		case "up", "k":
			m.move(-1)
		case "down", "j":
			m.move(+1)
		case "enter":
			if m.confirm.act != actNone {
				return m.ask(m.confirm.act) // Enter только подтверждает вопрос
			}
		case "f":
			if m.confirm.act == actToggle {
				return m, nil // вопрос уже стоит: подтверждает Enter
			}
			return m.ask(actToggle)
		case "x":
			if m.confirm.act == actEject {
				return m, nil // вопрос уже стоит: подтверждает Enter
			}
			return m.ask(actEject)
		}
	}
	return m, nil
}

// move двигает курсор. Любая стрелка снимает вопрос и убирает итог
// прошлого действия (ejected, mounted · … и т. д.).
func (m *model) move(dir int) {
	m.confirm = question{}
	m.status = ""
	if m.cursor >= 0 {
		m.cursor = m.next(m.cursor, dir)
	}
}

// has — есть ли устройство в списке.
func (m model) has(path string) bool {
	for _, r := range m.rows {
		if r.dev.Path == path {
			return true
		}
	}
	return false
}

// confirmPaths — строки, которых касается текущий вопрос.
func (m model) confirmPaths() []string {
	for _, r := range m.rows {
		if r.dev.Path != m.confirm.path {
			continue
		}
		if m.confirm.act == actEject {
			return m.diskRows(r)
		}
		return []string{r.dev.Path}
	}
	return nil
}

// ask — клавиша действия (F — смонтировать или отмонтировать, X —
// извлечь) задаёт вопрос у строки, Enter (ask с тем же действием)
// выполняет его. Действие — не Enter: двойное нажатие ничего не делает
// без подтверждения.
func (m model) ask(act action) (tea.Model, tea.Cmd) {
	if m.cursor < 0 {
		return m, nil
	}
	r := m.rows[m.cursor]
	paths := []string{r.dev.Path}
	if act == actEject {
		paths = m.diskRows(r)
	}
	if m.blocked(paths) || (act == actEject && !m.canEject(r)) {
		return m, nil // действие уже идёт, флешка занята или смонтирована
	}
	if m.confirm != (question{r.dev.Path, act}) {
		m.confirm = question{r.dev.Path, act}
		m.status = ""
		return m, nil
	}

	m.confirm = question{}
	for _, p := range paths {
		m.running[p] = true
		delete(m.failed, p)
	}
	m.statusS = theme.Progress
	switch {
	case act == actEject:
		m.status = "ejecting…"
	case r.dev.mounted():
		m.status = "unmounting…"
	default:
		m.status = "mounting…"
	}
	cmds := []tea.Cmd{run(act, r, paths)}
	if !m.ticking {
		m.ticking = true
		m.now = time.Now()
		cmds = append(cmds, pulse())
	}
	return m, tea.Batch(cmds...)
}

// reload подставляет свежий список устройств, оставляя курсор на том же
// устройстве, если оно ещё есть.
func (m *model) reload(devs []device) {
	path := ""
	if m.cursor >= 0 {
		path = m.rows[m.cursor].dev.Path
	}
	m.rows = buildRows(devs)
	m.cursor = m.next(-1, +1)
	present := map[string]bool{}
	for i, r := range m.rows {
		present[r.dev.Path] = true
		if r.dev.Path == path {
			m.cursor = i
		}
	}
	// Флешку вынули — забываем вопрос и ошибку, относившиеся к ней.
	if !present[m.confirm.path] {
		m.confirm = question{}
	}
	for p := range m.failed {
		if !present[p] {
			delete(m.failed, p)
		}
	}
}

// Колонки раздела: имя, размер, ФС, метка, точка монтирования.
func cells(r row) [5]string {
	d := r.dev
	mp := ""
	if ms := d.mounts(); len(ms) > 0 {
		mp = ms[0]
		if len(ms) > 1 {
			mp += " +" + strconv.Itoa(len(ms)-1)
		}
	}
	name := strings.Repeat("  ", max(r.depth-1, 0)) + d.Name // разделы — без отступа, вложенные (LUKS) — с отступом
	return [5]string{name, humanSize(d.Size), str(d.FSType), str(d.Label), mp}
}

func (m model) View() tea.View {
	if m.quit {
		v := tea.NewView("") // пустой кадр — меню стирается
		v.KeyboardEnhancements = theme.Keyboard
		return v
	}
	st := m.st.Pulse(m.now)

	// Ширина колонок — по самой широкой ячейке.
	var w [5]int
	for _, r := range m.rows {
		for i, c := range cells(r) {
			w[i] = max(w[i], lipgloss.Width(c))
		}
	}
	// Общая ширина колонок — чтобы фон под курсором был одной длины
	// у всех строк.
	full := 2 * (len(w) - 1)
	for _, x := range w {
		full += x
	}

	var b strings.Builder
	line := func(s string) {
		if m.width > 0 {
			s = ansi.Truncate(s, m.width, "…")
		}
		b.WriteString(s + "\n")
	}

	for i, r := range m.rows {
		state := m.state(r.dev)

		c := cells(r)
		cols := make([]string, len(c))
		for j := range c {
			pad := w[j] - lipgloss.Width(c[j])
			if j == 1 { // размер — по правому краю
				cols[j] = strings.Repeat(" ", pad) + c[j]
			} else {
				cols[j] = c[j] + strings.Repeat(" ", pad)
			}
		}
		text := strings.Join(cols, "  ")

		if i == m.cursor {
			// Фон — от курсора до конца самой длинной строки, с полем справа.
			hl := st.Highlight(state)
			l := st.Cursor.Render(theme.GlyphCursor) + hl.Render(" ") +
				st.GlyphOn(state) + hl.Render(" "+text+strings.Repeat(" ", full-lipgloss.Width(text))+" ")
			if m.confirm.path == r.dev.Path {
				// mount? — зелёный (станет активным), unmount? и eject? —
				// оранжевые (запустят процесс). Берём m.st: вопрос не мигает.
				q, c := "mount?", theme.Active
				switch {
				case m.confirm.act == actEject:
					q, c = "eject?", theme.Progress
				case r.dev.mounted():
					q, c = "unmount?", theme.Progress
				}
				l += " " + m.st.Chip(c, q)
			} else if users := m.users[r.dev.Path]; len(users) > 0 && state == theme.Busy {
				l += " " + m.st.Chip(theme.Busy, "busy · "+strings.Join(users, ", "))
			}
			line(l)
		} else {
			line("  " + st.Glyph(state) + " " + st.Row.Render(strings.TrimRight(text, " ")))
		}
	}

	if m.cursor < 0 {
		line("  " + st.Dim.Render("nothing to mount"))
	}
	if m.status != "" {
		s := st.Dim
		switch m.statusS {
		case theme.Busy, theme.Error, theme.Progress:
			s = lipgloss.NewStyle().Foreground(st.Color(m.statusS))
		}
		line("  " + s.Render(m.status))
	}

	hint := "↑↓ move · q quit"
	switch {
	case m.confirm.act == actToggle:
		hint = "enter confirm · esc cancel"
	case m.confirm.act == actEject:
		hint = "enter confirm · esc cancel"
	case m.cursor >= 0:
		r := m.rows[m.cursor]
		var acts []string
		if !m.blocked([]string{r.dev.Path}) {
			if r.dev.mounted() {
				acts = append(acts, "f unmount")
			} else {
				acts = append(acts, "f mount")
			}
		}
		if m.canEject(r) {
			acts = append(acts, "x eject")
		}
		hint = strings.Join(append(append([]string{"↑↓ move"}, acts...), "q quit"), " · ")
	}
	b.WriteString("  " + st.Hint.Render(hint))
	b.WriteString(theme.Gap()) // окно чуть выше низа терминала
	v := tea.NewView(b.String())
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}
