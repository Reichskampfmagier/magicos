package main

import (
	tea "charm.land/bubbletea/v2"

	"magicos/internal/clock"
	"magicos/internal/theme"
)

// Подтверждение — общее правило: X ставит у строки вопрос «delete?», а
// подтверждает его Enter. Повторный X ничего не меняет. Esc снимает
// вопрос и больше ничего не делает; любая другая клавиша тоже снимает
// вопрос и работает как обычно.

// question — у какой строки вопрос: экран и номер (у каждого списка свои
// номера). Нулевой — вопроса нет.
type question struct {
	scr screen
	id  uint32
}

// asking — у строки id на текущем экране стоит вопрос.
func (m model) asking(id uint32) bool { return m.confirm == question{m.scr, id} }

// askDelete — X у строки id: поставить вопрос «delete?»; del — что
// сделать по Enter.
func (m model) askDelete(id uint32, del func(*clock.Client) error) (tea.Model, tea.Cmd) {
	return m.ask(id, "delete?", del)
}

// ask — поставить у строки id вопрос q; do — что сделать по Enter.
func (m model) ask(id uint32, q string, do func(*clock.Client) error) (tea.Model, tea.Cmd) {
	if m.asking(id) && m.confirmAsk == q {
		return m, nil // вопрос уже стоит: подтверждает Enter
	}
	m.confirm, m.confirmDel, m.confirmAsk = question{m.scr, id}, do, q
	return m.repaint()
}

// confirmKey — клавиша, пока стоит вопрос. Enter — удалить, X — оставить
// вопрос, остальное — снять его. done — клавиша обработана, cmd — что
// сделать.
func (m model) confirmKey(k string) (mm model, cmd tea.Cmd, done bool) {
	if m.confirm == (question{}) || k == "x" {
		return m, nil, false
	}
	del := m.confirmDel
	m.confirm, m.confirmDel, m.confirmAsk = question{}, nil, ""
	switch k {
	case "enter":
		if del == nil {
			return m, nil, true
		}
		return m, m.act(func(c *clock.Client) (uint32, error) { return 0, del(c) }), true
	case "esc":
		return m, nil, true
	}
	return m, nil, false
}

// confirmHints — подсказки, пока стоит вопрос.
func confirmHints() []theme.KeyHint {
	return []theme.KeyHint{{Key: "enter", Do: "confirm"}, {Key: "esc", Do: "cancel"}}
}

// deleteChip — вопрос у строки («delete?», «reset?»): красный, ровный
// (из немигающих стилей).
func (m model) deleteChip() string { return m.st.Chip(theme.Alert, m.confirmAsk) }
