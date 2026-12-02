package main

import (
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/geo"
)

// Навигация: стрелки, зум клавишами + и −, перетаскивание мышью (левая
// кнопка), зум правой кнопкой: зажать, повести вверх или вниз, отпустить.
// Колесо не зумит (решение автора).
// В карте нет экранов, поэтому стрелки двигают карту (план, «Клавиши»).

const (
	PanStep     = 8  // стрелка сдвигает карту на 1/PanStep её размера
	PanStepFast = 2  // с Shift — на 1/PanStepFast
	HomeZoom    = 12 // первый запуск: город часового пояса на этом зуме
)

// Размер клетки, если терминал его не сообщил (текстовый режим): чтобы
// стрелки всё равно двигали карту на разумное расстояние.
const (
	fallbackCW = 10
	fallbackCH = 20
)

// startView — с чего открыться: последний вид или, при первом запуске,
// город часового пояса системы.
func startView(set settings) view {
	if set.View != nil {
		v := *set.View
		v.Lat, v.Lon = clampLat(v.Lat), wrapLon(v.Lon)
		v.Zoom = max(MinZoom, min(MaxZoom, v.Zoom))
		return v
	}
	if lat, lon, ok := geo.HomeCity(); ok {
		return view{Lat: lat, Lon: lon, Zoom: HomeZoom}
	}
	return view{Zoom: MinZoom} // пояс без города (UTC) — весь мир
}

// cell — размер клетки в пикселях: настоящий или запасной.
func (m model) cell() (cw, ch int) {
	if m.gfx.cw > 0 && m.gfx.ch > 0 {
		return m.gfx.cw, m.gfx.ch
	}
	return fallbackCW, fallbackCH
}

// mapPx — размер карты в пикселях.
func (m model) mapPx() (w, h float64) {
	l := m.layout()
	cw, ch := m.cell()
	return float64(l.mapW * cw), float64(l.mapH * ch)
}

// arrows — направление сдвига для стрелки.
var arrows = map[string][2]float64{"left": {-1, 0}, "right": {1, 0}, "up": {0, -1}, "down": {0, 1}}

// navKey — клавиша навигации по карте; false — не она.
func (m model) navKey(k string) (model, bool) {
	if d, ok := arrows[strings.TrimPrefix(k, "shift+")]; ok {
		w, h := m.mapPx()
		div := float64(PanStep)
		if strings.HasPrefix(k, "shift+") {
			div = PanStepFast
		}
		m.view = m.view.pan(d[0]*w/div, d[1]*h/div)
		return m, true
	}
	switch k {
	case "+", "=", "shift+=", "plus", "equal", "kp+":
		m.view = m.view.zoomAt(m.view.Zoom+1, 0, 0)
	case "-", "minus", "_", "shift+-", "kp-":
		m.view = m.view.zoomAt(m.view.Zoom-1, 0, 0)
	default:
		return m, false
	}
	return m, true
}

// MaxBack — сколько видов до прыжков помнит Backspace.
const MaxBack = 50

// jump — прыжок к виду v (к области, метке, объекту): прежний вид
// запоминается, Backspace на карте вернёт к нему. Сдвиг и зум — не
// прыжки, их история не копит.
func (m model) jump(v view) model {
	if v != m.view {
		m.back = append(m.back, m.view)
		if len(m.back) > MaxBack {
			m.back = m.back[len(m.back)-MaxBack:]
		}
	}
	m.view = v
	return m
}

// goBack — к виду до последнего прыжка; прыжков не было — ничего.
func (m model) goBack() model {
	if n := len(m.back); n > 0 {
		m.view = m.back[n-1]
		m.back = m.back[: n-1 : n-1] // копия модели не делит хвост с этой
	}
	return m
}

// drag — перетаскивание карты мышью. kitty в пиксельном режиме шлёт
// движение на каждый пиксель — сотни сообщений в секунду. Каждое только
// запоминает, где указатель (tx, ty); карта сдвигается по таймеру
// DragFrame сразу на весь путь с прошлого раза. Иначе сообщения копились бы
// в очереди: карта ползла бы, а потом рывком догоняла.
type drag struct {
	x, y    float64 // где указатель был при последнем сдвиге (пиксели карты)
	tx, ty  float64 // где он сейчас
	ticking bool    // сдвиг по таймеру уже назначен
}

// DragFrame — как часто карта догоняет указатель при перетаскивании.
const DragFrame = 16 * time.Millisecond

type dragTickMsg struct{}

// pointer — точка мыши (x, y терминала) в пикселях от левого верхнего
// угла карты; false — мимо карты.
func (m model) pointer(x, y int) (px, py float64, ok bool) {
	c, ok := m.mapClick(x, y)
	if !ok {
		return 0, 0, false
	}
	if c.pixel {
		return float64(c.x), float64(c.y), true
	}
	cw, ch := m.cell()
	return float64(c.col*cw + cw/2), float64(c.row*ch + ch/2), true
}

// navMouse — мышь на карте: нажатие начинает перетаскивание, движение с
// нажатой кнопкой запоминает указатель, отпускание — карта сразу под
// указатель и конец.
func (m model) navMouse(msg tea.MouseMsg) (model, tea.Cmd) {
	ms := msg.Mouse()
	switch msg.(type) {
	case tea.MouseClickMsg:
		px, py, ok := m.pointer(ms.X, ms.Y)
		switch {
		case !ok:
		case ms.Button == tea.MouseLeft && m.drw == nil:
			if mm, ok := m.vertexPress(px, py); ok { // вершина выделенного — тащить её, не карту
				mm.vdrag = true
				return mm, nil
			}
			m.drag = &drag{x: px, y: py, tx: px, ty: py}
			m.press, m.pressMod = &[2]float64{px, py}, ms.Mod
		case ms.Button == tea.MouseLeft:
			m.drag = &drag{x: px, y: py, tx: px, ty: py}
			m.press = &[2]float64{px, py}
		case ms.Button == tea.MouseRight:
			if mm, cmd, ok := m.vertexRightClick(px, py); ok {
				return mm, cmd
			}
			m.zoomFrom = &py // зум правой кнопкой: решится при отпускании
			m.zoomMod = ms.Mod
		}
	case tea.MouseMotionMsg:
		if m.vdrag && m.ve != nil {
			if px, py, ok := m.pointerAny(ms.X, ms.Y); ok {
				return m.vertexMove(px, py), nil
			}
			break
		}
		d := m.drag
		if d == nil {
			break
		}
		if px, py, ok := m.pointerAny(ms.X, ms.Y); ok {
			d.tx, d.ty = px, py // общий указатель: видимое не меняется
			if !d.ticking {
				d.ticking = true
				return m, tea.Tick(DragFrame, func(time.Time) tea.Msg { return dragTickMsg{} })
			}
		}
	case tea.MouseReleaseMsg:
		if m.vdrag {
			m.vdrag = false
			if m.ve != nil {
				if px, py, ok := m.pointerAny(ms.X, ms.Y); ok {
					m = m.vertexMove(px, py)
				}
			}
			return m.vertexRelease()
		}
		if m.zoomFrom != nil && ms.Button != tea.MouseLeft {
			if _, py, ok := m.pointerAny(ms.X, ms.Y); ok {
				steps := zoomSteps(m.zoomMod | ms.Mod)
				m = m.zoomGesture(py-*m.zoomFrom, steps)
			}
			m.zoomFrom = nil
			break
		}
		if m.drag != nil {
			px, py, ok := m.pointerAny(ms.X, ms.Y)
			if ok {
				m.drag.tx, m.drag.ty = px, py
			}
			// Рисуем, и мышь почти не сдвинулась — это клик: вершина.
			if p := m.press; m.drw != nil && ok && p != nil && math.Hypot(px-p[0], py-p[1]) < DragSlop {
				m.drag, m.press = nil, nil
				return m.drawClick(p[0], p[1], time.Now())
			}
			// Фокус на панели objects, мышь почти не сдвинулась — клик по
			// объекту: выделить его (или это зона B для вычитания).
			if p := m.press; m.drw == nil && m.focus == focusObjects && !m.rg.on && ok && p != nil &&
				math.Hypot(px-p[0], py-p[1]) < DragSlop {
				m.drag, m.press = nil, nil
				return m.mapPick(p[0], p[1], m.pressMod)
			}
			m = m.dragStep()
			m.drag, m.press = nil, nil
		}
	}
	return m, nil
}

// На сколько шагов зумит жест правой кнопкой: обычный — ZoomSteps, с
// Ctrl — на один, с Alt — ZoomFastSteps.
const (
	ZoomSteps     = 2
	ZoomFastSteps = 4
)

// zoomSteps — шаги жеста при модификаторах mod (нажатия или отпускания).
func zoomSteps(mod tea.KeyMod) int {
	switch {
	case mod&tea.ModAlt != 0:
		return ZoomFastSteps
	case mod&tea.ModCtrl != 0:
		return 1
	}
	return ZoomSteps
}

// zoomGesture — зум правой кнопкой: зажали, повели вверх (dy < 0) и
// отпустили — на steps шагов крупнее, вниз — мельче, вокруг прицела, как
// + и −. Сдвиг меньше высоты клетки не считается: рука дрогнула.
func (m model) zoomGesture(dy float64, steps int) model {
	_, ch := m.cell()
	switch {
	case dy <= -float64(ch):
		m.view = m.view.zoomAt(m.view.Zoom+steps, 0, 0)
	case dy >= float64(ch):
		m.view = m.view.zoomAt(m.view.Zoom-steps, 0, 0)
	}
	return m
}

// dragStep — карта догоняет указатель.
func (m model) dragStep() model {
	d := m.drag
	if d == nil {
		return m
	}
	m.view = m.view.pan(d.x-d.tx, d.y-d.ty)
	m.drag = &drag{x: d.tx, y: d.ty, tx: d.tx, ty: d.ty}
	return m
}

// pointerAny — как pointer, но и за краем карты: перетаскивание не
// обрывается, если указатель выехал на рамку.
func (m model) pointerAny(x, y int) (px, py float64, ok bool) {
	l := m.layout()
	if l.small || (m.mouse.asked && !m.mouse.known) {
		return 0, 0, false
	}
	left, top := 1, 1
	if l.top {
		top += TopH + 1
	}
	cw, ch := m.cell()
	if m.mouse.pixel {
		return float64(x - left*cw), float64(y - top*ch), true
	}
	return float64((x-left)*cw + cw/2), float64((y-top)*ch + ch/2), true
}
