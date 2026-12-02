package main

import (
	"testing"

	"math"
)

// placesMVT — слой places: точки с тегами (name, kind, kind_detail,
// min_zoom) в координатах тайла 0…4096.
func placesMVT(pts []struct {
	x, y               int64
	name, kind, detail string
	minZoom            uint64
}) []byte {
	keys := []string{"name", "kind", "kind_detail", "min_zoom"}
	var layer []byte
	layer = append(layer, pbBytes(1, []byte("places"))...)
	var vals [][]byte
	for i, p := range pts {
		base := uint64(len(vals))
		vals = append(vals, pbBytes(1, []byte(p.name)), pbBytes(1, []byte(p.kind)),
			pbBytes(1, []byte(p.detail)), pbVar(5, p.minZoom))
		f := append(pbPacked(2, 0, base, 1, base+1, 2, base+2, 3, base+3), pbVar(3, 1)...)
		f = append(f, pbPacked(4, cmd(1, 1), zig(p.x), zig(p.y))...)
		layer = append(layer, pbBytes(2, f)...)
		_ = i
	}
	for _, k := range keys {
		layer = append(layer, pbBytes(3, []byte(k))...)
	}
	for _, v := range vals {
		layer = append(layer, pbBytes(4, v)...)
	}
	layer = append(layer, pbVar(5, 4096)...)
	return pbBytes(3, layer)
}

func TestPlaceLabels(t *testing.T) {
	b := placesMVT([]struct {
		x, y               int64
		name, kind, detail string
		minZoom            uint64
	}{
		{2048, 2048, "Київ", "locality", "city", 4},
		{1000, 1000, "Липки", "neighbourhood", "neighbourhood", 13},
		{5000, 100, "За краєм", "locality", "town", 4},
	})
	ls, err := decodeMVT(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := placeLabels(ls, subTile{1, 0, 0}, 12, look{})
	if len(got) != 1 || got[0].name != "Київ" || got[0].level != 0 || got[0].x != 128 {
		t.Fatalf("z12: %+v", got) // район — с 13, за краем тайла — не наш
	}
	if got := placeLabels(ls, subTile{1, 0, 0}, 14, look{}); len(got) != 2 || got[1].level != levelDistrict {
		t.Errorf("z14: %d labels", len(got))
	}
	// Крупнее данных: четверть предка; Київ (в центре) — у правой нижней.
	if got := placeLabels(ls, subTile{2, 1, 1}, 15, look{}); len(got) != 1 || got[0].x != 0 || got[0].y != 0 {
		t.Errorf("overzoom: %+v", got)
	}
}

func TestLayoutLabels(t *testing.T) {
	v := view{Lat: 50.45, Lon: 30.52, Zoom: 12}
	const w, h, ch = 600, 400, 20
	cx, cy := project(v.Lat, v.Lon, v.Zoom)
	k := tileKey{12, int(cx) / TileSize, int(cy) / TileSize}
	// Точки — в пикселях тайла; центр картинки — пиксель (cx, cy) мира.
	at := func(dx, dy float64) (float64, float64) {
		return cx + dx - float64(k.x*TileSize), cy + dy - float64(k.y*TileSize)
	}
	x1, y1 := at(-150, -100) // место есть
	x2, y2 := at(-140, -100) // налезает на первую
	x3, y3 := at(0, 0)       // на прицеле
	x4, y4 := at(150, 100)   // улица, но её группа выключена
	x5, y5 := at(-295, 50)   // за краем картинки
	labs := []placeLabel{
		{name: "Small", x: x2, y: y2, rank: 100, level: levelDistrict},
		{name: "Big", x: x1, y: y1, rank: 500, level: levelCity},
		{name: "Centre", x: x3, y: y3, rank: 900},
		{name: "Street", x: x4, y: y4, rank: 900, level: levelStreet, room: 500},
		{name: "Edge", x: x5, y: y5, rank: 900},
	}
	get := func(q tileKey) []placeLabel {
		if q == k {
			return labs
		}
		return nil
	}
	show := [nNames]bool{true, true, false, true}
	busy := crosshairBoxes(w/2, h/2, ch/18.0)
	ps := layoutLabels(v, w, h, ch, show, busy, get)
	if len(ps) != 1 || ps[0].text != "Big" {
		t.Fatalf("placed %+v", ps)
	}
	if b := ps[0].at; math.Abs(b.cx-150) > 0.01 || math.Abs(b.cy-100) > 0.01 {
		t.Errorf("Big at %v,%v", b.cx, b.cy)
	}
	// Группа улиц включена — улица встаёт; без места вдоль дороги — нет.
	show[namesStreets] = true
	if ps := layoutLabels(v, w, h, ch, show, busy, get); len(ps) != 2 {
		t.Errorf("with streets: %+v", ps)
	}
	labs[3].room = 20
	if ps := layoutLabels(v, w, h, ch, show, busy, get); len(ps) != 1 {
		t.Errorf("street with no room: %+v", ps)
	}
}

// Имя улицы — на самом длинном прямом куске, буквами не вверх ногами.
func TestStraightRun(t *testing.T) {
	// Короткий кусок вправо, поворот на 90°, длинный кусок влево-вверх.
	pts := [][2]float64{{0, 0}, {10, 0}, {10, 10}, {-90, 110}}
	x, y, a, n := straightRun(pts)
	if math.Abs(n-math.Hypot(100, 100)) > 1e-9 || x != -40 || y != 60 {
		t.Errorf("run %v,%v len %v", x, y, n)
	}
	if math.Abs(a-(-math.Pi/4)) > 1e-9 { // направление влево-вниз → читается слева направо
		t.Errorf("angle %v", a)
	}
}

func TestBoxOverlaps(t *testing.T) {
	a := box{0, 0, 10, 2, 0}
	if !a.overlaps(box{15, 0, 6, 2, 0}) || a.overlaps(box{0, 5, 10, 2, 0}) {
		t.Error("level boxes")
	}
	// Наклонный под 45°: описанный прямоугольник задел бы, сама подпись — нет.
	if a.overlaps(box{14, 8, 6, 1, math.Pi / 4}) {
		t.Error("tilted box far enough")
	}
	if !a.overlaps(box{8, 3, 6, 1, math.Pi / 4}) {
		t.Error("tilted box touching")
	}
}

// Меню N: группа выключается и запоминается.
func TestNamesToggle(t *testing.T) {
	var s settings
	for i, on := range s.namesShown() {
		if !on {
			t.Fatalf("group %d off by default", i)
		}
	}
	s.toggleNames(namesDistricts)
	if s.namesShown()[namesDistricts] || len(s.HideNames) != 1 || s.HideNames[0] != "districts" {
		t.Errorf("off: %v", s.HideNames)
	}
	s.toggleNames(namesDistricts)
	if !s.namesShown()[namesDistricts] || len(s.HideNames) != 0 {
		t.Errorf("on again: %v", s.HideNames)
	}
}

// Номера трасс: первый из нескольких, у съездов нет, мелкие дороги —
// крупнее зумом.
func TestRouteRef(t *testing.T) {
	f := func(d, ref string) feature { return feature{tags: map[string]any{"kind_detail": d, "ref": ref}} }
	if ref, _, ok := routeRef(f("trunk", "М-18;E105"), 8); !ok || ref != "М-18" {
		t.Errorf("trunk: %q %v", ref, ok)
	}
	if _, _, ok := routeRef(f("trunk_link", "М-18"), 14); ok {
		t.Error("link has ref")
	}
	if _, _, ok := routeRef(f("secondary", "35К-001"), 11); ok {
		t.Error("secondary at z11")
	}
	if _, _, ok := routeRef(f("residential", "x"), 16); ok {
		t.Error("residential has ref")
	}
}

// Подписи точек: вершина — с высотой и под значком, без имени — только
// крупно; станция — под значком; площадь — по своему виду.
func TestMiscLabel(t *testing.T) {
	f := func(tags ...any) feature {
		m := map[string]any{}
		for i := 0; i+1 < len(tags); i += 2 {
			m[tags[i].(string)] = tags[i+1]
		}
		return feature{tags: m}
	}
	if lb, ok := miscLabel(f("kind", "peak", "name", "Ай-Петри", "ele", int64(1234)), 13); !ok || lb.name != "Ай-Петри 1234" || lb.mark == 0 || lb.level != levelPeak {
		t.Errorf("peak %+v", lb)
	}
	if _, ok := miscLabel(f("kind", "peak", "ele", int64(251)), 13); ok {
		t.Error("nameless peak at z13")
	}
	if lb, ok := miscLabel(f("kind", "peak", "ele", int64(251)), 14); !ok || lb.name != "251" {
		t.Errorf("nameless peak %+v", lb)
	}
	if lb, ok := miscLabel(f("kind", "station", "name", "Симферополь"), 12); !ok || lb.level != levelTransit || lb.mark == 0 {
		t.Errorf("station %+v", lb)
	}
	if lb, ok := miscLabel(f("kind", "name", "of", "water", "name", "Сасык"), 10); !ok || lb.level != levelWater {
		t.Errorf("lake %+v", lb)
	}
	if _, ok := miscLabel(f("kind", "tower"), 16); ok {
		t.Error("tower labelled")
	}
	for l := range nLevels {
		if testColors().Label[l] == nil {
			t.Errorf("level %d: no color", l)
		}
	}
}

// Город на мелком зуме — точкой с подписью под ней, крупнее — без точки.
func TestPlaceDot(t *testing.T) {
	f := feature{typ: geomPoint, tags: map[string]any{"name": "Керчь", "kind": "locality", "kind_detail": "city"}}
	if lb, ok := placeLabelOf(f, PlaceDotZoom); !ok || lb.mark != PlaceDot {
		t.Errorf("small zoom %+v", lb)
	}
	if lb, _ := placeLabelOf(f, PlaceDotZoom+1); lb.mark != 0 {
		t.Errorf("big zoom %+v", lb)
	}
}
