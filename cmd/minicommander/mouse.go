package main

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// Мышь: колесо прокручивает список (курсор на строку за щелчок колеса),
// клик левой ставит курсор на строку, двойной клик левой по папке
// открывает её (как →), клик правой в окне — на уровень вверх (как ←).
// Пока открыто меню, вопрос или поле ввода, мышь ничего не делает: там
// всё решают клавиши.

// doubleClick — сколько может пройти между кликами двойного клика.
const doubleClick = 400 * time.Millisecond

// wheelRows — на сколько строк сдвигает курсор один щелчок колеса.
const wheelRows = 1

// mouse — событие мыши.
func (m model) mouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if m.help { // сетка подсказок — клик её снимает (и только)
		if _, ok := msg.(tea.MouseClickMsg); ok {
			m.help = false
		}
		return m, nil
	}
	if m.menu != menuNone || m.confirm != "" || m.filterInput || m.renameInput {
		return m, nil
	}
	ms := msg.Mouse()
	switch msg.(type) {
	case tea.MouseWheelMsg:
		switch ms.Button {
		case tea.MouseWheelUp:
			m.move(-wheelRows)
		case tea.MouseWheelDown:
			m.move(+wheelRows)
		}
	case tea.MouseClickMsg:
		m.err = "" // клик — тоже следующее действие: ошибку прошлого видели
		row, ok := m.frame.Row(ms.Y)
		if !ok || row > m.frameRows() {
			return m, nil // мимо окна
		}
		switch ms.Button {
		case tea.MouseRight:
			m.lastClick = time.Time{}
			m.upDir()
		case tea.MouseLeft:
			i, ok := m.entryAt(row)
			if !ok {
				m.lastClick = time.Time{}
				return m, nil
			}
			now := timeNow()
			double := i == m.cursor && i == m.lastClickRow && now.Sub(m.lastClick) <= doubleClick
			m.cursor = i
			m.scroll()
			if double {
				m.lastClick = time.Time{} // третий клик — снова первый
				m.enterDir()              // на файле — ничего
				return m, nil
			}
			m.lastClick, m.lastClickRow = now, i
		}
	}
	return m, nil
}

// frameRows — номер последней строки окна над отступом снизу: верхняя
// линия (0), строки содержимого, прогресс и линия подсказок.
func (m model) frameRows() int {
	n := len(m.body(m.st, blockW)) + 1
	if m.prog.active {
		n++
	}
	return n
}

// entryAt — запись списка на строке окна row (0 — верхняя линия): строки
// идут сразу под ней, над ними может стоять «↑ N more». false — на этой
// строке записи нет.
func (m model) entryAt(row int) (int, bool) {
	lo, hi := m.window()
	k := row - 1
	if lo > 0 {
		k-- // «↑ N more»
	}
	if k < 0 || lo+k >= hi {
		return 0, false
	}
	return lo + k, true
}
