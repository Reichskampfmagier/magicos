package main

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/clock"
)

// X — вопрос, Enter — удаление, второй X ничего не меняет; Esc снимает
// вопрос и не закрывает окно; другая клавиша тоже снимает вопрос.
func TestDeleteConfirm(t *testing.T) {
	m := newModel()
	m.client = &clock.Client{}
	m.scr = scrTimer
	m.timers = []clock.Timer{{ID: 7, Status: clock.Wait, Total: 60000}}
	m.sel = 7
	key := func(m model, msg tea.KeyPressMsg) (model, tea.Cmd) {
		mm, cmd := m.update(msg)
		return mm.(model), cmd
	}
	esc := tea.KeyPressMsg{Code: tea.KeyEscape}

	asked, _ := key(m, press('x'))
	if !asked.asking(7) {
		t.Fatal("x did not ask")
	}
	if again, cmd := key(asked, press('x')); !again.asking(7) || cmd != nil {
		t.Fatal("second x must keep the question")
	}
	if done, cmd := key(asked, tea.KeyPressMsg{Code: tea.KeyEnter}); done.asking(7) || cmd == nil {
		t.Fatal("enter did not delete")
	}
	if done, cmd := key(asked, esc); done.asking(7) || (cmd != nil && isQuit(cmd)) {
		t.Fatal("esc must only cancel the question")
	}
	if done, _ := key(asked, press('r')); done.asking(7) {
		t.Fatal("another key did not cancel")
	}
}

// isQuit — команда закрывает окно.
func isQuit(cmd tea.Cmd) bool {
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

// R у таймера — вопрос «reset?», Enter — сброс; у сброшенного — ничего.
func TestTimerResetConfirm(t *testing.T) {
	m := newModel()
	m.client = &clock.Client{}
	m.scr = scrTimer
	m.timers = []clock.Timer{{ID: 3, Status: clock.Pause, Total: 60000, Left: 30000}}
	m.sel = 3
	mm, cmd := m.update(press('r'))
	asked := mm.(model)
	if !asked.asking(3) || asked.confirmAsk != "reset?" {
		t.Fatal("r did not ask reset?")
	}
	_ = cmd
	if _, cmd := asked.update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd == nil {
		t.Fatal("enter did not reset")
	}
	m.timers[0].Status = clock.Wait
	if mm, _ := m.update(press('r')); mm.(model).asking(3) {
		t.Fatal("asked to reset a reset timer")
	}
}
