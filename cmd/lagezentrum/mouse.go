package main

import (
	tea "charm.land/bubbletea/v2"
)

// Мышь. Фокус идёт за ней: мышь зашла в другую панель — фокус там, без
// клика. Внутри панели мышь фокус не трогает: Alt+←/→ перевёл фокус —
// он остаётся, пока мышь не зайдёт в другую панель. Клик тоже переводит
// фокус. Границу между деревом и редактором можно тянуть — ширина
// дерева запоминается, когда кнопку отпустили.

// noPanel — мышь ещё не была ни над одной панелью.
const noPanel focus = -1

// panelAt — панель под мышью в столбце x, строке y; ok — false над
// границей, строкой подсказок или в окне без рамки.
func (m model) panelAt(x, y int) (f focus, ok bool) {
	l := m.layout()
	if l.small || y > l.h+1 {
		return noPanel, false
	}
	switch b := l.border(); {
	case b >= 0 && x == b:
		return noPanel, false
	case b >= 0 && x < b:
		return focusTree, true
	}
	return focusEditor, true
}

// click — нажата кнопка мыши.
func (m model) click(ms tea.Mouse) (tea.Model, tea.Cmd) {
	if ms.Button != tea.MouseLeft {
		return m, nil
	}
	if l := m.layout(); !l.small && ms.X == l.border() && ms.Y <= l.h+1 {
		m.drag = true
		return m, nil
	}
	if f, ok := m.panelAt(ms.X, ms.Y); ok {
		m.focus, m.hover = f, f
	}
	return m, nil
}

// motion — мышь двигается. Тянут границу — дерево шире или уже. Без
// нажатой кнопки зашла в другую панель — фокус туда. С нажатой кнопкой
// (выделяют текст) фокус не прыгает.
func (m model) motion(ms tea.Mouse) (tea.Model, tea.Cmd) {
	if m.drag {
		m.set.TreeW = dragTreeW(ms.X, m.width)
		return m, nil
	}
	if ms.Button != tea.MouseNone {
		return m, nil
	}
	if f, ok := m.panelAt(ms.X, ms.Y); ok && f != m.hover {
		m.focus, m.hover = f, f
	}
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
