package main

import (
	"slices"
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/screenspy"
	"magicos/internal/theme"
)

// PollEvery — как часто перечитывать состояние: время записи идёт по
// секундам, а службы и мониторы меняются и без окна.
const PollEvery = time.Second

// folderLimit — самая длинная папка в знаках.
const folderLimit = 200

type (
	pulseMsg time.Time
	pollMsg  struct{}
	doneMsg  struct{ err error } // закончилось долгое действие (запись)
)

// Вопросы у строки (CLAUDE.md, «Подтверждение»): клавиша действия ставит
// вопрос, подтверждает всегда Enter.
const (
	askStart = "start?"         // F на строке recording, запись не идёт (зелёный)
	askStop  = "stop and save?" // F на строке recording, запись идёт (оранжевый)
	askReset = "reset?"         // R на строке клавиши
)

type model struct {
	b    backend
	snap snapshot
	err  string // последнее действие не удалось; "" — всё хорошо

	tab    tab
	cursor int

	field   *field // правится строка с ячейками; nil — нет
	text    []rune // правится папка; nil — нет
	textRow row
	capture bool      // ждём новое сочетание клавиш
	ask     string    // вопрос у строки под курсором; "" — нет
	picked  time.Time // когда начали правку папки или ввод клавиши (мигание)
	busy    string    // идёт долгое действие: «starting…», «stopping…»

	help     bool // h зажата: подсказки сеткой (если строкой не влезли)
	releases bool // терминал сообщает об отпускании клавиш

	width   int
	st      theme.Styles
	now     time.Time
	ticking bool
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
	m.cursor = min(m.cursor, len(m.rows())-1)
}

func (m model) rows() []row { return tabRows(m.tab, m.snap) }

func poll() tea.Cmd { return tea.Tick(PollEvery, func(time.Time) tea.Msg { return pollMsg{} }) }

func (m model) Init() tea.Cmd { return tea.Batch(tea.RequestBackgroundColor, poll(), m.tick()) }

// animating — нужен ли таймер мигания: идёт запись (мигает до тёмного),
// долгое действие (оранжевое), правка или ввод клавиши.
func (m model) animating() bool {
	rec, _ := m.snap.recording()
	return len(rec) > 0 || m.busy != "" || m.field != nil || m.text != nil || m.capture
}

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
		return m, tea.Batch(poll(), m.tick())
	case doneMsg:
		m.busy = ""
		if msg.err != nil {
			m.err = msg.err.Error()
		}
		m.reload()
	case tea.KeyReleaseMsg:
		if m.help && m.releases && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
		}
	case tea.KeyPressMsg:
		mm, cmd := m.key(msg)
		m = mm.(model)
		return m, tea.Batch(cmd, m.tick())
	}
	return m, m.tick()
}

// row — строка под курсором.
func (m model) row() (row, bool) {
	rs := m.rows()
	if m.cursor < 0 || m.cursor >= len(rs) {
		return row{}, false
	}
	return rs[m.cursor], true
}

func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if k == "ctrl+c" {
		m.quit = true
		return m, tea.Quit
	}
	switch {
	case m.ask != "":
		return m.askKey(k)
	case m.capture:
		return m.captureKey(msg, k)
	case m.text != nil:
		return m.textKey(msg, k)
	case m.field != nil:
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
	r, _ := m.row()
	switch k {
	case "up", "k":
		m.cursor = max(m.cursor-1, 0)
	case "down", "j":
		m.cursor = min(m.cursor+1, len(m.rows())-1)
	case "left":
		m.setTab((m.tab + nTabs - 1) % nTabs)
	case "right":
		m.setTab((m.tab + 1) % nTabs)
	case "1", "2", "3":
		m.setTab(tab(k[0] - '1'))
	case "f":
		if r.kind == rRecord {
			// Запись — действие с вопросом: F ставит его, Enter подтверждает.
			if m.busy == "" {
				m.ask = askStart
				if rec, _ := m.snap.recording(); len(rec) > 0 {
					m.ask = askStop
				}
			}
			return m, nil
		}
		return m.act()
	case "enter":
		if r.kind == rRecord {
			return m, nil // клавиша действия — никогда не Enter
		}
		return m.act()
	case "r":
		// Сброс — только с подтверждением: R ставит вопрос, Enter
		// подтверждает. Сбрасывается клавиша действия.
		if r.kind == rKey && m.snap.conf.Key(r.action) != screenspy.DefaultKeys[r.action] {
			m.ask = askReset
		}
	}
	return m, nil
}

// askKey — у строки вопрос: Enter подтверждает; повторное нажатие той же
// клавиши ничего не меняет; Esc и любая другая клавиша снимают вопрос и
// больше ничего не делают.
func (m model) askKey(k string) (tea.Model, tea.Cmd) {
	q := m.ask
	switch {
	case k == "enter":
		m.ask = ""
		if q == askReset {
			return m.resetKey()
		}
		return m.toggleRecording()
	case (k == "f" && q != askReset) || (k == "r" && q == askReset):
		return m, nil
	}
	m.ask = ""
	return m, nil
}

// setTab — другая вкладка; курсор не уходит за последнюю строку.
func (m *model) setTab(t tab) {
	m.tab = t
	m.cursor = min(m.cursor, len(m.rows())-1)
}

// act — Enter (или F) на строке: переключатель — сразу, без вопроса;
// клавиша — ждать новое сочетание; папка — править текст; остальное —
// править в строке.
func (m model) act() (tea.Model, tea.Cmd) {
	r, ok := m.row()
	if !ok {
		return m, nil
	}
	switch r.kind {
	case rRecAudio:
		c := m.snap.conf
		c.Record.Audio = !c.Record.Audio
		return m.save(c, nil)
	case rReplayOn:
		return m.toggleReplay()
	case rMonitor:
		return m.switchReplays(map[string]bool{r.output: !m.snap.state.Replay[r.output].Enabled}, m.snap.conf)
	case rSound:
		c := m.snap.conf
		c.Replay.Sound = !c.Replay.Sound
		var restart []string
		if o := screenspy.AudioOutput(m.snap.replayEnabled()); o != "" && m.snap.state.Replay[o].Running() {
			restart = []string{o}
		}
		return m.save(c, restart)
	case rKey:
		m.capture, m.picked = true, time.Now()
		return m, nil
	case rFolder:
		m.text, m.textRow, m.picked = []rune(folderValue(r, m.snap.conf)), r, time.Now()
		return m, nil
	}
	if layout(r, m.snap) != nil {
		m.field = newField(r, m.snap)
	}
	return m, nil
}

// save — записать настройки; restart — работающие повторы, которым нужны
// новые параметры.
func (m model) save(c screenspy.Settings, restart []string) (tea.Model, tea.Cmd) {
	if err := m.b.save(c); err != nil {
		m.err = err.Error()
		return m, nil
	}
	if len(restart) > 0 {
		if err := m.b.replayRestart(restart); err != nil {
			m.err = err.Error()
		}
	}
	m.reload()
	return m, nil
}

// runningReplays — мониторы, на которых повтор сейчас работает.
func (m model) runningReplays() []string {
	var outs []string
	for o, u := range m.snap.state.Replay {
		if u.Running() {
			outs = append(outs, o)
		}
	}
	slices.Sort(outs)
	return outs
}

// toggleRecording — запись идёт — остановить всю, нет — начать на мониторе,
// выбранном в окне (с фокусом, названном или всех). Остановка ждёт, пока
// файлы дописаны, поэтому идёт в фоне, а строка мигает оранжевым.
func (m model) toggleRecording() (tea.Model, tea.Cmd) {
	b := m.b
	if rec, _ := m.snap.recording(); len(rec) > 0 {
		m.busy = "stopping…"
		return m, func() tea.Msg { return doneMsg{b.recordStop(rec)} }
	}
	targets := recordTargets(m.snap.conf.Record.Output, m.snap.outputs)
	if len(targets) == 0 {
		m.err = "no monitor to record"
		return m, nil
	}
	m.busy = "starting…"
	return m, func() tea.Msg { return doneMsg{b.recordStart(targets)} }
}

// toggleReplay — повтор целиком. Выключить — запомнить, какие мониторы
// писались, и выключить их; включить — запомненные (из подключённых) или,
// если их нет, монитор с фокусом.
func (m model) toggleReplay() (tea.Model, tea.Cmd) {
	c := m.snap.conf
	want := map[string]bool{}
	if on := m.snap.replayEnabled(); len(on) > 0 {
		c.Replay.Remember = on
		for _, o := range on {
			want[o] = false
		}
		return m.switchReplays(want, c)
	}
	for _, o := range c.Replay.Remember {
		if slices.ContainsFunc(m.snap.outputs, func(x screenspy.Output) bool { return x.Name == o }) {
			want[o] = true
		}
	}
	if len(want) == 0 {
		if f := screenspy.Focused(m.snap.outputs); f != "" {
			want[f] = true
		}
	}
	if len(want) == 0 {
		m.err = "no monitor for instant replay"
		return m, nil
	}
	return m.switchReplays(want, c)
}

// switchReplays — включить или выключить повтор мониторов (want) и
// сохранить настройки c. Если звук должен перейти к другому монитору
// (сменился первый из включённых), оба перезапускаются.
func (m model) switchReplays(want map[string]bool, c screenspy.Settings) (tea.Model, tea.Cmd) {
	before := m.snap.soundOutput()
	if err := m.b.save(c); err != nil {
		m.err = err.Error()
		return m, nil
	}
	for _, o := range slices.Sorted(func(yield func(string) bool) {
		for o := range want {
			if !yield(o) {
				return
			}
		}
	}) {
		if err := m.b.replaySwitch(o, want[o]); err != nil {
			m.err = err.Error()
			break
		}
	}
	m.reload()
	if after := m.snap.soundOutput(); after != before {
		var restart []string
		for _, o := range []string{before, after} {
			if o != "" && !want[o] && m.snap.state.Replay[o].Running() {
				restart = append(restart, o) // только что включённые и так начали со звуком
			}
		}
		if len(restart) > 0 {
			if err := m.b.replayRestart(restart); err != nil {
				m.err = err.Error()
			}
			m.reload()
		}
	}
	return m, nil
}

// fieldKey — клавиши, пока правится строка с ячейками.
func (m model) fieldKey(k string) (tea.Model, tea.Cmd) {
	f := m.field
	switch k {
	case "esc", "backspace", "q":
		m.field = nil
	case "left":
		f.move(-1)
	case "right":
		f.move(+1)
	case "up", "k":
		f.step(+1)
	case "down", "j":
		f.step(-1)
	case "enter", "f":
		return m.saveField()
	default:
		if len(k) == 1 && k[0] >= '0' && k[0] <= '9' {
			f.digit(int(k[0] - '0'))
		}
	}
	return m, nil
}

// saveField — сохранить строку; параметры повтора перезапускают
// работающие повторы.
func (m model) saveField() (tea.Model, tea.Cmd) {
	f := m.field
	c := m.snap.conf
	if err := apply(f.row, f.v, &c, m.snap); err != nil {
		m.err = err.Error()
		return m, nil
	}
	m.field, m.err = nil, ""
	var restart []string
	switch f.row.kind {
	case rBuffer, rFPS, rBitrate:
		if f.row.tab == tabReplay {
			restart = m.runningReplays()
		}
	}
	return m.save(c, restart)
}

// folderValue — своя папка строки (пусто — по умолчанию).
func folderValue(r row, c screenspy.Settings) string {
	switch r.tab {
	case tabRecord:
		return c.Record.Folder
	case tabReplay:
		return c.Replay.Folder
	}
	return c.Shots.Folder
}

// textKey — правка папки (theme.EditText). Пустое поле — папка по
// умолчанию. Папка повтора перезапускает работающие повторы.
func (m model) textKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	switch k {
	case "esc":
		m.text = nil
		return m, nil
	case "enter":
		c := m.snap.conf
		v := string(m.text)
		var restart []string
		switch m.textRow.tab {
		case tabRecord:
			c.Record.Folder = v
		case tabReplay:
			c.Replay.Folder = v
			restart = m.runningReplays()
		default:
			c.Shots.Folder = v
		}
		m.text, m.err = nil, ""
		return m.save(c, restart)
	}
	if t, ok := theme.EditText(msg, m.text, folderLimit); ok {
		m.text = t
	}
	return m, nil
}

// captureKey — ждём новое сочетание: Esc или Backspace — отмена (вне
// текстовых полей Backspace — то же, что Esc), остальное — назначить.
// Вернуть клавишу по умолчанию — R на строке, потом Enter.
func (m model) captureKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	r, _ := m.row()
	if k == "esc" || k == "backspace" {
		m.capture = false
		return m, nil
	}
	combo, ok := swayCombo(msg)
	if !ok {
		return m, nil // одни модификаторы или неизвестная клавиша — ждём дальше
	}
	m.capture = false
	c := m.snap.conf
	if err := m.b.setKey(&c, r.action, combo); err != nil {
		m.err = err.Error()
		return m, nil
	}
	m.err = ""
	m.reload()
	return m, nil
}

// resetKey — вернуть клавишу по умолчанию (после «reset?» и Enter).
func (m model) resetKey() (tea.Model, tea.Cmd) {
	r, ok := m.row()
	if !ok || r.kind != rKey {
		return m, nil
	}
	c := m.snap.conf
	if err := m.b.setKey(&c, r.action, ""); err != nil {
		m.err = err.Error()
		return m, nil
	}
	m.reload()
	return m, nil
}

// hints — подсказки клавиш.
func (m model) hints() []theme.KeyHint {
	switch {
	case m.ask != "":
		do := map[string]string{askStart: "start recording", askStop: "stop and save", askReset: "reset to default"}[m.ask]
		return []theme.KeyHint{{Key: "enter", Do: do}, {Key: "esc", Do: "cancel"}}
	case m.capture:
		return []theme.KeyHint{{Key: "keys", Do: "new combination"}, {Key: "esc", Do: "cancel"}}
	case m.text != nil:
		return []theme.KeyHint{
			{Key: "enter", Do: "save"}, {Key: "empty", Do: "default"}, {Key: "esc", Do: "cancel"},
		}
	case m.field != nil:
		value := "↑↓ 0-9"
		if m.field.cur().kind != cNum {
			value = "↑↓"
		}
		return []theme.KeyHint{
			{Key: "←→", Do: "field"}, {Key: value, Do: "value"},
			{Key: "enter", Do: "save"}, {Key: "esc", Do: "cancel"},
		}
	}
	r, _ := m.row()
	var hs []theme.KeyHint
	hs = append(hs, theme.KeyHint{Key: "↑↓", Do: "select"})
	switch {
	case r.kind == rRecord:
		do := "start"
		if rec, _ := m.snap.recording(); len(rec) > 0 {
			do = "stop"
		}
		hs = append(hs, theme.KeyHint{Key: "f", Do: do})
	case r.toggle():
		hs = append(hs, theme.KeyHint{Key: "enter", Do: "on/off"})
	case r.kind == rKey:
		hs = append(hs, theme.KeyHint{Key: "enter", Do: "change key"})
		if m.snap.conf.Key(r.action) != screenspy.DefaultKeys[r.action] {
			hs = append(hs, theme.KeyHint{Key: "r", Do: "reset"})
		}
	default:
		hs = append(hs, theme.KeyHint{Key: "enter", Do: "edit"})
	}
	return append(hs,
		theme.KeyHint{Key: "←→ 1-" + strconv.Itoa(int(nTabs)), Do: "tabs"},
		theme.KeyHint{Key: "q", Do: "quit"},
	)
}

func (m model) View() tea.View {
	v := tea.NewView("") // при выходе — пустой кадр: блок стирается, как в mnt
	if !m.quit {
		v = tea.NewView(render(m))
	}
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}
