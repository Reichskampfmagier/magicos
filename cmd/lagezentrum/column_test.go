package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Колонка текста — посередине редактора и не шире TextWMax.
func TestTextColumn(t *testing.T) {
	for _, c := range []struct{ editW, textW, left int }{
		{EditorWMin, EditorWMin, 0},
		{TextWMax, TextWMax, 0},
		{TextWMax + 1, TextWMax, 0}, // лишний столбец — справа
		{TextWMax + 6, TextWMax, 3},
		{TextWMax * 3, TextWMax, TextWMax},
	} {
		l := newLayout(c.editW+2, 30, false, 0)
		if l.editW != c.editW || l.textW != c.textW || l.textX-l.editX != c.left {
			t.Errorf("редактор %d: колонка %d с отступом %d; want %d, %d", l.editW, l.textW, l.textX-l.editX, c.textW, c.left)
		}
	}
	if l := newLayout(160, 30, true, 40); l.textX != l.editX+(l.editW-TextWMax)/2 {
		t.Errorf("с деревом: колонка с %d, редактор с %d шириной %d", l.textX, l.editX, l.editW)
	}
}

// Широкое окно с настоящим Neovim: строка переносится на TextWMax, кадр
// цел, клик попадает в знак, клик в отступ — в край строки.
func TestNvimColumn(t *testing.T) {
	lv := newLive(t, strings.Repeat("слово ", 20)+"\nвторая\n", 160, 12)
	lv.pump("текст", func(m model) bool { return screenHas("вторая")(m) && m.scr.w == TextWMax })
	l := lv.m.layout()
	rows := strings.Split(lv.m.render(), "\n")
	for i, r := range rows[:len(rows)-1] {
		if w := lipgloss.Width(r); w != 160 {
			t.Errorf("строка %d шириной %d", i, w)
		}
	}
	margin := strings.Repeat(" ", l.textX-l.editX)
	if r := ansi.Strip(rows[1]); ansi.Cut(r, l.editX, l.textX+5) != margin+"слово" {
		t.Errorf("отступ слева: %q", r)
	}
	click := func(x, y int) {
		ms := tea.Mouse{X: x, Y: y, Button: tea.MouseLeft}
		lv.update(tea.MouseClickMsg(ms))
		lv.update(tea.MouseReleaseMsg(ms))
	}
	click(l.textX+3, 3) // 13 слов по 6 знаков — 78: вторая строка заметки — третья на экране
	lv.pump("клик в знак", func(m model) bool { return m.pos == [2]int{2, 4} })
	lv.pump("курсор на экране", func(m model) bool { // позиция приходит раньше кадра
		c := m.cursor()
		return c != nil && c.X == l.textX+3 && c.Y == 3
	})
	click(l.editX, 3)
	lv.pump("клик в отступ слева", func(m model) bool { return m.pos == [2]int{2, 1} })
	click(l.editX+l.editW-1, 3)
	lv.pump("клик в отступ справа", func(m model) bool { return m.pos == [2]int{2, 6} })
}
