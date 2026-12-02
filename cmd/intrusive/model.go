package main

import (
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// PollEvery — как часто перечитывать состояние: отсчёт eye-saver идёт
// по секундам.
const PollEvery = time.Second

// cursorNextday — курсор на nextday protection (в верхнем блоке); 0 и
// дальше — строки текущей вкладки (tabRows).
const cursorNextday = -1

type (
	pulseMsg time.Time
	pollMsg  struct{}
	gammaMsg struct {
		g   gammaSetter
		err error
	}
)

type model struct {
	b    backend
	snap snapshot
	err  string // последнее действие не удалось; "" — всё хорошо

	tab    helper
	cursor int
	field  *field // правится промежуток; nil — нет

	previewing int         // температура предпросмотра, которая сейчас записана; 0 — нет
	gamma      gammaSetter // гамма экранов на время предпросмотра; nil — не держим
	gammaTemp  int         // что сейчас стоит в gamma
	opening    bool        // гамма открывается (ждём, пока wlsunset её отпустит)

	help     bool // h зажата: подсказки сеткой (если строкой не влезли)
	releases bool // терминал сообщает об отпускании клавиш

	width   int
	st      theme.Styles
	now     time.Time
	ticking bool // идёт таймер мигания
	quit    bool
}

func newModel(b backend) model {
	m := model{b: b, st: theme.New(true), now: time.Now()}
	m.reload()
	return m
}

// reload перечитывает состояние; ошибка — в линию вкладок.
func (m *model) reload() {
	s, err := m.b.load()
	m.snap = s
	if err != nil {
		m.err = err.Error()
	}
}

func poll() tea.Cmd { return tea.Tick(PollEvery, func(time.Time) tea.Msg { return pollMsg{} }) }

func (m model) Init() tea.Cmd { return tea.Batch(tea.RequestBackgroundColor, poll(), m.tick()) }

// animating — нужен ли таймер мигания: что-то требует действия (красное
// мигает) или правится промежуток (мигает блок цифр).
func (m model) animating() bool { return len(m.snap.actions) > 0 || m.field != nil }

func (m *model) tick() tea.Cmd {
	if m.ticking || !m.animating() {
		return nil
	}
	m.ticking = true
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.IsDark(), msg.Color)
	case tea.WindowSizeMsg:
		m.width = msg.Width
	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()
	case pulseMsg:
		m.now, m.ticking = time.Time(msg), false
	case pollMsg:
		m.reload()
		m.now = time.Now()
		return m, tea.Batch(poll(), m.tick(), m.syncPreview(true))
	case tea.KeyReleaseMsg:
		if m.help && m.releases && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
		}
	case tea.KeyPressMsg:
		mm, cmd := m.key(msg)
		m = mm.(model)
		return m, tea.Batch(cmd, m.tick(), m.syncPreview(false))
	case gammaMsg:
		m.opening = false
		if msg.err != nil {
			m.err = "preview: " + msg.err.Error()
			return m, m.tick()
		}
		m.gamma, m.gammaTemp = msg.g, 0
		return m, tea.Batch(m.tick(), m.syncPreview(false))
	}
	return m, m.tick()
}

// wantPreview — какую температуру показывать на экране: пока в строке
// night light выбрана температура (и в ней не меньше предела); 0 — никакую.
func (m model) wantPreview() int {
	f := m.field
	if m.quit || f == nil || f.row != rNight || f.cur().name != tempCellName {
		return 0
	}
	if t := f.v[f.cell]; t >= f.cur().min {
		return t
	}
	return 0
}

// syncPreview включает, меняет или убирает предпросмотр температуры.
// Файл предпросмотра останавливает wlsunset в графическом слое (refresh —
// переписать его и без перемены: раз в секунду, иначе запись устареет).
// Саму температуру ставит intrusive: берёт гамму экранов, когда wlsunset
// её отпустит, и дальше меняет на месте — без мигания.
func (m *model) syncPreview(refresh bool) tea.Cmd {
	t := m.wantPreview()
	if t != m.previewing || (refresh && t > 0) {
		if err := m.b.preview(t); err != nil {
			m.err = err.Error()
		}
		m.previewing = t
	}
	switch {
	case t == 0 && m.gamma != nil:
		m.gamma.Close() // экраны — к обычной, дальше снова wlsunset
		m.gamma, m.gammaTemp = nil, 0
	case t > 0 && m.gamma != nil && t != m.gammaTemp:
		if err := m.gamma.Set(t); err != nil {
			m.err = "preview: " + err.Error()
		}
		m.gammaTemp = t
	case t > 0 && m.gamma == nil && !m.opening:
		m.opening = true
		b := m.b
		return func() tea.Msg { g, err := b.openGamma(); return gammaMsg{g, err} }
	}
	return nil
}

// row — строка под курсором; ok — курсор на строке вкладки.
func (m model) row() (rowID, bool) {
	rows := tabRows(m.tab)
	if m.cursor < 0 || m.cursor >= len(rows) {
		return 0, false
	}
	return rows[m.cursor], true
}

func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if k == "ctrl+c" {
		m.quit = true
		m.syncPreview(false) // экран — обратно (gamma закрывается сразу)
		return m, tea.Quit
	}
	if m.field != nil {
		return m.fieldKey(k)
	}
	switch k {
	case "q", "esc", "backspace": // вне полей Backspace — то же, что Esc
		m.quit = true
		return m, tea.Quit
	case "h":
		m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
		return m, nil
	}
	m.err = ""
	switch k {
	case "up", "k":
		m.cursor = max(m.cursor-1, cursorNextday)
	case "down", "j":
		m.cursor = min(m.cursor+1, len(tabRows(m.tab))-1)
	case "left":
		m.setTab((m.tab + nHelpers - 1) % nHelpers)
	case "right":
		m.setTab((m.tab + 1) % nHelpers)
	case "1", "2", "3":
		m.setTab(helper(k[0] - '1'))
	case "enter", "f":
		return m.act()
	}
	return m, nil
}

// setTab — другая вкладка; курсор остаётся на nextday или встаёт на
// последнюю строку, если на новой вкладке строк меньше.
func (m *model) setTab(h helper) {
	m.tab = h
	m.cursor = min(m.cursor, len(tabRows(h))-1)
}

// act — Enter (или F) на строке: переключатель — сразу, без вопроса
// (ничего не теряется); строка со значениями — править в строке.
func (m model) act() (tea.Model, tea.Cmd) {
	c := m.snap.conf
	if m.cursor == cursorNextday {
		c.Nextday = !c.Nextday
		return m.save(c)
	}
	r, ok := m.row()
	if !ok {
		return m, nil
	}
	switch r {
	case rEnabled:
		c.setEnabled(m.tab, !c.enabled(m.tab))
	case rCancel:
		c.SleepSaver.LockLogout = !c.SleepSaver.LockLogout
	case rSilent:
		c.NeugierGuard.Silent = !c.NeugierGuard.Silent
	default:
		m.field = newField(r, values(r, m.snap))
		return m, nil
	}
	return m.save(c)
}

func (m model) save(c settings) (tea.Model, tea.Cmd) {
	if err := m.b.save(c); err != nil {
		m.err = err.Error()
		return m, nil
	}
	m.reload()
	return m, nil
}

// fieldKey — клавиши, пока правится промежуток.
func (m model) fieldKey(k string) (tea.Model, tea.Cmd) {
	f := m.field
	switch k {
	case "esc", "backspace", "q":
		m.field = nil // предпросмотр уберёт syncPreview
	case "left":
		f.move(-1)
	case "right":
		f.move(+1)
	case "up", "k":
		f.step(+1)
	case "down", "j":
		f.step(-1)
	case "-", "minus":
		f.setSign(true)
	case "+", "=", "shift+=", "plus", "equal":
		f.setSign(false)
	case "enter", "f":
		c := m.snap.conf
		bed, err := apply(f.row, f.v, &c)
		if err == nil && bed >= 0 {
			err = m.b.setBed(bed) // время отхода ко сну хранит clock
			if err == nil {
				m.field, m.err = nil, ""
				m.reload()
				return m, nil
			}
		}
		if err != nil {
			m.err = err.Error()
			return m, nil
		}
		m.field, m.err = nil, ""
		return m.save(c)
	default:
		if len(k) == 1 && k[0] >= '0' && k[0] <= '9' {
			f.digit(int(k[0] - '0'))
		}
	}
	return m, nil
}

// hints — подсказки клавиш.
func (m model) hints() []theme.KeyHint {
	if m.field != nil {
		value := "↑↓ 0-9"
		if m.field.cur().kind != cNum {
			value = "↑↓"
			if m.field.cur().kind == cSign {
				value = "↑↓ -+"
			}
		}
		return []theme.KeyHint{
			{Key: "←→", Do: "field"}, {Key: value, Do: "value"},
			{Key: "enter", Do: "save"}, {Key: "esc", Do: "cancel"},
		}
	}
	do := "on/off"
	if r, ok := m.row(); ok && !toggleOnly(r) {
		do = "edit"
	}
	return []theme.KeyHint{
		{Key: "↑↓", Do: "select"},
		{Key: "enter", Do: do},
		{Key: "←→ 1-" + strconv.Itoa(int(nHelpers)), Do: "tabs"},
		{Key: "q", Do: "quit"},
	}
}

func (m model) View() tea.View {
	v := tea.NewView("") // при выходе — пустой кадр: блок стирается, как в mnt
	if !m.quit {
		v = tea.NewView(render(screen{
			st: m.st, now: m.now, snap: m.snap, err: m.err, tab: m.tab, cursor: m.cursor,
			field: m.field, width: m.width, hints: m.hints(), help: m.help,
		}))
	}
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}
