package main

import (
	"image"
	"math"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// drawModel — окно с пиксельной мышью, свои папки данных.
func drawModel(t *testing.T) model {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	return navModel(kyiv)
}

// leftClick — клик левой кнопкой в точке терминала (пиксели).
func leftClick(m model, x, y int) model {
	m = upd(m, tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	return upd(m, tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
}

func near2(a, b lonLat) bool { return math.Abs(a[0]-b[0]) < 1e-6 && math.Abs(a[1]-b[1]) < 1e-6 }

// Пиксель ↔ точка: туда и обратно; прицел — середина карты.
func TestPixelLonLat(t *testing.T) {
	m := navModel(kyiv)
	w, h := m.mapPx()
	if p := m.pixelLonLat(w/2, h/2); !near2(p, m.crossLonLat()) {
		t.Errorf("centre %v", p)
	}
	p := m.pixelLonLat(37, 211)
	if x, y := m.lonLatPixel(p); math.Abs(x-37) > 1e-6 || math.Abs(y-211) > 1e-6 {
		t.Errorf("back: %v %v", x, y)
	}
}

// A, P — точка в прицел; холста не было — заведён «canvas», записан,
// точка выбрана.
func TestAddPoint(t *testing.T) {
	m := drawModel(t)
	m = press(t, m, key('ф'), key('p')) // a в русской раскладке
	if m.cv == nil || m.cv.name != "canvas" || len(m.cv.objs) != 1 || m.menu != menuNone {
		t.Fatalf("canvas %+v", m.cv)
	}
	o := m.cv.objs[0]
	if o.Kind != kindPoint || !near2(o.Pts[0], m.crossLonLat()) || m.sel != o.ID {
		t.Errorf("point %+v sel %d", o, m.sel)
	}
	if !m.cvDirty || !m.savePending {
		t.Fatalf("save not scheduled: dirty %v pending %v", m.cvDirty, m.savePending)
	}
	mm, cmd := m.Update(saveTickMsg{}) // через SaveDelay — запись
	m = run(t, mm.(model), cmd, func(msg tea.Msg) bool { _, ok := msg.(canvasSavedMsg); return ok })
	if m.cvDirty || m.savePending || m.err != "" {
		t.Fatalf("after save: dirty %v pending %v err %q", m.cvDirty, m.savePending, m.err)
	}
	if c, err := loadCanvas("canvas"); err != nil || len(c.objs) != 1 || c.objs[0].Kind != kindPoint {
		t.Errorf("not saved: %v", err)
	}
}

// Линия: Enter — вершина в прицел, сдвиг, Enter, Backspace убирает,
// Enter снова, Enter на последней — конец. Esc — бросить.
func TestDrawLine(t *testing.T) {
	m := drawModel(t)
	right := tea.KeyPressMsg{Code: tea.KeyRight}
	m = press(t, m, key('a'), key('l'), enter)
	a := m.crossLonLat()
	m = press(t, m, right, enter)
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if len(m.drw.pts) != 1 {
		t.Fatalf("backspace: %d", len(m.drw.pts))
	}
	m = press(t, m, enter)
	b := m.crossLonLat()
	m = press(t, m, enter) // прицел на последней — конец
	if m.drw != nil || m.cv == nil || len(m.cv.objs) != 1 {
		t.Fatalf("not finished: %+v", m.drw)
	}
	if o := m.cv.objs[0]; o.Kind != kindLine || len(o.Pts) != 2 || !near2(o.Pts[0], a) || !near2(o.Pts[1], b) {
		t.Errorf("line %+v", o)
	}
	// Одна вершина — Enter на ней не кончает (линии нужно две); Esc — бросить.
	m = press(t, m, key('a'), key('l'), enter, enter)
	if m.drw == nil || len(m.drw.pts) != 1 {
		t.Errorf("one vertex: %+v", m.drw)
	}
	m = press(t, m, esc)
	if m.drw != nil || len(m.cv.objs) != 1 {
		t.Errorf("esc: %+v", m.drw)
	}
}

// Зона кликами: три вершины, клик по первой — замкнуть. Перетаскивание —
// сдвиг карты, а не вершина. Линия двойным кликом.
func TestDrawZoneClicks(t *testing.T) {
	m := drawModel(t)
	m = press(t, m, key('a'), key('z'))
	m = leftClick(m, 100, 100)
	m.drw.lastClick = time.Time{} // не двойной
	m = leftClick(m, 300, 120)
	m.drw.lastClick = time.Time{}
	// Перетаскивание — сдвиг карты, вершин не прибавилось.
	v := m.view
	m = upd(m, tea.MouseClickMsg{X: 200, Y: 300, Button: tea.MouseLeft})
	m = upd(m, tea.MouseReleaseMsg{X: 260, Y: 300, Button: tea.MouseLeft})
	if len(m.drw.pts) != 2 || m.view == v {
		t.Fatalf("drag: %d vertices, moved %v", len(m.drw.pts), m.view != v)
	}
	m = leftClick(m, 200, 300)
	m.drw.lastClick = time.Time{}
	first := m.drw.pts[0]
	fx, fy := m.lonLatPixel(first)
	// Клик рядом с первой вершиной (в координатах терминала — плюс рамка).
	l := m.layout()
	top := 1
	if l.top {
		top += TopH + 1
	}
	cw, ch := m.cell()
	m = leftClick(m, int(fx)+cw+2, int(fy)+top*ch+1)
	if m.drw != nil || len(m.cv.objs) != 1 {
		t.Fatalf("zone not closed: %+v", m.drw)
	}
	if z := m.cv.objs[0]; z.Kind != kindZone || len(z.Parts[0][0]) != 3 {
		t.Errorf("zone %+v", z)
	}
	// Линия: клик, клик, двойной клик — конец.
	m = press(t, m, key('a'), key('l'))
	m = leftClick(m, 100, 100)
	m.drw.lastClick = time.Time{}
	m = leftClick(m, 200, 200)
	m = leftClick(m, 200, 200)
	if m.drw != nil || len(m.cv.objs) != 2 || len(m.cv.objs[1].Pts) != 2 {
		t.Errorf("double click: %+v", m.drw)
	}
}

// Панель objects: Tab — фокус, ↑↓ — выбор, Enter — к объекту.
func TestObjectsPanel(t *testing.T) {
	m := drawModel(t)
	m = press(t, m, key('a'), key('p'))
	first := m.crossLonLat()
	for range 5 {
		m = press(t, m, tea.KeyPressMsg{Code: tea.KeyRight})
	}
	m = press(t, m, key('a'), key('p'))
	if m.sel != 2 {
		t.Fatalf("sel %d", m.sel)
	}
	m = press(t, m, tab, tea.KeyPressMsg{Code: tea.KeyUp}, enter)
	if m.sel != 1 || !near2(m.crossLonLat(), first) || len(m.back) != 1 {
		t.Errorf("jump: sel %d cross %v", m.sel, m.crossLonLat())
	}
}

// На кадре: точка — её цвет на месте точки, рисуемая линия — вершины.
func TestDrawObjectsPixels(t *testing.T) {
	st := theme.New(true)
	img := image.NewNRGBA(image.Rect(0, 0, 200, 100))
	v := view{Lat: 0, Lon: 0, Zoom: 10}
	p := lonLat{0.01, 0}
	x, y := framePixel(v, 200, 100, p)
	drawObjects(img, st, v, 1, drawSnap{objs: []object{{ID: 1, Kind: kindPoint, Pts: []lonLat{p}}}})
	want := drawColor(st.Map, "")
	r, g, b, _ := want.RGBA()
	if c := img.NRGBAAt(int(x), int(y)); c.R != uint8(r>>8) || c.G != uint8(g>>8) || c.B != uint8(b>>8) {
		t.Errorf("point colour %v at %v,%v", c, x, y)
	}
	if c := img.NRGBAAt(5, 5); c.A != 0 {
		t.Errorf("background touched: %v", c)
	}
}

// Наложение слоя: непрозрачное — как есть; полупрозрачное на карте — смесь;
// на пустом месте кадра — цвет слоя с его прозрачностью; только на месте
// слоя.
func TestOver(t *testing.T) {
	dst := image.NewNRGBA(image.Rect(0, 0, 4, 1))
	copy(dst.Pix, []uint8{100, 100, 100, 255, 100, 100, 100, 255, 0, 0, 0, 0, 7, 7, 7, 255})
	src := image.NewRGBA(image.Rect(0, 0, 3, 1))
	copy(src.Pix, []uint8{200, 0, 0, 255, 100, 0, 0, 128, 100, 0, 0, 128}) // умноженная альфа
	over(dst, src)
	want := []uint8{200, 0, 0, 255, 150, 50, 50, 255, 199, 0, 0, 128, 7, 7, 7, 255}
	for i := range want {
		if d := int(dst.Pix[i]) - int(want[i]); d < -1 || d > 1 {
			t.Fatalf("pix %v, want %v", dst.Pix, want)
		}
	}
}
