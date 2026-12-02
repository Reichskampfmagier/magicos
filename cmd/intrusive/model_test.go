package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/clock"
)

// fakeClock — clockd в памяти.
type fakeClock struct{ x clock.Sleep }

func (c *fakeClock) Sleep() (clock.Sleep, error)  { return c.x, nil }
func (c *fakeClock) SetSleep(x clock.Sleep) error { c.x = x; return nil }

// fakeGamma — гамма экранов в памяти: что поставили и закрыли ли.
type fakeGamma struct {
	temp   int
	closed bool
}

func (g *fakeGamma) Set(t int) error { g.temp = t; return nil }
func (g *fakeGamma) Close() error    { g.closed = true; return nil }

// testFiles — backend в своей временной папке; now — часы теста.
func testFiles(t *testing.T, demo bool) *files {
	dir := t.TempDir()
	now := time.UnixMilli(1_800_000_000_000)
	return &files{
		conf: filepath.Join(dir, "intrusive.json"), state: filepath.Join(dir, EyeState),
		sleepState: filepath.Join(dir, SleepState), guardState: filepath.Join(dir, GuardState), previewFile: filepath.Join(dir, Preview),
		clock: &fakeClock{clock.DefaultSleep},
		now:   func() time.Time { return now }, demo: demo, demoUntil: now.Add(30 * time.Second),
	}
}

// writeState — как будто EyeSaver.qml записал состояние ago назад.
func writeState(t *testing.T, f *files, es eyeState, ago time.Duration) {
	es.At = f.now().Add(-ago).UnixMilli()
	b, _ := json.Marshal(es)
	if err := os.WriteFile(f.state, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func press(m model, code rune) model {
	mm, _ := m.Update(tea.KeyPressMsg{Code: code})
	return mm.(model)
}

// Из нескольких действий показывается самое важное: охрана важнее перерыва.
func TestTopAction(t *testing.T) {
	s, _ := testFiles(t, true).load()
	if a, ok := s.top(); !ok || a.who != neugierGuard {
		t.Fatalf("top = %v %v, want neugier-guard", a, ok)
	}
}

// eye-saver работает, только если его состояние свежее; рамка — действие.
func TestEyeState(t *testing.T) {
	f := testFiles(t, false)
	c := defaults()
	c.EyeSaver.Enabled = true
	f.save(c)
	if s, _ := f.load(); s.running[eyeSaver] {
		t.Fatal("running without a state file")
	}
	writeState(t, f, eyeState{Work: 2800, Warning: true}, time.Second)
	s, _ := f.load()
	if !s.running[eyeSaver] || !s.wants(eyeSaver) || s.work != 2800 {
		t.Fatalf("fresh state: running %v wants %v work %d", s.running[eyeSaver], s.wants(eyeSaver), s.work)
	}
	writeState(t, f, eyeState{Warning: true}, 10*time.Second)
	if s, _ := f.load(); s.running[eyeSaver] || s.wants(eyeSaver) {
		t.Fatal("stale state still counts")
	}
}

// По умолчанию всё выключено. Enter на «enabled» включает помощника
// текущей вкладки и пишет файл; на nextday — переключает nextday.
func TestToggle(t *testing.T) {
	f := testFiles(t, false)
	m := newModel(f)
	m = press(m, '3')
	m = press(m, tea.KeyEnter)
	c, err := readConf(f.conf)
	if err != nil || !c.NeugierGuard.Enabled || c.EyeSaver.Enabled || c.SleepSaver.Enabled {
		t.Fatalf("after toggle: %+v %v", c, err)
	}
	m = press(m, tea.KeyUp)
	m = press(m, tea.KeyEnter)
	if c, _ := readConf(f.conf); !c.Nextday {
		t.Fatal("nextday not toggled")
	}
}

// Промежуток правится на табло: цифры, ←, Enter — и уходит в файл.
func TestEditDuration(t *testing.T) {
	f := testFiles(t, false)
	m := newModel(f)
	m = press(m, tea.KeyDown) // first warning
	m = press(m, tea.KeyEnter)
	if m.field == nil || m.field.row != rWarn {
		t.Fatal("field not opened")
	}
	m = press(m, '1') // часы: 01
	m = press(m, tea.KeyRight)
	m = press(m, '3') // минуты: 03
	m = press(m, '0') // 30
	m = press(m, tea.KeyEnter)
	if c, _ := readConf(f.conf); c.EyeSaver.WarnAfter != 90*60 {
		t.Fatalf("warnAfter = %d, want 5400", c.EyeSaver.WarnAfter)
	}
	// Ноль не сохраняется; Esc — отмена без записи.
	m = press(m, tea.KeyDown) // idle reset
	m = press(m, tea.KeyEnter)
	m = press(m, '0')
	m = press(m, tea.KeyLeft)
	m = press(m, '0')
	m = press(m, tea.KeyEnter)
	if m.field == nil || m.err == "" {
		t.Fatal("zero accepted")
	}
	m = press(m, tea.KeyEscape)
	if c, _ := readConf(f.conf); m.field != nil || c.EyeSaver.IdleReset != 5*60 {
		t.Fatalf("esc: field %v idle %d", m.field, c.EyeSaver.IdleReset)
	}
}

// На вкладке, где строк меньше, курсор встаёт на последнюю.
func TestCursorClamp(t *testing.T) {
	m := newModel(testFiles(t, false))
	m = press(m, '2')
	for range 6 {
		m = press(m, tea.KeyDown)
	}
	m = press(m, '3')
	if want := len(tabRows(neugierGuard)) - 1; m.cursor != want {
		t.Fatalf("cursor = %d, want %d", m.cursor, want)
	}
}

// Охрана работает, если пишет состояние; взведена — требует win+q, за ПК
// сели — со сроком. Тихий режим и окно ожидания — в настройках.
func TestGuard(t *testing.T) {
	f := testFiles(t, false)
	m := newModel(f)
	m = press(m, '3')
	m = press(m, tea.KeyEnter) // enabled
	m = press(m, tea.KeyDown)
	m = press(m, tea.KeyDown)
	m = press(m, tea.KeyEnter) // silent mode
	m = press(m, tea.KeyDown)
	m = press(m, tea.KeyEnter)
	m = press(m, tea.KeyRight)
	m = press(m, '9')
	m = press(m, tea.KeyEnter) // wait window 9s
	c, _ := readConf(f.conf)
	if g := c.NeugierGuard; !g.Enabled || !g.Silent || g.Wait != 9 || g.ArmAfter != 20*60 {
		t.Fatalf("guard = %+v", g)
	}
	if s, _ := f.load(); s.running[neugierGuard] {
		t.Fatal("no state: the guard is not running")
	}
	deadline := f.now().Add(4 * time.Second)
	b, _ := json.Marshal(guardState{At: f.now().UnixMilli(), Armed: true, Waiting: true, Deadline: deadline.UnixMilli()})
	if err := os.WriteFile(f.guardState, b, 0o644); err != nil {
		t.Fatal(err)
	}
	s, _ := f.load()
	a, ok := s.top()
	if !s.running[neugierGuard] || !ok || a.who != neugierGuard || !a.deadline.Equal(deadline) {
		t.Fatalf("running %v, action %+v", s.running, a)
	}
	b, _ = json.Marshal(guardState{At: f.now().UnixMilli(), Armed: true})
	if err := os.WriteFile(f.guardState, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.load(); len(s.actions) != 1 || !s.actions[0].deadline.IsZero() {
		t.Fatalf("armed: win+q without a deadline: %+v", s.actions)
	}
}

// Выход — сразу; клавиши в русской раскладке работают.
func TestQuitCyrillic(t *testing.T) {
	if m := press(newModel(testFiles(t, false)), 'й'); !m.quit {
		t.Fatal("й did not quit")
	}
}

// Кадр не шире окна ни в узком, ни в широком терминале, на любой вкладке.
func TestWidth(t *testing.T) {
	for _, w := range []int{30, 64, blockW, 200} {
		for tab := range nHelpers {
			m := newModel(testFiles(t, true))
			for _, line := range strings.Split(render(screen{
				st: m.st, now: m.now, snap: m.snap, tab: tab, cursor: 1, width: w, hints: m.hints(),
				field: newField(rNight, values(rNight, m.snap)),
			}), "\n") {
				if got := lipgloss.Width(line); got > min(w, blockW) {
					t.Fatalf("width %d: line %q is %d wide", w, ansi.Strip(line), got)
				}
			}
		}
	}
}

func TestCountdown(t *testing.T) {
	for d, want := range map[time.Duration]string{24 * time.Second: "0:24", 90 * time.Second: "1:30", -time.Second: "0:00", 500 * time.Millisecond: "0:01"} {
		if got := countdown(d); got != want {
			t.Errorf("countdown(%v) = %q, want %q", d, got, want)
		}
	}
}

// bed time — общее с clock: правка уходит в clockd, в файл intrusive — нет.
func TestBedTime(t *testing.T) {
	f := testFiles(t, false)
	m := newModel(f)
	m = press(m, '2')
	m = press(m, tea.KeyDown) // bed time
	m = press(m, tea.KeyEnter)
	m = press(m, '2') // часы: 02
	m = press(m, '3') // 23
	m = press(m, tea.KeyRight)
	m = press(m, '3') // минуты: 03
	m = press(m, '0') // 30
	m = press(m, tea.KeyEnter)
	if got := f.clock.(*fakeClock).x.Bed; got != 23*60+30 || m.field != nil {
		t.Fatalf("bed = %d, field %v, err %q", got, m.field, m.err)
	}
	if m.snap.bed != 23*60+30 {
		t.Fatalf("snapshot bed = %d", m.snap.bed)
	}
	// Совпадает с подъёмом — не сохраняется.
	m = press(m, tea.KeyEnter)
	m = press(m, '7')
	m = press(m, tea.KeyRight)
	m = press(m, '0')
	m = press(m, tea.KeyEnter)
	if m.err != errSameAsUp.Error() {
		t.Fatalf("err = %q", m.err)
	}
}

// forced powermenu уходит в минус: «-» на ячейке знака.
func TestPowermenuSign(t *testing.T) {
	f := testFiles(t, false)
	m := newModel(f)
	m = press(m, '2')
	for range 3 {
		m = press(m, tea.KeyDown)
	}
	m = press(m, tea.KeyEnter)
	m = press(m, '-')
	m = press(m, tea.KeyEnter)
	if c, _ := readConf(f.conf); c.SleepSaver.PowermenuAt != -5*60 {
		t.Fatalf("powermenuAt = %d, want -300", c.SleepSaver.PowermenuAt)
	}
}

// night light: температура и start в одной строке; start позже full — нельзя.
func TestNightLight(t *testing.T) {
	f := testFiles(t, false)
	m := newModel(f)
	m = press(m, '2')
	for range 6 { // до night light
		m = press(m, tea.KeyDown)
	}
	m = press(m, tea.KeyEnter)
	m = press(m, tea.KeyRight) // температура
	for _, d := range "2700" {
		m = press(m, d)
	}
	m = press(m, tea.KeyRight) // знак start
	m = press(m, tea.KeyRight) // часы start
	m = press(m, '3')
	m = press(m, tea.KeyEnter)
	c, _ := readConf(f.conf)
	if n := c.SleepSaver.Night; n.Temp != 2700 || n.Start != -(3*3600+40*60) || n.Full != -20*60 || n.Day != 6*60 || !n.Enabled {
		t.Fatalf("night = %+v", n)
	}
	m = press(m, tea.KeyEnter)
	m = press(m, tea.KeyRight)
	m = press(m, tea.KeyRight)
	m = press(m, tea.KeyUp) // знак start: плюс — позже full
	m = press(m, tea.KeyEnter)
	if m.err != errStartFull.Error() {
		t.Fatalf("err = %q", m.err)
	}
}

// Рамка sleep-saver — действие «go to sleep»; wlsunset не работает — ошибка.
func TestSleepState(t *testing.T) {
	f := testFiles(t, false)
	c := defaults()
	c.SleepSaver.Enabled = true
	f.save(c)
	// Первое предупреждение — только рамка, действия не требует.
	b, _ := json.Marshal(sleepState{At: f.now().UnixMilli(), Warning: true, Night: true})
	os.WriteFile(f.sleepState, b, 0o644)
	s, _ := f.load()
	if !s.running[sleepSaver] || s.wants(sleepSaver) || !s.nightError {
		t.Fatalf("first: running %v wants %v nightError %v", s.running[sleepSaver], s.wants(sleepSaver), s.nightError)
	}
	// Второе (bed time) — требует.
	b, _ = json.Marshal(sleepState{At: f.now().UnixMilli(), Warning: true, Alarm: true})
	os.WriteFile(f.sleepState, b, 0o644)
	if s, _ := f.load(); !s.wants(sleepSaver) {
		t.Fatal("second warning wants nothing")
	}
}

// Сверху — действие того, кто выше в иерархии: eye-saver выше sleep-saver.
func TestPriority(t *testing.T) {
	s := snapshot{actions: []action{{who: sleepSaver}, {who: eyeSaver}}}
	if a, _ := s.top(); a.who != eyeSaver {
		t.Fatalf("top = %s, want eye-saver", helperNames[a.who])
	}
}

// Пока в night light выбрана температура, она пишется в файл (он
// останавливает wlsunset) и ставится в гамму экранов; меняется — на месте;
// ушли с ячейки или закончили — гамма отдана, файл убран.
func TestPreview(t *testing.T) {
	f := testFiles(t, false)
	m := newModel(f)
	m = press(m, '2')
	for range 6 { // до night light
		m = press(m, tea.KeyDown)
	}
	m = press(m, tea.KeyEnter)
	if _, err := os.Stat(f.previewFile); err == nil || m.opening {
		t.Fatal("preview on the toggle cell")
	}
	m = press(m, tea.KeyRight) // температура
	if !m.opening {
		t.Fatal("gamma is not being opened")
	}
	g := &fakeGamma{}
	mm, _ := m.Update(gammaMsg{g: g})
	m = mm.(model)
	if g.temp != 3500 {
		t.Fatalf("gamma = %d, want 3500", g.temp)
	}
	m = press(m, tea.KeyDown) // 3400
	b, err := os.ReadFile(f.previewFile)
	var p struct{ Temp int }
	if err != nil || json.Unmarshal(b, &p) != nil || p.Temp != 3400 || g.temp != 3400 {
		t.Fatalf("preview file %s (%v), gamma %d", b, err, g.temp)
	}
	m = press(m, tea.KeyRight)
	if _, err := os.Stat(f.previewFile); err == nil || !g.closed || m.gamma != nil {
		t.Fatal("preview stays after leaving the cell")
	}
	// Гамма открылась, когда с ячейки уже ушли, — сразу отдаётся.
	m = press(m, tea.KeyLeft)
	m = press(m, tea.KeyEscape)
	late := &fakeGamma{}
	mm, _ = m.Update(gammaMsg{g: late})
	m = mm.(model)
	if !late.closed || m.gamma != nil {
		t.Fatal("late gamma is kept")
	}
}

// cancel logout — переключатель: Enter сразу; idle logout — off/on и время.
func TestLogoutRows(t *testing.T) {
	f := testFiles(t, false)
	m := newModel(f)
	m = press(m, '2')
	for range 4 {
		m = press(m, tea.KeyDown)
	}
	m = press(m, tea.KeyEnter) // cancel logout: on → off
	c, _ := readConf(f.conf)
	if !c.SleepSaver.LockLogout {
		t.Fatal("cancel logout must turn off at once")
	}
	m = press(m, tea.KeyDown)
	m = press(m, tea.KeyEnter) // уже on — по умолчанию
	m = press(m, tea.KeyRight)
	m = press(m, tea.KeyRight) // минуты
	m = press(m, '4')
	m = press(m, '0')
	m = press(m, tea.KeyEnter)
	c, _ = readConf(f.conf)
	if i := c.SleepSaver.IdleLogout; !i.Enabled || i.After != 40*60 {
		t.Fatalf("idle logout = %+v", i)
	}
}
