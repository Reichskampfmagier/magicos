package main

import (
	"bytes"
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"magicos/internal/theme"
)

// Маленький файл OSM для тестов: узлы (обычные, не плотные), линии и
// отношения с тегами, одним блоком.
type tNode struct {
	id       int64
	lat, lon float64
	tags     []string
}
type tWay struct {
	id   int64
	refs []int64
	tags []string
}
type tRel struct {
	id      int64
	members []osmMember
	tags    []string
}

func buildPBF(nodes []tNode, ways []tWay, rels []tRel) []byte {
	strs := []string{""}
	idx := map[string]uint64{"": 0}
	s := func(v string) uint64 {
		if i, ok := idx[v]; ok {
			return i
		}
		idx[v] = uint64(len(strs))
		strs = append(strs, v)
		return idx[v]
	}
	kv := func(tags []string) (ks, vs []uint64) {
		for i := 0; i+1 < len(tags); i += 2 {
			ks, vs = append(ks, s(tags[i])), append(vs, s(tags[i+1]))
		}
		return
	}
	var group []byte
	for _, n := range nodes {
		ks, vs := kv(n.tags)
		b := pbVar(1, zig(n.id))
		b = append(b, pbPacked(2, ks...)...)
		b = append(b, pbPacked(3, vs...)...)
		b = append(b, pbVar(8, zig(int64(math.Round(n.lat*1e7))))...)
		b = append(b, pbVar(9, zig(int64(math.Round(n.lon*1e7))))...)
		group = append(group, pbBytes(1, b)...)
	}
	for _, w := range ways {
		ks, vs := kv(w.tags)
		b := append(pbVar(1, uint64(w.id)), pbPacked(2, ks...)...)
		b = append(b, pbPacked(3, vs...)...)
		var refs []uint64
		var last int64
		for _, r := range w.refs {
			refs = append(refs, zig(r-last))
			last = r
		}
		group = append(group, pbBytes(3, append(b, pbPacked(8, refs...)...))...)
	}
	for _, r := range rels {
		ks, vs := kv(r.tags)
		b := append(pbVar(1, uint64(r.id)), pbPacked(2, ks...)...)
		b = append(b, pbPacked(3, vs...)...)
		var roles, ids, types []uint64
		var last int64
		for _, m := range r.members {
			roles, ids, types = append(roles, s(m.role)), append(ids, zig(m.id-last)), append(types, uint64(m.typ))
			last = m.id
		}
		b = append(b, pbPacked(8, roles...)...)
		b = append(b, pbPacked(9, ids...)...)
		group = append(group, pbBytes(4, append(b, pbPacked(10, types...)...))...)
	}
	var st []byte
	for _, v := range strs {
		st = append(st, pbBytes(1, []byte(v))...)
	}
	block := append(pbBytes(1, st), pbBytes(2, group)...)
	head := append(pbBytes(4, []byte("OsmSchema-V0.6")), pbBytes(4, []byte("DenseNodes"))...)
	return append(pbfBlob("OSMHeader", head, true), pbfBlob("OSMData", block, true)...)
}

// square — четыре узла квадрата со стороной d градусов от (lat, lon),
// номера от id, и замкнутый обход по ним.
func square(id int64, lat, lon, d float64) ([]tNode, []int64) {
	ns := []tNode{{id, lat, lon, nil}, {id + 1, lat, lon + d, nil}, {id + 2, lat - d, lon + d, nil}, {id + 3, lat - d, lon, nil}}
	return ns, []int64{id, id + 1, id + 2, id + 3, id}
}

// testOSM — кусок города: здание с номером, район контуром (отношение из
// двух линий), река-водохранилище, обрезанная краем выгрузки (части нет),
// улица, место-точка.
func testOSM() []byte {
	var nodes []tNode
	b, bRefs := square(1, 48.4651, 35.0401, 0.0004)
	nodes = append(nodes, b...)
	// Район: квадрат 0.01°, две половины контура.
	d, _ := square(10, 48.47, 35.03, 0.01)
	nodes = append(nodes, d...)
	// Вода: три стороны квадрата — четвёртая за краем выгрузки. Через
	// границу столбцов зума 12 (35.0684°): при делении — в двух полосах.
	w, _ := square(20, 48.44, 35.062, 0.01)
	nodes = append(nodes, w...)
	nodes = append(nodes,
		tNode{30, 48.466, 35.035, nil}, tNode{31, 48.466, 35.045, nil},
		tNode{40, 48.462, 35.038, []string{"place", "city", "name", "Дніпро", "population", "1000000"}},
	)
	ways := []tWay{
		{100, bRefs, []string{"building", "yes", "addr:housenumber", "5-А"}},
		{101, []int64{10, 11, 12}, nil},
		{102, []int64{12, 13, 10}, nil},
		{103, []int64{20, 21, 22}, nil},
		{104, []int64{22, 23}, nil},
		{105, []int64{30, 31}, []string{"highway", "residential", "name", "вулиця Тестова"}},
	}
	rels := []tRel{
		{200, []osmMember{{memberWay, 101, "outer"}, {memberWay, 102, "outer"}},
			[]string{"type", "boundary", "boundary", "administrative", "admin_level", "9", "place", "borough", "name", "Соборний район"}},
		{201, []osmMember{{memberWay, 103, "outer"}, {memberWay, 104, "outer"}, {memberWay, 999, "outer"}},
			[]string{"type", "multipolygon", "natural", "water", "water", "reservoir"}},
	}
	return buildPBF(nodes, ways, rels)
}

func convertTest(t *testing.T, b []byte) []vfeat {
	t.Helper()
	r := bytes.NewReader(b)
	s, err := scanPBF(context.Background(), r, int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	fs, err := convertStrip(context.Background(), r, s, strip{0, 1})
	if err != nil {
		t.Fatal(err)
	}
	return fs
}

func TestConvertOSM(t *testing.T) {
	fs := convertTest(t, testOSM())
	got := map[string]vfeat{}
	for _, f := range fs {
		k := f.layer + "/" + f.tags["kind"].(string)
		if _, ok := got[k]; ok {
			t.Errorf("twice: %s", k)
		}
		got[k] = f
	}
	if f := got["buildings/building"]; f.typ != geomPolygon || f.minZoom != 14 || len(f.parts) != 1 || ringArea(f.parts[0]) <= 0 {
		t.Errorf("building %+v", f)
	}
	if f := got["buildings/address"]; f.tags["addr_housenumber"] != "5-А" || !inRing(f.parts[0][0], got["buildings/building"].parts[0]) {
		t.Errorf("address %+v", f)
	}
	if f := got["roads/minor_road"]; f.tags["name"] != "вулиця Тестова" || f.minZoom != 12 || len(f.parts[0]) != 2 {
		t.Errorf("street %+v", f)
	}
	if f := got["places/locality"]; f.tags["kind_detail"] != "city" || f.minZoom != 4 {
		t.Errorf("city %+v", f)
	}
	// Район контуром — точка подписи внутри контура.
	d := got["places/macrohood"]
	if d.tags["name"] != "Соборний район" || d.typ != geomPoint {
		t.Fatalf("district %+v", d)
	}
	lat, lon := unproject(d.parts[0][0].X*TileSize, d.parts[0][0].Y*TileSize, 0)
	if lat > 48.47 || lat < 48.46 || lon < 35.03 || lon > 35.04 {
		t.Errorf("district label at %v, %v", lat, lon)
	}
	// Вода без части контура — всё равно площадь: оборванное замкнуто.
	if f := got["water/water"]; f.typ != geomPolygon || len(f.parts) != 1 || len(f.parts[0]) != 5 {
		t.Errorf("water %+v", f)
	}
}

func TestJoinRings(t *testing.T) {
	p := func(x, y float64) wpt { return wpt{x, y} }
	// Квадрат из двух кусков, второй — задом наперёд.
	ws := []*member{
		{1, 3, []wpt{p(0, 0), p(1, 0), p(1, 1)}},
		{1, 3, []wpt{p(0, 0), p(0, 1), p(1, 1)}},
	}
	rings := joinRings(ws)
	if len(rings) != 1 || len(rings[0]) != 5 || math.Abs(ringArea(rings[0])) != 1 {
		t.Errorf("rings %v", rings)
	}
	// Два берега реки, оборванные с обеих сторон: замыкаются друг с другом.
	open := [][]wpt{{p(0, 0), p(10, 0)}, {p(0, 1), p(10, 1)}}
	rings = closeOpen(open)
	if len(rings) != 1 || math.Abs(ringArea(rings[0])) != 10 {
		t.Errorf("banks %v", rings)
	}
}

// Точка подписи у буквы «Г» — внутри, а не в середине охвата.
func TestLabelPoint(t *testing.T) {
	l := []wpt{{0, 0}, {10, 0}, {10, 2}, {2, 2}, {2, 10}, {0, 10}, {0, 0}}
	if p := labelPoint([][]wpt{l}); !inRing(p, l) {
		t.Errorf("label point %v outside", p)
	}
	// Дыра в середине: точка — не в дыре.
	outer := orient([]wpt{{0, 0}, {10, 0}, {10, 10}, {0, 10}, {0, 0}}, true)
	hole := orient([]wpt{{3, 3}, {7, 3}, {7, 7}, {3, 7}, {3, 3}}, false)
	if p := labelPoint([][]wpt{outer, hole}); inRing(p, hole) {
		t.Errorf("label point %v in the hole", p)
	}
}

func TestSimplifyClip(t *testing.T) {
	line := []wpt{{0, 0}, {1, 0.001}, {2, 0}, {3, 1}}
	if s := simplify(line, 0.01); len(s) != 3 {
		t.Errorf("simplify %v", s)
	}
	// Отрезок через квадрат 0…10 — кусок внутри; две части — два куска.
	ls := clipLine([][2]float64{{-5, 5}, {15, 5}, {15, 20}, {5, 20}, {5, 8}}, 0, 10)
	if len(ls) != 2 || ls[0][0] != [2]float64{0, 5} || ls[0][1] != [2]float64{10, 5} || ls[1][1] != [2]float64{5, 8} {
		t.Errorf("clip line %v", ls)
	}
	// Кольцо больше квадрата — квадрат, обход тот же.
	r := clipRing([][2]float64{{-5, -5}, {15, -5}, {15, 15}, {-5, 15}, {-5, -5}}, 0, 10)
	if len(r) != 4 {
		t.Errorf("clip ring %v", r)
	}
}

// Записанный тайл читается нашим же MVT: слои, теги, геометрия.
func TestEncodeMVT(t *testing.T) {
	f1 := vfeat{layer: "roads", typ: geomLine, tags: map[string]any{"kind": "highway", "is_tunnel": true, "min_zoom": int64(-3)}}
	f2 := vfeat{layer: "water", typ: geomPolygon, tags: map[string]any{"kind": "water", "h": 2.5}}
	b := encodeMVT([]tileFeat{
		{&f1, [][][2]int32{{{10, 10}, {100, 50}}}},
		{&f2, [][][2]int32{{{0, 0}, {50, 0}, {50, 50}, {0, 0}}}},
	})
	ls, err := decodeMVT(b, nil)
	if err != nil || len(ls) != 2 {
		t.Fatalf("decode: %v, %d layers", err, len(ls))
	}
	r, w := ls[0].features[0], ls[1].features[0]
	if r.tags["is_tunnel"] != true || r.tags["min_zoom"] != int64(-3) || r.parts[0][1] != (pt{100, 50}) {
		t.Errorf("road %+v", r)
	}
	if w.tags["h"] != 2.5 || len(w.parts[0]) != 4 || w.parts[0][3] != (pt{0, 0}) {
		t.Errorf("water %+v", w)
	}
}

func TestParsePoly(t *testing.T) {
	src := "test\n1\n\t35.0\t48.0\n\t35.1\t48.0\n\t35.1\t48.1\n\t35.0\t48.1\nEND\n!2\n 35.04 48.04\n 35.06 48.04\n 35.06 48.06\nEND\nEND\n"
	p, err := parsePoly(strings.NewReader(src))
	if err != nil || len(p.rings) != 1 || len(p.holes) != 1 || len(p.rings[0]) != 5 {
		t.Fatalf("%v %+v", err, p)
	}
	if !p.inside(35.02, 48.02) || p.inside(35.055, 48.045) || p.inside(35.2, 48.05) {
		t.Error("inside")
	}
	if b := p.box(); b != [4]float64{35.0, 48.0, 35.1, 48.1} {
		t.Errorf("box %v", b)
	}
	if _, err := parsePoly(strings.NewReader("test\n1\n 35 48\n")); err == nil {
		t.Error("cut file accepted")
	}
}

// Вся цепочка: файл OSM → тайлы → наш рендер: здание и подписи на месте,
// пустой тайл внутри области — есть (рисуется своим, а не растровым),
// снаружи — нет. Одной полосой и многими (по два узла: контуры
// района и воды — через несколько полос).
func TestBuildRegion(t *testing.T) {
	t.Run("one strip", testBuildRegion)
	defer func(n int) { StripNodes = n }(StripNodes)
	StripNodes = 2
	t.Run("strips", testBuildRegion)
}

// Полосы: столбцы группируются до StripNodes узлов, крайние — до краёв мира.
func TestSplitStrips(t *testing.T) {
	defer func(n int) { StripNodes = n }(StripNodes)
	StripNodes = 10
	s := &pbfScan{hist: map[int]int{2446 << 0: 6, 2447: 6, 2448: 3}, nodes: 15}
	st, z := s.splitStrips()
	if z != 12 || len(st) != 2 || st[0].x0 != 0 || st[1].x1 != 1 || st[0].x1 != 2447.0/4096 {
		t.Errorf("z%d %v", z, st)
	}
	s.nodes = 5
	if st, z := s.splitStrips(); z != 0 || len(st) != 1 {
		t.Errorf("small file: z%d %v", z, st)
	}
}

func testBuildRegion(t *testing.T) {
	dir := t.TempDir()
	pbf := filepath.Join(dir, "test.osm.pbf")
	if err := os.WriteFile(pbf, testOSM(), 0o644); err != nil {
		t.Fatal(err)
	}
	poly, _ := parsePoly(strings.NewReader("t\n1\n 35.0 48.40\n 35.1 48.40\n 35.1 48.5\n 35.0 48.5\nEND\nEND\n"))
	out := filepath.Join(dir, "test.pmtiles")
	last := 0.0
	if err := buildRegion(context.Background(), pbf, poly, out, func(f float64) { last = f }); err != nil {
		t.Fatal(err)
	}
	if last != 1 {
		t.Errorf("progress ended at %v", last)
	}
	v, err := openRegion(out)
	if err != nil || v == nil {
		t.Fatalf("open: %v", err)
	}
	defer v.f.Close()
	// Версия тайлов и контур — в метаданных: область не старая, а
	// перевести её заново можно без каталога.
	if v.ver != TilesVersion || v.poly == nil || len(v.poly.rings) != 1 || len(v.poly.rings[0]) != len(poly.rings[0]) {
		t.Errorf("meta: version %d, poly %+v", v.ver, v.poly)
	}
	set := &vecSet{dir: dir, sources: []*vecSource{v}}
	if set.stale(nil) != nil {
		t.Error("fresh region is stale")
	}
	v.ver = TilesVersion - 1
	if set.stale(nil) != v || set.stale(map[string]bool{"test": true}) != nil {
		t.Error("old region is not stale or not skipped")
	}
	v.ver = TilesVersion
	c := theme.New(true).Map
	at := func(lat, lon float64, z int) (tileKey, int, int) {
		x, y := project(lat, lon, z)
		return tileKey{z, int(x) / TileSize, int(y) / TileSize}, int(x) % TileSize, int(y) % TileSize
	}
	// z17 — увеличенный z15: середина здания — цвет здания, номер дома есть.
	k, px, py := at(48.4649, 35.0403, 17)
	img, labels, err := v.render(k, c, look{})
	if err != nil || img == nil {
		t.Fatalf("render: %v", err)
	}
	if !sameColor(img.At(px, py), c.Buildings[""]) {
		t.Errorf("no building at %d,%d: %v", px, py, img.At(px, py))
	}
	names := map[string]bool{}
	for _, l := range labels {
		names[l.name] = true
	}
	if !names["5-А"] {
		t.Errorf("labels %+v", labels)
	}
	// z13: район подписан.
	k, _, _ = at(48.465, 35.035, 13)
	_, labels, _ = v.render(k, c, look{})
	found := false
	for _, l := range labels {
		found = found || l.name == "Соборний район"
	}
	if !found {
		t.Errorf("no district at z13: %+v", labels)
	}
	// Вода — по обе стороны границы полос, в том числе на мелком зуме.
	for _, z := range []int{9, 15} {
		for _, lon := range []float64{35.064, 35.070} {
			k, px, py := at(48.435, lon, z)
			img, _, _ := v.render(k, c, look{})
			if img == nil || !sameColor(img.At(px, py), c.Water) {
				t.Errorf("z%d: no water at %v", z, lon)
			}
		}
	}
	// Пустое место внутри области — тайл есть; снаружи — нет.
	k, _, _ = at(48.49, 35.09, 15)
	if img, _, _ := v.render(k, c, look{}); img == nil {
		t.Error("empty tile inside the area is missing")
	}
	k, _, _ = at(48.6, 35.3, 15)
	if img, _, _ := v.render(k, c, look{}); img != nil {
		t.Error("tile outside the area")
	}
}

// Площади земли: болото важнее леса, неизвестное — не площадь.
func TestLandKind(t *testing.T) {
	for _, c := range []struct {
		tags osmTags
		kind string
	}{
		{osmTags{"natural", "wood"}, "forest"},
		{osmTags{"landuse", "forest", "natural", "wetland"}, "wetland"},
		{osmTags{"landuse", "vineyard"}, "orchard"},
		{osmTags{"amenity", "grave_yard"}, "cemetery"},
		{osmTags{"leisure", "pitch"}, "pitch"},
		{osmTags{"landuse", "residential"}, "residential"},
		{osmTags{"landuse", "basin"}, ""},
	} {
		if k, _ := landKind(c.tags); k != c.kind {
			t.Errorf("%v: %q, want %q", c.tags, k, c.kind)
		}
		if k, _ := landKind(c.tags); k != "" && theme.New(true).Map.Areas[k].Fill == nil {
			t.Errorf("%s: no color", k)
		}
	}
}

// Граница области из двух линий: по суше — в слое boundaries, по морю
// (maritime=yes) — нет.
func TestBorderSkipsSea(t *testing.T) {
	nodes, _ := square(10, 45.0, 34.0, 0.1)
	ways := []tWay{
		{101, []int64{10, 11, 12}, nil},
		{102, []int64{12, 13, 10}, []string{"maritime", "yes"}},
	}
	rels := []tRel{
		{200, []osmMember{{memberWay, 101, "outer"}, {memberWay, 102, "outer"}},
			[]string{"type", "boundary", "boundary", "administrative", "admin_level", "4", "name", "Область"}},
	}
	var lines []vfeat
	for _, f := range convertTest(t, buildPBF(nodes, ways, rels)) {
		if f.layer == "boundaries" {
			lines = append(lines, f)
		}
	}
	if len(lines) != 1 || len(lines[0].parts[0]) != 3 || lines[0].tags["admin_level"] != "4" {
		t.Errorf("borders %+v", lines)
	}
}

// Маленький дом далеко от начала координат: точка номера — внутри него
// (центр площади считается от угла дома, а не от начала мира).
func TestLabelPointSmallHouse(t *testing.T) {
	ns := []wpt{
		toWorld(446085000, 334985000), toWorld(446085000, 334986200),
		toWorld(446084100, 334986200), toWorld(446084100, 334985600),
		toWorld(446084500, 334985600), toWorld(446084500, 334985000),
	}
	ring := append(ns, ns[0])
	// Обход по часовой на экране (восток, потом юг) — площадь больше нуля:
	// полный прямоугольник 120×90 минус вырез 60×40 (в 1e-7 градуса).
	full := (ns[1].X - ns[0].X) * (ns[2].Y - ns[1].Y)
	if a := ringArea(ring); math.Abs(a/full-(1-60.0*40/(120*90))) > 0.01 {
		t.Errorf("area %v, want %v of %v", a, 1-60.0*40/(120*90), full)
	}
	p := labelPoint([][]wpt{ring})
	if !inRing(p, ring) {
		t.Errorf("label %v outside house %v", p, ring)
	}
}
