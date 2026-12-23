package main

import (
	"strings"
	"time"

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

func runCreate(p paths) {
	if p.exists() {
		fail(plain("archive already exists · " + tilde(p, p.Archive())))
	}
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
	m.jobs = newJobs()
	prog := tea.NewProgram(m, tea.WithoutSignalHandler())
	quitOnSignals(prog)
	last, err := prog.Run()
	agent.Stop()
	if last, ok := last.(createModel); ok {
		last.wipe()
	}
	tellLate(m.jobs.finish())
	if err != nil {
		fail(err)
	}
}

type createModel struct {
	p     paths
	u     udisks
	agent *polkit.Agent
	jobs  *jobs // работа в фоне; nil — тесты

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
	return tea.Batch(tea.RequestBackgroundColor, pulse(), waitAuth(m.agent))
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
		next := waitAuth(m.agent)
		if !m.working || m.auth != nil {
			go msg.req.Cancel() // пароль сейчас никто не ждёт — отказ
			return m, next
		}
		m.auth = newAuth(msg.req)
		return m, tea.Batch(next, m.auth.watch())
	case authResultMsg:
		if m.auth.of(msg.req) {
			m.auth.result(msg.err)
		}
	case authGoneMsg:
		if m.auth.of(msg.req) {
			m.auth.text.wipe()
			m.auth = nil // принят — дальше работает udisks2
		}

	case jobMsg:
		return m.Update(m.jobs.take(msg))
	case createdMsg:
		m.working = false
		m.dropAuth()
		if msg.err != nil {
			m.fail(msg.err)
			m.field, m.picked = 0, time.Now()
			return m, nil
		}
		m.done = true
		m.statusS, m.status = theme.Inactive, "created · "+tilde(m.p, m.p.Archive())
		if msg.depot != nil {
			m.notes = append(m.notes, explain(msg.depot))
		}
		return m, tea.Quit

	case tea.PasteMsg:
		switch {
		case m.auth != nil:
			m.auth.paste(msg.Content)
		case !m.working:
			m.typed(m.fields[m.field].paste(msg.Content))
		}
	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m *createModel) fail(err error) { m.statusS, m.status = errState(err), explain(err) }

// typed — в поле что-то ввели (err — не вышло): прежняя ошибка неактуальна.
func (m *createModel) typed(err error) {
	if err != nil {
		m.fail(err)
	} else if m.statusS == theme.Error {
		m.status = ""
	}
}

func (m createModel) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if m.auth != nil {
		if k == "esc" || k == "ctrl+c" {
			m.dropAuth() // отказ: udisks2 ответит «canceled»
			return m, nil
		}
		return m, m.auth.key(msg, k)
	}
	if m.working {
		return m, nil // udisks2 уже работает: прерывать посреди Format нельзя
	}
	switch k {
	case "esc", "ctrl+c":
		m.wipe()
		m.quit = true
		return m, tea.Quit
	case "up", "shift+tab":
		m.pick(0)
	case "down", "tab":
		m.toRepeat()
	case "enter":
		switch {
		case len(m.fields[m.field].text) == 0:
		case m.field == 0:
			m.toRepeat()
		case !equalRunes(m.fields[0].text, m.fields[1].text):
			m.restart(errDiffer)
		case m.fields[0].isKey():
			m.restart(errPassIsKey)
		default:
			pass := m.fields[0].bytes()
			m.wipe()
			m.working = true
			m.statusS, m.status = theme.Progress, "creating…"
			u, p, agent := m.u, m.p, m.agent
			return m, m.jobs.do(func() tea.Msg { return createNow(u, p, agent, pass) })
		}
	default:
		if ok, err := m.fields[m.field].edit(msg); ok {
			m.typed(err)
		}
	}
	return m, nil
}

func (m *createModel) pick(i int) {
	if m.field != i {
		m.field, m.picked = i, time.Now()
	}
}

// toRepeat — к полю «ещё раз»; пароль короткий — предупредить.
func (m *createModel) toRepeat() {
	if n := len(m.fields[0].text); n > 0 && n < WeakPass {
		m.statusS, m.status = theme.Paused, weakNote
	}
	m.pick(1)
}

// restart — пароли не годятся (почему — err): ввести заново.
func (m *createModel) restart(err error) {
	m.wipe()
	m.pick(0)
	m.fail(err)
}

// wipe — затереть всё секретное.
func (m *createModel) wipe() {
	m.fields[0].wipe()
	m.fields[1].wipe()
	m.dropAuth()
}

func (m *createModel) dropAuth() {
	if m.auth != nil {
		m.auth.refuse()
		m.auth = nil
	}
}

func (m createModel) View() tea.View {
	if m.quit {
		v := tea.NewView("") // пустой кадр — окно стирается
		v.KeyboardEnhancements = theme.Keyboard
		return v
	}
	st := m.st.Pulse(m.now)
	w := m.width
	if w <= 0 {
		w = 80
	}

	var lines []string
	// Строка архива: глиф и слово состояния.
	state, word := theme.Inactive, "new"
	switch {
	case m.working:
		state, word = theme.Progress, "creating"
	case m.done:
		state, word = theme.Active, "sealed" // запечатан — зелёный, как в окне
	}
	glyph := st.Glyph(state)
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
			s += dots(st, len(m.fields[i].text), max(w-width(s)-1, 0))
			if i == m.field && !m.working && m.auth == nil {
				s += fg(st.Blink(m.now, m.picked), theme.GlyphCaret)
			}
			lines = append(lines, s)
		}
		lines = append(lines, "  "+st.Dim.Render("no recovery key yet · forgotten password = lost data"))
	}
	if m.auth != nil {
		lines = append(lines, "  "+m.auth.line(st, m.now, w-2))
	}
	if m.status != "" {
		s := st.Dim
		if m.statusS != theme.Inactive {
			s = lipgloss.NewStyle().Foreground(st.Color(m.statusS))
		}
		for _, l := range strings.Split(ansi.Wrap(m.status, max(w-2, 8), ""), "\n") {
			lines = append(lines, "  "+s.Render(l))
		}
	}
	for _, n := range m.notes {
		lines = append(lines, "  "+fg(st.Color(theme.Paused), n))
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
	b.WriteString(left + st.FrameLine(min(w, MaxW)-width(left)))
	b.WriteString(theme.Gap())
	v := tea.NewView(b.String())
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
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
