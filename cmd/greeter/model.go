package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"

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
}

// greetMsg — ответ greetd на запрос kind.
type greetMsg struct {
	kind string
	resp response
	err  error
}

func newModel(g greeter, session []string) model {
	return model{st: theme.New(true), g: g, session: session}
}

// send — запрос к greetd в фоне; ответ придёт greetMsg.
func (m model) send(r request) tea.Cmd {
	g := m.g
	return func() tea.Msg {
		resp, err := g.send(r)
		return greetMsg{r.Type, resp, err}
	}
}

func (m model) Init() tea.Cmd { return tea.RequestBackgroundColor }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.IsDark(), msg.Color)
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case greetMsg:
		return m.greet(msg)
	case tea.KeyPressMsg:
		return m.key(msg)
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
