package main

import (
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/logo"
	"magicos/internal/power"
	"magicos/internal/theme"
)

// Вход — как в консоли (tty): одно поле, сначала логин, Enter — greetd
// открывает сессию PAM и просит пароль, тогда то же поле просит пароль
// (звёздочки), Enter — проверка. Неверно — «login incorrect» и снова логин.
// Сколько попыток — решает PAM (pam_faillock: три неверных подряд —
// вход заблокирован на 10 минут), его сообщение экран и показывает.

type phase int

const (
	askLogin    phase = iota // поле просит логин
	askPassword              // поле просит пароль (или другое, что спросит PAM)
)

const (
	loginLimit  = 64   // знаков в логине
	secretLimit = 1024 // и в пароле
)

type model struct {
	st            theme.Styles
	width, height int
	g             greeter
	session       []string // чем запускать сессию человека
	demo          bool

	phase    phase
	busy     bool // ждём ответа greetd
	user     []rune
	secret   []rune // набранный ответ: пароль или то, что спросил PAM
	visible  bool   // PAM спросил то, что можно показывать (не пароль)
	prompt   string // что спросил PAM, если не пароль
	pamNote  string // последнее сообщение PAM в этой попытке (info, error)
	note     string // строка под полем: почему не вошли
	starting bool   // пароль принят, запускаем сессию
	started  bool   // сессия запущена: экран входа закрывается
	err      error  // связь с greetd потеряна: выйти с ошибкой

	now    time.Time // кадр мигания
	picked time.Time // когда поле стало просить то, что просит: место ввода сразу гаснет
	caps   bool      // Caps Lock: kitty присылает его с каждой клавишей
	host   string    // имя компьютера — в верхней линии, как «host login:» в консоли
	layout string    // раскладка экрана входа, коротко: US

	// Автосон: сколько осталось до сна (сторож power-conf пишет раз в
	// секунду). sleepOK — отсчёт идёт; иначе (автосон выключен, кто-то
	// вошёл на другом терминале) верхняя линия — просто серая.
	logo   *theme.Pics // картинка логотипа у терминала (internal/logo)
	cw, ch int         // размер знака в пикселях; 0 — неизвестен (логотип — знаками)

	sleep     power.AutosleepStatus
	sleepOK   bool
	readSleep func(now time.Time) (power.AutosleepStatus, bool)
}

// greetMsg — ответ greetd на запрос kind.
type greetMsg struct {
	kind string
	resp response
	err  error
}

func newModel(g greeter, session []string) model {
	host, _ := os.Hostname()
	now := time.Now()
	return model{st: theme.New(true), g: g, session: session, now: now, picked: now, logo: theme.NewPics(logo.ID),
		host: host, layout: layoutShort(os.Getenv("XKB_DEFAULT_LAYOUT")),
		readSleep: func(now time.Time) (power.AutosleepStatus, bool) {
			return power.ReadAutosleepStatus(power.AutosleepStatusPath, now)
		}}
}

// sleepMsg — отсчёт автосна прочитан.
type sleepMsg struct {
	s  power.AutosleepStatus
	ok bool
}

// watchSleep — прочитать отсчёт автосна сейчас (delay 0) или через delay.
func (m model) watchSleep(delay time.Duration) tea.Cmd {
	read := m.readSleep
	if delay == 0 {
		return func() tea.Msg { s, ok := read(time.Now()); return sleepMsg{s, ok} }
	}
	return tea.Tick(delay, func(t time.Time) tea.Msg { s, ok := read(t); return sleepMsg{s, ok} })
}

// layoutShort — первая раскладка XKB коротко: «us,ru» — US. Экран входа
// работает на первой раскладке (пароли обычно латиницей), без переключения:
// cage берёт её из XKB_DEFAULT_LAYOUT, а без неё — us.
func layoutShort(xkb string) string {
	l, _, _ := strings.Cut(xkb, ",")
	if l = strings.TrimSpace(l); l == "" {
		l = "us"
	}
	return strings.ToUpper(l)
}

// pulseMsg — кадр мигания.
type pulseMsg time.Time

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) }) // по часам: ровно в кадр
}

// send — запрос к greetd в фоне; ответ придёт greetMsg.
func (m model) send(r request) tea.Cmd {
	g := m.g
	return func() tea.Msg {
		resp, err := g.send(r)
		return greetMsg{r.Type, resp, err}
	}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, pulse(), m.watchSleep(0))
}

// Update — обработка сообщения и, если картинка логотипа устарела,
// передача новой терминалу.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m, cmd := m.update(msg)
	if spec, ok := m.logoSpec(); ok {
		cmd = tea.Batch(cmd, m.logo.Sync([]theme.PicSpec{spec}))
	}
	return m, cmd
}

func (m model) update(msg tea.Msg) (model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.RawMsg:
		m.logo.Delivered(msg)
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.IsDark(), msg.Color)
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if theme.GraphicsOK() {
			m.cw, m.ch = theme.CellSize() // шрифт могли сменить вместе с размером
		}
	case pulseMsg:
		m.now = time.Time(msg)
		return m, pulse()
	case sleepMsg:
		m.sleep, m.sleepOK = msg.s, msg.ok
		return m, m.watchSleep(time.Second)
	case greetMsg:
		return m.greet(msg)
	case tea.KeyPressMsg:
		m.caps = msg.Mod&tea.ModCapsLock != 0
		return m.key(msg)
	case tea.KeyReleaseMsg: // отпустили Caps Lock — уже новое положение
		m.caps = msg.Mod&tea.ModCapsLock != 0
	}
	return m, nil
}

// greet — ответ greetd.
func (m model) greet(msg greetMsg) (model, tea.Cmd) {
	if msg.err != nil {
		m.err = msg.err
		return m, tea.Quit // greetd запустит экран входа заново
	}
	if msg.kind == "cancel_session" {
		return m, nil // сессия отменена, поле уже просит логин
	}
	r := msg.resp
	switch r.Type {
	case "auth_message":
		switch r.MessageType {
		case "secret", "visible":
			m.phase, m.busy, m.visible = askPassword, false, r.MessageType == "visible"
			m.prompt = strings.ToLower(strings.TrimRight(strings.TrimSpace(r.Message), ":"))
			m.picked = time.Now()
			return m, nil
		default: // info, error — запомнить и дальше
			m.pamNote = strings.TrimSpace(r.Message)
			return m, m.send(next())
		}
	case "success":
		if m.starting {
			m.started = true
			return m, tea.Quit
		}
		m.starting = true
		return m, m.send(startSession(m.session))
	}
	// error: неверный логин или пароль, или сессия не запустилась.
	note := "login incorrect"
	switch {
	case m.pamNote != "":
		note = m.pamNote // например, «The account is locked due to 3 failed logins.»
	case r.ErrorType != "auth_error" && r.Description != "":
		note = r.Description
	}
	m = m.reset()
	m.note = note
	return m, m.send(cancelSession())
}

// reset — снова пустое поле логина.
func (m model) reset() model {
	m.phase, m.busy, m.user, m.secret, m.visible = askLogin, false, nil, nil, false
	m.pamNote, m.note, m.starting = "", "", false
	m.picked = time.Now()
	return m
}

func (m model) key(msg tea.KeyPressMsg) (model, tea.Cmd) {
	k := theme.Key(msg)
	if m.demo && k == "ctrl+c" {
		return m, tea.Quit
	}
	if m.busy {
		return m, nil
	}
	switch k {
	case "enter":
		return m.submit()
	case "esc":
		if m.phase == askPassword { // другой логин
			m = m.reset()
			return m, m.send(cancelSession())
		}
		m.user = nil
		return m, nil
	}
	if m.phase == askLogin {
		if u, ok := theme.EditText(msg, m.user, loginLimit); ok {
			m.user, m.note = u, ""
		}
	} else if s, ok := theme.EditText(msg, m.secret, secretLimit); ok {
		m.secret = s
	}
	return m, nil
}

// submit — Enter: логин — открыть сессию, пароль — ответить PAM.
func (m model) submit() (model, tea.Cmd) {
	if m.phase == askLogin {
		if len(m.user) == 0 {
			return m, nil
		}
		m.busy, m.note, m.pamNote = true, "", ""
		return m, m.send(createSession(string(m.user)))
	}
	text := string(m.secret)
	m.busy, m.secret = true, nil
	return m, m.send(answer(text))
}
