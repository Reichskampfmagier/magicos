package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Клик по подписи кнопки в кадре выбирает её вариант; клик в промежуток
// между кнопками ничего не меняет. Кнопки ищутся в самом кадре (без
// графики — текстом), так что попадание сверяется с тем, что видно.
func TestButtonClicks(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // выбор сохраняется — не в настоящий дом
	m := newModel(settings{}, nil)
	mm, _ := m.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	m = mm.(model)
	at := func(row int, word string) int { // по кадру сейчас: раскладка зависит от выбора
		lines := strings.Split(ansi.Strip(m.render()), "\n")
		i := strings.Index(lines[row], " "+word+" ")
		if i < 0 {
			t.Fatalf("no %q in row %d: %q", word, row, lines[row])
		}
		return len([]rune(lines[row][:i])) + 1 // первая буква подписи
	}
	click := func(row int, word string) {
		mm, _ := m.Update(clickAt(at(row, word), row))
		m = mm.(model)
	}

	click(1, "satellite")
	if m.mode != nameIndex(modeNames, "satellite", -1) {
		t.Errorf("mode %d", m.mode)
	}
	click(3, "sentinel")
	if m.imagery != nameIndex(imageryNames, "sentinel", -1) {
		t.Errorf("imagery %d", m.imagery)
	}
	click(1, "roads")
	if m.emph != nameIndex(emphNames, "roads", -1) {
		t.Errorf("emphasis %d", m.emph)
	}

	// Промежуток между satellite и hybrid — мимо.
	gap := at(1, "hybrid") - 2
	if _, _, ok := m.btnAt(gap, 1); ok {
		t.Errorf("gap at %d counts as a button", gap)
	}
	// Без верхнего блока кнопок нет.
	col := at(1, "satellite")
	m.set.HideTop = true
	if _, _, ok := m.btnAt(col, 1); ok {
		t.Errorf("button without the top block")
	}
}
