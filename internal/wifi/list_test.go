package wifi

import (
	"errors"
	"fmt"
	"image/color"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/godbus/dbus/v5"

	"magicos/internal/theme"
)

const dev = dbus.ObjectPath("/net/connman/iwd/0/29")

// around — снимок: подключены к home, вокруг ещё пять сетей, порядок — iwd.
func around() snapshot {
	s := snap("connected")
	net := func(id, name, typ string, known bool) network {
		n := network{Path: dev + dbus.ObjectPath("/"+id), Device: dev, Name: name, Type: typ}
		if known {
			n.Known = "/net/connman/iwd/" + dbus.ObjectPath(id)
		}
		return n
	}
	s.Networks = map[dbus.ObjectPath]network{}
	for _, n := range []network{
		net("home", "home", "psk", true), net("cafe", "cafe", "psk", false), net("free", "free", "open", false),
		net("corp", "corp", "8021x", false), net("old", "old", "wep", false), net("work", "work", "psk", true),
	} {
		s.Networks[n.Path] = n
	}
	h := s.Networks[dev+"/home"]
	h.Connected = true
	s.Networks[h.Path] = h
	s.Devices[0].Station.Network = h.Path
	for _, o := range []struct {
		id  string
		sig int16
	}{{"home", -5400}, {"work", -6000}, {"cafe", -6800}, {"free", -7000}, {"corp", -8000}, {"old", -9100}} {
		s.Ordered = append(s.Ordered, ordered{dev + dbus.ObjectPath("/"+o.id), o.sig})
	}
	return s
}

// at — модель с курсором на сети name.
func onRow(t *testing.T, m model, name string) model {
	t.Helper()
	for i := 0; i < 10 && (m.cursor < 0 || m.rows()[m.cursor].name != name); i++ {
		m, _ = key(m, 'j')
	}
	if m.cursor < 0 || m.rows()[m.cursor].name != name {
		t.Fatalf("no row %q", name)
	}
	return m
}

func frame(m model) []string { return strings.Split(ansi.Strip(m.View().Content), "\n") }

// listPart — строки списка: всё ниже линии с вкладками.
func listPart(m model) []string {
	f := frame(m)
	for i, l := range f {
		if strings.Contains(l, "available") {
			return f[i+1:]
		}
	}
	return nil
}

func row(t *testing.T, m model, name string) string {
	t.Helper()
	for _, l := range listPart(m) {
		if strings.Contains(l, " "+name+" ") {
			return l
		}
	}
	t.Fatalf("no line for %q:\n%s", name, strings.Join(frame(m), "\n"))
	return ""
}

func TestListRows(t *testing.T) {
	m := loaded(&fake{}, around())
	m.diag, m.hasDiag = diag{Security: "WPA3-Personal", RSSI: -54, HasRSSI: true}, true
	var names []string
	for _, r := range m.rows() {
		names = append(names, r.name)
	}
	if got := strings.Join(names, " "); got != "home work cafe free corp old" {
		t.Fatalf("order: %s (must be as iwd gives)", got)
	}
	for name, want := range map[string]string{
		"home": " home  🬋🬋🬋🬋🬋 −54  ● wpa3        saved", // подключена: защита точно, из диагностики
		"work": " work  🬋🬋🬋🬋🬋 −60  ○ wpa         saved", // известная
		"cafe": " cafe  🬋🬋🬋🬋🬋 −68    wpa",
		"free": " free  🬋🬋🬋🬋🬋 −70    open",
		"corp": " corp  🬋🬋🬋🬋🬋 −80    enterprise",
		"old":  " old   🬋🬋🬋🬋🬋 −91    wep",
	} {
		if l := row(t, m, name); !strings.Contains(l, want) {
			t.Errorf("%s:\n%q\nwant %q", name, l, want)
		}
	}
}

// ↓ с radio — в список, ↑ с первой строки — обратно на radio.
func TestCursor(t *testing.T) {
	m := loaded(&fake{}, around())
	if m.cursor != -1 {
		t.Fatal("starts on radio")
	}
	m, _ = key(m, 'j')
	if m.cursor != 0 || !strings.Contains(strings.Join(frame(m), "\n"), "enter disconnect") {
		t.Fatalf("down: %d", m.cursor)
	}
	m, _ = key(m, 'k')
	if m.cursor != -1 {
		t.Fatal("up from the first row should go to radio")
	}
	// Курсор держится за сеть, когда iwd меняет порядок.
	m = onRow(t, m, "cafe")
	s := around()
	s.Ordered[1], s.Ordered[2] = s.Ordered[2], s.Ordered[1]
	mm, _ := m.Update(stateMsg{snap: s})
	if m = mm.(model); m.rows()[m.cursor].name != "cafe" {
		t.Fatalf("cursor left cafe: %s", m.rows()[m.cursor].name)
	}
}

func TestEnterActions(t *testing.T) {
	f := &fake{}
	m := loaded(f, around())

	m, cmd := key(onRow(t, m, "home"), '\r') // подключена — отключиться
	run(m, cmd)
	if f.disconnects != 1 {
		t.Fatal("enter on connected did not disconnect")
	}

	m, cmd = key(onRow(t, loaded(f, around()), "work"), '\r') // известная — без пароля
	run(m, cmd)
	m, cmd = key(onRow(t, loaded(f, around()), "free"), '\r') // открытая — без пароля
	run(m, cmd)
	if got := strings.Join(f.connects, " "); got != string(dev)+"/work|work| "+string(dev)+"/free|free|" {
		t.Fatalf("connects: %s", got)
	}

	for _, name := range []string{"corp", "old"} { // корпоративная и WEP
		m, cmd = key(onRow(t, loaded(f, around()), name), '\r')
		if cmd != nil || m.field != nil || !strings.Contains(row(t, m, name), "not supported") {
			t.Errorf("%s: should only say not supported", name)
		}
		if m, _ = key(m, 'j'); strings.Contains(strings.Join(frame(m), ""), "not supported") {
			t.Errorf("%s: note should go away on the next key", name)
		}
	}
}

func typeText(m model, s string) model {
	for _, r := range s {
		mm, _ := m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = mm.(model)
	}
	return m
}

func press(m model, code rune) (model, tea.Cmd) {
	mm, cmd := m.Update(tea.KeyPressMsg{Code: code})
	return mm.(model), cmd
}

// Сеть с паролем: поле в строке, знаки скрыты; q и r — просто буквы.
func TestPasswordField(t *testing.T) {
	f := &fake{}
	m, _ := key(onRow(t, loaded(f, around()), "cafe"), '\r')
	if m.field == nil || m.field.kind != fPassword {
		t.Fatal("no password field")
	}
	m = typeText(m, "qr")
	if m.quit || f.scans != 0 {
		t.Fatal("letters in the field acted as keys")
	}
	l := row(t, m, "cafe")
	if !strings.Contains(l, "password ••") || strings.Contains(l, "qr") {
		t.Fatalf("field must hide the text: %q", l)
	}

	// Короче 8 знаков — не подключаемся, говорим почему.
	m, cmd := press(m, tea.KeyEnter)
	if cmd != nil || m.field == nil || !strings.Contains(row(t, m, "cafe"), "8–63 characters") {
		t.Fatal("short password went through")
	}

	m = typeText(m, "secret1")
	m, cmd = press(m, tea.KeyEnter)
	if m.field != nil || cmd == nil {
		t.Fatal("enter did not submit")
	}
	m = run(m, cmd)
	if got := f.connects[len(f.connects)-1]; got != string(dev)+"/cafe|cafe|qrsecret1" {
		t.Fatalf("connect: %q", got)
	}

	// Esc и Backspace на пустом поле — отмена.
	m, _ = key(onRow(t, loaded(f, around()), "cafe"), '\r')
	m = typeText(m, "a")
	m, _ = press(m, tea.KeyBackspace)
	if m.field == nil {
		t.Fatal("backspace on a non-empty field cancelled")
	}
	m, _ = press(m, tea.KeyBackspace)
	if m.field != nil {
		t.Fatal("backspace on the empty field did not cancel")
	}
	m, _ = key(m, '\r')
	m, _ = press(m, tea.KeyEscape)
	if m.field != nil || m.quit {
		t.Fatal("esc should cancel the field, not quit")
	}
}

// Ошибка — в строке, коралловым. На новый пароль iwd отвечает общим
// Failed — подсказываем проверить пароль.
func TestRowErrors(t *testing.T) {
	f := &fake{err: dbus.Error{Name: "net.connman.iwd.Failed"}}
	m, _ := key(onRow(t, loaded(f, around()), "cafe"), '\r')
	m = typeText(m, "wrongpass")
	m, cmd := press(m, tea.KeyEnter)
	m = run(m, cmd)
	if l := row(t, m, "cafe"); !strings.Contains(l, "! failed · check password") || !strings.Contains(l, "!") {
		t.Fatalf("row: %q", l)
	}

	f.err = dbus.Error{Name: "net.connman.iwd.Timeout"}
	m, cmd = key(onRow(t, loaded(f, around()), "work"), '\r')
	m = run(m, cmd)
	if l := row(t, m, "work"); !strings.Contains(l, "! timeout") || strings.Contains(l, "password") {
		t.Fatalf("row: %q", l)
	}
	// Подключились — ошибка строки больше не правда.
	s := around()
	s.Devices[0].Station.Network = dev + "/work"
	mm, _ := m.Update(stateMsg{snap: s})
	if l := row(t, mm.(model), "work"); strings.Contains(l, "timeout") {
		t.Fatalf("error stayed after connecting: %q", l)
	}
}

// A — скрытая сеть: имя, потом пароль; пустой пароль — открытая.
func TestHidden(t *testing.T) {
	f := &fake{}
	m, _ := key(loaded(f, around()), 'a')
	if m.field == nil || m.field.kind != fHiddenName || m.cursor != 0 {
		t.Fatal("a did not open the hidden network row")
	}
	m = typeText(m, "secret net")
	m, _ = press(m, tea.KeyEnter)
	if m.field == nil || m.field.kind != fHiddenPass {
		t.Fatal("enter did not move to the password")
	}
	m, cmd := press(m, tea.KeyEnter)
	m = run(m, cmd)
	if got := strings.Join(f.connects, " "); got != "hidden|secret net|" {
		t.Fatalf("connect: %q", got)
	}

	f.err = dbus.Error{Name: "net.connman.iwd.NotFound"}
	m, _ = key(m, 'a')
	m = typeText(m, "ghost")
	m, _ = press(m, tea.KeyEnter)
	m = typeText(m, "password1")
	m, cmd = press(m, tea.KeyEnter)
	m = run(m, cmd)
	if !strings.Contains(strings.Join(frame(m), "\n"), "! ghost: network not found") {
		t.Fatalf("hidden error:\n%s", strings.Join(frame(m), "\n"))
	}
}

func TestRescanAndScroll(t *testing.T) {
	f := &fake{}
	m := onRow(t, loaded(f, around()), "home")
	m, cmd := key(m, 'r')
	runAll(m, cmd)
	if f.scans != 1 {
		t.Fatal("r did not rescan")
	}

	// Терминал впритык: видно 2 строки списка, курсор не уходит из вида.
	height := 1 + antRows + 1 + 2 + 1 + theme.BottomGap + 1 // и строка приглашения оболочки
	mm, _ := m.Update(tea.WindowSizeMsg{Width: 120, Height: height})
	m = mm.(model)
	if m.visibleRows() != 2 {
		t.Fatalf("visible %d", m.visibleRows())
	}
	m = onRow(t, m, "corp")
	text := strings.Join(listPart(m), "\n")
	if !strings.Contains(text, " corp ") || strings.Contains(text, " home ") {
		t.Fatalf("scroll:\n%s", text)
	}
	if n := len(frame(m)); n != height-1 {
		t.Fatalf("frame is %d lines for a %d-line terminal", n, height)
	}
}

// Радио выключено — списка нет, курсор на radio.
func TestListWhenOff(t *testing.T) {
	m := onRow(t, loaded(&fake{}, around()), "cafe")
	mm, _ := m.Update(stateMsg{snap: offSnap()})
	m = mm.(model)
	if m.cursor != -1 || !strings.Contains(strings.Join(frame(m), "\n"), "radio is off") {
		t.Fatalf("cursor %d", m.cursor)
	}
}

// Агент отдаёт пароль только iwd и только пока идёт подключение.
func TestAgent(t *testing.T) {
	a := &agent{
		pending:  map[string]string{},
		register: func() error { return nil },
		owner:    func() string { return ":1.7" },
		nameOf:   func(dbus.ObjectPath) (string, error) { return "cafe", nil },
	}
	ask := func(sender string) (string, bool) {
		p, err := a.RequestPassphrase(dbus.Sender(sender), dev+"/cafe")
		return p, err == nil
	}
	if _, ok := ask(":1.7"); ok {
		t.Fatal("gave a password when none is pending")
	}
	err := a.with("cafe", "hunter22", func() error {
		if _, ok := ask(":1.99"); ok {
			t.Error("gave the password to someone who is not iwd")
		}
		if p, ok := ask(":1.7"); !ok || p != "hunter22" {
			t.Errorf("iwd got %q %v", p, ok)
		}
		return errors.New("done")
	})
	if err == nil || len(a.pending) != 0 {
		t.Fatal("password stayed after connecting")
	}
	if _, ok := ask(":1.7"); ok {
		t.Fatal("gave the password after connecting")
	}
	a.register = func() error { return errors.New("no iwd") }
	if a.with("cafe", "x", func() error { t.Fatal("connected without an agent"); return nil }) == nil {
		t.Fatal("register error lost")
	}
}

// Фон строки — по состоянию, шкала — цветом качества сигнала.
func TestRowColors(t *testing.T) {
	m := loaded(&fake{}, around())
	st := m.st
	rgb := func(c color.Color) string {
		r, g, b, _ := c.RGBA()
		return fmt.Sprintf("%d;%d;%d", r>>8, g>>8, b>>8)
	}
	in := m.input()
	styled := map[string]string{}
	for _, r := range in.rows {
		styled[r.name] = netLine(st, in, r, 4, 70, false)
	}
	for name, bg := range map[string]color.Color{"home": st.Tint[theme.Active], "work": st.Tint[theme.Paused]} {
		if !strings.Contains(styled[name], "48;2;"+rgb(bg)+"m") {
			t.Errorf("%s: no state background", name)
		}
	}
	if strings.Contains(styled["cafe"], "48;2;") {
		t.Error("unknown network should have no background")
	}
	for name, c := range map[string]color.Color{
		"home": st.Active, "work": st.Active, "cafe": st.Paused, "corp": st.Alert, "old": st.Alert,
	} {
		sgr := regexp.MustCompile("\x1b\\[([0-9;]*)m\U0001FB0B").FindStringSubmatch(styled[name])
		if sgr == nil || !strings.Contains(sgr[1]+";", "38;2;"+rgb(c)+";") {
			t.Errorf("%s: scale is not %s", name, rgb(c))
		}
	}
}

// Шкала — одна полоса: горящая и пустая части — один знак, разный цвет.
func TestMeterOneBar(t *testing.T) {
	st := theme.New(true)
	segs := miniBar(st, -68) // fair: 2 из 5
	if len(segs) != 2 || segs[0].t != strings.Repeat(theme.GlyphMeter, 2) || segs[1].t != strings.Repeat(theme.GlyphMeter, 3) {
		t.Fatalf("%+v", segs)
	}
	if segs[0].c != st.Paused || segs[1].c != st.MeterOff {
		t.Fatalf("colors: %v %v", segs[0].c, segs[1].c)
	}
}

// Авторескан — раз в ScanEvery; ручной R начинает отсчёт заново.
func TestAutoRescan(t *testing.T) {
	f := &fake{}
	m := loaded(f, around())
	mm, cmd := m.Update(scanTickMsg{gen: 0})
	m = mm.(model)
	runAll(m, cmd)
	if f.scans != 1 {
		t.Fatalf("tick did not rescan: %d", f.scans)
	}
	m, cmd = key(m, 'r')
	runAll(m, cmd)
	if f.scans != 2 || m.scanGen != 1 {
		t.Fatalf("manual: scans %d gen %d", f.scans, m.scanGen)
	}
	if _, cmd := m.Update(scanTickMsg{gen: 0}); cmd != nil {
		t.Fatal("old countdown still running after r")
	}
	mm, cmd = m.Update(scanTickMsg{gen: 1})
	runAll(mm.(model), cmd)
	if f.scans != 3 {
		t.Fatal("new countdown did not rescan")
	}
	// Радио выключено — не сканируем, но отсчёт идёт.
	mm, _ = m.Update(stateMsg{snap: offSnap()})
	m = mm.(model)
	if _, cmd := m.Update(scanTickMsg{gen: 1}); cmd == nil {
		t.Fatal("countdown stopped while radio is off")
	}
}

// runAll выполняет команду, не дожидаясь таймеров (tea.Tick пропускаем).
func runAll(m model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	select {
	case msg := <-done:
		if b, ok := msg.(tea.BatchMsg); ok {
			for _, c := range b {
				runAll(m, c)
			}
			return
		}
		m.Update(msg)
	case <-time.After(100 * time.Millisecond): // таймер — не ждём
	}
}
