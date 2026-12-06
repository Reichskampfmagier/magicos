package main

import (
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Мышь. Bubble Tea включает отчёты о кликах в клетках (SGR, режим 1006).
// kitty умеет и в пикселях (SGR-Pixels, режим 1016): тогда вершину можно
// поставить точнее клетки. Bubble Tea этот режим сам не включает, но
// разбирает его отчёты так же — только числа в них пиксели. Поэтому:
//
//  1. Режим 1016 включается после первого кадра (иначе Bubble Tea
//     включит 1006 позже и перебьёт его). Признак, что кадр уже был, —
//     ответ терминала о клавиатуре: Bubble Tea спрашивает его в первом
//     кадре. Нет ответа — по таймеру GfxWait.
//  2. Сразу за ним — вопрос, включился ли режим (DECRQM). Ответ «да» —
//     координаты в пикселях, иначе — в клетках.

// mouse — состояние мыши.
type mouse struct {
	asked bool // включили 1016 и спросили, включился ли
	known bool // терминал ответил
	pixel bool // координаты в пикселях
}

// click — клик по карте: клетка от левого верхнего угла карты и, в
// пиксельном режиме, пиксель картинки (как подписи сетки).
type click struct {
	col, row int
	x, y     int
	pixel    bool
}

// askPixels — включить пиксельные координаты мыши и спросить, вышло ли.
func (m model) askPixels() (model, tea.Cmd) {
	if m.mouse.asked {
		return m, nil
	}
	m.mouse.asked = true
	return m, tea.Raw(ansi.SetModeMouseExtSgrPixel + ansi.RequestModeMouseExtSgrPixel)
}

// mouseUpdate — сообщения мыши; ok — сообщение её.
func (m model) mouseUpdate(msg tea.Msg) (model, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.ModeReportMsg:
		if msg.Mode != ansi.ModeMouseExtSgrPixel {
			return m, nil, false
		}
		m.mouse.known, m.mouse.pixel = true, msg.Value.IsSet()
		return m, nil, true

	case tea.MouseMsg:
		if mm, cmd, ok := m.btnMouse(msg); ok {
			return mm, cmd, true
		}
		if mm, cmd, ok := m.panelMouse(msg); ok {
			return mm, cmd, true
		}
		m, cmd := m.navMouse(msg)
		return m, cmd, true
	case dragTickMsg:
		return m.dragStep(), nil, true
	}
	return m, nil, false
}

// mapClick — куда на карте пришёлся клик в точке (x, y) терминала (в
// пикселях или клетках — как сейчас сообщает терминал); false — мимо
// карты или пока неизвестно, в чём координаты.
func (m model) mapClick(x, y int) (click, bool) {
	l := m.layout()
	if l.small || (m.mouse.asked && !m.mouse.known) {
		return click{}, false // режим включили, а ответа ещё нет: не знаем, пиксели это или клетки
	}
	left, top := 1, 1 // левый верхний угол карты в клетках: за рамкой
	if l.top {
		top += TopH + 1
	}
	c := click{col: x - left, row: y - top}
	if m.mouse.pixel {
		cw, ch := m.gfx.cw, m.gfx.ch
		if cw <= 0 || ch <= 0 {
			return click{}, false
		}
		c = click{x: x - left*cw, y: y - top*ch, pixel: true}
		if c.x < 0 || c.y < 0 {
			return click{}, false
		}
		c.col, c.row = c.x/cw, c.y/ch
	}
	if c.col < 0 || c.row < 0 || c.col >= l.mapW || c.row >= l.mapH {
		return click{}, false
	}
	return c, true
}
