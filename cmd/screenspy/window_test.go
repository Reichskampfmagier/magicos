package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/screenspy"
)

// fake — backend без системы: службы и мониторы — в памяти, вызовы
// записываются.
type fake struct {
	snap  snapshot
	calls []string
}

func newFake() *fake {
	c := screenspy.Defaults()
	c.Shots.Folder = "/pics"
	c.Record.Folder = "/rec"
	c.Replay.Folder = "/rep"
	return &fake{snap: snapshot{
		conf: c,
		state: screenspy.State{
			Replay: map[string]screenspy.Unit{"HDMI-A-2": {Output: "HDMI-A-2", Active: "active", Enabled: true, Memory: 160e6}},
			Record: map[string]screenspy.Unit{},
		},
		outputs: []screenspy.Output{{Name: "HDMI-A-1", Active: true}, {Name: "HDMI-A-2", Active: true, Focused: true}},
		sizes:   [3]int64{1.2e9, 4.1e9, 2e9},
	}}
}

func (f *fake) load() (snapshot, error) { return f.snap, nil }
func (f *fake) save(c screenspy.Settings) error {
	f.snap.conf = c
	f.calls = append(f.calls, "save")
	return nil
}
func (f *fake) replaySwitch(o string, on bool) error {
	f.calls = append(f.calls, fmt.Sprintf("replay %s %v", o, on))
	if on {
		f.snap.state.Replay[o] = screenspy.Unit{Output: o, Active: "active", Enabled: true}
	} else {
		delete(f.snap.state.Replay, o)
	}
	return nil
}
func (f *fake) replayRestart(outs []string) error {
	f.calls = append(f.calls, "restart "+strings.Join(outs, ","))
	return nil
}
func (f *fake) recordStart(outs []string) error {
	f.calls = append(f.calls, "record start "+strings.Join(outs, ","))
	for _, o := range outs {
		f.snap.state.Record[o] = screenspy.Unit{Output: o, Active: "active", Since: time.Now().Add(-75 * time.Second)}
	}
	return nil
}
func (f *fake) recordStop(outs []string) error {
	f.calls = append(f.calls, "record stop "+strings.Join(outs, ","))
	for _, o := range outs {
		delete(f.snap.state.Record, o)
	}
	return nil
}
func (f *fake) setKey(s *screenspy.Settings, a screenspy.Action, combo string) error {
	if combo == "" {
		combo = screenspy.DefaultKeys[a]
	}
	if err := s.SetKey(a, combo); err != nil {
		return err
	}
	f.snap.conf = *s
	f.calls = append(f.calls, "key "+string(a)+" "+s.Key(a))
	return nil
}

func press(k string) tea.KeyPressMsg {
	codes := map[string]rune{"enter": tea.KeyEnter, "esc": tea.KeyEscape, "backspace": tea.KeyBackspace,
		"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight}
	if c, ok := codes[k]; ok {
		return tea.KeyPressMsg{Code: c}
	}
	r := []rune(k)[0]
	return tea.KeyPressMsg{Code: r, Text: k}
}

// keys — нажать клавиши; команды (долгие действия) выполняются сразу.
func keys(m model, ks ...any) model {
	for _, k := range ks {
		var msg tea.Msg
		switch k := k.(type) {
		case string:
			msg = press(k)
		case tea.KeyPressMsg:
			msg = k
		}
		mm, cmd := m.Update(msg)
		m = mm.(model)
		if cmd != nil {
			if d, ok := runCmd(cmd).(doneMsg); ok {
				mm, _ = m.Update(d)
				m = mm.(model)
			}
		}
	}
	return m
}

// runCmd — выполнить команду, если это долгое действие (doneMsg); таймеры
// и прочее не ждём.
func runCmd(cmd tea.Cmd) tea.Msg {
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				if c != nil {
					if d, ok := runCmd(c).(doneMsg); ok {
						return d
					}
				}
			}
		}
		return msg
	case <-time.After(20 * time.Millisecond):
		return nil
	}
}

func frame(m model) string { return ansi.Strip(m.View().Content) }

func TestTabsAndSummary(t *testing.T) {
	m := newModel(newFake())
	out := frame(m)
	for _, want := range []string{"screenspy · HDMI-A-1 · HDMI-A-2", "● HDMI-A-2 · 01m 00s", "○ idle",
		"7.3 GB on disk · replay 160 MB in RAM", "area → clipboard", "Print", "/pics · 1.2 GB", "auto-clean", "030 days"} {
		if !strings.Contains(out, want) {
			t.Errorf("frame lacks %q:\n%s", want, out)
		}
	}
	out = frame(keys(m, "2"))
	for _, want := range []string{"all", "1 hour ≈ 9.0 GB per monitor\n  fps", "start", "Mod4+Ctrl+Print", "Mod4+Shift+Print"} {
		if !strings.Contains(out, want) {
			t.Errorf("recording tab lacks %q:\n%s", want, out)
		}
	}
	out = frame(keys(m, "3"))
	for _, want := range []string{"in RAM ≈ 75 MB per monitor · 75 MB for 1 now\n  buffer", "HDMI-A-1", "Mod4+Print"} {
		if !strings.Contains(out, want) {
			t.Errorf("replay tab lacks %q:\n%s", want, out)
		}
	}
}

// Запись — действие с вопросом: F ставит «start?», Enter подтверждает;
// Enter без вопроса и второе F ничего не делают, другая клавиша снимает вопрос.
func TestRecordAsk(t *testing.T) {
	f := newFake()
	m := keys(newModel(f), "2", "enter")
	if len(f.calls) != 0 {
		t.Fatalf("enter acted: %v", f.calls)
	}
	m = keys(m, "f", "f")
	if m.ask != askStart || len(f.calls) != 0 {
		t.Fatalf("ask %q calls %v", m.ask, f.calls)
	}
	m = keys(m, "down")
	if m.ask != "" || m.cursor != 0 {
		t.Fatalf("other key: ask %q cursor %d", m.ask, m.cursor)
	}
	m = keys(m, "f", "enter")
	if !slices.Contains(f.calls, "record start HDMI-A-2") {
		t.Fatalf("calls = %v", f.calls)
	}
	if out := frame(m); !strings.Contains(out, "HDMI-A-2 1:1") {
		t.Errorf("recording time missing:\n%s", out)
	}
	m = keys(m, "f")
	if m.ask != askStop {
		t.Fatalf("ask = %q", m.ask)
	}
	keys(m, "enter")
	if !slices.Contains(f.calls, "record stop HDMI-A-2") {
		t.Fatalf("calls = %v", f.calls)
	}
}

// Выбор «all» в окне — запись всех мониторов из окна.
func TestRecordAllFromWindow(t *testing.T) {
	f := newFake()
	m := keys(newModel(f), "2", "down", "enter", "left", "enter") // focused → (влево по кругу) all
	if f.snap.conf.Record.Output != screenspy.AllOutputs {
		t.Fatalf("output = %q", f.snap.conf.Record.Output)
	}
	keys(m, "up", "f", "enter")
	if !slices.Contains(f.calls, "record start HDMI-A-1,HDMI-A-2") {
		t.Fatalf("calls = %v", f.calls)
	}
}

// Клавиши sway: win+ctrl — монитор с фокусом (выбор в окне не важен),
// win+shift — все.
func TestHotkeyTargets(t *testing.T) {
	outs := newFake().snap.outputs
	if got := recordTargets("", outs); !slices.Equal(got, []string{"HDMI-A-2"}) {
		t.Errorf("focused = %v", got)
	}
	if got := recordTargets(screenspy.AllOutputs, outs); !slices.Equal(got, []string{"HDMI-A-1", "HDMI-A-2"}) {
		t.Errorf("all = %v", got)
	}
}

func TestReplayOffRemembersAndOn(t *testing.T) {
	f := newFake()
	m := keys(newModel(f), "3", "enter") // enabled → off
	if f.snap.replayOn() || !slices.Equal(f.snap.conf.Replay.Remember, []string{"HDMI-A-2"}) {
		t.Fatalf("off: state %v remember %v", f.snap.state.Replay, f.snap.conf.Replay.Remember)
	}
	keys(m, "enter") // on — запомненный монитор
	if !f.snap.state.Replay["HDMI-A-2"].Enabled || f.snap.state.Replay["HDMI-A-1"].Enabled {
		t.Fatalf("on: %v", f.snap.state.Replay)
	}
}

// Звук — у первого из включённых мониторов: включили HDMI-A-1 — звук
// переходит к нему, HDMI-A-2 перезапускается без звука.
func TestSoundMovesToFirst(t *testing.T) {
	f := newFake()
	f.snap.conf.Replay.Sound = true
	m := newModel(f)
	if !strings.Contains(frame(keys(m, "3")), "HDMI-A-2             off   on    sound") {
		t.Errorf("sound mark:\n%s", frame(keys(m, "3")))
	}
	m = keys(m, "3", "down", "enter")
	if !f.snap.state.Replay["HDMI-A-1"].Enabled || !slices.Contains(f.calls, "restart HDMI-A-2") {
		t.Fatalf("state %v calls %v", f.snap.state.Replay, f.calls)
	}
	if out := frame(m); !strings.Contains(out, "HDMI-A-1             off   on    sound") {
		t.Errorf("sound should move to HDMI-A-1:\n%s", out)
	}
}

func TestBufferRestartsRunning(t *testing.T) {
	f := newFake()
	// buffer: строки enabled, HDMI-A-1, HDMI-A-2, audio, buffer.
	keys(newModel(f), "3", "down", "down", "down", "down", "enter", "0", "2", "enter")
	if f.snap.conf.Replay.Seconds != 120 || !slices.Contains(f.calls, "restart HDMI-A-2") {
		t.Fatalf("seconds %d calls %v", f.snap.conf.Replay.Seconds, f.calls)
	}
	m := keys(newModel(f), "3", "down", "down", "down", "down", "enter", "0", "0", "right", "0", "0", "enter")
	if m.err == "" || f.snap.conf.Replay.Seconds != 120 {
		t.Errorf("zero buffer accepted: %d", f.snap.conf.Replay.Seconds)
	}
}

func TestCleanRow(t *testing.T) {
	f := newFake()
	// screenshots: area, edit, full, folder, auto-clean.
	keys(newModel(f), "down", "down", "down", "down", "enter", "right", "7", "enter")
	if c := f.snap.conf.Shots.Clean; c.Off || c.Days != 7 {
		t.Fatalf("clean = %+v", c)
	}
	keys(newModel(f), "down", "down", "down", "down", "enter", "up", "enter")
	if !f.snap.conf.Shots.Clean.Off {
		t.Fatal("clean not switched off")
	}
}

func TestKeyCaptureAndReset(t *testing.T) {
	f := newFake()
	shiftS := tea.KeyPressMsg{Code: 's', Mod: tea.ModSuper | tea.ModShift}
	m := keys(newModel(f), "enter", shiftS)
	if f.snap.conf.Key(screenspy.AreaClip) != "Mod4+Shift+s" {
		t.Fatalf("key = %q calls %v", f.snap.conf.Key(screenspy.AreaClip), f.calls)
	}
	// R — вопрос; любая другая клавиша снимает его.
	m = keys(m, "r", "down")
	if f.snap.conf.Key(screenspy.AreaClip) != "Mod4+Shift+s" || m.cursor != 0 {
		t.Fatalf("reset without confirm: %q cursor %d", f.snap.conf.Key(screenspy.AreaClip), m.cursor)
	}
	m = keys(m, "r", "r", "enter") // повторное R ничего не меняет — вопрос снят, Enter правит заново
	m = keys(m, "esc")
	keys(m, "r", "enter")
	if f.snap.conf.Key(screenspy.AreaClip) != "Print" {
		t.Fatalf("after reset: %q", f.snap.conf.Key(screenspy.AreaClip))
	}
	// Esc и Backspace отменяют ввод клавиши.
	before := len(f.calls)
	keys(newModel(f), "enter", "backspace", "enter", "esc")
	if len(f.calls) != before {
		t.Errorf("cancel changed something: %v", f.calls[before:])
	}
}

func TestFolderEdit(t *testing.T) {
	f := newFake()
	m := keys(newModel(f), "down", "down", "down", "enter")
	m = keys(m, tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModCtrl})
	m = keys(m, "/", "s", "enter")
	if f.snap.conf.Shots.Folder != "/s" {
		t.Fatalf("folder = %q", f.snap.conf.Shots.Folder)
	}
	keys(m, "enter", tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModCtrl}, "enter")
	if f.snap.conf.Shots.Folder != "" {
		t.Fatalf("empty folder should mean default, got %q", f.snap.conf.Shots.Folder)
	}
}

func TestSwayCombo(t *testing.T) {
	for _, c := range []struct {
		msg  tea.KeyPressMsg
		want string
		ok   bool
	}{
		{tea.KeyPressMsg{Code: tea.KeyPrintScreen, Mod: tea.ModCtrl | tea.ModShift}, "Ctrl+Shift+Print", true},
		{tea.KeyPressMsg{Code: 'ы', BaseCode: 's', Mod: tea.ModSuper}, "Mod4+s", true},
		{tea.KeyPressMsg{Code: tea.KeyF12}, "F12", true},
		{tea.KeyPressMsg{Code: tea.KeyLeftShift}, "", false},
	} {
		got, ok := swayCombo(c.msg)
		if got != c.want || ok != c.ok {
			t.Errorf("swayCombo(%v) = %q %v, want %q %v", c.msg, got, ok, c.want, c.ok)
		}
	}
}

// PREVIEW=1 go test ./cmd/screenspy -run Preview -v — кадры окна на
// подделке и на настоящей системе (только читает).
func TestPreview(t *testing.T) {
	if os.Getenv("PREVIEW") == "" {
		t.Skip()
	}
	show := func(m model, w int, ks ...any) {
		m.width = w
		fmt.Println(frame(keys(m, ks...)))
		fmt.Println()
	}
	f := newFake()
	show(newModel(f), 80)
	show(newModel(f), 80, "2")
	show(newModel(f), 80, "3")
	show(newModel(f), 80, "2", "f")
	show(newModel(f), 80, "down", "down", "down", "down", "enter")
	show(newModel(f), 50, "3")
	show(newModel(newSystem()), 80, "3")
}
