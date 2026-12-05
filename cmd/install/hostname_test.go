package main

import (
	"strings"
	"testing"
)

// hostname: Enter — поле с нынешним именем, буквы — в поле (f, q, h — не
// команды), заглавные — строчные, Enter — сохранить, Esc — как было,
// пустое — magicos.
func TestHostname(t *testing.T) {
	m := newModel()
	m.width, m.height = 160, 50
	m.cursor = itemHostname
	m = press(m, "enter")
	if !m.inside || string(m.host.text) != "magicos" {
		t.Fatalf("enter: inside %v, text %q", m.inside, string(m.host.text))
	}
	for range 7 {
		m = press(m, "backspace")
	}
	if !m.inside {
		t.Fatal("backspace in the field must erase, not leave")
	}
	for _, r := range "Fqh-1" {
		m = press(m, string(r))
	}
	if string(m.host.text) != "fqh-1" || !strings.Contains(frame(m), "fqh-1") {
		t.Fatalf("typed %q", string(m.host.text))
	}
	m = press(m, "enter")
	if m.inside || m.value[itemHostname] != "fqh-1" {
		t.Fatalf("enter: inside %v, value %q", m.inside, m.value[itemHostname])
	}

	// Esc — как было.
	m = press(press(press(m, "enter"), "x"), "esc")
	if m.value[itemHostname] != "fqh-1" {
		t.Errorf("esc changed the name to %q", m.value[itemHostname])
	}

	// Плохое имя — ошибка, поле открыто.
	m = press(m, "enter")
	m = press(press(m, "-"), "enter")
	if !m.inside || m.host.err == "" || !strings.Contains(frame(m), "no -") {
		t.Fatalf("bad name: inside %v, err %q", m.inside, m.host.err)
	}
	m = press(press(m, "backspace"), "backspace")
	m = press(m, "я")
	m = press(m, "enter")
	if !m.inside || !strings.Contains(m.host.err, "latin") {
		t.Fatalf("cyrillic: err %q", m.host.err)
	}

	// Пустое — по умолчанию.
	for range 10 {
		m = press(m, "backspace")
	}
	m = press(m, "enter")
	if m.inside || m.value[itemHostname] != "magicos" {
		t.Errorf("empty: value %q", m.value[itemHostname])
	}
}
