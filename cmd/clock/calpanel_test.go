package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/clock"
)

// На шкале дня шириной 52 (2 знака на час, отступ 1) — ▲ на часах
// событий этого дня; другие дни не видны; сейчас — «┃».
func TestDayStrip(t *testing.T) {
	m := newModel()
	m.now = time.Date(2026, 11, 24, 13, 30, 0, 0, time.Local)
	at := func(d, h int) int64 { return time.Date(2026, 11, d, h, 0, 0, 0, time.Local).UnixMilli() }
	l := []clock.Event{{At: at(24, 10), Status: clock.Seen}, {At: at(24, 21), Status: clock.On}, {At: at(25, 9), Status: clock.On}}
	rows := m.dayStrip(m.st, 52, m.now, l, dayState)
	row := []rune(ansi.Strip(rows[1]))
	if len(row) != 52 || row[1+20] != '▲' || row[1+42] != '▲' || row[1+18] == '▲' || row[1+27] != '┃' {
		t.Fatalf("row %q", string(row))
	}
	if h := ansi.Strip(rows[0]); !strings.HasPrefix(h, " 00    03") {
		t.Fatalf("hours %q", h)
	}
}

// ←→ в меню дня и в списке событий переключают вкладки.
func TestEventsTabs(t *testing.T) {
	m := newModel()
	m.scr = scrCalendar
	m.cal.menu = true
	if mm, _ := m.update(tea.KeyPressMsg{Code: tea.KeyRight}); mm.(model).scr != scrStopwatch {
		t.Fatal("right in the day menu did not switch the tab")
	}
	m.cal.menu, m.cal.list = false, listAll
	if mm, _ := m.update(tea.KeyPressMsg{Code: tea.KeyLeft}); mm.(model).scr != scrAlarm {
		t.Fatal("left in the event list did not switch the tab")
	}
}
