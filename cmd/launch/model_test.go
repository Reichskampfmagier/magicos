package main

import (
	"regexp"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func testApps() []app {
	return []app{
		{ID: "a.desktop", Name: "Alpha", Exec: []string{"alpha"}},
		{ID: "b.desktop", Name: "Beta", Exec: []string{"beta"}, Search: []string{"browser"}},
		{ID: "c.desktop", Name: "Gamma", Exec: []string{"gamma"}},
	}
}

func press(m model, keys ...tea.KeyPressMsg) model {
	for _, k := range keys {
		mm, _ := m.Update(k)
		m = mm.(model)
	}
	return m
}

func text(s string) []tea.KeyPressMsg {
	var out []tea.KeyPressMsg
	for _, r := range s {
		out = append(out, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return out
}

func TestTypingFilters(t *testing.T) {
	m := newModel(testApps(), state{}, nil)
	m.height = 10
	m = press(m, text("br")...)
	if string(m.query) != "br" || len(m.found) != 1 || m.apps[m.found[0]].Name != "Beta" {
		t.Fatalf("query %q found %v", string(m.query), m.found)
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyBackspace}, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if len(m.query) != 0 || len(m.found) != 3 {
		t.Fatalf("after erase: %q %v", string(m.query), m.found)
	}
}

// Backspace на пустом запросе — ничего, а не «спрятать».
func TestBackspaceOnEmpty(t *testing.T) {
	m := newModel(testApps(), state{}, nil)
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	if cmd != nil {
		t.Error("backspace on empty query must do nothing")
	}
}

// Esc прячет окно и сбрасывает запрос.
func TestEscHides(t *testing.T) {
	t.Setenv("KITTY_LISTEN_ON", "")
	m := press(newModel(testApps(), state{}, nil), text("ga")...)
	mm, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if cmd == nil || len(mm.(model).query) != 0 {
		t.Error("esc must hide and reset the query")
	}
}

// Показ окна (фокус) — запрос заново.
func TestFocusResets(t *testing.T) {
	m := press(newModel(testApps(), state{}, nil), text("ga")...)
	m.err = "no gamma"
	mm, _ := m.Update(tea.FocusMsg{})
	if m2 := mm.(model); len(m2.query) != 0 || m2.err != "" || len(m2.found) != 3 {
		t.Errorf("focus: %q %q %v", string(m2.query), m2.err, m2.found)
	}
}

// Ошибка запуска — окно остаётся, подпись в нижней рамке.
func TestLaunchError(t *testing.T) {
	m := newModel(testApps(), state{}, nil)
	m.width, m.height = 60, 10
	mm, cmd := m.Update(launchedMsg{"a.desktop", errString("no alpha")})
	if cmd != nil || mm.(model).err != "no alpha" {
		t.Error("launch error must stay on screen")
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestScroll(t *testing.T) {
	var apps []app
	for range 20 {
		apps = append(apps, app{Name: "x", Exec: []string{"x"}})
	}
	m := newModel(apps, state{}, nil)
	m.height = 13 // 5 строк списка: ещё рамка и сетка слотов с линией
	for range 7 {
		m.move(1)
	}
	if m.sel != 7 || m.top != 3 {
		t.Errorf("sel %d top %d, want 7 3", m.sel, m.top)
	}
	m.move(-5)
	if m.sel != 2 || m.top != 2 || m.inSlots {
		t.Errorf("sel %d top %d", m.sel, m.top)
	}
	m.move(-100) // выше начала списка — в нижний ряд слотов
	if !m.inSlots || m.slot != SlotRows-1 {
		t.Errorf("up from the list: inSlots %v slot %d", m.inSlots, m.slot)
	}
}

func TestUnitName(t *testing.T) {
	u, err := unitName("org.telegram.desktop.desktop")
	if err != nil || !regexp.MustCompile(`^app-org\.telegram\.desktop-[0-9a-f]{16}\.scope$`).MatchString(u) {
		t.Errorf("unit %q %v", u, err)
	}
	if got := escapeUnit("my-app ü"); got != `my\x2dapp\x20\xc3\xbc` {
		t.Errorf("escape = %q", got)
	}
	if got := escapeUnit(".hidden"); got != `\x2ehidden` {
		t.Errorf("leading dot = %q", got)
	}
}

func TestCleanEnv(t *testing.T) {
	got := cleanEnv([]string{"HOME=/h", "KITTY_WINDOW_ID=1", "KITTY_LISTEN_ON=unix:/x", "TERM=xterm-kitty", "PATH=/bin"})
	if !slices.Equal(got, []string{"HOME=/h", "PATH=/bin"}) {
		t.Errorf("env = %q", got)
	}
}

func TestTerminalCommand(t *testing.T) {
	if got := command(app{ID: "htop.desktop", Exec: []string{"htop"}, Terminal: true}); !slices.Equal(got, []string{"kitty", "--class", "htop", "htop"}) {
		t.Errorf("terminal app = %q", got)
	}
}

func TestKittenArgs(t *testing.T) {
	got := kittenArgs([]string{"/etc/xdg/kitty/magicos-launch.conf"}, "/run/user/1000", "/usr/bin/launch", true)
	want := []string{"kitten", "quick-access-terminal", "--instance-group", "magicos-launch",
		"-c", "/etc/xdg/kitty/magicos-launch.conf", "-o", "start_as_hidden=yes",
		"--listen-on", "unix:/run/user/1000/magicos-launch.sock", "/usr/bin/launch"}
	if !slices.Equal(got, want) {
		t.Errorf("args =\n%q\nwant\n%q", got, want)
	}
}

func slotsModel() model {
	var st state
	st.pin("a.desktop", 0)
	st.pin("c.desktop", 9)
	m := newModel(testApps(), st, nil)
	m.width, m.height = 64, 20
	return m
}

func alt(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Mod: tea.ModAlt} }

// alt+цифра — приложение из слота; цифра без Alt — текст поиска.
func TestAltSlot(t *testing.T) {
	m := slotsModel()
	if _, cmd := m.Update(alt('0')); cmd == nil {
		t.Error("alt+0 must launch slot 0 (Gamma)")
	}
	if _, cmd := m.Update(alt('5')); cmd != nil {
		t.Error("alt+5 on an empty slot must do nothing")
	}
	m = press(m, text("1")...)
	if string(m.query) != "1" {
		t.Errorf("a digit without alt is search text: %q", string(m.query))
	}
	if i, ok := altSlot("alt+1"); !ok || i != 0 {
		t.Error("alt+1 is slot 0")
	}
}

// Показ начинается со слота 1, если слоты есть; при наборе слоты прячутся.
func TestSlotsShownOnlyWhenEmpty(t *testing.T) {
	m := slotsModel()
	if a, ok := m.selected(); !m.inSlots || !ok || a.Name != "Alpha" {
		t.Fatalf("start: inSlots %v %v", m.inSlots, a)
	}
	m = press(m, text("b")...)
	if m.inSlots || m.slotsShown() {
		t.Error("typing must hide the slots")
	}
}

// alt+a — меню; занятый слот — вопрос, Enter подтверждает; повторная
// цифра не подтверждает; Esc сначала снимает вопрос.
func TestPinMenu(t *testing.T) {
	m := slotsModel()
	m = press(m, tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeyDown},
		tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeyDown}) // из слотов — в список, на Alpha
	m = press(m, tea.KeyPressMsg{Code: tea.KeyDown}) // Beta
	if a, _ := m.selected(); a.Name != "Beta" {
		t.Fatalf("selected %q", a.Name)
	}
	m = press(m, alt('a'))
	if !m.menu.open || m.menu.sel != 1 {
		t.Fatalf("menu %+v: want open on the first free slot", m.menu)
	}
	m = press(m, text("0")...) // занят Gamma
	if m.menu.ask != 9 || m.st.Slots[9] != "c.desktop" {
		t.Fatalf("occupied slot must ask: %+v", m.menu)
	}
	m = press(m, text("0")...)
	if m.st.Slots[9] != "c.desktop" || m.menu.ask != 9 {
		t.Fatal("the same digit again must not confirm")
	}
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if !m.menu.open || m.menu.ask != -1 {
		t.Fatal("esc must drop the question only")
	}
	m = press(m, text("0")...)
	m = press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.st.Slots[9] != "b.desktop" || m.menu.open {
		t.Errorf("enter must replace: %q", m.st.Slots)
	}
	m = press(m, alt('x'))
	if m.st.Slots[9] != "" {
		t.Errorf("alt+x must unpin: %q", m.st.Slots)
	}
}
