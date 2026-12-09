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
	m := newModel(MiniConfig{}, false)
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
	for _, key := range []string{"uptime:"} {
		if !strings.Contains(v, key) {
			t.Errorf("после тика нет %q", key)
		}
	}
	t.Logf("кадр:\n%s", strip(v))
}

// TestMiniBlockNarrow — миниатюра прячется, когда бок о бок с серафимом
// и сводкой не помещается (вся ширина достаётся сводке), и видна, когда
// помещается. Иначе область заполнителей миниатюры рваная и kitty рисует
// распадком. Порог считается из самой модели, так тест не зависит ни от
// размера клетки терминала, ни от железа.
func TestMiniBlockNarrow(t *testing.T) {
	t.Setenv("KITTY_WINDOW_ID", "1")
	m := newModel(MiniConfig{Sockets: 2, Slots: 8, Sticks: 4}, true)

	_, aw := m.seraphimLines()
	_, cols := m.miniLines()
	if cols <= 0 {
		t.Fatal("в kitty миниатюра должна быть")
	}

	// Ровно впритык: сводке не остаётся ни клетки — миниатюра прячется.
	mm, cmd := m.Update(tea.WindowSizeMsg{Width: aw + cols + 4})
	m = drain(mm.(model), cmd)
	if lines, c := m.miniBlock(); c != 0 || lines != nil {
		t.Errorf("впритык: миниатюра должна прятаться, получено %d клеток", c)
	}

	// На клетку шире: миниатюра видна, строки заполнителей одинаковые.
	mm, cmd = m.Update(tea.WindowSizeMsg{Width: aw + cols + 5})
	m = drain(mm.(model), cmd)
	lines, c := m.miniBlock()
	if c != cols {
		t.Fatalf("широкое окно: ждали %d клеток миниатюры, получено %d", cols, c)
	}
	ph := string(rune('\U0010EEEE'))
	for i, s := range lines {
		if n := strings.Count(s, ph); n != cols {
			t.Errorf("строка %d: %d заполнителей, ждали %d", i, n, cols)
		}
	}
}

// drain проигрывает команды доставки: tea.RawMsg уходит обратно в модель —
// значит, картинки уже у терминала и заполнители в кадре настоящие.
func drain(m model, cmd tea.Cmd) model {
	for cmd != nil {
		msg := cmd()
		cmd = nil
		switch v := msg.(type) {
		case tea.BatchMsg:
			for _, c := range v {
				m = drain(m, c)
			}
		case tea.RawMsg:
			mm, c := m.Update(v)
			m, cmd = mm.(model), c
		}
	}
	return m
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
