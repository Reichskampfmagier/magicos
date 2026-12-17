package main

import (
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/godbus/dbus/v5"

	"magicos/internal/polkit"
	"magicos/internal/theme"
)

// arkancrypt — строчное окно архива: состояние, место, кто держит файлы.
// Enter — открыть (поле пароля), C — закрыть (вопрос «close?», Enter
// подтверждает). Пароль системы, если его просит polkit (подключить файл
// как диск), — полем у строки.

// RefreshEvery — как часто перечитывать состояние: его могут поменять
// снаружи (другой экземпляр, служба автозакрытия, udisksctl).
const RefreshEvery = time.Second

// runWindow — окно архива; window — в своём окне kitty (служба
// magicos-arkancrypt, ctrl+win+a), а не в строках терминала.
func runWindow(p paths, window bool) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		fail(err)
	}
	defer conn.Close()
	agent, err := polkit.New(conn, "/org/magicos/arkancrypt/polkit", actLoopSetup)
	if err != nil {
		fail(err)
	}
	m := newModel(p, udisks{conn}, agent)
	m.window = window
	prog := tea.NewProgram(m)
	if l := listenPanic(p); l != nil { // нажатия тревожной кнопки — этому окну
		defer l.Close()
		go servePanic(l, prog)
	}
	if _, err := prog.Run(); err != nil {
		fail(err)
	}
}

// snapshot — всё, что окно показывает о системе.
type snapshot struct {
	s       archState
	err     error
	exists  bool
	used    uint64 // архив на диске
	hasUsed bool
	free    uint64 // свободно в home
	holders []holder
	swaps   []string
	ro      bool
}

type (
	snapMsg    snapshot
	refreshMsg struct{}
	layoutMsg  string
	doneMsg    struct {
		closing bool
		s       archState
		err     error
		holders []holder // кто держал, если закрыть не дали
	}
)

type model struct {
	p     paths
	u     udisks
	agent *polkit.Agent

	st       theme.Styles
	window   bool // своё окно kitty: без отступа снизу
	width    int
	now      time.Time
	ticking  bool
	help     bool
	releases bool // терминал присылает отпускание клавиш

	snap   snapshot
	loaded bool

	asking bool // поле пароля архива
	pass   secretField
	picked time.Time
	layout string
	caps   bool

	confirm bool      // вопрос «close?»
	panicAt time.Time // вопрос «kill?»: когда нажали тревожную кнопку
	working string    // "opening", "closing" или ""
	auth    *authField
	status  string
	statusS theme.State
	quit    bool
}

func newModel(p paths, u udisks, agent *polkit.Agent) model {
	return model{p: p, u: u, agent: agent, st: theme.New(), now: time.Now(), pass: newSecret()}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.refresh(), m.waitAuth())
}

// look — снимок состояния в фоне.
func (m model) refresh() tea.Cmd {
	u, p := m.u, m.p
	return func() tea.Msg { return snapMsg(look(u, p)) }
}

func look(u udisks, p paths) snapshot {
	var sn snapshot
	sn.s, sn.err = u.find(p.Archive())
	sn.exists = p.exists()
	sn.used, sn.hasUsed = used(p.Archive())
	dir := p.Data
	if !sn.exists {
		dir = p.Home
	}
	sn.free, _ = freeSpace(dir)
	if sn.s.Stage == stMounted {
		sn.holders = holders(sn.s.Mount)
		sn.ro = readOnly(sn.s.Mount)
	}
	sn.swaps = plainSwap()
	return sn
}

func (m model) waitAuth() tea.Cmd {
	a := m.agent
	if a == nil {
		return nil
	}
	return func() tea.Msg { return authRequestMsg{a.Next()} }
}

func pollLayout() tea.Cmd {
	return tea.Tick(500*time.Millisecond, func(time.Time) tea.Msg { return layoutMsg(swayLayout()) })
}

// animate — нужна ли перерисовка по таймеру: мигает процесс или каретка.
func (m model) animate() bool { return m.working != "" || m.asking || m.auth != nil }

// tick запускает мигание, если оно нужно и ещё не идёт.
func (m *model) tick() tea.Cmd {
	if m.ticking || !m.animate() {
		return nil
	}
	m.ticking, m.now = true, time.Now()
	return pulse()
}

// view — что показать: состояние архива словом и цветом.
func (m model) view() (theme.State, string) {
	sn := m.snap
	switch {
	case m.working != "":
		return theme.Progress, m.working
	case !m.loaded:
		return theme.Inactive, "…"
	case sn.err != nil:
		return theme.Error, "error"
	case sn.s.Other:
		return theme.Error, "error"
	case sn.s.Stage == stClosed && !sn.exists:
		return theme.Error, "error"
	case sn.s.half():
		return theme.Paused, "half open"
	case sn.s.Stage == stClosed && sn.free < MinFree:
		return theme.Paused, "low space"
	case sn.s.Stage == stClosed:
		return theme.Off, "sealed"
	case sn.ro:
		return theme.Error, "read-only"
	case len(sn.holders) > 0:
		return theme.Busy, "busy"
	}
	return theme.Active, "open"
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.Color)
	case tea.WindowSizeMsg:
		m.width = msg.Width

	case pulseMsg:
		m.now = time.Time(msg)
		if !m.animate() {
			m.ticking = false
			return m, nil
		}
		return m, pulse()

	case snapMsg:
		m.snap, m.loaded = snapshot(msg), true
		if m.snap.s.Stage == stClosed {
			m.confirm, m.panicAt = false, time.Time{} // закрыли снаружи
		}
		if m.asking && m.snap.s.Stage >= stUnlocked {
			m.dropPass() // открыли снаружи
		}
		return m, tea.Tick(RefreshEvery, func(time.Time) tea.Msg { return refreshMsg{} })
	case refreshMsg:
		return m, m.refresh()

	case layoutMsg:
		m.layout = string(msg)
		if m.asking {
			return m, pollLayout()
		}

	case authRequestMsg:
		if m.working != "" && m.auth == nil {
			m.auth = &authField{req: msg.req, text: newSecret(), picked: time.Now()}
		} else {
			go func() { msg.req.Reply <- nil }()
		}
		return m, tea.Batch(m.waitAuth(), m.tick())

	case authResultMsg:
		if a := m.auth; a != nil {
			a.checking = false
			switch {
			case msg.err == nil:
				m.auth = nil
			case errors.Is(msg.err, polkit.ErrWrongPassword):
				a.err, a.picked = "wrong password", time.Now()
			default:
				a.err = firstLine(msg.err.Error())
			}
		}

	case doneMsg:
		m.working = ""
		if m.auth != nil {
			m.dropAuth()
		}
		m.snap.s = msg.s
		m.status, m.statusS = "", theme.Inactive
		if msg.err != nil {
			m.statusS, m.status = theme.Error, explain(msg.err)
			if errors.Is(msg.err, errBusy) {
				m.snap.holders = msg.holders
				if len(msg.holders) > 0 {
					m.statusS, m.status = theme.Busy, "files in use"
				} else {
					m.status = errHeldOthers.Error() // держит чужой процесс: его не видно
				}
			}
			if !msg.closing && errors.Is(msg.err, errWrongPass) && m.snap.s.Stage == stClosed {
				m.ask() // пароль не подошёл — поле снова ждёт
			}
		}
		return m, tea.Batch(m.refresh(), m.tick())

	case panicMsg:
		return m.panic()
	case panicAskMsg:
		m.working = ""
		m.snap, m.loaded = msg.s, true
		m.panicAt = time.Now()
		m.statusS, m.status = theme.Busy, "files in use"
		return m, m.tick()

	case tea.KeyReleaseMsg:
		m.releases = true
		if k := theme.Key(tea.KeyPressMsg(msg)); m.help && k == "h" {
			m.help = false
		}

	case tea.KeyPressMsg:
		m.caps = msg.Mod&tea.ModCapsLock != 0 // kitty присылает Caps Lock с каждой клавишей
		return m.key(msg)
	}
	return m, nil
}

// explain — ошибка словом для нижней рамки.
func explain(err error) string {
	switch {
	case errors.Is(err, errWrongPass), errors.Is(err, errNoArchive), errors.Is(err, errOtherUser):
		return err.Error()
	case errors.Is(err, errLowSpace):
		return "low space in home · need " + strings.TrimSpace(humanSize(MinFree)) + " free"
	}
	return describe(err)
}

func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if m.auth != nil {
		mm, cmd := m.authKey(msg, k)
		return mm, cmd
	}
	if m.working != "" {
		return m, nil // udisks2 работает: прерывать нельзя
	}
	if m.asking {
		return m.passKey(msg, k)
	}
	if !m.panicAt.IsZero() {
		m.panicAt = time.Time{} // любая клавиша, кроме Enter, только снимает вопрос
		if k == "enter" {
			return m.kill(false)
		}
		return m, nil
	}
	if m.confirm {
		m.confirm = false // любая клавиша, кроме Enter, только снимает вопрос
		if k == "enter" {
			return m.start(true)
		}
		return m, nil
	}
	if k == "backspace" {
		k = "esc"
	}
	switch k {
	case "q", "esc", "ctrl+c":
		return m.exit()
	case "h":
		m.help = true
	case "enter":
		switch m.snap.s.Stage {
		case stClosed, stLoop:
			if m.loaded && m.snap.exists && !m.snap.s.Other {
				m.status = ""
				m.ask()
				return m, tea.Batch(m.tick(), func() tea.Msg { return layoutMsg(swayLayout()) })
			}
		case stUnlocked:
			return m.start(false) // расшифрован — пароль не нужен
		}
	case "c":
		if m.snap.s.Stage != stClosed && !m.snap.s.Other {
			m.confirm, m.status = true, ""
		}
	}
	return m, nil
}

// panic — нажали тревожную кнопку. Первое нажатие: никто не держит —
// закрыть, держат — вопрос «kill?». Второе — не раньше PanicGap: SIGTERM,
// потом SIGKILL, закрыть.
func (m model) panic() (tea.Model, tea.Cmd) {
	if m.working != "" {
		return m, nil // уже открывается или закрывается
	}
	if !m.panicAt.IsZero() {
		if time.Since(m.panicAt) < PanicGap {
			return m, nil // двойное нажатие
		}
		return m.kill(true)
	}
	if m.auth != nil {
		m.dropAuth()
	}
	m.dropPass()
	m.confirm, m.status = false, ""
	m.working = "closing"
	u, p := m.u, m.p
	return m, tea.Batch(func() tea.Msg { return panicFirst(u, p) }, m.tick())
}

// kill — убить держателей и закрыть; soft — сначала SIGTERM.
func (m model) kill(soft bool) (tea.Model, tea.Cmd) {
	m.panicAt = time.Time{}
	m.status = ""
	m.working = "closing"
	u, p := m.u, m.p
	return m, tea.Batch(func() tea.Msg { return killAndClose(u, p, soft) }, m.tick())
}

func (m *model) ask() {
	m.asking, m.picked = true, time.Now()
	m.pass.wipe()
}

func (m *model) dropPass() {
	m.asking = false
	m.pass.wipe()
}

// passKey — клавиша в поле пароля архива: буквы — в поле, Enter —
// открыть, Esc — убрать поле.
func (m model) passKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	switch k {
	case "esc", "ctrl+c":
		m.dropPass()
		return m, nil
	case "enter":
		if len(m.pass.text) == 0 {
			return m, nil
		}
		return m.start(false)
	}
	if text, ok := theme.EditText(msg, m.pass.text, PassLimit); ok {
		m.pass.text = text
		if m.statusS == theme.Error {
			m.status = ""
		}
	}
	return m, nil
}

// start — открыть или закрыть в фоне, под блокировкой: два экземпляра
// не делают одно и то же одновременно.
func (m model) start(closing bool) (tea.Model, tea.Cmd) {
	var pass []byte
	if !closing && m.asking {
		pass = m.pass.bytes()
	}
	m.dropPass()
	m.status = ""
	m.working = "opening"
	if closing {
		m.working = "closing"
	}
	u, p, agent := m.u, m.p, m.agent
	run := func() tea.Msg {
		defer clear(pass)
		lock, err := lockState(p)
		if err != nil {
			return doneMsg{closing: closing, err: err}
		}
		defer lock.Close()
		var msg doneMsg
		msg.closing = closing
		do := func() error {
			if closing {
				msg.s, msg.err = u.close(p)
				if errors.Is(msg.err, errBusy) {
					msg.holders = holders(msg.s.Mount)
				}
			} else {
				msg.s, msg.err = u.open(p, pass)
			}
			return nil
		}
		if agent != nil {
			agent.With(do)
		} else {
			do()
		}
		return msg
	}
	return m, tea.Batch(run, m.tick())
}

func (m model) authKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	a := m.auth
	if a.checking {
		return m, nil
	}
	switch k {
	case "esc":
		m.dropAuth()
		return m, nil
	case "enter":
		if len(a.text.text) == 0 {
			return m, nil
		}
		pass := a.text.bytes()
		a.text.wipe()
		a.checking, a.err = true, ""
		req := a.req
		return m, func() tea.Msg {
			req.Reply <- pass
			return authResultMsg{<-req.Result}
		}
	}
	if text, ok := theme.EditText(msg, a.text.text, PassLimit); ok {
		a.text.text = text
	}
	return m, nil
}

func (m *model) dropAuth() {
	a := m.auth
	a.text.wipe()
	m.auth = nil
	go func() { a.req.Reply <- nil }()
}

func (m model) exit() (tea.Model, tea.Cmd) {
	m.dropPass()
	m.quit = true
	return m, tea.Quit
}
