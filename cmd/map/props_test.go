package main

import (
	"image"
	"strings"
	"testing"

	"magicos/internal/theme"
)

// F у точки: name, group, points, —, text, color, text position, text
// color, text scale, text size, —, image, image position, image scale,
// image size. Поля — буквой,
// значения — ←→ (буква — только курсор), разделители — мимо; меню
// остаётся открытым; U в меню отменяет.
func TestPropsPoint(t *testing.T) {
	m := drawModel(t)
	m = press(t, m, key('a'), key('p'), tab, key('а')) // f в русской раскладке
	if m.menu != menuProps {
		t.Fatal("F: no menu")
	}
	var names []string
	for _, it := range m.propsMenuItems() {
		if it.sep {
			names = append(names, "—")
		} else {
			names = append(names, it.name)
		}
	}
	want := "name, group, points, —, text, color, text position, text color, text scale, text size, —, image, image position, image scale, image size"
	if got := strings.Join(names, ", "); got != want {
		t.Fatalf("items %s", got)
	}
	m = press(t, m, key('n'))
	m = typeText(t, m, "Дом")
	m = press(t, m, enter, key('t'))
	m = typeText(t, m, "ночлег")
	m = press(t, m, enter, key('c'), right)
	o, _, _ := m.selected()
	if o.Name != "Дом" || o.Label != "ночлег" || o.Style.Color != m.st.Map.Draw[1].Name || m.menu != menuProps {
		t.Fatalf("props %+v menu %v", o, m.menu)
	}
	// Текст: над точкой, цвет — свой (пока не трогали — как у точки), размер
	// — ×4 на экране.
	if it := m.propsMenuItems()[7]; it.note != "as point" {
		t.Errorf("text color default %q", it.note)
	}
	m = press(t, m, key('o'), right, key('k'), right, right, key('s'), right, right, right)
	if o, _, _ = m.selected(); o.Style.TextPos != "top" || o.Style.TextColor != m.st.Map.Draw[1].Name || o.Style.TextSize != -4 {
		t.Errorf("text style %+v", o.Style)
	}
	// Курсор ↓ — мимо разделителя: с text size — на image.
	m = press(t, m, down)
	if it := m.propsMenuItems()[m.menuSel]; it.name != "image" {
		t.Errorf("down past separator: %q", it.name)
	}
	m = press(t, m, key('u'))
	if o, _, _ = m.selected(); o.Style.TextSize != -3 || m.menu != menuProps {
		t.Errorf("undo in menu: %+v", o.Style)
	}
	// Масштаб: screen → map — метры, на экране сейчас того же размера
	// (из вариантов — не дальше соседнего); обратно — около ×3 (шаги
	// метров 1-2-5 грубее).
	m = press(t, m, key('e'), right)
	o, _, _ = m.selected()
	scale := float64(max(m.gfx.ch, 18)) / 18
	px := metersAt(o.Style.TextSize, o.Pts[0][1], m.view.Zoom)
	if want := 3 * labelPx(scale); o.Style.TextSize <= 0 || px < want/2.6 || px > want*2.6 {
		t.Errorf("screen → map: %d m = %v px, want ≈ %v", o.Style.TextSize, px, want)
	}
	if it := m.propsMenuItems()[8]; !strings.Contains(it.note, "map") {
		t.Errorf("text scale %q", it.note)
	}
	m = press(t, m, left)
	if o, _, _ = m.selected(); o.Style.TextSize > -2 || o.Style.TextSize < -4 {
		t.Errorf("map → screen: %d", o.Style.TextSize)
	}
	if m = press(t, m, esc); m.menu != menuNone {
		t.Error("esc")
	}
}

// F у зоны: name, group, points, subtract, —, color, line, fill, hatch;
// значения — ←→.
func TestPropsZone(t *testing.T) {
	m := drawModel(t)
	m, _ = m.addObject(object{Kind: kindZone, Parts: [][][]lonLat{{{{30, 50}, {31, 50}, {31, 51}}}}})
	m = press(t, m, tab, key('f'))
	if n := len(m.propsMenuItems()); n != 9 {
		t.Fatalf("zone props: %d", n)
	}
	m = press(t, m, key('l'), right, right, right, key('f'), right, right, key('t'))
	o, _, _ := m.selected()
	if o.Style.Line != "dotted" || o.Style.Fill != fillSteps[2] || !o.Style.Hatch {
		t.Errorf("zone %+v", o.Style)
	}
	if it := m.propsMenuItems()[7]; it.note != "25%" {
		t.Errorf("fill note %q", it.note)
	}
	// Линия — без заливки и штриховки.
	m, _ = m.addObject(object{Kind: kindLine, Pts: []lonLat{{30, 50}, {31, 50}}})
	m = press(t, m, esc, key('f'))
	if n := len(m.propsMenuItems()); n != 6 {
		t.Errorf("line props: %d", n)
	}
}

// Выделение — только пока фокус на objects: на карте выбранный не
// выделен, X и F ничего не делают.
func TestSelectionOnlyInPanel(t *testing.T) {
	m := drawModel(t)
	m = press(t, m, key('a'), key('p'))
	if m.sel == 0 || m.shownSel() != 0 || m.drawSnap().sel != 0 {
		t.Fatalf("selected on the map: %d", m.shownSel())
	}
	if m = press(t, m, key('x'), key('f')); len(m.cv.objs) != 1 || m.menu != menuNone {
		t.Error("X/F on the map acted")
	}
	m = press(t, m, tab)
	if m.shownSel() != m.sel || m.drawSnap().sel != m.sel {
		t.Error("not shown in the panel")
	}
}

// Прежний объект «текст» из файла — точка с текстом вместо значка.
func TestTextMigration(t *testing.T) {
	b := []byte(`{"type":"FeatureCollection","features":[
		{"type":"Feature","geometry":{"type":"Point","coordinates":[1,2]},"properties":{"id":1,"kind":"text","label":"Привал"}}]}`)
	c, err := parseCanvas("x", b)
	if err != nil || c.objs[0].Kind != kindPoint || c.objs[0].Label != "Привал" || c.objs[0].Style.TextPos != "center" {
		t.Errorf("%+v %v", c, err)
	}
	// Настройки точки — в файл и обратно.
	c.objs[0].Style = objStyle{TextPos: "top", TextColor: "red", TextSize: 50, ImgPos: "bottom", ImgSize: 100}
	out, _ := c.marshal()
	c2, _ := parseCanvas("x", out)
	if c2.objs[0].Style != c.objs[0].Style {
		t.Errorf("round trip %+v", c2.objs[0].Style)
	}
}

// Подписи на карте: у точки — под значком, у текста по центру — на точке
// (и без значка); у линий и зон — нет.
func TestObjectLabels(t *testing.T) {
	st := theme.New(true)
	p := lonLat{10, 10}
	objs := []object{
		{ID: 1, Rev: 1, Kind: kindPoint, Pts: []lonLat{p}, Name: "в списке", Label: "Дом", Style: objStyle{Color: "red"}},
		{ID: 2, Rev: 1, Kind: kindPoint, Pts: []lonLat{p}, Label: "Привал", Style: objStyle{TextPos: "center"}},
		{ID: 3, Rev: 1, Kind: kindLine, Pts: []lonLat{p, {10.0001, 10}}, Name: "линия", Label: "нет"},
	}
	l := newObjLayer()
	l.sync(objs, nil, "s", "")
	x, y := project(p[1], p[0], 9)
	k := tileKey{9, int(x) / TileSize, int(y) / TileSize}
	ls := l.labels(st, k, 18)
	if len(ls) != 2 {
		t.Fatalf("labels %+v", ls)
	}
	for _, lb := range ls {
		switch lb.name {
		case "Дом":
			if lb.mark == 0 || lb.fg != drawColor(st.Map, "red") {
				t.Errorf("point label %+v", lb)
			}
		case "Привал":
			if lb.mark != 0 { // по центру
				t.Errorf("text label %+v", lb)
			}
		default:
			t.Errorf("unexpected %q", lb.name)
		}
	}
	// Текст по центру — без значка: в тайле точек пусто.
	l2 := newObjLayer()
	l2.sync(objs[1:2], nil, "s", "")
	if img := l2.tile(st, k, 18, true); img != nil {
		t.Error("centred text drawn with a marker")
	}
}

// Старый файл: showName у точки — подпись, fill: true — 25 %.
func TestCanvasLegacy(t *testing.T) {
	b := []byte(`{"type":"FeatureCollection","features":[
		{"type":"Feature","geometry":{"type":"Point","coordinates":[1,2]},"properties":{"id":1,"name":"Дом","showName":true}},
		{"type":"Feature","geometry":{"type":"Polygon","coordinates":[[[0,0],[1,0],[1,1],[0,0]]]},"properties":{"id":2,"fill":true}}]}`)
	c, err := parseCanvas("x", b)
	if err != nil || c.objs[0].Label != "Дом" || c.objs[1].Style.Fill != FillDefault {
		t.Errorf("%+v %v", c, err)
	}
}

// Штриховка — только внутри зоны и не в дыре.
func TestHatch(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 100, 100))
	outer := orientPx([][2]float32{{10, 10}, {90, 10}, {90, 90}, {10, 90}, {10, 10}}, true)
	hole := orientPx([][2]float32{{40, 40}, {60, 40}, {60, 60}, {40, 60}, {40, 40}}, false)
	hatch(img, [][][2]float32{outer, hole}, theme.New(true).Map.Draw[0].C, 1, 0, 0)
	count := func(x0, y0, x1, y1 int) int {
		n := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				if img.RGBAAt(x, y).A > 0 {
					n++
				}
			}
		}
		return n
	}
	if count(0, 0, 100, 9) > 0 || count(0, 0, 9, 100) > 0 {
		t.Error("hatch outside the zone")
	}
	if count(42, 42, 58, 58) > 0 {
		t.Error("hatch in the hole")
	}
	if count(12, 12, 38, 38) == 0 {
		t.Error("no hatch inside")
	}
}
