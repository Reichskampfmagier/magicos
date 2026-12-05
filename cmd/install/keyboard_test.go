package main

import (
	"strings"
	"testing"

	"magicos/internal/layouts"
)

// keyboard: по умолчанию us; A — поиск (буквы — в поле), Enter — добавить;
// Enter на строке — первой; alt+↑ — порядок; X, потом Enter — убрать;
// последнюю убрать нельзя.
func TestKeyboard(t *testing.T) {
	loadCatalog = func() ([]layouts.Layout, error) {
		return []layouts.Layout{
			{Layout: "us", Short: "en", Desc: "English (US)"},
			{Layout: "ru", Short: "ru", Desc: "Russian"},
			{Layout: "de", Short: "de", Desc: "German"},
		}, nil
	}
	m := newModel()
	m.width, m.height = 160, 50
	m.cursor = itemKeyboard
	if m.value[itemKeyboard] != "En" {
		t.Fatalf("default value %q", m.value[itemKeyboard])
	}
	m = press(m, "enter")
	m = press(m, "a")
	if m.kbd.add == nil {
		t.Fatal("a must open the search")
	}
	for _, r := range "rus" { // буквы — в поле, а не команды
		m = press(m, string(r))
	}
	if !strings.Contains(frame(m), "Russian") || strings.Contains(frame(m), "German") {
		t.Fatalf("search frame:\n%s", frame(m))
	}
	m = press(m, "enter")
	if m.kbd.add != nil || m.value[itemKeyboard] != "En Ru" || m.kbd.cursor != 1 {
		t.Fatalf("added: %q cursor %d", m.value[itemKeyboard], m.kbd.cursor)
	}
	m = press(m, "enter") // Ru — первой
	if m.value[itemKeyboard] != "Ru En" || m.kbd.cursor != 0 {
		t.Fatalf("first: %q", m.value[itemKeyboard])
	}
	m = press(press(m, "down"), "alt+up")
	if m.value[itemKeyboard] != "En Ru" {
		t.Fatalf("alt+up: %q", m.value[itemKeyboard])
	}
	m = press(press(m, "x"), "x") // повторное X ничего не делает
	if !m.kbd.ask || !strings.Contains(frame(m), "remove?") {
		t.Fatal("x must ask remove?")
	}
	m = press(m, "esc")
	if m.kbd.ask || !m.inside || len(m.kbd.ls) != 2 {
		t.Fatal("esc must only clear the question")
	}
	m = press(press(m, "x"), "enter")
	if m.value[itemKeyboard] != "Ru" {
		t.Fatalf("removed: %q", m.value[itemKeyboard])
	}
	m = press(m, "x")
	if m.kbd.ask {
		t.Error("the last layout must stay")
	}
	m = press(m, "backspace")
	if m.inside {
		t.Error("backspace must leave like esc")
	}
}
