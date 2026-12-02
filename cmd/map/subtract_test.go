package main

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// zoneSquare — квадрат со стороной 2r вокруг (lon, lat) в градусах.
func zoneSquare(lon, lat, r float64) []lonLat {
	return []lonLat{{lon - r, lat - r}, {lon + r, lat - r}, {lon + r, lat + r}, {lon - r, lat + r}}
}

// A − B: B внутри — дыра; B поперёк — две части; B накрывает — ошибка;
// стиль и имя — от A.
func TestSubtractZone(t *testing.T) {
	a := object{ID: 1, Kind: kindZone, Name: "A", Style: objStyle{Color: "red"}, Parts: [][][]lonLat{{zoneSquare(30, 50, 1)}}}
	inner := object{ID: 2, Kind: kindZone, Parts: [][][]lonLat{{zoneSquare(30, 50, 0.3)}}}
	r, err := subtractZone(a, inner)
	if err != nil || len(r.Parts) != 1 || len(r.Parts[0]) != 2 || r.Name != "A" || r.Style.Color != "red" {
		t.Fatalf("hole: %v %+v", err, r.Parts)
	}
	if n := len(r.Parts[0][0]); n != 4 { // без повтора первой точки
		t.Errorf("outer ring %d points", n)
	}
	bar := object{ID: 3, Kind: kindZone, Parts: [][][]lonLat{{{{29.9, 48}, {30.1, 48}, {30.1, 52}, {29.9, 52}}}}}
	if r, err = subtractZone(a, bar); err != nil || len(r.Parts) != 2 || len(r.Parts[0]) != 1 || len(r.Parts[1]) != 1 {
		t.Errorf("cut: %v %+v", err, r.Parts)
	}
	// Части результата — снова зона: из неё тоже вычитается.
	if r2, err := subtractZone(r, inner); err != nil || len(r2.Parts) != 2 {
		t.Errorf("again: %v %+v", err, r2.Parts)
	}
	big := object{ID: 4, Kind: kindZone, Parts: [][][]lonLat{{zoneSquare(30, 50, 2)}}}
	if _, err := subtractZone(a, big); err != errNothingLeft {
		t.Errorf("covered: %v", err)
	}
}

// subModel — две зоны: A (большая) и B (внутри, правее центра); курсор —
// на A, фокус — objects.
func subModel(t *testing.T) (model, int, int) {
	t.Helper()
	m := drawModel(t)
	w, h := m.mapPx()
	sq := func(cx, cy, r float64) []lonLat {
		return []lonLat{m.pixelLonLat(cx-r, cy-r), m.pixelLonLat(cx+r, cy-r), m.pixelLonLat(cx+r, cy+r), m.pixelLonLat(cx-r, cy+r)}
	}
	m, _ = m.addObject(object{Kind: kindZone, Name: "A", Parts: [][][]lonLat{{sq(w/2, h/2, 150)}}})
	a := m.sel
	m, _ = m.addObject(object{Kind: kindZone, Name: "B", Parts: [][][]lonLat{{sq(w/2+60, h/2, 40)}}})
	b := m.sel
	m = press(t, m, tab)
	m = m.setCursor(treeRow{id: a})
	return m, a, b
}

// F → subtract → клик по B на карте: A — с дырой, B — на месте; U —
// всё назад одним шагом.
func TestSubtractByMapClick(t *testing.T) {
	m, a, b := subModel(t)
	before := m.cv.objs[m.objIndex(a)]
	steps := len(m.hist.undo)
	m = press(t, m, key('f'), key('s'))
	if m.sub == nil || m.sub.a != a || m.menu != menuNone {
		t.Fatalf("not picking: sub %+v menu %v", m.sub, m.menu)
	}
	w, h := m.mapPx()
	x, y := termPx(m, w/2+60, h/2)
	m = leftClick(m, x, y)
	if m.sub != nil || m.err != "" {
		t.Fatalf("still picking: %+v err %q", m.sub, m.err)
	}
	got := m.cv.objs[m.objIndex(a)]
	if len(got.Parts) != 1 || len(got.Parts[0]) != 2 {
		t.Errorf("A: %+v", got.Parts)
	}
	if m.objIndex(b) < 0 || len(m.hist.undo) != steps+1 || m.sel != a {
		t.Errorf("B kept %v, steps %d→%d, sel %d", m.objIndex(b) >= 0, steps, len(m.hist.undo), m.sel)
	}
	m = press(t, m, key('u'))
	if got := m.cv.objs[m.objIndex(a)]; len(got.Parts[0]) != 1 || len(got.Parts[0][0]) != len(before.Parts[0][0]) {
		t.Errorf("undo: %+v", got.Parts)
	}
}

// С клавиатуры: курсор на B и Enter; Esc — отмена без правки; A сама
// себя — нет; клик мимо объектов — ждём дальше.
func TestSubtractKeys(t *testing.T) {
	m, a, b := subModel(t)
	m = press(t, m, key('f'), key('s'), esc)
	if m.sub != nil || len(m.cv.objs[m.objIndex(a)].Parts[0]) != 1 {
		t.Fatal("esc")
	}
	m = press(t, m, key('f'), key('s'), enter) // курсор — на самой A
	if m.sub == nil || m.err == "" {
		t.Fatalf("A − A: sub %+v err %q", m.sub, m.err)
	}
	m = press(t, m, key('x')) // удаление — не сейчас
	if m.objIndex(a) < 0 {
		t.Fatal("x deleted A while picking")
	}
	w, h := m.mapPx()
	x, y := termPx(m, w/2-145+2, h/2-145-40) // мимо зон
	m = leftClick(m, x, y)
	if m.sub == nil {
		t.Fatal("click on nothing ended picking")
	}
	m = m.setCursor(treeRow{id: b})
	m = press(t, m, enter)
	if m.sub != nil || len(m.cv.objs[m.objIndex(a)].Parts[0]) != 2 {
		t.Errorf("enter on B: sub %+v parts %+v", m.sub, m.cv.objs[m.objIndex(a)].Parts)
	}
}

// Клик по объекту на карте выделяет его — только при фокусе на панели;
// Ctrl — добавляет к выделению.
func TestMapClickSelects(t *testing.T) {
	m, a, b := subModel(t)
	w, h := m.mapPx()
	bx, by := termPx(m, w/2+60, h/2)
	ax, ay := termPx(m, w/2-100, h/2) // в A, мимо B
	m = leftClick(m, bx, by)
	if m.sel != b || m.focus != focusObjects {
		t.Fatalf("click B: sel %d", m.sel)
	}
	m = upd(m, tea.MouseClickMsg{X: ax, Y: ay, Button: tea.MouseLeft, Mod: tea.ModCtrl})
	m = upd(m, tea.MouseReleaseMsg{X: ax, Y: ay, Button: tea.MouseLeft, Mod: tea.ModCtrl})
	if ids := m.selObjIDs(); len(ids) != 2 {
		t.Errorf("ctrl+click: %v", ids)
	}
	// Фокус на карте — клик ничего не выделяет.
	m = press(t, m, tab)
	for m.focus != focusMap {
		m = press(t, m, tab)
	}
	m = m.setCursor(treeRow{id: a})
	m = leftClick(m, bx, by)
	if m.sel != a {
		t.Errorf("selected with map focus: %d", m.sel)
	}
}

// Разрезала надвое — две зоны: A — первая часть, вторая — новый объект с
// её стилем, именем и группой сразу за ней; U — снова одна A.
func TestSubtractSplitsObjects(t *testing.T) {
	m := drawModel(t)
	m, _ = m.addObject(object{Kind: kindZone, Name: "A", Group: "g", Style: objStyle{Color: "red", Fill: 25},
		Parts: [][][]lonLat{{zoneSquare(30, 50, 1)}}})
	a := m.sel
	m, _ = m.addObject(object{Kind: kindZone, Name: "B", Parts: [][][]lonLat{{{{29.9, 48}, {30.1, 48}, {30.1, 52}, {29.9, 52}}}}})
	b := m.sel
	m = press(t, m, tab)
	m = m.setCursor(treeRow{id: a})
	n, steps := len(m.cv.objs), len(m.hist.undo)
	m = press(t, m, key('f'), key('s'))
	m, _ = m.subtractWith(b)
	if len(m.cv.objs) != n+1 || len(m.hist.undo) != steps+1 {
		t.Fatalf("objects %d→%d, steps %d→%d", n, len(m.cv.objs), steps, len(m.hist.undo))
	}
	ai := m.objIndex(a)
	A, N := m.cv.objs[ai], m.cv.objs[ai+1]
	if len(A.Parts) != 1 || len(N.Parts) != 1 || N.ID == a || N.ID == b || N.Name != "A" || N.Group != "g" || N.Style != A.Style {
		t.Errorf("A %+v\nnew %+v", A, N)
	}
	m = press(t, m, key('u'))
	if len(m.cv.objs) != n || len(m.cv.objs[m.objIndex(a)].Parts) != 1 || len(m.cv.objs[m.objIndex(a)].Parts[0][0]) != 4 {
		t.Errorf("undo: %d objects, A %+v", len(m.cv.objs), m.cv.objs[m.objIndex(a)].Parts)
	}
}

// Дыра из трёх вершин: удалить ещё одну — дыра исчезает целиком (мышью
// и в режиме вершин); у внешнего кольца три вершины остаются.
func TestHoleVanishes(t *testing.T) {
	hole := []lonLat{{30, 50}, {30.1, 50}, {30.1, 50.1}}
	o := object{ID: 1, Kind: kindZone, Parts: [][][]lonLat{{zoneSquare(30, 50, 1), hole}}}
	r, ok := withoutVtx(o, vref{0, 1, 2})
	if !ok || len(r.Parts[0]) != 1 || len(o.Parts[0]) != 2 {
		t.Fatalf("hole: %v %+v (orig %d rings)", ok, r.Parts, len(o.Parts[0]))
	}
	if at := atAfterRemove(o, r, vref{0, 1, 2}, vref{0, 1, 2}); at != (vref{0, 0, 3}) {
		t.Errorf("selected after: %+v", at)
	}
	tri := object{ID: 1, Kind: kindZone, Parts: [][][]lonLat{{hole}}}
	if _, ok := withoutVtx(tri, vref{0, 0, 1}); ok {
		t.Error("outer ring went below three")
	}
	// Режим вершин: выбрана вершина дыры, X — дыра исчезла, Enter — шаг.
	m := drawModel(t)
	m, _ = m.addObject(object{Kind: kindZone, Parts: [][][]lonLat{{zoneSquare(30, 50, 1), hole}}})
	m = press(t, m, tab)
	m = m.startVertexMode()
	m.ve.at = vref{0, 1, 0}
	m = press(t, m, key('x'), enter)
	if o, _, _ := m.selected(); len(o.Parts[0]) != 1 || m.ve != nil {
		t.Errorf("keyboard: %+v", o.Parts)
	}
}
