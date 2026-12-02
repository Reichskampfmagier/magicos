package main

import (
	"errors"
	"image"
	"math"
	"strconv"

	tea "charm.land/bubbletea/v2"
	"github.com/peterstace/simplefeatures/geom"

	"magicos/internal/theme"
)

// Вычитание зон: зона A → F → subtract → указать зону B (клик по ней на
// карте или в панели objects, или курсор на неё и Enter) — A становится
// A − B: с дырой, если B внутри; если B её разрезает — каждая часть
// отдельной зоной (A — первая). B остаётся; всё — один шаг отмены (U).
// Esc — передумали.
//
// Геометрию считает библиотека simplefeatures (чистый Go, без GEOS) — в
// координатах Меркатора: в них рёбра на экране прямые.

// subPick — ждём зону B: из какой зоны (A) вычитаем.
type subPick struct{ a int }

// errNothingLeft — B накрывает A целиком.
var errNothingLeft = errors.New("nothing left")

// mercXY — точка в пикселях Меркатора на зуме 0 (x — по долготе).
func mercXY(p lonLat) (float64, float64) {
	x, y := project(p[1], p[0], 0)
	return x, y
}

// zoneGeom — зона o многоугольниками (кольца замкнуты).
func zoneGeom(o object) geom.Geometry {
	polys := make([]geom.Polygon, 0, len(o.Parts))
	for _, part := range o.Parts {
		var rings []geom.LineString
		for _, r := range part {
			if len(r) < 3 {
				continue
			}
			xy := make([]float64, 0, 2*len(r)+2)
			for _, p := range r {
				x, y := mercXY(p)
				xy = append(xy, x, y)
			}
			xy = append(xy, xy[0], xy[1])
			rings = append(rings, geom.NewLineString(geom.NewSequence(xy, geom.DimXY)))
		}
		if len(rings) > 0 {
			polys = append(polys, geom.NewPolygon(rings))
		}
	}
	return geom.NewMultiPolygon(polys).AsGeometry()
}

// geomParts — многоугольники результата как части зоны (кольца — без
// повтора первой точки).
func geomParts(g geom.Geometry) [][][]lonLat {
	polys := partsPolys(g)
	if gc, ok := g.AsGeometryCollection(); ok { // бывает и так: берём площадные
		for i := range gc.NumGeometries() {
			polys = append(polys, partsPolys(gc.GeometryN(i))...)
		}
	}
	ring := func(ls geom.LineString) []lonLat {
		s := ls.Coordinates()
		n := s.Length()
		if n > 1 && s.GetXY(0) == s.GetXY(n-1) {
			n--
		}
		out := make([]lonLat, 0, n)
		for i := range n {
			xy := s.GetXY(i)
			lat, lon := unproject(xy.X, xy.Y, 0)
			out = append(out, lonLat{lon, lat})
		}
		return out
	}
	var parts [][][]lonLat
	for _, p := range polys {
		if p.IsEmpty() {
			continue
		}
		part := [][]lonLat{ring(p.ExteriorRing())}
		for i := range p.NumInteriorRings() {
			part = append(part, ring(p.InteriorRingN(i)))
		}
		parts = append(parts, part)
	}
	return parts
}

// partsPolys — многоугольники в g (многоугольник или их набор).
func partsPolys(g geom.Geometry) []geom.Polygon {
	switch {
	case g.IsPolygon():
		p, _ := g.AsPolygon()
		return []geom.Polygon{p}
	case g.IsMultiPolygon():
		mp, _ := g.AsMultiPolygon()
		out := make([]geom.Polygon, mp.NumPolygons())
		for i := range out {
			out[i] = mp.PolygonN(i)
		}
		return out
	}
	return nil
}

// subtractZone — зона a без зоны b (стиль, имя, группа — от a).
func subtractZone(a, b object) (object, error) {
	ga, gb := zoneGeom(a), zoneGeom(b)
	if err := ga.Validate(); err != nil {
		return a, errors.New("zone crosses itself")
	}
	if err := gb.Validate(); err != nil {
		return a, errors.New("second zone crosses itself")
	}
	g, err := geom.Difference(ga, gb)
	if err != nil {
		return a, err
	}
	parts := geomParts(g)
	if len(parts) == 0 {
		return a, errNothingLeft
	}
	a.Parts = parts
	return a, nil
}

// startSubtract — F → subtract: ждём зону B. Фокус — на панели: в ней
// и на карте выбирают B.
func (m model) startSubtract() model {
	o, _, ok := m.selected()
	if !ok || o.Kind != kindZone {
		return m
	}
	m.menu = menuNone
	m.sub = &subPick{a: o.ID}
	m.focus = focusObjects
	m.cvGen++
	return m
}

// subtractWith — B выбрана: A − B одним шагом отмены.
func (m model) subtractWith(bID int) (model, tea.Cmd) {
	s := m.sub
	if s == nil || m.cv == nil {
		return m, nil
	}
	ai, bi := m.objIndex(s.a), m.objIndex(bID)
	if bi < 0 || m.cv.objs[bi].Kind != kindZone {
		m.err = "subtract: pick a zone"
		return m, nil
	}
	if bID == s.a {
		m.err = "subtract: pick another zone"
		return m, nil
	}
	m.sub = nil
	m.cvGen++
	if ai < 0 {
		return m, nil
	}
	a := m.cv.objs[ai]
	res, err := subtractZone(a, m.cv.objs[bi])
	if err != nil {
		m.err = "subtract: " + err.Error()
		return m, nil
	}
	// Разрезала надвое и больше — каждая часть отдельной зоной: A — первая,
	// остальные — новые объекты с её стилем, именем и группой, сразу за ней.
	c := *m.cv
	parts := res.Parts
	res.Parts = parts[:1]
	c.nextRev++
	res.Rev = c.nextRev
	ch := []objChange{{before: &a, after: &res, at: ai}}
	for i, p := range parts[1:] {
		o := res
		c.nextID++
		c.nextRev++
		o.ID, o.Rev, o.Parts = c.nextID, c.nextRev, [][][]lonLat{p}
		ch = append(ch, objChange{after: &o, at: ai + 1 + i})
	}
	m.cv = &c
	m, cmd := m.commit(ch, a.ID)
	return m.setCursor(treeRow{id: a.ID}), cmd
}

// subtractKey — клавиши, пока ждём зону B; false — пусть обработает
// панель (курсор).
func (m model) subtractKey(k string) (model, tea.Cmd, bool) {
	switch k {
	case "esc", "backspace":
		m.sub = nil
		m.cvGen++
		return m, nil, true
	case "enter":
		if o, _, ok := m.selected(); ok {
			mm, cmd := m.subtractWith(o.ID)
			return mm, cmd, true
		}
		return m, nil, true
	case "up", "down", "left", "right", "home", "end", "pgup", "pgdown":
		return m, nil, false // курсор по панели — к зоне B
	}
	return m, nil, true // остальное — не сейчас
}

// subtractHints — подсказки, пока ждём зону B.
func (m model) subtractHints() []theme.KeyHint {
	return []theme.KeyHint{{Key: "click", Do: "zone to subtract"}, {Key: "↑↓", Do: "move"},
		{Key: "enter", Do: "subtract"}, {Key: "esc", Do: "cancel"}}
}

// objectAt — объект холста под пикселем (px, py) карты: сверху — точки,
// под ними линии и зоны, из них — нарисованные позже; 0 — ничего.
func (m model) objectAt(px, py float64) int {
	if m.cv == nil {
		return 0
	}
	_, ch := m.cell()
	k := float64(ch) / 18
	dir := imagesDir(m.cv.name)
	objs := m.cv.objs
	for i := len(objs) - 1; i >= 0; i-- { // точки — поверх всего
		o := objs[i]
		if o.Kind != kindPoint || len(o.Pts) == 0 {
			continue
		}
		x, y := m.lonLatPixel(o.Pts[0])
		if math.Hypot(x-px, y-py) <= max(SnapPx, (objPointR+objEdgeW)*k+2) {
			return o.ID
		}
		// Картинка и крупный текст: что нарисовал бы рисовальщик точки.
		v := newPointView(m.st, [2]float32{float32(x), float32(y)}, o.Style, o.Label, pointFile(o, dir), o.Pts[0][1], k, m.view.Zoom)
		dst := image.NewRGBA(image.Rect(int(px)-1, int(py)-1, int(px)+1, int(py)+1))
		if image.Pt(int(px), int(py)).In(v.draw(dst, k, m.st.Map.DrawEdge, false)) {
			return o.ID
		}
	}
	tol := max(SnapPx/2, (objLineW/2+objEdgeW)*k+2)
	for i := len(objs) - 1; i >= 0; i-- {
		o := objs[i]
		switch o.Kind {
		case kindLine:
			if m.nearPath(o.Pts, false, px, py, tol) {
				return o.ID
			}
		case kindZone:
			inside := false
			for _, part := range o.Parts {
				for _, r := range part {
					if m.nearPath(r, true, px, py, tol) {
						return o.ID
					}
					if m.inRing(r, px, py) {
						inside = !inside // дыра выворачивает: чёт-нечет
					}
				}
			}
			if inside {
				return o.ID
			}
		}
	}
	return 0
}

// nearPath — пиксель (px, py) ближе tol к ломаной pts (closed — кольцо).
func (m model) nearPath(pts []lonLat, closed bool, px, py, tol float64) bool {
	n := len(pts)
	if n == 0 {
		return false
	}
	last := n - 1
	if closed {
		last = n
	}
	ax, ay := m.lonLatPixel(pts[0])
	if n == 1 {
		return math.Hypot(ax-px, ay-py) <= tol
	}
	for i := 1; i <= last; i++ {
		bx, by := m.lonLatPixel(pts[i%n])
		if segDist(wpt{px, py}, wpt{ax, ay}, wpt{bx, by}) <= tol {
			return true
		}
		ax, ay = bx, by
	}
	return false
}

// inRing — пиксель внутри кольца r (на экране).
func (m model) inRing(r []lonLat, px, py float64) bool {
	in := false
	n := len(r)
	for i, j := 0, n-1; i < n; j, i = i, i+1 {
		xi, yi := m.lonLatPixel(r[i])
		xj, yj := m.lonLatPixel(r[j])
		if (yi > py) != (yj > py) && px < (xj-xi)*(py-yi)/(yj-yi)+xi {
			in = !in
		}
	}
	return in
}

// mapPick — клик по карте, пока фокус на панели objects: объект под
// указателем — выделен в панели (как клик по его строке: Ctrl — добавить
// или убрать, Alt — диапазон); ждём зону B — вычитание. Мимо объектов —
// ничего.
func (m model) mapPick(px, py float64, mod tea.KeyMod) (model, tea.Cmd) {
	id := m.objectAt(px, py)
	if id == 0 {
		return m, nil
	}
	if m.sub != nil {
		return m.subtractWith(id)
	}
	o := m.cv.objs[m.objIndex(id)]
	for g := o.Group; g != ""; g = parentOf(g) { // строка объекта — видна
		m.folded = withFold(m.folded, g, false)
	}
	rows := m.objRows()
	key := "o:" + strconv.Itoa(id)
	for i, r := range rows {
		if r.key() == key {
			return m.panelClick(rows, i, mod), nil
		}
	}
	return m, nil
}
