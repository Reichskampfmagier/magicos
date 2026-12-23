package main

import (
	tea "charm.land/bubbletea/v2"
)

// Мышь. Фокус идёт за ней: мышь зашла в другую панель — фокус там, без
// клика. Внутри панели мышь фокус не трогает: Alt+←/→ перевёл фокус —
// он остаётся, пока мышь не зайдёт в другую панель. Клик тоже переводит
// фокус. Границу между деревом и редактором можно тянуть — ширина
// дерева запоминается, когда кнопку отпустили.
//
// В тексте мышь — у Neovim (nvim_input_mouse): клик ставит курсор,
// двойной и тройной — выделяют слово и строку, перетаскивание выделяет,
// колесо прокручивает. В write выделенное заменяется набранным, в read
// выделение — обычное, буквы — команды (appmode.go). Правая и средняя
// кнопки в Neovim не идут: меню и вставку выделения он рисовал бы сам.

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

// mouse — событие мыши.
func (m model) mouse(msg tea.Msg) (model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.MouseClickMsg:
		return m.click(msg.Mouse())
	case tea.MouseMotionMsg:
		return m.motion(msg.Mouse())
	case tea.MouseReleaseMsg:
		return m.release(msg.Mouse())
	case tea.MouseWheelMsg:
		return m.wheel(msg.Mouse())
	}
	return m, nil
}

// click — нажата кнопка мыши.
func (m model) click(ms tea.Mouse) (model, tea.Cmd) {
	m.mouseY = ms.Y
	if m.format.open { // щелчок мимо меню только закрывает его: выделение цело
		m.format.open = false
		return m, nil
	}
	if l := m.layout(); m.open && !l.small && !m.menu && !m.help && ms.Y == 0 && ms.X >= l.editX && ms.X < l.editX+l.editW {
		if mm, ok := m.tabClick(ms, ms.X-l.editX); ok { // tabs.go
			return mm, nil
		}
	}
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
	if i, ok := m.treeAt(ms.X, ms.Y); ok {
		return m.treeClick(i) // tree.go
	}
	if row, col, ok := m.gridAt(ms.X, ms.Y); ok {
		m.pressed = true
		m.press = pressPlace{x: ms.X, y: ms.Y}
		if r, c := m.gridCell(m.layout(), row, col); r != row || c != col {
			m.press.slack = 1 // крупный заголовок: дрогнувшая рука — ещё не выделение
		}
		m.toNvimMouse("left", "press", ms, row, col)
	}
	return m, nil
}

// gridAt — клетка сетки Neovim под мышью; ok — мышь над редактором. Слева и
// справа от колонки текста столбец — за краем сетки: toNvimMouse берёт
// крайний, и клик в отступ ставит курсор в начало или конец строки.
func (m model) gridAt(x, y int) (row, col int, ok bool) {
	l := m.layout()
	row, col = y-1, x-l.textX
	ok = !l.small && !m.menu && !m.help && m.ed != nil && !m.nvimDown && m.file != "" &&
		row >= 0 && row < l.h && x >= l.editX && x < l.editX+l.editW
	return row, col, ok
}

// toNvimMouse — событие мыши в Neovim. Сообщения уходят, как от клавиши.
func (m model) toNvimMouse(button, action string, ms tea.Mouse, row, col int) {
	if m.ed == nil || m.nvimDown {
		return
	}
	l := m.layout()
	row, col = m.gridCell(l, row, col) // на крупном заголовке — своя буква
	row, col = max(min(row, l.h-1), 0), max(min(col, l.textW-1), 0)
	mod := ""
	if ms.Mod&tea.ModShift != 0 {
		mod += "S"
	}
	if ms.Mod&tea.ModCtrl != 0 {
		mod += "C"
	}
	if ms.Mod&tea.ModAlt != 0 {
		mod += "A"
	}
	if m.scr != nil {
		m.scr.clearMessages()
	}
	if !m.ed.mouse(button, action, mod, row, col) {
		m.err = "nvim: " + errLost.Error()
	}
}

// wheel — колесо над текстом прокручивает его, над деревом — листает дерево.
func (m model) wheel(ms tea.Mouse) (model, tea.Cmd) {
	if m.inTree(ms.X, ms.Y) {
		if ms.Button == tea.MouseWheelUp || ms.Button == tea.MouseWheelDown {
			m = m.treeWheel(ms.Button == tea.MouseWheelUp).treeHover(ms.X, ms.Y)
		}
		return m, nil
	}
	row, col, ok := m.gridAt(ms.X, ms.Y)
	if !ok {
		return m, nil
	}
	dir := map[tea.MouseButton]string{
		tea.MouseWheelUp: "up", tea.MouseWheelDown: "down",
		tea.MouseWheelLeft: "left", tea.MouseWheelRight: "right",
	}[ms.Button]
	if dir != "" {
		m.toNvimMouse("wheel", dir, ms, row, col)
	}
	return m, nil
}

// motion — мышь двигается. Тянут границу — дерево шире или уже. Без
// нажатой кнопки зашла в другую панель — фокус туда; над деревом с фокусом
// курсор идёт за мышью. С нажатой кнопкой
// (выделяют текст) фокус не прыгает.
func (m model) motion(ms tea.Mouse) (model, tea.Cmd) {
	if m.drag {
		m.set.TreeW = dragTreeW(ms.X, m.width)
		return m, nil
	}
	if m.tree.press != "" && ms.Button == tea.MouseLeft { // тащат строку дерева
		return m.treeDrag(ms.X, ms.Y, ms.Mod.Contains(tea.ModAlt)), nil
	}
	if m.pressed { // выделение; за краем текста — у края
		if !m.press.left(ms) {
			return m, nil
		}
		m.press.moved = true
		l := m.layout()
		m.toNvimMouse("left", "drag", ms, ms.Y-1, ms.X-l.textX)
		return m, nil
	}
	if ms.Button != tea.MouseNone || m.format.open {
		return m, nil
	}
	if f, ok := m.panelAt(ms.X, ms.Y); ok && f != m.hover {
		m.focus, m.hover = f, f
	} else if ok && f == focusTree && ms.Y != m.mouseY {
		// Заметку открыли — фокус в редакторе, а мышь осталась над деревом.
		// Сдвинулась на другую строку — снова выбирают в дереве; дрогнула на
		// той же — набор в редакторе не сбивается.
		m.focus = focusTree
	}
	m.mouseY = ms.Y
	return m.treeHover(ms.X, ms.Y), nil // tree.go
}

// pressPlace — где нажали кнопку над текстом и сдвинулась ли мышь. Клик
// открывает знаки у фрагмента под курсором, а крупный заголовок делает
// обычным: буквы уезжают из-под неподвижной мыши. Поэтому, пока она не
// сдвинулась, Neovim о ней не знает — иначе простой клик выделял бы текст
// от старого места буквы до нового.
type pressPlace struct {
	x, y, slack int // slack — на сколько клеток можно сдвинуться
	moved       bool
}

// left — мышь ушла с места нажатия.
func (p pressPlace) left(ms tea.Mouse) bool {
	return p.moved || ms.Y != p.y || max(ms.X-p.x, p.x-ms.X) > p.slack
}

// release — кнопку отпустили: выделение кончилось или новая ширина
// дерева запоминается.
func (m model) release(ms tea.Mouse) (model, tea.Cmd) {
	if m.tree.press != "" {
		return m.treeDrop(ms.Mod.Contains(tea.ModAlt)) // tree.go; Alt — вложить слоем
	}
	if m.pressed {
		m.pressed = false
		if !m.press.moved && !m.press.left(ms) {
			return m, nil // простой клик: курсор уже на месте
		}
		l := m.layout()
		m.toNvimMouse("left", "release", ms, ms.Y-1, ms.X-l.textX)
		return m, nil
	}
	if !m.drag {
		return m, nil
	}
	m.drag = false
	return m, m.save()
}
