package main

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// fakeReveal — помощник-подделка: отдаёт pass или err и запоминает, кого спросили.
func fakeReveal(asked *[]string, pass string, err error) func(string, int) tea.Cmd {
	return func(name string, gen int) tea.Cmd {
		*asked = append(*asked, name)
		return func() tea.Msg { return secretMsg{gen: gen, pass: []byte(pass), err: err} }
	}
}

func TestShowPassword(t *testing.T) {
	var asked []string
	m := knownTab(t, &fake{}, "work")
	m.reveal = fakeReveal(&asked, "hunter22", nil)

	m, cmd := key(m, 'p')
	if cmd != nil || !strings.Contains(row(t, m, "work"), " show password? ") || len(asked) != 0 {
		t.Fatal("p should only ask")
	}
	if m, cmd = key(m, 'p'); cmd != nil || m.ask == "" {
		t.Fatal("second p must change nothing")
	}
	m, cmd = key(m, '\r')
	if len(asked) != 1 || asked[0] != "work" {
		t.Fatalf("helper asked for %v", asked)
	}
	m = run(m, cmd)
	text := strings.Join(listPart(m), "\n")
	if !strings.Contains(text, "password  hunter22") || !strings.Contains(strings.Join(frame(m), ""), "any key hide") {
		t.Fatalf("password not shown:\n%s", text)
	}
	v := m.secret
	pass := v.pass
	m, cmd = key(m, 'j') // любая клавиша — только скрывает
	if m.secret != nil || cmd != nil || strings.Contains(strings.Join(frame(m), ""), "hunter22") {
		t.Fatal("any key should hide the password")
	}
	if r, _ := m.knownAt(); r.name != "work" {
		t.Fatal("the key that hides must not move the cursor")
	}
	if string(pass) != strings.Repeat("\x00", len("hunter22")) {
		t.Fatalf("password not wiped: %q", pass)
	}
}

// Сам скрывается через RevealFor; ответ помощника для скрытого показа — затирается.
func TestRevealTimeout(t *testing.T) {
	var asked []string
	m := knownTab(t, &fake{}, "work")
	m.reveal = fakeReveal(&asked, "hunter22", nil)
	m, _ = key(m, 'p')
	m, cmd := key(m, '\r')
	m = run(m, cmd)
	gen := m.secret.gen
	mm, _ := m.Update(hideMsg{gen: gen - 1}) // таймер старого показа — мимо
	if mm.(model).secret == nil {
		t.Fatal("old timer hid the new reveal")
	}
	mm, _ = m.Update(hideMsg{gen: gen})
	if mm.(model).secret != nil {
		t.Fatal("did not hide after RevealFor")
	}
	late := []byte("late-pass")
	mm.(model).Update(secretMsg{gen: gen, pass: late})
	if strings.Trim(string(late), "\x00") != "" {
		t.Fatal("late password not wiped")
	}
}

func TestShowQR(t *testing.T) {
	var asked []string
	m := knownTab(t, &fake{}, "work")
	m.reveal = fakeReveal(&asked, "hunter22", nil)
	m, _ = key(m, 'g')
	if !strings.Contains(row(t, m, "work"), " show qr? ") {
		t.Fatal("g on a network with a password should ask")
	}
	m, cmd := key(m, '\r')
	m = run(m, cmd)
	text := strings.Join(listPart(m), "\n")
	if strings.Count(text, "▀") < 400 || !strings.Contains(text, "scan to join work") {
		t.Fatalf("no qr:\n%s", text)
	}

	// Открытая сеть: QR сразу, без вопроса и без помощника.
	asked = nil
	m = knownTab(t, &fake{}, "far")
	m.reveal = fakeReveal(&asked, "", nil)
	m, _ = key(m, 'g')
	if m.ask != "" || len(asked) != 0 || !strings.Contains(strings.Join(listPart(m), ""), "scan to join far") {
		t.Fatal("open network qr should show at once")
	}
}

func TestRevealErrors(t *testing.T) {
	for err, want := range map[error]string{
		errNoPassphrase:           "no original password stored — only a derived key",
		errors.New("not allowed"): "! not allowed",
		errNoHelper:               "! helper is not installed",
	} {
		var asked []string
		m := knownTab(t, &fake{}, "work")
		m.reveal = fakeReveal(&asked, "", err)
		m, _ = key(m, 'p')
		m, cmd := key(m, '\r')
		m = run(m, cmd)
		if l := strings.Join(listPart(m), "\n"); !strings.Contains(l, want) {
			t.Errorf("%v: no %q in\n%s", err, want, l)
		}
	}
	// Ошибки помощника и pkexec — по кодам выхода.
	for code, want := range map[string]string{"126": "canceled", "127": "not allowed", "2": "no saved password",
		"3": errNoPassphrase.Error(), "5": "helper failed (exit 5)"} {
		err := exec.Command("sh", "-c", "exit "+code).Run()
		if got := helperErr(err); got == nil || got.Error() != want {
			t.Errorf("exit %s: %v, want %q", code, got, want)
		}
	}
}

func TestWifiQR(t *testing.T) {
	for _, c := range []struct {
		name, pass   string
		open, hidden bool
		want         string
	}{
		{"home", "hunter22", false, false, "WIFI:T:WPA;S:home;P:hunter22;;"},
		{`a;b:c`, `p\q,"`, false, false, `WIFI:T:WPA;S:a\;b\:c;P:p\\q\,\";;`},
		{"free", "", true, false, "WIFI:T:nopass;S:free;;"},
		{"ghost", "password1", false, true, "WIFI:T:WPA;S:ghost;P:password1;H:true;;"},
	} {
		if got := wifiQR(c.name, []byte(c.pass), c.open, c.hidden); got != c.want {
			t.Errorf("%q: %q, want %q", c.name, got, c.want)
		}
	}
	lines, err := qrLines(theme.New(true), "WIFI:T:WPA;S:home;P:hunter22;;")
	if err != nil {
		t.Fatal(err)
	}
	n := ansi.StringWidth(lines[0])
	if len(lines) != (n+1)/2 {
		t.Fatalf("qr is %dx%d: must be square (two modules per line)", n, len(lines))
	}
}
