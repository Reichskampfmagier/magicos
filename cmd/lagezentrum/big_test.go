package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// bigBase — база из 10 000 файлов: 50 папок по 100 заметок и одна папка
// на 5 000.
func bigBase(t testing.TB) string {
	t.Helper()
	b := filepath.Join(t.TempDir(), "база")
	os.MkdirAll(filepath.Join(b, MarkerDir), 0o700)
	for i := range 50 {
		d := filepath.Join(b, fmt.Sprintf("папка %02d", i))
		os.Mkdir(d, 0o700)
		for j := range 100 {
			os.WriteFile(filepath.Join(d, fmt.Sprintf("заметка %03d.md", j)), nil, 0o600)
		}
	}
	d := filepath.Join(b, "много")
	os.Mkdir(d, 0o700)
	for j := range 5000 {
		os.WriteFile(filepath.Join(d, fmt.Sprintf("файл %04d.md", j)), nil, 0o600)
	}
	return b
}

// Большая база не тормозит (план, 1.3.7): все папки раскрыты — 10 051
// строка. Чтение — в фоне (команда), остальное — в интерфейсе, и каждое из
// этого укладывается в BigLimit с большим запасом (на деле — доли
// миллисекунды, чтение — около 10 мс). Время — в -v.
func TestTreeBig(t *testing.T) {
	b := bigBase(t)
	m := treeModel(t, b)
	var dirs []string
	for _, r := range m.tree.rows {
		m.tree.open[r.path] = true
		dirs = append(dirs, r.path)
	}
	took := func(what string, f func()) time.Duration {
		start := time.Now()
		f()
		d := time.Since(start)
		t.Logf("%-28s %v", what, d)
		lim := BigLimit
		if what == "чтение (в фоне)" {
			lim = BigRead
		}
		if d > lim {
			t.Errorf("%s: %v — дольше %v", what, d, lim)
		}
		return d
	}
	var msg tea.Msg
	took("чтение (в фоне)", func() { msg = readTree(b, dirs...)() })
	took("приём прочитанного", func() { m = drive(t, m, msg) })
	if len(m.tree.rows) != 10051 {
		t.Fatalf("строк: %d", len(m.tree.rows))
	}
	took("кадр целиком", func() { _ = m.View() })
	m = at(t, m, "много/файл 4999.md")
	took("↓ в конце", func() { m = drive(t, m, downKey) })
	took("кадр в конце", func() { _ = m.View() })
	took("shift+↑ в начало", func() { m = drive(t, m, tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModShift}) })
	took("сортировка по размеру", func() { m, _ = m.setSort("size", false) })
	if m.tree.cur != "много/файл 0000.md" && m.tree.cur != "много" {
		t.Errorf("курсор после shift+↑: %q", m.tree.cur)
	}
}

// Пределы TestTreeBig: действие в интерфейсе — меньше кадра у медленной
// машины; чтение в фоне — меньше секунды.
const (
	BigLimit = 50 * time.Millisecond
	BigRead  = time.Second
)
