package main

import (
	"math"
	"reflect"
	"strings"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// Правка вершин выделенного объекта (фокус — на панели objects).
//
// Мышью, каждое действие — шаг отмены:
//   - перетащить вершину (точку, текст — целиком);
//   - клик по середине ребра (полый квадрат) — новая вершина, её сразу
//     можно тащить;
//   - правый клик по вершине — удалить (у линии остаётся не меньше двух, у
//     кольца зоны — трёх).
//
// С клавиатуры — режим вершин (F → vertices): Tab, Shift+Tab — вершина;
// стрелки — сдвиг на пиксель, с Shift — на VertexFast; A — новая вершина
// после текущей; X — удалить текущую; Enter — готово (вся правка — один
// шаг отмены), Esc — отменить правку. Мышь в режиме правит ту же копию.

// VertexFast — сдвиг вершины стрелкой с Shift, пиксели.
const VertexFast = 10

// vref — вершина объекта: у линии, точки и текста — part < 0 и номер в
// Pts; у зоны — часть, кольцо, номер.
type vref struct{ part, ring, i int }

// vertexRefs — все вершины объекта по порядку.
func vertexRefs(o object) []vref {
	var out []vref
	for i := range o.Pts {
		out = append(out, vref{-1, 0, i})
	}
	for p, part := range o.Parts {
		for r, ring := range part {
			for i := range ring {
				out = append(out, vref{p, r, i})
			}
		}
	}
	return out
}

// vtx — где вершина r.
func (o object) vtx(r vref) lonLat {
	if r.part < 0 {
		return o.Pts[r.i]
	}
	return o.Parts[r.part][r.ring][r.i]
}

// cloneGeom — объект со своими копиями списков вершин (правка не трогает
// прежний: он — в истории).
func cloneGeom(o object) object {
	o.Pts = append([]lonLat(nil), o.Pts...)
	parts := make([][][]lonLat, len(o.Parts))
	for p, part := range o.Parts {
		parts[p] = make([][]lonLat, len(part))
		for r, ring := range part {
			parts[p][r] = append([]lonLat(nil), ring...)
		}
	}
	o.Parts = parts
	return o
}

// ring — список вершин, где лежит r (у линии — Pts), и замкнут ли он.
func (o *object) ring(r vref) (*[]lonLat, bool) {
	if r.part < 0 {
		return &o.Pts, false
	}
	return &o.Parts[r.part][r.ring], true
}

// withVtx — копия o: вершина r — в p.
func withVtx(o object, r vref, p lonLat) object {
	o = cloneGeom(o)
	l, _ := o.ring(r)
	(*l)[r.i] = p
	return o
}

// withInserted — копия o: новая вершина p сразу после r; её ссылка.
func withInserted(o object, r vref, p lonLat) (object, vref) {
	o = cloneGeom(o)
	l, _ := o.ring(r)
	at := r.i + 1
	*l = append((*l)[:at], append([]lonLat{p}, (*l)[at:]...)...)
	return o, vref{r.part, r.ring, at}
}

// withoutVtx — копия o без вершины r; false — нельзя (линии нужно две
// вершины, внешнему кольцу — три, у точки и текста вершина одна). У дыры
// из трёх вершин без одной вышла бы линия — дыра исчезает целиком.
func withoutVtx(o object, r vref) (object, bool) {
	l, closedRing := o.ring(r)
	min := 2
	if closedRing {
		min = 3
	}
	if closedRing && r.ring > 0 && len(*l) <= min { // дыра — вся
		o = cloneGeom(o)
		part := o.Parts[r.part]
		o.Parts[r.part] = append(part[:r.ring:r.ring], part[r.ring+1:]...)
		return o, true
	}
	if o.Kind == kindPoint || o.Kind == kindText || len(*l) <= min {
		return o, false
	}
	o = cloneGeom(o)
	l, _ = o.ring(r)
	*l = append((*l)[:r.i], (*l)[r.i+1:]...)
	return o, true
}

// atAfterRemove — какая вершина выбрана после удаления вершины r из
// before (вышел after), если была выбрана at: на месте удалённой —
// предыдущая; исчезла дыра — последняя вершина кольца перед ней.
func atAfterRemove(before, after object, r, at vref) vref {
	if r.part >= 0 && len(after.Parts[r.part]) < len(before.Parts[r.part]) { // исчезло кольцо r.ring
		switch {
		case at.part != r.part || at.ring < r.ring:
			return at
		case at.ring > r.ring:
			at.ring--
			return at
		}
		prev := after.Parts[r.part][r.ring-1]
		return vref{r.part, r.ring - 1, len(prev) - 1}
	}
	if at.part == r.part && at.ring == r.ring && at.i >= r.i && at.i > 0 {
		at.i--
	}
	return at
}

// edges — рёбра объекта: от вершины a к следующей (у кольца — и от
// последней к первой).
func edges(o object) [][2]vref {
	var out [][2]vref
	if o.Kind == kindLine {
		for i := 0; i+1 < len(o.Pts); i++ {
			out = append(out, [2]vref{{-1, 0, i}, {-1, 0, i + 1}})
		}
	}
	for p, part := range o.Parts {
		for r, ring := range part {
			for i := range ring {
				out = append(out, [2]vref{{p, r, i}, {p, r, (i + 1) % len(ring)}})
			}
		}
	}
	return out
}

// midpoint — середина ребра e (в градусах; на зумах правки — точно).
func midpoint(o object, e [2]vref) lonLat {
	a, b := o.vtx(e[0]), o.vtx(e[1])
	return lonLat{(a[0] + b[0]) / 2, (a[1] + b[1]) / 2}
}

// hitVertex — вершина объекта o под пикселем (px, py) карты; false — нет.
func (m model) hitVertex(o object, px, py float64) (vref, bool) {
	best, bestD := vref{}, SnapPx
	found := false
	for _, r := range vertexRefs(o) {
		x, y := m.lonLatPixel(o.vtx(r))
		if d := math.Hypot(x-px, y-py); d < bestD {
			best, bestD, found = r, d, true
		}
	}
	return best, found
}

// hitMid — ребро объекта o, чья середина под пикселем; false — нет.
func (m model) hitMid(o object, px, py float64) ([2]vref, bool) {
	for _, e := range edges(o) {
		x, y := m.lonLatPixel(midpoint(o, e))
		if math.Hypot(x-px, y-py) < SnapPx {
			return e, true
		}
	}
	return [2]vref{}, false
}

// vertexEdit — правка вершин: объект до правки, копия с правками,
// выбранная вершина; mode — режим с клавиатуры (Enter — готово), иначе —
// перетаскивание мышью (отпустили — готово).
type vertexEdit struct {
	orig, cur object
	at        vref
	mode      bool
}

// editedObj — выделенный объект как он сейчас на экране (с правкой).
func (m model) editedObj() (object, bool) {
	if m.ve != nil {
		return m.ve.cur, true
	}
	if m.shownSel() == 0 {
		return object{}, false
	}
	o, _, ok := m.selected()
	return o, ok
}

// commitObj — объект o вместо прежнего before: шаг истории.
func (m model) commitObj(before, o object) (model, tea.Cmd) {
	i := m.objIndex(before.ID)
	if i < 0 {
		return m, nil
	}
	c := *m.cv
	c.nextRev++
	o.Rev = c.nextRev
	m.cv = &c
	return m.commit([]objChange{{before: &before, after: &o, at: i}}, o.ID)
}

// vertexPress — левая кнопка нажата в (px, py): у выделенного — вершина
// (тащить) или середина ребра (новая вершина, тащить); true — это правка,
// карту не двигать.
func (m model) vertexPress(px, py float64) (model, bool) {
	o, ok := m.editedObj()
	if !ok {
		return m, false
	}
	base := o
	if m.ve != nil {
		base = m.ve.orig
	}
	if r, ok := m.hitVertex(o, px, py); ok {
		m.ve = &vertexEdit{orig: base, cur: o, at: r, mode: m.ve != nil && m.ve.mode}
		return m, true
	}
	if e, ok := m.hitMid(o, px, py); ok {
		cur, r := withInserted(o, e[0], midpoint(o, e))
		m.ve = &vertexEdit{orig: base, cur: cur, at: r, mode: m.ve != nil && m.ve.mode}
		m.cvGen++
		return m, true
	}
	return m, false
}

// vertexMove — тащим вершину в (px, py).
func (m model) vertexMove(px, py float64) model {
	m.ve = &vertexEdit{orig: m.ve.orig, cur: withVtx(m.ve.cur, m.ve.at, m.pixelLonLat(px, py)), at: m.ve.at, mode: m.ve.mode}
	m.cvGen++
	return m
}

// vertexRelease — отпустили: вне режима — правка в историю; в режиме —
// копия остаётся до Enter.
func (m model) vertexRelease() (model, tea.Cmd) {
	if m.ve == nil || m.ve.mode {
		return m, nil
	}
	e := m.ve
	m.ve = nil
	m.cvGen++
	if reflect.DeepEqual(e.orig.Pts, e.cur.Pts) && reflect.DeepEqual(e.orig.Parts, e.cur.Parts) {
		return m, nil // просто клик по вершине — правки нет
	}
	return m.commitObj(e.orig, e.cur)
}

// vertexRightClick — правый клик в (px, py): по вершине выделенного —
// удалить её; true — это правка (не зум).
func (m model) vertexRightClick(px, py float64) (model, tea.Cmd, bool) {
	o, ok := m.editedObj()
	if !ok {
		return m, nil, false
	}
	r, ok := m.hitVertex(o, px, py)
	if !ok {
		return m, nil, false
	}
	cur, ok := withoutVtx(o, r)
	if !ok {
		return m, nil, true // последние вершины не удаляются, но и зума нет
	}
	if m.ve != nil { // в режиме — в копию
		at := atAfterRemove(o, cur, r, m.ve.at)
		m.ve = &vertexEdit{orig: m.ve.orig, cur: cur, at: at, mode: true}
		m.cvGen++
		return m, nil, true
	}
	mm, cmd := m.commitObj(o, cur)
	return mm, cmd, true
}

// startVertexMode — F → vertices: режим вершин, текущая — первая.
func (m model) startVertexMode() model {
	o, _, ok := m.selected()
	if !ok {
		return m
	}
	m.menu = menuNone
	m.ve = &vertexEdit{orig: o, cur: o, at: vertexRefs(o)[0], mode: true}
	m.cvGen++
	return m
}

// vertexKey — клавиша в режиме вершин; false — не его.
func (m model) vertexKey(k string) (model, tea.Cmd, bool) {
	e := *m.ve
	refs := vertexRefs(e.cur)
	idx := 0
	for i, r := range refs {
		if r == e.at {
			idx = i
		}
	}
	move := func(dx, dy float64) {
		x, y := m.lonLatPixel(e.cur.vtx(e.at))
		e.cur = withVtx(e.cur, e.at, m.pixelLonLat(x+dx, y+dy))
	}
	switch k {
	case "tab":
		e.at = refs[(idx+1)%len(refs)]
	case "shift+tab":
		e.at = refs[(idx+len(refs)-1)%len(refs)]
	case "left", "right", "up", "down", "shift+left", "shift+right", "shift+up", "shift+down":
		step := 1.0
		if strings.HasPrefix(k, "shift+") {
			step = VertexFast
		}
		d := arrows[strings.TrimPrefix(k, "shift+")]
		move(d[0]*step, d[1]*step)
	case "a":
		if es := edges(e.cur); len(es) > 0 {
			for _, ed := range es {
				if ed[0] == e.at {
					e.cur, e.at = withInserted(e.cur, e.at, midpoint(e.cur, ed))
					break
				}
			}
		}
	case "x", "backspace":
		if cur, ok := withoutVtx(e.cur, e.at); ok {
			e.cur, e.at = cur, atAfterRemove(e.cur, cur, e.at, e.at)
		}
	case "enter":
		m.ve = nil
		m.cvGen++
		if reflect.DeepEqual(e.orig.Pts, e.cur.Pts) && reflect.DeepEqual(e.orig.Parts, e.cur.Parts) {
			return m, nil, true
		}
		mm, cmd := m.commitObj(e.orig, e.cur)
		return mm, cmd, true
	case "esc":
		m.ve = nil
		m.cvGen++
		return m, nil, true
	case "q", "ctrl+c":
		return m, nil, false
	default:
		return m, nil, true // в режиме — только его клавиши
	}
	m.ve = &e
	m.cvGen++
	return m, nil, true
}

// vertexHints — подсказки режима вершин.
func (m model) vertexHints() []theme.KeyHint {
	return []theme.KeyHint{{Key: "tab", Do: "next vertex"}, {Key: "←↑↓→", Do: "move"}, {Key: "shift", Do: "×10"},
		{Key: "a", Do: "add"}, {Key: "x", Do: "delete"}, {Key: "drag", Do: "move"},
		{Key: "enter", Do: "done"}, {Key: "esc", Do: "cancel"}}
}
