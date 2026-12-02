package main

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// termPx — точка терминала (пиксельная мышь) для пикселя (px, py) карты.
func termPx(m model, px, py float64) (int, int) {
	top := 1
	if m.layout().top {
		top += TopH + 1
	}
	cw, ch := m.cell()
	return int(px) + cw, int(py) + top*ch
}

// zoneModel — холст с зоной-квадратом вокруг прицела, она выделена (фокус —
// objects).
func zoneModel(t *testing.T) model {
	t.Helper()
	m := drawModel(t)
	w, h := m.mapPx()
	sq := []lonLat{m.pixelLonLat(w/2-100, h/2-100), m.pixelLonLat(w/2+100, h/2-100), m.pixelLonLat(w/2+100, h/2+100), m.pixelLonLat(w/2-100, h/2+100)}
	m, _ = m.addObject(object{Kind: kindZone, Parts: [][][]lonLat{{sq}}})
	return press(t, m, tab)
}

// Мышь: перетащить вершину — шаг истории; клик по середине ребра — новая
// вершина; правый клик по вершине — удалить (не меньше трёх у кольца);
// клик по вершине без сдвига — не правка.
func TestVertexMouse(t *testing.T) {
	m := zoneModel(t)
	w, h := m.mapPx()
	steps := len(m.hist.undo)
	// Вершина (−100, −100) от центра — тащим на (−50, −120).
	x0, y0 := termPx(m, w/2-100, h/2-100)
	x1, y1 := termPx(m, w/2-50, h/2-120)
	m = upd(m, tea.MouseClickMsg{X: x0, Y: y0, Button: tea.MouseLeft})
	if m.ve == nil || m.drag != nil {
		t.Fatal("vertex not grabbed")
	}
	v := m.view
	m = upd(m, tea.MouseMotionMsg{X: x1, Y: y1, Button: tea.MouseLeft})
	m = upd(m, tea.MouseReleaseMsg{X: x1, Y: y1, Button: tea.MouseLeft})
	o, _, _ := m.selected()
	got := o.Parts[0][0][0]
	if px, py := m.lonLatPixel(got); abs(int(px-(w/2-50))) > 1 || abs(int(py-(h/2-120))) > 1 || m.view != v {
		t.Errorf("moved to %v,%v; map moved %v", px, py, m.view != v)
	}
	if len(m.hist.undo) != steps+1 || m.ve != nil {
		t.Fatalf("history %d → %d", steps, len(m.hist.undo))
	}
	// Клик без сдвига — не правка.
	m = upd(m, tea.MouseClickMsg{X: x1, Y: y1, Button: tea.MouseLeft})
	m = upd(m, tea.MouseReleaseMsg{X: x1, Y: y1, Button: tea.MouseLeft})
	if len(m.hist.undo) != steps+1 {
		t.Error("click made an edit")
	}
	// Середина правого ребра (100, 0) — новая вершина.
	mx, my := termPx(m, w/2+100, h/2)
	m = upd(m, tea.MouseClickMsg{X: mx, Y: my, Button: tea.MouseLeft})
	m = upd(m, tea.MouseReleaseMsg{X: mx, Y: my, Button: tea.MouseLeft})
	if o, _, _ = m.selected(); len(o.Parts[0][0]) != 5 {
		t.Fatalf("insert: %d vertices", len(o.Parts[0][0]))
	}
	// Правый клик по ней — удалить; до трёх — можно, дальше — нет.
	for range 4 {
		o, _, _ = m.selected()
		px, py := m.lonLatPixel(o.Parts[0][0][1])
		tx, ty := termPx(m, px, py)
		m = upd(m, tea.MouseClickMsg{X: tx, Y: ty, Button: tea.MouseRight})
		m = upd(m, tea.MouseReleaseMsg{X: tx, Y: ty, Button: tea.MouseRight})
	}
	if o, _, _ = m.selected(); len(o.Parts[0][0]) != 3 || m.view.Zoom != v.Zoom {
		t.Errorf("delete: %d vertices, zoom %d", len(o.Parts[0][0]), m.view.Zoom)
	}
	// U — по шагу назад: два удаления и вставка — снова четыре вершины,
	// ещё U — вершина на прежнем месте.
	m = press(t, m, key('u'), key('u'), key('u'))
	if o, _, _ = m.selected(); len(o.Parts[0][0]) != 4 {
		t.Errorf("undo: %d", len(o.Parts[0][0]))
	}
	m = press(t, m, key('u'))
	if o, _, _ = m.selected(); len(o.Parts[0][0]) != 4 || near2(o.Parts[0][0][0], got) {
		t.Errorf("undo: %d", len(o.Parts[0][0]))
	}
}

// На карте без выделения (фокус — карта) мышь вершины не трогает.
func TestVertexMouseNeedsPanel(t *testing.T) {
	m := zoneModel(t)
	m = press(t, m, tab) // фокус — на карту
	w, h := m.mapPx()
	x0, y0 := termPx(m, w/2-100, h/2-100)
	m = upd(m, tea.MouseClickMsg{X: x0, Y: y0, Button: tea.MouseLeft})
	if m.ve != nil || m.drag == nil {
		t.Error("vertex grabbed without selection")
	}
}

// Режим вершин: Tab — следующая, стрелки — сдвиг (Shift — ×10), A — новая,
// X — удалить; Enter — один шаг истории; Esc — всё назад.
func TestVertexMode(t *testing.T) {
	m := zoneModel(t)
	o0, _, _ := m.selected()
	steps := len(m.hist.undo)
	m = press(t, m, key('f'), key('p'))
	if m.ve == nil || !m.ve.mode || m.menu != menuNone {
		t.Fatal("no vertex mode")
	}
	m = press(t, m, tab, tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift}, tea.KeyPressMsg{Code: tea.KeyDown})
	px, py := m.lonLatPixel(m.ve.cur.Parts[0][0][1])
	w, h := m.mapPx()
	if abs(int(px-(w/2+110))) > 1 || abs(int(py-(h/2-99))) > 1 {
		t.Errorf("moved to %v,%v", px, py)
	}
	m = press(t, m, key('a'), key('a'), key('x'))
	if n := len(m.ve.cur.Parts[0][0]); n != 5 {
		t.Errorf("add add delete: %d", n)
	}
	m = press(t, m, enter)
	if o, _, _ := m.selected(); m.ve != nil || len(m.hist.undo) != steps+1 || len(o.Parts[0][0]) != 5 {
		t.Errorf("enter: history %d", len(m.hist.undo)-steps)
	}
	// Esc — всё назад, без шага.
	m = press(t, m, key('f'), key('p'), tab, tea.KeyPressMsg{Code: tea.KeyLeft}, key('x'), esc)
	if o, _, _ := m.selected(); m.ve != nil || len(m.hist.undo) != steps+1 || len(o.Parts[0][0]) != 5 {
		t.Errorf("esc changed things")
	}
	m = press(t, m, key('u'))
	if o, _, _ := m.selected(); !sameLL(o.Parts[0][0], o0.Parts[0][0]) {
		t.Error("undo")
	}
}

func sameLL(a, b []lonLat) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !near2(a[i], b[i]) {
			return false
		}
	}
	return true
}

// Точку тащат целиком; удалить её вершину нельзя.
func TestVertexPoint(t *testing.T) {
	m := drawModel(t)
	m = press(t, m, key('a'), key('p'), tab)
	w, h := m.mapPx()
	x0, y0 := termPx(m, w/2, h/2)
	x1, y1 := termPx(m, w/2+40, h/2)
	m = upd(m, tea.MouseClickMsg{X: x0, Y: y0, Button: tea.MouseLeft})
	m = upd(m, tea.MouseMotionMsg{X: x1, Y: y1, Button: tea.MouseLeft})
	m = upd(m, tea.MouseReleaseMsg{X: x1, Y: y1, Button: tea.MouseLeft})
	o, _, _ := m.selected()
	if px, _ := m.lonLatPixel(o.Pts[0]); abs(int(px-(w/2+40))) > 1 {
		t.Errorf("point at %v", px)
	}
	if _, ok := withoutVtx(o, vref{-1, 0, 0}); ok {
		t.Error("point vertex deleted")
	}
}
