package main

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

func typeText(m createModel, s string) createModel {
	for _, r := range s {
		next, _ := m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		m = next.(createModel)
	}
	return m
}

func press(m createModel, code rune) (createModel, tea.Cmd) {
	next, cmd := m.Update(tea.KeyPressMsg{Code: code})
	return next.(createModel), cmd
}

// Пароль уходит в udisks2 байтами UTF-8, ровно как набран: без перевода
// строки, кириллица — как есть.
func TestSecretBytes(t *testing.T) {
	f := newSecret()
	f.text = append(f.text, []rune("пароль q1")...)
	if got := string(f.bytes()); got != "пароль q1" {
		t.Errorf("bytes = %q", got)
	}
	f.wipe()
	if len(f.text) != 0 || f.text[:1][0] != 0 {
		t.Error("wipe left text")
	}
}

// Разные пароли: оба поля стираются, курсор — в первое, коралловое слово,
// создание не начинается.
func TestCreateMismatch(t *testing.T) {
	m := newCreateModel(testPaths(t), udisks{}, nil)
	m = typeText(m, "abc")
	m, _ = press(m, tea.KeyEnter)
	if m.field != 1 {
		t.Fatalf("field = %d after enter", m.field)
	}
	m = typeText(m, "abd")
	m, cmd := press(m, tea.KeyEnter)
	if m.working || cmd != nil {
		t.Fatal("creation started with different passwords")
	}
	if m.field != 0 || len(m.fields[0].text) != 0 || len(m.fields[1].text) != 0 {
		t.Errorf("fields not reset: field %d, %q %q", m.field, string(m.fields[0].text), string(m.fields[1].text))
	}
	if m.statusS != theme.Error || m.status != "passwords differ" {
		t.Errorf("status %v %q", m.statusS, m.status)
	}
}

// Буквы в поле — просто буквы: q не закрывает окно.
func TestCreateLettersAreText(t *testing.T) {
	m := newCreateModel(testPaths(t), udisks{}, nil)
	m = typeText(m, "qh")
	if m.quit || string(m.fields[0].text) != "qh" {
		t.Errorf("quit=%v text=%q", m.quit, string(m.fields[0].text))
	}
}
