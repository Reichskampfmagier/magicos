package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/polkit"
)

// Пароль системы — в поле под строкой: неверный — «wrong password»
// и снова; верный — дальше ответит помощник; Esc — отказ.
func TestAuthField(t *testing.T) {
	m := knownTab(t, &fake{}, "work")
	m.reveal = func(string, int) tea.Cmd { return nil } // pkexec «ждёт»
	m, _ = key(m, 'p')
	m, _ = key(m, '\r')
	req := authRequest{User: "alice", Reply: make(chan []byte, 1), Result: make(chan error, 1)}
	mm, _ := m.Update(authRequestMsg{req})
	m = mm.(model)
	m = typeText(m, "qwerty")
	if l := strings.Join(listPart(m), "\n"); !strings.Contains(l, "password for alice  ••••••") || strings.Contains(l, "qwerty") {
		t.Fatalf("field:\n%s", l)
	}
	m, cmd := press(m, tea.KeyEnter)
	if !m.secret.auth.checking {
		t.Fatal("not checking")
	}
	req.Result <- polkit.ErrWrongPassword
	m = run(m, cmd)
	if string(<-req.Reply) != "qwerty" {
		t.Fatal("password not sent")
	}
	if l := strings.Join(listPart(m), ""); !strings.Contains(l, "! wrong password") {
		t.Fatalf("no error:\n%s", l)
	}
	m = typeText(m, "right")
	m, cmd = press(m, tea.KeyEnter)
	req.Result <- nil
	m = run(m, cmd)
	<-req.Reply
	if m.secret == nil || m.secret.auth != nil {
		t.Fatal("accepted password should close the field")
	}
	mm, _ = m.Update(secretMsg{gen: m.secret.gen, pass: []byte("hunter22")})
	if !strings.Contains(strings.Join(listPart(mm.(model)), ""), "password  hunter22") {
		t.Fatal("password not shown after auth")
	}

	// Esc — отказ: агенту уходит nil.
	m = knownTab(t, &fake{}, "work")
	m.reveal = func(string, int) tea.Cmd { return nil }
	m, _ = key(m, 'p')
	m, _ = key(m, '\r')
	req = authRequest{User: "alice", Reply: make(chan []byte, 1), Result: make(chan error, 1)}
	mm, _ = m.Update(authRequestMsg{req})
	m, _ = press(mm.(model), tea.KeyEscape)
	if m.secret != nil || m.quit {
		t.Fatal("esc should cancel")
	}
	if p := <-req.Reply; p != nil {
		t.Fatal("cancel must send nil")
	}
}
