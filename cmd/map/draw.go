package main

import (
	"fmt"
	"math"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// Рисование. A — меню point · line · zone:
//   - point — точка сразу в прицел;
//   - line, zone — вершины: Enter — в прицел, клик — под курсор;
//     Backspace — убрать последнюю; Enter на последней вершине (прицел не
//     сдвигали) или двойной клик — закончить; клик по первой вершине —
//     замкнуть зону; Esc — бросить. Стрелки и мышь двигают карту, как
//     обычно.
//
// Холста нет — он заводится сам («canvas», «canvas 2»…). После каждого
// изменения холст пишется на диск (автосохранение).

// addItems — пункты меню A: буква и вид объекта.
var addItems = []struct{ key, kind string }{{"p", kindPoint}, {"l", kindLine}, {"z", kindZone}}

// drawing — рисуемая линия или зона.
type drawing struct {
	kind string
	pts  []lonLat

	lastClick    time.Time // для двойного клика
	lastX, lastY float64
}

// Клики при рисовании: дальше DragSlop — перетаскивание, а не клик;
// двойной — два клика за DoubleClick не дальше SnapPx; клик ближе SnapPx
// к первой вершине зоны — замкнуть.
const (
	DragSlop    = 4.0
	SnapPx      = 8.0
	DoubleClick = 400 * time.Millisecond
)

// canvasSavedMsg — холст записан (err — не вышло).
type canvasSavedMsg struct{ err error }

// SaveDelay — запись холста не чаще: тысячи объектов — это мегабайты, а
// правок бывает много подряд. При выходе и перед сменой холста — сразу.
const SaveDelay = 500 * time.Millisecond

type saveTickMsg struct{}

// saveCanvas — холст изменился: записать через SaveDelay (если запись
// ещё не назначена).
func (m *model) saveCanvas() tea.Cmd {
	if m.cv == nil {
		return nil
	}
	m.cvDirty = true
	if m.savePending {
		return nil
	}
	m.savePending = true
	return tea.Tick(SaveDelay, func(time.Time) tea.Msg { return saveTickMsg{} })
}

// saveCanvasNow — записать холст в фоне сейчас.
func (m *model) saveCanvasNow() tea.Cmd {
	m.savePending = false
	if m.cv == nil || !m.cvDirty {
		return nil
	}
	m.cvDirty = false
	c := *m.cv
	return func() tea.Msg { return canvasSavedMsg{c.save()} }
}

// flushCanvas — записать холст сразу и дождаться (перед сменой холста,
// при выходе); ошибка — в m.err.
func (m model) flushCanvas() model {
	if m.cv != nil && m.cvDirty {
		if err := m.cv.save(); err != nil {
			m.err = "canvas: " + err.Error()
		}
		m.cvDirty = false
	}
	return m
}

// ensureCanvas — холст для рисования: открытый или новый «canvas»,
// «canvas 2»…
func (m model) ensureCanvas() (model, tea.Cmd, error) {
	if m.cv != nil {
		return m, nil, nil
	}
	name := "canvas"
	for i := 2; canvasExists(name); i++ {
		name = fmt.Sprintf("canvas %d", i)
	}
	c, err := newCanvas(name)
	if err != nil {
		return m, nil, err
	}
	m, cmd := m.useCanvas(c)
	return m, cmd, nil
}

// addObject — объект o в холст: номер, выбран, холст записан.
func (m model) addObject(o object) (model, tea.Cmd) {
	m, open, err := m.ensureCanvas()
	if err != nil {
		m.err = "canvas: " + err.Error()
		return m, nil
	}
	c := *m.cv
	c.nextID++
	c.nextRev++
	o.ID, o.Rev = c.nextID, c.nextRev
	m.cv = &c
	m, save := m.commit([]objChange{{after: &o, at: len(c.objs)}}, o.ID) // отменяется U
	return m, tea.Batch(open, save)
}

// crossLonLat — точка под прицелом.
func (m model) crossLonLat() lonLat {
	return lonLat{wrapLon(m.view.Lon), m.view.Lat}
}

// pixelLonLat — точка под пикселем (px, py) карты.
func (m model) pixelLonLat(px, py float64) lonLat {
	w, h := m.mapPx()
	cx, cy := project(m.view.Lat, m.view.Lon, m.view.Zoom)
	lat, lon := unproject(cx-w/2+px, cy-h/2+py, m.view.Zoom)
	return lonLat{wrapLon(lon), lat}
}

// lonLatPixel — пиксель карты точки p (может быть за краем).
func (m model) lonLatPixel(p lonLat) (float64, float64) {
	w, h := m.mapPx()
	return framePixel(m.view, w, h, p)
}

// framePixel — пиксель точки p на картинке w×h вида v (центр вида — в
// центре картинки); долгота — ближайшая к виду через линию перемены дат.
func framePixel(v view, w, h float64, p lonLat) (float64, float64) {
	cx, cy := project(v.Lat, v.Lon, v.Zoom)
	x, y := project(p[1], p[0], v.Zoom)
	ws := worldSize(v.Zoom)
	dx := math.Mod(x-cx, ws)
	switch {
	case dx > ws/2:
		dx -= ws
	case dx < -ws/2:
		dx += ws
	}
	return w/2 + dx, h/2 + y - cy
}

// startAdd — пункт меню A: точка сразу, линия или зона — рисовать.
func (m model) startAdd(kind string) (model, tea.Cmd) {
	m.menu = menuNone
	if kind == kindPoint {
		return m.addObject(object{Kind: kindPoint, Pts: []lonLat{m.crossLonLat()}})
	}
	m.drw = &drawing{kind: kind}
	m.cvGen++
	return m, nil
}

// drawKey — клавиша при рисовании; false — не её (стрелки, зум — дальше).
func (m model) drawKey(k string) (model, tea.Cmd, bool) {
	d := m.drw
	switch k {
	case "enter":
		p := m.crossLonLat()
		if n := len(d.pts); n > 0 {
			lx, ly := m.lonLatPixel(d.pts[n-1])
			w, h := m.mapPx()
			if math.Hypot(lx-w/2, ly-h/2) < 1 { // прицел на последней вершине
				mm, cmd := m.finishDraw()
				return mm, cmd, true
			}
		}
		return m.addVertex(p), nil, true
	case "backspace":
		if n := len(d.pts); n > 0 {
			nd := *d
			nd.pts = d.pts[: n-1 : n-1]
			m.drw = &nd
			m.cvGen++
		}
		return m, nil, true
	case "esc":
		m.drw = nil
		m.cvGen++
		return m, nil, true
	}
	return m, nil, false
}

// addVertex — вершина p в рисуемую фигуру.
func (m model) addVertex(p lonLat) model {
	nd := *m.drw
	nd.pts = append(append([]lonLat(nil), nd.pts...), p)
	m.drw = &nd
	m.cvGen++
	return m
}

// drawClick — клик при рисовании в пикселе (px, py) карты: вершина, или
// конец (двойной клик), или замкнуть зону (клик по первой вершине).
func (m model) drawClick(px, py float64, now time.Time) (model, tea.Cmd) {
	d := m.drw
	if n := len(d.pts); n > 0 && now.Sub(d.lastClick) < DoubleClick && math.Hypot(px-d.lastX, py-d.lastY) < SnapPx {
		return m.finishDraw() // второй клик двойного — вершина уже есть
	}
	if d.kind == kindZone && len(d.pts) >= 3 {
		fx, fy := m.lonLatPixel(d.pts[0])
		if math.Hypot(px-fx, py-fy) < SnapPx {
			return m.finishDraw()
		}
	}
	m = m.addVertex(m.pixelLonLat(px, py))
	m.drw.lastClick, m.drw.lastX, m.drw.lastY = now, px, py
	return m, nil
}

// finishDraw — фигура готова: в холст (линии нужно 2 вершины, зоне — 3;
// меньше — рисование продолжается).
func (m model) finishDraw() (model, tea.Cmd) {
	d := m.drw
	switch {
	case d.kind == kindLine && len(d.pts) >= 2:
		m.drw = nil
		return m.addObject(object{Kind: kindLine, Pts: d.pts})
	case d.kind == kindZone && len(d.pts) >= 3:
		m.drw = nil
		return m.addObject(object{Kind: kindZone, Parts: [][][]lonLat{{d.pts}}})
	}
	return m, nil
}

// drawHints — подсказки при рисовании.
func (m model) drawHints() []theme.KeyHint {
	h := []theme.KeyHint{{Key: "enter", Do: "vertex"}, {Key: "click", Do: "vertex"}}
	if len(m.drw.pts) > 0 {
		h = append(h, theme.KeyHint{Key: "⌫", Do: "undo vertex"})
	}
	done := "enter twice"
	if m.drw.kind == kindZone {
		done += " · first vertex"
	}
	return append(h, theme.KeyHint{Key: done, Do: "finish"}, theme.KeyHint{Key: "←↑↓→", Do: "move"},
		theme.KeyHint{Key: "esc", Do: "cancel"})
}

// addMenuItems — пункты меню A.
func (m model) addMenuItems() []menuItem {
	out := make([]menuItem, len(addItems))
	for i, it := range addItems {
		out[i] = menuItem{key: it.key, name: it.kind, on: true}
	}
	return out
}

// objectTitle — подпись объекта в списке: имя, у текста — сама надпись,
// иначе «вид номер».
func objectTitle(o object) string {
	switch {
	case o.Name != "":
		return o.Name
	case o.Kind == kindText && o.Label != "":
		return o.Label
	}
	return fmt.Sprintf("%s %d", o.Kind, o.ID)
}

// shownSel — выделенный объект: выбранный, пока фокус — на панели objects
// (или открыто его меню F); иначе — никакого (0).
func (m model) shownSel() int {
	if m.ve != nil {
		return m.ve.cur.ID
	}
	if m.focus == focusObjects && !m.rg.on || m.menu == menuProps {
		if m.objIndex(m.sel) >= 0 {
			return m.sel
		}
	}
	return 0
}

// objectCenter — куда смотреть, переходя к объекту: середина его рамки.
func objectCenter(o object) lonLat {
	pts := o.Pts
	for _, p := range o.Parts {
		if len(p) > 0 {
			pts = append(pts, p[0]...)
		}
	}
	if len(pts) == 0 {
		return lonLat{}
	}
	lo, hi := pts[0], pts[0]
	for _, p := range pts {
		lo = lonLat{min(lo[0], p[0]), min(lo[1], p[1])}
		hi = lonLat{max(hi[0], p[0]), max(hi[1], p[1])}
	}
	return lonLat{(lo[0] + hi[0]) / 2, (lo[1] + hi[1]) / 2}
}

// objIndex — номер объекта id в холсте; -1 — нет.
func (m model) objIndex(id int) int {
	if m.cv == nil {
		return -1
	}
	for i, o := range m.cv.objs {
		if o.ID == id {
			return i
		}
	}
	return -1
}
