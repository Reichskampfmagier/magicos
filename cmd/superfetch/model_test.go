package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// TestModelView — модель должна показывать все строки, включая distro,
// uptime и load.
func TestModelView(t *testing.T) {
	m := newModel()
	mm, _ := m.Update(tea.WindowSizeMsg{Width: 120})
	m = mm.(model)

	// Статические значения уже на месте. Средовые строки (wm, layout,
	// display) здесь не проверяются: они появляются только под композитором.
	v := m.View().Content
	for _, key := range []string{"user:", "machine:", "distro:", "kernel:", "arch:", "shell:"} {
		if !strings.Contains(v, key) {
			t.Errorf("в первом кадре нет %q", key)
		}
	}

	// Тик → сбор динамических значений в фоне.
	mm, cmd := m.Update(tickMsg(time.Now()))
	m = mm.(model)
	if cmd == nil {
		t.Fatal("на тик должна быть команда сбора")
	}
	msg := cmd()
	dm, ok := msg.(dataMsg)
	if !ok {
		t.Fatalf("команда вернула %T, а не dataMsg", msg)
	}
	mm, _ = m.Update(dm)
	m = mm.(model)

	v = m.View().Content
	for _, key := range []string{"uptime:", "memory:", "dimm:"} {
		if !strings.Contains(v, key) {
			t.Errorf("после тика нет %q", key)
		}
	}
	t.Logf("кадр:\n%s", strip(v))
}

func strip(s string) string {
	var b strings.Builder
	for _, line := range strings.Split(s, "\n") {
		b.WriteString(strings.TrimSpace(line) + "\n")
	}
	return b.String()
}

// TestCollapse — одинаковые значения схлопываются в одно с числом «Nx»,
// порядок первого появления сохраняется.
func TestCollapse(t *testing.T) {
	got := collapse([]string{"Samsung · 16 GiB", "Samsung · 16 GiB", "859B · 8 GiB"})
	want := []string{"2x Samsung · 16 GiB", "859B · 8 GiB"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("схлопывание дало %q, ждали %q", got, want)
	}

	// Одинаковые значения не рядом: считаем все вхождения.
	got = collapse([]string{"A", "B", "A"})
	want = []string{"2x A", "B"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("схлопывание дало %q, ждали %q", got, want)
	}

	// Разные значения и один элемент — без числа.
	got = collapse([]string{"A", "B"})
	if strings.Join(got, "|") != "A|B" {
		t.Errorf("разные значения изменились: %q", got)
	}
	if got = collapse([]string{"A"}); len(got) != 1 || got[0] != "A" {
		t.Errorf("один элемент изменился: %q", got)
	}
}
