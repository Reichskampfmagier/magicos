package main

import (
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

func mouseMsg(m model, msg tea.Msg) model {
	mm, _ := m.Update(msg)
	return mm.(model)
}

// Колесо двигает курсор, клик левой ставит его на строку, двойной клик
// открывает папку, клик правой — на уровень вверх. Окно — с 5-й строки
// экрана: верхняя линия на y=5, первая запись — на y=6.
func TestMouse(t *testing.T) {
	m, _ := fixture(t)
	m.frame = theme.NewInlineFrame(5, 100)
	dir := m.dir
	subRow := -1
	for i, e := range m.view {
		if e.name == "sub" {
			subRow = i
		}
	}
	if subRow < 0 {
		t.Fatal("no sub in view")
	}
	m.cursor = 0
	m = mouseMsg(m, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if m.cursor != 1 {
		t.Fatalf("wheel down: cursor %d, want 1", m.cursor)
	}
	m = mouseMsg(m, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if m.cursor != 0 {
		t.Fatalf("wheel up: cursor %d, want 0", m.cursor)
	}

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	timeNow = func() time.Time { return now }
	defer func() { timeNow = time.Now }()
	click := tea.MouseClickMsg{Button: tea.MouseLeft, Y: 6 + subRow}
	m = mouseMsg(m, click)
	if m.cursor != subRow || m.dir != dir {
		t.Fatalf("single click: cursor %d dir %s", m.cursor, m.dir)
	}
	now = now.Add(time.Second) // слишком медленно — не двойной
	m = mouseMsg(m, click)
	if m.dir != dir {
		t.Fatal("slow clicks opened the folder")
	}
	now = now.Add(200 * time.Millisecond)
	m = mouseMsg(m, click)
	if m.dir != filepath.Join(dir, "sub") {
		t.Fatalf("double click: dir %s", m.dir)
	}

	m = mouseMsg(m, tea.MouseClickMsg{Button: tea.MouseRight, Y: 5})
	if m.dir != dir {
		t.Fatalf("right click: dir %s, want %s", m.dir, dir)
	}
	// Выше окна — мимо.
	m = mouseMsg(m, tea.MouseClickMsg{Button: tea.MouseRight, Y: 2})
	if m.dir != dir {
		t.Fatal("right click above the window acted")
	}
}

// Без места окна клики не работают, колесо — работает.
func TestMouseUnknownFrame(t *testing.T) {
	m, _ := fixture(t)
	m.cursor = 0
	m = mouseMsg(m, tea.MouseClickMsg{Button: tea.MouseLeft, Y: 2})
	if m.cursor != 0 {
		t.Fatal("click without frame moved cursor")
	}
	m = mouseMsg(m, tea.MouseWheelMsg{Button: tea.MouseWheelDown})
	if m.cursor != 1 {
		t.Fatal("wheel without frame did nothing")
	}
}
