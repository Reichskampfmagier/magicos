package main

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Разъём socket — справа в секции на обе строки; рисунок симметричен
// сверху и снизу (отзеркаленная верхняя половина).
func TestSocketStub(t *testing.T) {
	m := kittyModel(200, 40)
	cols := socketCols(m.gfx.cw, m.gfx.ch)
	rows := m.section(m.st, secSocket, sectionMinW[secSocket]-1)
	for r := range rows {
		if !strings.HasSuffix(rows[r], theme.PlaceholderCells(SocketID, r, 0, cols)) {
			t.Errorf("row %d without the socket: %q", r, rows[r])
		}
	}
	img := socketImage(m.st.Gray[0], m.st.Bg, true, m.gfx.cw, m.gfx.ch)
	b := img.Bounds()
	for y := range b.Dy() {
		for x := range b.Dx() {
			_, _, _, a := img.At(x, y).RGBA()
			_, _, _, ma := img.At(x, b.Dy()-1-y).RGBA()
			if d := int(a) - int(ma); d > 0x4000 || d < -0x4000 {
				t.Fatalf("not mirrored at (%d,%d): %d vs %d", x, y, a, ma)
			}
		}
	}
}

// Каждое состояние заглушки задаётся через SockEnv и показывается своей
// подписью, цветом и скоростью; разъём при этом виден справа целиком.
func TestSocketStates(t *testing.T) {
	want := map[string]struct {
		state theme.State
		text  string // строка state без подписи
		rate  string
	}{
		"":           {theme.Inactive, "○ none", "—"},
		"none":       {theme.Inactive, "○ none", "—"},
		"bogus":      {theme.Inactive, "○ none", "—"},
		"off":        {theme.Off, "× off", "—"},
		"waiting":    {theme.Paused, "◉ waiting", "—"},
		"connecting": {theme.Progress, "◌ connecting", "—"},
		"idle":       {theme.Active, "● connected", "0 B/s"},
		"transfer":   {theme.Active, "● connected", "1.24 MB/s"},
		"error":      {theme.Error, "! error refused", "—"},
	}
	for env, w := range want {
		t.Setenv(SockEnv, env)
		m := kittyModel(200, 40)
		if s := m.socket.state(); s != w.state {
			t.Errorf("%q: state %v, want %v", env, s, w.state)
		}
		rows := m.section(m.st, secSocket, sectionMinW[secSocket]-1)
		got := []string{ansi.Strip(rows[0]), ansi.Strip(rows[1])}
		if !strings.HasPrefix(got[0], "state: "+w.text) || !strings.HasPrefix(got[1], "rate:  "+w.rate) {
			t.Errorf("%q: %q", env, got)
		}
		if !strings.HasSuffix(rows[0], theme.PlaceholderCells(SocketID, 0, 0, socketCols(m.gfx.cw, m.gfx.ch))) {
			t.Errorf("%q: socket picture does not fit", env)
		}
	}
}

// «Подключается» мигает: кадры мигания идут с самого начала, разъём в
// погашенной фазе — тусклый серый.
func TestSocketConnectingBlinks(t *testing.T) {
	t.Setenv(SockEnv, "connecting")
	m := newModel(settings{}, nil)
	if !m.pulsing {
		t.Fatal("no blink frames")
	}
	m.now = time.UnixMilli(0) // фаза горения
	if c := m.sockColor(); c != m.st.Color(theme.Progress) {
		t.Errorf("lit: %v", c)
	}
	m.now = time.UnixMilli(theme.ProgressHalf.Milliseconds()) // погашено
	if c := m.sockColor(); c != m.st.Gray[0] {
		t.Errorf("dark: %v", c)
	}
	m.now = time.Now()
	mm, cmd := m.update(pulseMsg(time.Now())) // кадры не прекращаются
	if cmd == nil || !mm.(model).pulsing {
		t.Errorf("blink frames stopped")
	}
}
