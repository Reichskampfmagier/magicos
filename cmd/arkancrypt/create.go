package main

import (
	"errors"
	"image/color"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/godbus/dbus/v5"

	"magicos/internal/polkit"
	"magicos/internal/theme"
)

// arkancrypt create — строчное окно: пароль дважды, Enter — создать.
// Пароль системы (его просит polkit на подключение файла как диска и на
// права на новую файловую систему) — полем у строки, как в powermenu.

// PassLimit — самый длинный пароль, в знаках.
const PassLimit = 256

func runCreate(p paths) {
	if p.exists() {
		fail(errors.New("archive already exists · " + tilde(p, p.Archive())))
	}
	lock, err := lockState(p)
	if err != nil {
		fail(err)
	}
	defer lock.Close()
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		fail(err)
	}
	defer conn.Close()
	agent, err := polkit.New(conn, "/org/magicos/arkancrypt/polkit", actLoopSetup, actTakeOwnership)
	if err != nil {
		fail(err)
	}
	m := newCreateModel(p, udisks{conn}, agent)
	if _, err := tea.NewProgram(m).Run(); err != nil {
		fail(err)
	}
}

// secretField — поле пароля. Знаки — в []rune с запасом ёмкости, чтобы
// ввод не переносил их в новую память; после использования затираются.
type secretField struct{ text []rune }

func newSecret() secretField { return secretField{make([]rune, 0, PassLimit+64)} }

func (f *secretField) wipe() {
	clear(f.text[:cap(f.text)])
	f.text = f.text[:0]
}

// bytes — пароль в UTF-8, сразу в []byte: строка (string) осталась бы в
// памяти, её не затереть.
func (f *secretField) bytes() []byte {
	b := make([]byte, 0, len(f.text)*utf8.UTFMax)
	for _, r := range f.text {
		b = utf8.AppendRune(b, r)
	}
	return b
}

func equalRunes(a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// authField — поле пароля системы.
type authField struct {
	req      polkit.Request
	text     secretField
	picked   time.Time
	checking bool
	err      string
}

type (
	createdMsg struct {
		err   error
		depot error // ~/Depot не сделана (занята чужим)
	}
	authRequestMsg struct{ req polkit.Request }
	authResultMsg  struct{ err error }
	pulseMsg       time.Time
)

type createModel struct {
	p     paths
	u     udisks
	agent *polkit.Agent

	st    theme.Styles
	width int
	now   time.Time

	fields [2]secretField // пароль и ещё раз
	field  int
	picked time.Time // когда выбрали поле: каретка гаснет в этот момент

	working bool
	done    bool
	quit    bool
	auth    *authField
	status  string
	statusS theme.State
	notes   []string // строки после создания
}

func newCreateModel(p paths, u udisks, agent *polkit.Agent) createModel {
	now := time.Now()
	return createModel{p: p, u: u, agent: agent, st: theme.New(), now: now, picked: now,
		fields: [2]secretField{newSecret(), newSecret()}}
}

func (m createModel) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, pulse(), m.waitAuth())
}

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

func (m createModel) waitAuth() tea.Cmd {
	a := m.agent
	return func() tea.Msg { return authRequestMsg{a.Next()} }
}

// start — создать архив в фоне. Пароль затирается сразу после вызова.
func (m createModel) start() tea.Cmd {
	pass := m.fields[0].bytes()
	u, p, agent := m.u, m.p, m.agent
	return func() tea.Msg {
		err := agent.With(func() error { return createArchive(u, p, pass) })
		clear(pass)
		msg := createdMsg{err: err}
		if err == nil {
			msg.depot = linkDepot(p)
		}
		return msg
	}
}

func (m createModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.Color)
	case tea.WindowSizeMsg:
		m.width = msg.Width
	case pulseMsg:
		m.now = time.Time(msg)
		if m.done {
			return m, nil
		}
		return m, pulse()

	case authRequestMsg:
		if m.working && m.auth == nil {
			m.auth = &authField{req: msg.req, text: newSecret(), picked: time.Now()}
		} else {
			go func() { msg.req.Reply <- nil }() // пароль сейчас никто не ждёт — отказ
		}
		return m, m.waitAuth()

	case authResultMsg:
		if a := m.auth; a != nil {
			a.checking = false
			switch {
			case msg.err == nil:
				m.auth = nil // принят — дальше работает udisks2
			case errors.Is(msg.err, polkit.ErrWrongPassword):
				a.err, a.picked = "wrong password", time.Now()
			default:
				a.err = firstLine(msg.err.Error())
			}
		}

	case createdMsg:
		m.working = false
		if m.auth != nil {
			m.dropAuth()
		}
		if msg.err != nil {
			m.statusS, m.status = theme.Error, describe(msg.err)
			if errors.Is(msg.err, errExists) {
				m.status = "archive already exists"
			}
			m.field, m.picked = 0, time.Now()
			return m, nil
		}
		m.done = true
		m.statusS, m.status = theme.Inactive, "created · "+tilde(m.p, m.p.Archive())
		if msg.depot != nil {
			m.notes = append(m.notes, msg.depot.Error())
		}
		return m, tea.Quit

	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m createModel) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if m.auth != nil {
		return m.authKey(msg, k)
	}
	if m.working {
		return m, nil // udisks2 уже работает: прерывать посреди Format нельзя
	}
	switch k {
	case "esc", "ctrl+c":
		return m.exit()
	case "up", "shift+tab":
		m.pick(0)
		return m, nil
	case "down", "tab":
		m.pick(1)
		return m, nil
	case "enter":
		f := &m.fields[m.field]
		if len(f.text) == 0 {
			return m, nil
		}
		if m.field == 0 {
			m.pick(1)
			return m, nil
		}
		if !equalRunes(m.fields[0].text, m.fields[1].text) {
			m.fields[0].wipe()
			m.fields[1].wipe()
			m.pick(0)
			m.statusS, m.status = theme.Error, "passwords differ"
			return m, nil
		}
		cmd := m.start()
		m.fields[0].wipe()
		m.fields[1].wipe()
		m.working = true
		m.statusS, m.status = theme.Progress, "creating…"
		return m, cmd
	}
	f := &m.fields[m.field]
	if text, ok := theme.EditText(msg, f.text, PassLimit); ok {
		f.text = text
		if m.statusS == theme.Error {
			m.status = ""
		}
	}
	return m, nil
}

func (m *createModel) pick(i int) {
	if m.field != i {
		m.field, m.picked = i, time.Now()
	}
}

// authKey — клавиша в поле пароля системы: буквы — в поле, Enter —
// проверить, Esc — отказаться (udisks2 ответит «canceled»).
func (m createModel) authKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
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
			req.Reply <- pass // агент затирает пароль после проверки
			return authResultMsg{<-req.Result}
		}
	}
	if text, ok := theme.EditText(msg, a.text.text, PassLimit); ok {
		a.text.text = text
	}
	return m, nil
}

func (m *createModel) dropAuth() {
	a := m.auth
	a.text.wipe()
	m.auth = nil
	go func() { a.req.Reply <- nil }()
}

func (m createModel) exit() (tea.Model, tea.Cmd) {
	m.fields[0].wipe()
	m.fields[1].wipe()
	m.quit = true
	return m, tea.Quit
}

// tilde — путь с ~ вместо домашней папки.
func tilde(p paths, path string) string {
	if p.Home != "" && strings.HasPrefix(path, p.Home+"/") {
		return "~" + path[len(p.Home):]
	}
	return path
}

func (m createModel) View() tea.View {
	if m.quit {
		v := tea.NewView("") // пустой кадр — окно стирается
		v.KeyboardEnhancements = theme.Keyboard
		return v
	}
	st := m.st.Pulse(m.now)
	fg := func(c color.Color, s string) string { return lipgloss.NewStyle().Foreground(c).Render(s) }

	var lines []string
	// Строка архива: глиф и слово состояния.
	state, word := theme.Inactive, "new"
	switch {
	case m.working:
		state, word = theme.Progress, "creating"
	case m.done:
		state, word = theme.Off, "sealed"
	}
	glyph := st.Glyph(state)
	if state == theme.Off {
		glyph = fg(st.Color(state), theme.GlyphOff)
	}
	lines = append(lines, "  "+glyph+" "+st.Selected.Render("arkancrypt")+"  "+
		fg(st.Color(state), word)+st.Dim.Render("  1 TB sparse · "+tilde(m.p, m.p.Data)))

	if !m.done {
		for i, label := range []string{"password", "repeat"} {
			cur := "  "
			l := st.Row
			if i == m.field && !m.working {
				cur, l = st.Cursor.Render(theme.GlyphCursor)+" ", st.Selected
			}
			s := "  " + cur + l.Render(lipgloss.NewStyle().Width(10).Render(label))
			// Вместо знаков — точки, как у пароля системы; каретка — в выбранном поле.
			s += fg(st.Gray[3], strings.Repeat("•", len(m.fields[i].text)))
			if i == m.field && !m.working && m.auth == nil {
				s += fg(st.Blink(m.now, m.picked), theme.GlyphCaret)
			}
			lines = append(lines, s)
		}
		lines = append(lines, "  "+st.Dim.Render("no recovery key · forgotten password = lost data"))
	}
	if m.auth != nil {
		lines = append(lines, m.authLine(st))
	}
	if m.status != "" {
		s := st.Dim
		if m.statusS != theme.Inactive {
			s = lipgloss.NewStyle().Foreground(st.Color(m.statusS))
		}
		lines = append(lines, "  "+s.Render(m.status))
	}
	for _, n := range m.notes {
		lines = append(lines, "  "+fg(st.Color(theme.Paused), n))
	}

	w := m.width
	if w <= 0 {
		w = 80
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(ansi.Truncate(l, w, "…") + "\n")
	}
	if m.done {
		// Итог остаётся в терминале: последний кадр без подсказок и отступа.
		v := tea.NewView(strings.TrimSuffix(b.String(), "\n") + "\n")
		v.KeyboardEnhancements = theme.Keyboard
		return v
	}
	// Подсказки — слева в нижней линии, как в окне архива.
	bar, _ := theme.HintBar(m.hints(), max(w-4, 0))
	left := st.FrameLine(1)
	if bar != "" {
		left += " " + st.Hint.Render(bar) + " "
	}
	b.WriteString(left + st.FrameLine(min(w, MaxW)-lipgloss.Width(left)))
	b.WriteString(theme.Gap())
	v := tea.NewView(b.String())
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}

func (m createModel) authLine(st theme.Styles) string {
	a := m.auth
	fg := func(c color.Color, s string) string { return lipgloss.NewStyle().Foreground(c).Render(s) }
	l := "    " + fg(st.Gray[1], "system password for "+a.req.User+"  ") +
		fg(st.Gray[3], strings.Repeat("•", len(a.text.text))) + fg(st.Blink(m.now, a.picked), theme.GlyphCaret)
	switch {
	case a.checking:
		l += fg(st.Gray[1], "  checking…")
	case a.err != "":
		l += fg(st.Color(theme.Error), "  "+theme.GlyphError+" "+a.err)
	}
	return l
}

func (m createModel) hints() []theme.KeyHint {
	h := func(k, d string) theme.KeyHint { return theme.KeyHint{Key: k, Do: d} }
	switch {
	case m.auth != nil:
		return []theme.KeyHint{h("enter", "confirm"), h("esc", "cancel")}
	case m.working:
		return nil
	case m.field == 0:
		return []theme.KeyHint{h("enter", "next"), h("↑↓", "field"), h("esc", "cancel")}
	default:
		return []theme.KeyHint{h("enter", "create"), h("↑↓", "field"), h("esc", "cancel")}
	}
}
