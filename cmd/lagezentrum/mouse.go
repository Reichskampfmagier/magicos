package main

import (
	tea "charm.land/bubbletea/v2"
)

// Мышь: клик по панели переводит в неё фокус, границу между деревом и
// редактором можно тянуть — ширина дерева запоминается, когда кнопку
// отпустили.

// click — нажата кнопка мыши.
func (m model) click(ms tea.Mouse) (tea.Model, tea.Cmd) {
	if ms.Button != tea.MouseLeft {
		return m, nil
	}
	l := m.layout()
	if l.small || ms.Y > l.h+1 { // строка подсказок
		return m, nil
	}
	switch b := l.border(); {
	case b >= 0 && ms.X == b:
		m.drag = true
	case b >= 0 && ms.X < b:
		m.focus = focusTree
	default:
		m.focus = focusEditor
	}
	return m, nil
}

// motion — мышь двигается с нажатой кнопкой: тянут границу — дерево
// шире или уже.
func (m model) motion(ms tea.Mouse) (tea.Model, tea.Cmd) {
	if !m.drag {
		return m, nil
	}
	m.set.TreeW = dragTreeW(ms.X, m.width)
	return m, nil
}

// release — кнопку отпустили: новая ширина дерева запоминается.
func (m model) release() (tea.Model, tea.Cmd) {
	if !m.drag {
		return m, nil
	}
	m.drag = false
	return m, m.save()
}
