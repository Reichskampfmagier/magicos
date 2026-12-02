package main

import (
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/godbus/dbus/v5"
)

// withKnown — снимок around() и известные сети: home (подключена, сейчас),
// work (в зоне, 3 дня назад), far (не в зоне, ни разу).
func withKnown() snapshot {
	s := around()
	now := time.Now()
	s.Known = map[dbus.ObjectPath]knownNet{
		"/net/connman/iwd/home": {Path: "/net/connman/iwd/home", Name: "home", Type: "psk", AutoConnect: true, Last: now.Add(-time.Minute * 5)},
		"/net/connman/iwd/work": {Path: "/net/connman/iwd/work", Name: "work", Type: "psk", AutoConnect: false, Last: now.Add(-72 * time.Hour)},
		"/net/connman/iwd/far":  {Path: "/net/connman/iwd/far", Name: "far", Type: "open", AutoConnect: true},
	}
	return s
}

// knownTab — модель на вкладке known с курсором на сети name.
func knownTab(t *testing.T, f *fake, name string) model {
	t.Helper()
	m := loaded(f, withKnown())
	m, _ = press(m, tea.KeyRight)
	if m.tab != tabKnown {
		t.Fatal("→ did not switch to known")
	}
	for i := 0; i < 5; i++ {
		if r, ok := m.knownAt(); ok && r.name == name {
			return m
		}
		m, _ = key(m, 'j')
	}
	t.Fatalf("no known row %q", name)
	return m
}

func TestKnownRows(t *testing.T) {
	m := knownTab(t, &fake{}, "home")
	m.diag, m.hasDiag = diag{Security: "WPA3-Personal"}, true
	for name, want := range map[string]string{
		"home": " home  🬋🬋🬋🬋🬋 −54  ● wpa3        auto on   5m ago",
		"work": " work  🬋🬋🬋🬋🬋 −60  ○ wpa         auto off  3d ago",
		"far":  " far           —    open        auto on   never",
	} {
		if l := row(t, m, name); !strings.HasPrefix(l, want) {
			t.Errorf("%s:\n%q\nwant prefix %q", name, l, want)
		}
	}
	var order []string
	for _, r := range m.known() {
		order = append(order, r.name)
	}
	if strings.Join(order, " ") != "home work far" {
		t.Fatalf("order: %v (recent first, never last)", order)
	}
	// ← обратно на available, и по кругу.
	if m, _ = press(m, tea.KeyLeft); m.tab != tabAvailable {
		t.Fatal("← did not go back")
	}
	if m, _ = press(m, tea.KeyLeft); m.tab != tabVPN {
		t.Fatal("tabs should wrap around")
	}
}

func TestKnownMenu(t *testing.T) {
	f := &fake{}
	m := knownTab(t, f, "work")
	m, _ = key(m, '\r')
	items := m.menuOpen()
	var keys []string
	for _, it := range items {
		keys = append(keys, it.key)
	}
	if strings.Join(keys, "") != "cpgtx" || items[0] != (menuItem{"c", "connect"}) || items[3] != (menuItem{"t", "autoconnect on"}) {
		t.Fatalf("menu: %+v", items)
	}
	text := strings.Join(listPart(m), "\n")
	if !strings.Contains(text, "› c  connect") || !strings.Contains(text, "t  autoconnect on") {
		t.Fatalf("menu not shown:\n%s", text)
	}
	// Буква — сразу.
	m, cmd := key(m, 't')
	m = run(m, cmd)
	if len(f.autos) != 1 || f.autos[0] != "/net/connman/iwd/work=true" || m.menuOpen() != nil {
		t.Fatalf("t: %v", f.autos)
	}
	// ↓ и Enter — выбранный пункт; Esc закрывает, ничего не делая.
	m, _ = key(m, '\r')
	m, _ = key(m, 'j')
	m, _ = press(m, tea.KeyEscape)
	if m.menuOpen() != nil || m.quit || len(f.autos) != 1 {
		t.Fatal("esc should only close the menu")
	}
	m, _ = key(m, '\r')
	m, cmd = key(m, '\r') // выбран первый — connect
	run(m, cmd)
	if len(f.connects) != 1 || f.connects[0] != string(dev)+"/work|work|" {
		t.Fatalf("connect: %v", f.connects)
	}

	// Подключённая — disconnect; не в зоне — без connect.
	m = knownTab(t, f, "home")
	m, _ = key(m, '\r')
	if m.menuOpen()[0] != (menuItem{"c", "disconnect"}) {
		t.Fatalf("home: %+v", m.menuOpen())
	}
	m = knownTab(t, f, "far")
	m, _ = key(m, '\r')
	if items := m.menuOpen(); items[0] != (menuItem{"g", "qr code"}) || items[1].key != "t" {
		t.Fatalf("far (open, out of range): no connect, no password: %+v", items)
	}
}

// Забыть — только после вопроса и Enter (CLAUDE.md).
func TestForgetAsks(t *testing.T) {
	f := &fake{}
	m := knownTab(t, f, "far")
	m, _ = key(m, '\r')
	m, cmd := key(m, 'x')
	if cmd != nil || m.ask == "" || !strings.Contains(row(t, m, "far"), " forget? ") {
		t.Fatal("x should only ask")
	}
	if !strings.Contains(strings.Join(frame(m), ""), "enter forget") {
		t.Fatal("hints should say enter forget")
	}
	m, cmd = key(m, 'x') // ещё раз — ничего
	if cmd != nil || m.ask == "" || len(f.forgets) != 0 {
		t.Fatal("second x did something")
	}
	m, _ = press(m, tea.KeyEscape) // Esc — только снимает вопрос
	if m.ask != "" || m.quit || len(f.forgets) != 0 {
		t.Fatal("esc should only cancel")
	}
	m, _ = key(m, '\r')
	m, _ = key(m, 'x')
	m, _ = key(m, 'j') // любая другая клавиша — тоже снимает, и только
	if m.ask != "" || len(f.forgets) != 0 {
		t.Fatal("other key should cancel")
	}
	if r, _ := m.knownAt(); r.name != "far" {
		t.Fatal("the key that cancels the question must not also move the cursor")
	}
	m, _ = key(m, '\r')
	m, _ = key(m, 'x')
	m, cmd = key(m, '\r')
	run(m, cmd)
	if len(f.forgets) != 1 || f.forgets[0] != "/net/connman/iwd/far" {
		t.Fatalf("forget: %v", f.forgets)
	}
}

// Модуль включили — сразу рескан, отсчёт авторескана заново.
func TestRescanOnPowerOn(t *testing.T) {
	f := &fake{}
	m := loaded(f, offSnap())
	mm, cmd := m.Update(stateMsg{snap: around()})
	runAll(mm.(model), cmd) // тик через секунду — не ждём
	if f.scans != 0 || mm.(model).scanGen != 1 {
		t.Fatalf("must wait for the interface: scans %d gen %d", f.scans, mm.(model).scanGen)
	}
	mm, cmd = mm.(model).Update(scanTickMsg{gen: 1}) // секунда прошла
	runAll(mm.(model), cmd)
	if f.scans != 1 {
		t.Fatalf("no scan after the delay: %d", f.scans)
	}
	// Уже включено — второй снимок не сканирует.
	mm, cmd = mm.(model).Update(stateMsg{snap: around()})
	runAll(mm.(model), cmd)
	if f.scans != 1 {
		t.Fatal("rescanned without power-on")
	}
}

func TestAgo(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	for d, want := range map[time.Duration]string{
		10 * time.Second: "now", 5 * time.Minute: "5m ago", 3 * time.Hour: "3h ago",
		3 * 24 * time.Hour: "3d ago", 90 * 24 * time.Hour: "3mo ago", 800 * 24 * time.Hour: "2y ago",
	} {
		if got := ago(now, now.Add(-d)); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
	if ago(now, time.Time{}) != "never" {
		t.Error("never")
	}
}

// Действия — и без меню, сразу клавишей; Backspace — как Esc.
func TestKnownHotkeys(t *testing.T) {
	f := &fake{}
	m := knownTab(t, f, "work")
	m, cmd := key(m, 't')
	run(m, cmd)
	m, cmd = key(m, 'c')
	run(m, cmd)
	if len(f.autos) != 1 || len(f.connects) != 1 {
		t.Fatalf("hotkeys: autos %v connects %v", f.autos, f.connects)
	}
	m, _ = key(m, 'x')
	if m.ask == "" {
		t.Fatal("x without menu should ask")
	}
	m, _ = press(m, tea.KeyBackspace)
	if m.ask != "" || m.quit || len(f.forgets) != 0 {
		t.Fatal("backspace should cancel like esc")
	}
	m, _ = key(m, '\r')
	m, _ = press(m, tea.KeyBackspace)
	if m.menuOpen() != nil || m.quit {
		t.Fatal("backspace should close the menu like esc")
	}
	// Подсказки не влезают строкой — «h help», а по h — сеткой (CLAUDE.md).
	if !strings.Contains(strings.Join(frame(m), ""), "h help") {
		t.Fatalf("hints:\n%s", strings.Join(frame(m), "\n"))
	}
	m, _ = key(m, 'h')
	grid := strings.Join(frame(m), "\n")
	for _, want := range []string{`c +connect`, `p +pass`, `g +qr`, `t +auto`, `x +forget`} {
		if !regexp.MustCompile(want).MatchString(grid) {
			t.Fatalf("grid has no %q:\n%s", want, grid)
		}
	}
	m, _ = key(m, 'h')
	// far — не в зоне: c ничего не делает.
	m = knownTab(t, f, "far")
	if _, cmd := key(m, 'c'); cmd != nil {
		t.Fatal("c on a network out of range")
	}
}
