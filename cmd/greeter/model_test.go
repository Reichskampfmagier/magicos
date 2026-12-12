package main

import (
	"bytes"
	"image/color"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/power"
	"magicos/internal/theme"
)

// run — выполнить команду модели и отдать её ответ обратно в модель, пока
// команды не кончатся (или не придёт выход).
func run(t *testing.T, m model, cmd tea.Cmd) (model, bool) {
	t.Helper()
	for cmd != nil {
		msg := cmd()
		if _, ok := msg.(tea.QuitMsg); ok {
			return m, true
		}
		var mm tea.Model
		mm, cmd = m.Update(msg)
		m = mm.(model)
	}
	return m, false
}

func typeText(t *testing.T, m model, s string) model {
	t.Helper()
	for _, r := range s {
		mm, _ := m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = mm.(model)
	}
	return m
}

func enter(t *testing.T, m model) (model, bool) {
	t.Helper()
	mm, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	return run(t, mm.(model), cmd)
}

func TestLoginThenPassword(t *testing.T) {
	d := &demo{}
	m := newModel(d, sessionCmd)
	m = typeText(t, m, "anna")
	m, quit := enter(t, m)
	if quit || m.phase != askPassword || m.label() != "password" {
		t.Fatalf("after login: phase %v label %q quit %v", m.phase, m.label(), quit)
	}
	m = typeText(t, m, demoPassword)
	m.revealed = true
	if v := m.render(); !strings.Contains(v, "password") || !strings.Contains(v, "*****") {
		t.Fatalf("view:\n%s", v)
	}
	m, quit = enter(t, m)
	if !quit || !m.started || d.started != "anna" {
		t.Fatalf("after password: quit %v started %v demo %q", quit, m.started, d.started)
	}
}

func TestWrongPasswordBackToLogin(t *testing.T) {
	m := newModel(&demo{}, sessionCmd)
	m = typeText(t, m, "anna")
	m, _ = enter(t, m)
	m = typeText(t, m, "nope")
	m, quit := enter(t, m)
	if quit || m.phase != askLogin || len(m.user) != 0 || m.note != "login incorrect" {
		t.Fatalf("phase %v user %q note %q quit %v", m.phase, string(m.user), m.note, quit)
	}
	// Буквы снова идут в логин и снимают сообщение.
	m = typeText(t, m, "b")
	if string(m.user) != "b" || m.note != "" {
		t.Fatalf("user %q note %q", string(m.user), m.note)
	}
}

func TestEmptyLoginIgnored(t *testing.T) {
	m, quit := enter(t, newModel(&demo{}, sessionCmd))
	if quit || m.busy || m.phase != askLogin {
		t.Fatalf("busy %v phase %v", m.busy, m.phase)
	}
}

// pamScript — greetd с заранее заданными ответами.
type pamScript struct {
	got  []request
	resp []response
}

func (p *pamScript) send(r request) (response, error) {
	p.got = append(p.got, r)
	if r.Type == "cancel_session" || len(p.resp) == 0 {
		return response{Type: "success"}, nil
	}
	x := p.resp[0]
	p.resp = p.resp[1:]
	return x, nil
}

func TestPamNoteShownOnFailure(t *testing.T) {
	p := &pamScript{resp: []response{
		{Type: "auth_message", MessageType: "error", Message: "The account is locked due to 3 failed logins.\n"},
		{Type: "auth_message", MessageType: "secret", Message: "Password: "},
		{Type: "error", ErrorType: "auth_error"},
	}}
	m := typeText(t, newModel(p, sessionCmd), "anna")
	m, _ = enter(t, m)
	if m.phase != askPassword {
		t.Fatalf("phase %v", m.phase)
	}
	m = typeText(t, m, "x")
	m, _ = enter(t, m)
	if m.note != "The account is locked due to 3 failed logins." {
		t.Fatalf("note %q", m.note)
	}
	if last := p.got[len(p.got)-1]; last.Type != "cancel_session" {
		t.Fatalf("last request %q, want cancel_session", last.Type)
	}
}

func TestEscCancelsPassword(t *testing.T) {
	p := &pamScript{resp: []response{{Type: "auth_message", MessageType: "secret"}}}
	m := typeText(t, newModel(p, sessionCmd), "anna")
	m, _ = enter(t, m)
	mm, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m, _ = run(t, mm.(model), cmd)
	if m.phase != askLogin || len(m.user) != 0 || p.got[len(p.got)-1].Type != "cancel_session" {
		t.Fatalf("phase %v user %q", m.phase, string(m.user))
	}
}

func TestWireFormat(t *testing.T) {
	var b bytes.Buffer
	if err := writeMsg(&b, createSession("anna")); err != nil {
		t.Fatal(err)
	}
	want := `{"type":"create_session","username":"anna"}`
	if got := b.String()[4:]; got != want || int(b.Bytes()[0]) != len(want) {
		t.Fatalf("got %q (len byte %d)", got, b.Bytes()[0])
	}
	b.Reset()
	writeMsg(&b, next())
	if got := b.String()[4:]; got != `{"type":"post_auth_message_response"}` {
		t.Fatalf("next: %q", got)
	}
	var r request
	b.Reset()
	writeMsg(&b, answer(""))
	if err := readMsg(&b, &r); err != nil || r.Response == nil || *r.Response != "" {
		t.Fatalf("empty answer must be sent: %+v %v", r, err)
	}
}

// Рамка ровная на любой ширине: все строки одной ширины, ячейки уходят,
// когда не помещаются.
func TestBoxWidth(t *testing.T) {
	m := newModel(&demo{}, sessionCmd)
	m.host = "magicbox"
	m = typeText(t, m, "anna")
	for _, w := range []int{20, 30, 40, 50, 60, boxW} {
		for i, l := range m.box(w) {
			if got := lipgloss.Width(l); got != w {
				t.Errorf("w=%d line %d width %d: %q", w, i, got, ansi.Strip(l))
			}
		}
	}
	// С временем до автосна — та же ширина, линия обычная.
	m.now = time.UnixMilli(0)
	m.sleep = power.AutosleepStatus{SleepAt: 12_000, After: 30_000}
	m.sleepOK = true
	for _, w := range []int{20, 30, 40, 50, 60, boxW} {
		if got := lipgloss.Width(m.box(w)[0]); got != w {
			t.Errorf("sleep w=%d width %d: %q", w, got, ansi.Strip(m.box(w)[0]))
		}
	}
	if top := ansi.Strip(m.box(boxW)[0]); !strings.Contains(top, "sleep 12 s") || strings.Contains(top, "━") {
		t.Errorf("top: %q", top)
	}
	if os.Getenv("SHOW") != "" {
		m.note = "login incorrect"
		for _, w := range []int{boxW, 40} {
			t.Log("\n" + ansi.Strip(strings.Join(m.box(w), "\n")))
		}
		m = m.reset()
		m.note = "login incorrect"
		m.now = time.UnixMilli(0)
		t.Log("\n" + ansi.Strip(strings.Join(m.box(boxW), "\n")))
	}
}

// Кадр — ровно в экран на любом размере; без картинок логотип — знаками.
func TestFrameFits(t *testing.T) {
	m := newModel(&demo{}, sessionCmd)
	m.revealed = true
	for _, size := range [][2]int{{200, 60}, {100, 30}, {80, 24}, {60, 12}, {40, 6}} {
		m.width, m.height = size[0], size[1]
		lines := strings.Split(m.render(), "\n")
		if len(lines) != size[1] {
			t.Errorf("%v: %d lines", size, len(lines))
		}
		for i, l := range lines {
			if lipgloss.Width(l) > size[0] {
				t.Errorf("%v: line %d is %d wide", size, i, lipgloss.Width(l))
			}
		}
	}
	m.width, m.height = 100, 30
	if !strings.Contains(m.render(), "█") {
		t.Error("no logo on 100x30")
	}
}

// deliver — выполнить команду передачи картинок и отметить их у терминала.
func deliver(t *testing.T, m model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.RawMsg:
		m.logo.Delivered(msg)
	case tea.BatchMsg:
		for _, c := range msg {
			deliver(t, m, c)
		}
	}
}

// Блик: кадры уходят в терминал, через shineDelay блик идёт shineFor и
// кончается, кадры убираются.
func TestShine(t *testing.T) {
	m := newModel(&demo{}, sessionCmd)
	m.width, m.height, m.cw, m.ch = 100, 30, 10, 20
	spec, ok := m.logoSpec()
	if !ok {
		t.Fatal("no logo picture")
	}
	if m2, cmd := m.syncShine(spec.Key); cmd != nil || len(m2.shine) > 0 {
		t.Fatal("shine before the background color is known")
	}
	m.bgKnown = true
	if m2, cmd := m.syncShine(spec.Key); cmd != nil || len(m2.shine) > 0 {
		t.Fatal("shine frames before the logo itself is on screen")
	}
	deliver(t, m, m.logo.Sync([]theme.PicSpec{spec}))
	m, cmd := m.syncShine(spec.Key)
	if len(m.shine) != shineFrames || !m.shineAt.IsZero() {
		t.Fatalf("%d frames, started %v", len(m.shine), m.shineAt)
	}
	deliver(t, m, cmd)
	m, _ = m.syncShine(spec.Key)
	if !m.shineAt.IsZero() {
		t.Fatalf("shine started at once: %v", m.shineAt)
	}
	if m.shineWait.IsZero() {
		t.Fatal("frames delivered, but no delay countdown")
	}
	m.shineWait = time.Now().Add(-shineDelay) // время подождать прошло
	m, _ = m.syncShine(spec.Key)
	if m.shineAt.IsZero() {
		t.Fatal("frames delivered, shine did not start")
	}
	m.now = m.shineAt.Add(shineFor / 2)
	if f, ok := m.shineFrame(); !ok || f.Key != m.shine[len(m.shine)/2].Key {
		t.Fatalf("middle frame: %q %v", f.Key, ok)
	}
	mm, cmd := m.Update(shineMsg(m.shineAt.Add(shineFor)))
	m = mm.(model)
	if !m.shineDone || cmd == nil {
		t.Fatal("shine did not end")
	}
	if _, ok := m.shineFrame(); ok || !strings.Contains(m.render(), "\U0010EEEE") {
		t.Fatal("after shine: still a frame, or the logo picture is gone")
	}
}

// Экран появляется целиком, когда логотип у терминала; без картинки —
// сразу, как известен размер.
func TestReveal(t *testing.T) {
	t.Setenv("KITTY_WINDOW_ID", "")
	t.Setenv("TERM", "xterm-256color")
	m := newModel(&demo{}, sessionCmd)
	if m.render() != "" {
		t.Fatal("screen shown before the size is known")
	}
	mm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if !mm.(model).revealed {
		t.Fatal("no picture possible, but the screen is hidden")
	}

	m = newModel(&demo{}, sessionCmd)
	m.width, m.height, m.cw, m.ch = 100, 30, 10, 20
	mm, cmd := m.Update(tea.BackgroundColorMsg{Color: color.Black})
	m = mm.(model)
	if m.revealed || m.render() != "" {
		t.Fatal("screen shown before the logo picture is delivered")
	}
	deliver(t, m, cmd)
	mm, _ = m.Update(pulseMsg(time.Now()))
	if m = mm.(model); !m.revealed || !strings.Contains(m.render(), "\U0010EEEE") {
		t.Fatal("logo delivered, screen still hidden")
	}
}
