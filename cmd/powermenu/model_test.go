package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/polkit"
	"magicos/internal/power"
)

type fake struct {
	pending   []power.Pending
	scheduled []power.Request
	canceled  []power.Pending
	autosleep power.Autosleep
	log       []string
	closed    int // сколько раз оставили отметку ForcedMark
}

func (f *fake) List() ([]power.Pending, error)      { return f.pending, nil }
func (f *fake) Schedule(r power.Request) error      { f.scheduled = append(f.scheduled, r); return nil }
func (f *fake) Cancel(p power.Pending) error        { f.canceled = append(f.canceled, p); return nil }
func (f *fake) Autosleep() power.Autosleep          { return f.autosleep }
func (f *fake) NextAuth() polkit.Request            { select {} }
func (f *fake) Updates() (power.Updates, error)     { return power.Updates{}, nil }
func (f *fake) Log(power.Pending) ([]string, error) { return f.log, nil }
func (f *fake) Closed(time.Time) error              { f.closed++; return nil }

// press — клавиша; если модель вернула команду с результатом действия,
// выполняет её и отдаёт результат модели.
func press(t *testing.T, m model, keys ...string) (model, tea.Cmd) {
	t.Helper()
	var cmd tea.Cmd
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "up":
			msg = tea.KeyPressMsg{Code: tea.KeyUp}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		case "left":
			msg = tea.KeyPressMsg{Code: tea.KeyLeft}
		case "right":
			msg = tea.KeyPressMsg{Code: tea.KeyRight}
		case "backspace":
			msg = tea.KeyPressMsg{Code: tea.KeyBackspace}
		default:
			msg = tea.KeyPressMsg{Code: rune(k[0]), Text: k}
		}
		mm, c := m.Update(msg)
		m, cmd = mm.(model), c
		if done, ok := findDone(cmd); ok {
			mm, cmd = m.Update(done)
			m = mm.(model)
		}
	}
	return m, cmd
}

// findDone выполняет команду (и команды из пачки) и ищет итог действия.
// Частые кадры (pulse) ждут не дольше theme.PulseFrame.
func findDone(cmd tea.Cmd) (doneMsg, bool) {
	if cmd == nil {
		return doneMsg{}, false
	}
	switch msg := cmd().(type) {
	case doneMsg:
		return msg, true
	case tea.BatchMsg:
		for _, c := range msg {
			if d, ok := findDone(c); ok {
				return d, true
			}
		}
	}
	return doneMsg{}, false
}

// Enter выбирает действие, курсор — на when: второй Enter ничего не
// делает. Выполняет только Enter на строке action.
func TestChooseThenConfirm(t *testing.T) {
	f := &fake{}
	m := newModel(f)
	m, _ = press(t, m, "down", "down", "down", "enter", "enter") // poweroff, двойной Enter
	if len(f.scheduled) != 0 || m.opts == nil || m.opts.current() != fWhen {
		t.Fatalf("double enter must only choose: %+v", f.scheduled)
	}
	var rows []string
	for _, l := range strings.Split(ansi.Strip(m.View().Content), "\n") {
		rows = append(rows, strings.TrimRight(l, " "))
	}
	view := strings.Join(rows, "\n")
	if !strings.Contains(view, "action:    poweroff") || !strings.Contains(view, "› when") || strings.Contains(view, "○") {
		t.Fatalf("list, then the block:\n%s", view)
	}
	m, _ = press(t, m, "up", "enter") // на action
	if len(f.scheduled) != 1 || f.scheduled[0] != (power.Request{Action: power.Poweroff}) {
		t.Fatalf("scheduled %+v", f.scheduled)
	}
	if !m.quit {
		t.Error("immediate poweroff must close the window")
	}
}

func TestClearChoice(t *testing.T) {
	m := newModel(&fake{})
	m, _ = press(t, m, "p", "esc")
	if m.opts != nil || m.cursor != int(power.Poweroff) || m.quit {
		t.Fatal("esc must clear the choice, cursor on the action")
	}
	m, _ = press(t, m, "p", "backspace") // Backspace — то же, что Esc
	if m.opts != nil || m.quit {
		t.Fatal("backspace must clear the choice")
	}
	m, _ = press(t, m, "p", "up", "up") // выше action — в список, выбор остаётся
	if m.opts == nil || m.opts.inside || m.cursor != int(power.Poweroff) {
		t.Fatalf("up out of the block: opts %+v cursor %d", m.opts, m.cursor)
	}
	m, _ = press(t, m, "up", "down", "down") // по списку и обратно в блок
	if !m.opts.inside || m.opts.current() != fConfirm {
		t.Fatalf("down into the block: %+v", m.opts)
	}
	m, _ = press(t, m, "up", "esc", "backspace")
	if !m.quit {
		t.Fatal("esc clears, then backspace quits")
	}
}

// Другое действие сохраняет срок и обновление прежнего выбора.
func TestSwitchKeepsOptions(t *testing.T) {
	m := newModel(&fake{})
	m, _ = press(t, m, "p", "4", "5", "down", "right", "r")
	o := m.opts
	if o.action != power.Reboot || o.delay().In != 45*time.Minute || !o.update || o.current() != fWhen {
		t.Fatalf("%+v", o)
	}
}

func TestEnterOnOptionDoesNothing(t *testing.T) {
	f := &fake{}
	m := newModel(f)
	m, _ = press(t, m, "p", "enter")
	if m.opts.current() != fWhen || len(f.scheduled) != 0 {
		t.Fatalf("enter on an option must not confirm: %+v", f.scheduled)
	}
}

func TestTimeEntry(t *testing.T) {
	f := &fake{}
	m := newModel(f)
	m, _ = press(t, m, "r", "9", "0") // с «now» цифры идут во «через»
	if m.opts.current() != fWhen {
		t.Fatalf("row %v", m.opts.current())
	}
	if got := m.opts.delay(); got != (power.Delay{Mode: power.In, In: 90 * time.Minute}) {
		t.Fatalf("in: %+v", got)
	}
	view := m.View().Content
	if !strings.Contains(view, "in 00:90") || !strings.Contains(view, "now") || !strings.Contains(view, "at ") {
		t.Errorf("when row:\n%s", ansi.Strip(view))
	}
	m, _ = press(t, m, "right", "2", "5", "7", "5") // «в», больше предела
	if got := m.opts.delay(); got != (power.Delay{Mode: power.At, At: 23*60 + 59}) {
		t.Fatalf("at: %+v", got)
	}
	m, _ = press(t, m, "left", "left") // назад на «now»
	if got := m.opts.delay(); got.Mode != power.Now {
		t.Fatalf("now: %+v", got)
	}
}

func TestUpdateRows(t *testing.T) {
	f := &fake{}
	m := newModel(f)
	m, _ = press(t, m, "p", "down") // на «update»
	if m.opts.current() != fUpdate {
		t.Fatalf("row %v", m.opts.current())
	}
	if len(m.opts.fields()) != 3 {
		t.Fatalf("on error shown without update: %v", m.opts.fields())
	}
	m, _ = press(t, m, "right", "down", "right", "up", "up", "up", "enter")
	want := power.Request{Action: power.Poweroff, Update: true, OnError: power.GoOnError}
	if len(f.scheduled) != 1 || f.scheduled[0] != want {
		t.Fatalf("scheduled %+v", f.scheduled)
	}
	if m.quit || m.opts != nil {
		t.Error("update: the choice is done, the window stays")
	}
}

func TestLogoutAutosleep(t *testing.T) {
	f := &fake{autosleep: power.AutosleepAlways}
	m := newModel(f)
	m, _ = press(t, m, "l", "down")
	if m.opts.current() != fAutosleep || m.opts.autosleep != power.AutosleepAlways {
		t.Fatalf("%+v", m.opts)
	}
	m, _ = press(t, m, "left", "up", "up", "enter")
	if len(f.scheduled) != 1 || f.scheduled[0].Autosleep != power.AutosleepOnce {
		t.Fatalf("%+v", f.scheduled)
	}
}

// Назначенное — экран выполнения: X ставит вопрос, повторное X ничего не
// меняет, другая клавиша снимает вопрос, Enter отменяет.
func TestCancelQuestion(t *testing.T) {
	f := &fake{pending: []power.Pending{{Request: power.Request{Action: power.Suspend}, When: time.Now().Add(time.Hour)}}}
	m := newModel(f)
	mm, _ := m.Update(listMsg{ps: f.pending})
	m = mm.(model)
	if !m.executing() {
		t.Fatal("pending must show the execution screen")
	}
	m, _ = press(t, m, "x", "x")
	if !m.asking || len(f.canceled) != 0 {
		t.Fatal("x twice must only ask")
	}
	m, _ = press(t, m, "c") // любая другая клавиша снимает вопрос
	if m.asking || !m.executing() {
		t.Fatal("other key must only drop the question")
	}
	m, _ = press(t, m, "x", "enter")
	if len(f.canceled) != 1 {
		t.Fatalf("canceled %+v", f.canceled)
	}
}

// Выбрать другое поверх назначенного нельзя: F и буквы действий на
// экране выполнения ничего не делают.
func TestNoChangeWhileExecuting(t *testing.T) {
	f := &fake{pending: []power.Pending{{Request: power.Request{Action: power.Suspend}, When: time.Now().Add(time.Hour)}}}
	m := newModel(f)
	mm, _ := m.Update(listMsg{ps: f.pending})
	m = mm.(model)
	m, _ = press(t, m, "f", "r", "enter")
	if !m.executing() || m.opts != nil || len(f.scheduled) != 0 {
		t.Fatal("execution screen must stay")
	}
}

// Ход обновления — из вывода pacman.
func TestExecUpdating(t *testing.T) {
	f := &fake{pending: []power.Pending{{Request: power.Request{Action: power.Reboot, Update: true}, Status: power.Running}},
		log: []string{":: Starting full system upgrade...", "(12/40) upgrading linux"}}
	m := newModel(f)
	mm, _ := m.Update(m.list()())
	m = mm.(model)
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "install") || !strings.Contains(view, "12 / 40  linux") || strings.Contains(view, "x cancel") {
		t.Fatalf("%s", view)
	}
}

func TestRunningUpdateNotCancelable(t *testing.T) {
	f := &fake{pending: []power.Pending{{Request: power.Request{Action: power.Logout, Update: false}, Status: power.Running},
		{Request: power.Request{Action: power.Suspend}}}}
	f.pending[0].Request = power.Request{Action: power.Reboot, Update: true}
	m := newModel(f)
	mm, _ := m.Update(listMsg{ps: f.pending})
	m = mm.(model)
	m.cursor = int(power.Reboot)
	m, _ = press(t, m, "x")
	if m.asking {
		t.Fatal("running update must not be cancelable")
	}
}

func TestAuthField(t *testing.T) {
	m := newModel(&fake{})
	m.busy = true
	req := polkit.Request{User: "me", Reply: make(chan []byte, 1), Result: make(chan error, 1)}
	mm, _ := m.Update(authRequestMsg{req})
	m = mm.(model)
	if m.auth == nil {
		t.Fatal("no password field")
	}
	for _, r := range "qx" { // буквы — в поле, а не команды
		mm, _ = m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = mm.(model)
	}
	mm, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m = mm.(model)
	req.Result <- nil
	if res := cmd().(authResultMsg); res.err != nil {
		t.Fatal(res.err)
	}
	if string(<-req.Reply) != "qx" {
		t.Fatal("password not sent")
	}
}

func TestCountdown(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "0:00", 65 * time.Second: "1:05", time.Hour + 12*time.Minute + 5*time.Second: "1:12:05", -time.Second: "0:00",
	} {
		if got := countdown(d); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
}

// Частые кадры — только когда что-то мигает, как в clock.
func TestPulsing(t *testing.T) {
	m := newModel(&fake{})
	if !m.pulsing() {
		t.Fatal("the empty arrow blinks while choosing")
	}
	m, _ = press(t, m, "p")
	if !m.pulsing() {
		t.Fatal("selected time blinks")
	}
	m, _ = press(t, m, "up")
	if m.pulsing() {
		t.Fatal("action row does not blink")
	}
	m = newModel(&fake{})
	m.pending = []power.Pending{{Request: power.Request{Action: power.Suspend}, When: time.Now().Add(time.Hour)}}
	if !m.pulsing() {
		t.Fatal("pending action blinks")
	}
	m.pending[0].Status = power.Failed
	if m.pulsing() {
		t.Fatal("failed update does not blink")
	}
}

// Во время обновления updates — из списка pacman, а не из checkupdates.
func TestUpdatesWhileUpdating(t *testing.T) {
	f := &fake{pending: []power.Pending{{Request: power.Request{Action: power.Reboot, Update: true}, Status: power.Running}},
		log: []string{":: Starting full system upgrade...", "Package (40)  Old  New", "core/linux  1  2", "", ":: Processing package changes...", "upgrading linux..."}}
	m := newModel(f)
	m.kernels = []string{"linux"}
	m.updates = &power.Updates{Count: 3} // checkupdates уже видит обновлённое
	mm, _ := m.Update(m.list()())
	m = mm.(model)
	if got := ansi.Strip(m.updatesLine(m.st)); !strings.Contains(got, "40 packages · incl. linux") {
		t.Fatalf("%q", got)
	}
}
