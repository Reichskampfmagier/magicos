package main

import (
	"os/exec"
	"slices"
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// Сообщения.
type (
	// kbdMsg — sway сообщил о смене раскладки.
	kbdMsg struct {
		k  swayKeyboard
		ch <-chan swayEvent
	}
	// appliedMsg — команда sway выполнена (k — раскладки после неё).
	appliedMsg struct {
		prev []layout // список до изменения: вернуть, если sway отказал
		err  error
		k    swayKeyboard
		kerr error
	}
	pulseMsg time.Time
)

// PickRows — сколько строк видно в списке «add layout».
const PickRows = 8

// picker — выбор раскладки для добавления: поле поиска и список.
type picker struct {
	query  []rune
	sel    int // выбранная строка среди найденных
	off    int // первая видимая строка
	picked time.Time
}

type model struct {
	cat []layout // все раскладки xkeyboard-config
	ls  []layout // свои раскладки, по порядку
	// active — какая из ls включена; -1 — неизвестно.
	active int

	cursor  int  // -1 — строка radial menu, иначе номер раскладки
	radial  bool // смена раскладки круговым меню
	infield bool // подпись раскладки прямо в поле ввода
	ask     int  // строка с вопросом «remove?»; -1 — вопроса нет
	add     *picker
	busy    bool // sway выполняет команду

	status string // строка под списком
	isErr  bool   // status — ошибка

	st       theme.Styles
	width    int
	now      time.Time
	ticking  bool
	help     bool // h зажата
	releases bool // терминал сообщает об отпускании клавиш
	quit     bool
	events   <-chan swayEvent
}

// Строки настроек над списком: курсор на них — отрицательный.
const (
	rowRadial  = -2 // radial menu
	rowInfield = -1 // in-field hint
)

func newModel(cat, ls []layout, k swayKeyboard, radial, infield bool, events <-chan swayEvent) model {
	m := model{
		cat: cat, ls: ls, active: -1, radial: radial, infield: infield, ask: -1,
		st: theme.New(true), events: events, now: time.Now(),
	}
	m.sync(k)
	m.cursor = max(m.active, 0)
	if len(ls) == 0 {
		m.cursor = rowRadial
	}
	return m
}

// sync берёт у sway, какая раскладка включена. Если раскладок у sway
// столько же, сколько в списке, номер совпадает с нашим.
func (m *model) sync(k swayKeyboard) {
	m.active = -1
	if len(k.Names) == len(m.ls) && k.Active >= 0 && k.Active < len(m.ls) {
		m.active = k.Active
	}
}

// wait — ждать следующего сообщения sway о раскладке.
func wait(ch <-chan swayEvent) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		for ev := range ch {
			if k, ok := ev.keyboard(); ok {
				return kbdMsg{k, ch}
			}
		}
		return nil // sway закрыл поток: дальше без слежения
	}
}

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

// animating — есть ли что-то мигающее: идёт команда или открыт поиск
// (место ввода гаснет раз в секунду).
func (m model) animating() bool { return m.busy || m.add != nil }

// tick запускает мигание, если оно нужно и ещё не идёт.
func (m *model) tick() tea.Cmd {
	if m.ticking || !m.animating() {
		return nil
	}
	m.ticking, m.now = true, time.Now()
	return pulse()
}

func (m model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, wait(m.events))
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
		m.now = time.Time(msg)
		if !m.animating() {
			m.ticking = false
			return m, nil
		}
		return m, pulse()

	case kbdMsg:
		if !m.busy { // пока идёт своя команда, промежуточные раскладки не в счёт
			m.sync(msg.k)
		}
		return m, wait(msg.ch)

	case appliedMsg:
		m.busy = false
		if msg.err != nil {
			if msg.prev != nil {
				m.ls = msg.prev
				m.cursor = min(m.cursor, len(m.ls)-1)
			}
			m.status, m.isErr = msg.err.Error(), true
		}
		if msg.kerr == nil {
			m.sync(msg.k)
		}

	case tea.KeyReleaseMsg:
		if m.help && m.releases && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
		}

	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if k == "ctrl+c" {
		return m.exit()
	}
	if m.add != nil {
		return m.pickKey(msg, k)
	}
	if k == "backspace" {
		k = "esc" // вне текстовых полей Backspace — то же, что Esc
	}
	m.status, m.isErr = "", false

	// Вопрос «remove?» подтверждает только Enter; повторное X ничего не
	// меняет, любая другая клавиша снимает вопрос.
	if m.ask >= 0 {
		ask := m.ask
		switch k {
		case "x":
			return m, nil
		case "enter":
			m.ask = -1
			return m.remove(ask)
		}
		m.ask = -1
		if k == "esc" {
			return m, nil
		}
	}

	switch k {
	case "esc", "q":
		return m.exit()
	case "h":
		m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
	case "up", "k":
		m.cursor = max(m.cursor-1, rowRadial)
	case "down", "j":
		m.cursor = min(m.cursor+1, len(m.ls)-1)
	case "enter":
		switch m.cursor {
		case rowRadial:
			return m.setRadial(!m.radial)
		case rowInfield:
			return m.setInfield(!m.infield)
		}
		return m.switchTo(m.cursor)
	case "left", "right":
		switch m.cursor { // ← off, → on: как кнопки стоят
		case rowRadial:
			return m.setRadial(k == "right")
		case rowInfield:
			return m.setInfield(k == "right")
		}
	case "x":
		if m.cursor >= 0 && len(m.ls) > 1 && !m.busy {
			m.ask = m.cursor
		}
	case "a":
		if !m.canAdd() {
			m.status = "radial menu fits " + strconv.Itoa(MaxRadial) + " layouts"
			return m, nil
		}
		if !m.busy {
			m.add = &picker{picked: time.Now()}
			return m, m.tick()
		}
	case "alt+up":
		return m.reorder(-1)
	case "alt+down":
		return m.reorder(+1)
	}
	return m, nil
}

// setRadial — включить или выключить смену раскладки круговым меню
// и сохранить. Не сохранилось — остаётся как было.
func (m model) setRadial(on bool) (tea.Model, tea.Cmd) {
	if on == m.radial {
		return m, nil
	}
	if on && len(m.ls) > MaxRadial {
		m.status = "radial menu fits " + strconv.Itoa(MaxRadial) + " layouts"
		return m, nil
	}
	if m.busy {
		return m, nil
	}
	if err := saveFlag(RadialFile, on); err != nil {
		m.status, m.isErr = err.Error(), true
		return m, nil
	}
	m.radial, m.busy = on, true
	ls := m.ls
	return m, tea.Batch(m.tick(), func() tea.Msg {
		// win+space — меню или следующая раскладка: сразу в sway и в файл.
		err := saveLayouts(ls, on)
		if err == nil {
			err = swaymsg(winSpace(on)...)
		}
		if err == nil && !on {
			swaymsg(unbindRelease) // ошибка — его и не было
		}
		if err == nil && on {
			// Меню рисует графический слой: если он ещё не запущен — запустить.
			if e := exec.Command("systemctl", "--user", "start", "--no-block", ShellUnit).Run(); e != nil {
				err = e
			}
		}
		k, kerr := readSway()
		return appliedMsg{err: err, k: k, kerr: kerr}
	})
}

// setInfield — включить или выключить подпись раскладки прямо в поле.
// Помощника (layouttool --indicator) запускает и останавливает quickshell,
// следя за файлом настройки.
func (m model) setInfield(on bool) (tea.Model, tea.Cmd) {
	if on == m.infield {
		return m, nil
	}
	if err := saveFlag(InfieldFile, on); err != nil {
		m.status, m.isErr = err.Error(), true
		return m, nil
	}
	m.infield = on
	return m, nil
}

// pickKey — клавиши при открытом поиске раскладки. Буквы — в поле,
// а не команды.
func (m model) pickKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	p := m.add
	found := m.candidates()
	switch k {
	case "esc":
		m.add = nil
		return m, nil
	case "up":
		p.sel = max(p.sel-1, 0)
	case "down":
		p.sel = min(p.sel+1, max(len(found)-1, 0))
	case "enter":
		if len(found) == 0 {
			return m, nil
		}
		l := found[min(p.sel, len(found)-1)]
		m.add = nil
		next := append(slices.Clone(m.ls), l)
		m.cursor = len(next) - 1
		return m.apply(next)
	default:
		q, ok := theme.EditText(msg, p.query, 40)
		if !ok {
			return m, nil
		}
		p.query, p.sel, p.off = q, 0, 0
		return m, nil
	}
	// Видимое окно списка — вслед за выбором.
	if p.sel < p.off {
		p.off = p.sel
	}
	if p.sel >= p.off+PickRows {
		p.off = p.sel - PickRows + 1
	}
	return m, nil
}

// candidates — раскладки для добавления: каких ещё нет в списке и
// которые подходят под поиск.
func (m model) candidates() []layout {
	q := ""
	if m.add != nil {
		q = string(m.add.query)
	}
	var out []layout
	for _, l := range m.cat {
		if !m.has(l) && l.matches(q) {
			out = append(out, l)
		}
	}
	return out
}

func (m model) has(l layout) bool {
	for _, x := range m.ls {
		if x.id() == l.id() {
			return true
		}
	}
	return false
}

// switchTo включает раскладку i — сразу, без вопроса.
func (m model) switchTo(i int) (tea.Model, tea.Cmd) {
	if m.busy || i == m.active {
		return m, nil
	}
	m.busy = true
	return m, tea.Batch(m.tick(), func() tea.Msg {
		err := swaymsg(switchCmd(i))
		k, kerr := readSway()
		return appliedMsg{err: err, k: k, kerr: kerr}
	})
}

// remove убирает раскладку i (после вопроса и Enter). Последнюю убрать
// нельзя: без раскладки клавиатура не печатает.
func (m model) remove(i int) (tea.Model, tea.Cmd) {
	if i < 0 || i >= len(m.ls) || len(m.ls) < 2 {
		return m, nil
	}
	next := slices.Delete(slices.Clone(m.ls), i, i+1)
	m.cursor = min(m.cursor, len(next)-1)
	return m.apply(next)
}

// reorder сдвигает выбранную раскладку вверх или вниз. Порядок — это и
// порядок переключения, а первая включается при входе.
func (m model) reorder(dir int) (tea.Model, tea.Cmd) {
	j := m.cursor + dir
	if m.cursor < 0 || j < 0 || j >= len(m.ls) {
		return m, nil
	}
	next := slices.Clone(m.ls)
	next[m.cursor], next[j] = next[j], next[m.cursor]
	m.cursor = j
	return m.apply(next)
}

// apply ставит новый список раскладок: сначала sway, и только если он
// принял, — в файл. Включённой остаётся та же раскладка, если она есть.
func (m model) apply(next []layout) (tea.Model, tea.Cmd) {
	if m.busy {
		return m, nil
	}
	active := 0
	if m.active >= 0 {
		for i, l := range next {
			if l.id() == m.ls[m.active].id() {
				active = i
			}
		}
	}
	prev, radial := m.ls, m.radial
	m.ls, m.busy = next, true
	return m, tea.Batch(m.tick(), func() tea.Msg {
		msg := appliedMsg{err: swaymsg(applyCmds(next, active)...)}
		if msg.err != nil {
			msg.prev = prev // sway не принял — ничего не изменилось
		} else {
			msg.err = saveLayouts(next, radial) // sway уже с новым списком: его и показываем
		}
		msg.k, msg.kerr = readSway()
		return msg
	})
}

func (m model) exit() (tea.Model, tea.Cmd) {
	m.quit = true
	return m, tea.Quit
}
