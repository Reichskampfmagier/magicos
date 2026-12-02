package main

import (
	"image"
	"math"
	"math/rand/v2"
	"sort"
	"testing"

	"magicos/internal/theme"
)

// randomObjects — n объектов вокруг (lon, lat): точки, линии и зоны
// разного размера, от метров до сотен километров.
func randomObjects(n int, lon, lat float64, seed uint64) []object {
	r := rand.New(rand.NewPCG(seed, 1))
	out := make([]object, n)
	for i := range out {
		c := lonLat{lon + r.NormFloat64()*0.5, lat + r.NormFloat64()*0.3}
		size := math.Pow(10, -4+r.Float64()*4) // 0.0001…1°
		o := object{ID: i + 1, Rev: 1}
		switch i % 3 {
		case 0:
			o.Kind, o.Pts = kindPoint, []lonLat{c}
		case 1:
			o.Kind = kindLine
			for j := range 2 + r.IntN(30) {
				o.Pts = append(o.Pts, lonLat{c[0] + size*float64(j)/10, c[1] + size*r.NormFloat64()/10})
			}
			if i%2 == 0 {
				o.Style.Line = "dashed"
			}
		default:
			o.Kind = kindZone
			if i%2 == 0 {
				o.Style.Fill = 25
			}
			o.Parts = [][][]lonLat{{{c, {c[0] + size, c[1]}, {c[0] + size, c[1] + size}, {c[0], c[1] + size}}}}
		}
		out[i] = o
	}
	return out
}

// Индекс: объекты тайла — те же, что перебором всех рамок, на любом зуме.
func TestObjLayerQuery(t *testing.T) {
	objs := randomObjects(3000, 33.5, 44.6, 1)
	l := newObjLayer()
	l.sync(objs, nil, "s", "")
	r := rand.New(rand.NewPCG(2, 2))
	for range 300 {
		z := 2 + r.IntN(18)
		x, y := project(44.6+r.NormFloat64()*0.3, 33.5+r.NormFloat64()*0.5, z)
		k := tileKey{z, int(x) / TileSize, int(y) / TileSize}
		var got []int
		l.mu.Lock()
		for _, g := range l.query(k, 1) {
			got = append(got, g.id)
		}
		n := math.Exp2(float64(z))
		m := objMargin / TileSize / n
		tb := [4]float64{float64(k.x)/n - m, float64(k.y)/n - m, float64(k.x+1)/n + m, float64(k.y+1)/n + m}
		var want []int
		for _, g := range l.geoms {
			b := g.box
			if b[0] <= tb[2] && b[2] >= tb[0] && b[1] <= tb[3] && b[3] >= tb[1] {
				want = append(want, g.id)
			}
		}
		l.mu.Unlock()
		sort.Ints(got)
		sort.Ints(want)
		if len(got) != len(want) {
			t.Fatalf("tile %v: %d objects, want %d", k, len(got), len(want))
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("tile %v: %v, want %v", k, got, want)
			}
		}
	}
}

// Правка объекта сбрасывает только его тайлы; выбор — тайлы прежнего и
// нового выбранного; выбранный в тайле не рисуется.
func TestObjLayerInvalidate(t *testing.T) {
	st := theme.New(true)
	a := object{ID: 1, Rev: 1, Kind: kindPoint, Pts: []lonLat{{10, 10}}}
	b := object{ID: 2, Rev: 1, Kind: kindPoint, Pts: []lonLat{{-10, -10}}}
	l := newObjLayer()
	l.sync([]object{a, b}, nil, "s", "")
	tileOf := func(p lonLat) tileKey {
		x, y := project(p[1], p[0], 8)
		return tileKey{8, int(x) / TileSize, int(y) / TileSize}
	}
	ka, kb := tileOf(a.Pts[0]), tileOf(b.Pts[0])
	if l.tile(st, ka, 18, true) == nil || l.tile(st, kb, 18, true) == nil || len(l.tiles) != 2 {
		t.Fatal("tiles not drawn")
	}
	a.Rev, a.Pts = 2, []lonLat{{10.001, 10}}
	l.sync([]object{a, b}, nil, "s", "")
	if _, ok := l.tiles[layerKey{ka, true}]; ok {
		t.Error("changed object's tile kept")
	}
	if _, ok := l.tiles[layerKey{kb, true}]; !ok {
		t.Error("untouched tile dropped")
	}
	l.sync([]object{a, b}, []int{2}, "s", "") // выбран b — его тайл заново, без него
	if _, ok := l.tiles[layerKey{kb, true}]; ok {
		t.Error("selection did not drop the tile")
	}
	if img := l.tile(st, kb, 18, true); img != nil {
		t.Error("selected object drawn in the tile")
	}
}

// Пунктир на стыке тайлов: штрихи двух соседних тайлов — те же, что у
// всей линии (узор считается от её начала).
func TestDashedAcrossTiles(t *testing.T) {
	line := [][2]float32{{-300, 100}, {200, 100}, {500, 120}}
	whole := dashedIn(line, 10, 6, 1e6, 1e6)
	shift := func(pts [][2]float32, dx float32) [][2]float32 {
		out := make([][2]float32, len(pts))
		for i, p := range pts {
			out[i] = [2]float32{p[0] - dx, p[1]}
		}
		return out
	}
	// Тайл со сдвигом 256: его штрихи, сдвинутые обратно, — среди штрихов
	// всей линии.
	in := dashedIn(shift(line, 256), 10, 6, 256, 4)
	if len(in) == 0 {
		t.Fatal("no dashes in the tile")
	}
	for _, d := range in {
		a := [2]float32{d[0][0] + 256, d[0][1]}
		found := false
		for _, w := range whole {
			if math.Abs(float64(w[0][0]-a[0])) < 0.01 && math.Abs(float64(w[0][1]-a[1])) < 0.01 {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("dash at %v not in the whole line", a)
		}
	}
}

// Упрощение: вершины ближе пикселя пропускаются, концы остаются.
func TestTilePixelsSimplify(t *testing.T) {
	var line []wpt
	for i := range 1000 {
		line = append(line, wpt{0.5 + float64(i)*1e-9, 0.5})
	}
	px := tilePixels(line, tileKey{10, 512, 512})
	if len(px) > 10 || px[0] != [2]float32{0, 0} {
		t.Errorf("%d points, first %v", len(px), px[0])
	}
}

// Замеры на 10 000 объектах: тайл слоя (первый раз — рисуется, дальше —
// из памяти), кадр после сдвига.
func BenchmarkObjLayerTile(b *testing.B) {
	st := theme.New(true)
	objs := randomObjects(10000, 33.5, 44.6, 3)
	l := newObjLayer()
	l.sync(objs, nil, "s", "")
	x, y := project(44.6, 33.5, 12)
	k := tileKey{12, int(x) / TileSize, int(y) / TileSize}
	for b.Loop() {
		l.mu.Lock()
		l.dropAll()
		l.mu.Unlock()
		l.tile(st, k, 18, false)
	}
}

func BenchmarkObjLayerPan(b *testing.B) {
	st := theme.New(true)
	objs := randomObjects(10000, 33.5, 44.6, 3)
	l := newObjLayer()
	l.sync(objs, nil, "s", "")
	// Карта под объектами — готовые тайлы (как из памяти).
	mapTile := image.NewNRGBA(image.Rect(0, 0, TileSize, TileSize))
	for i := 3; i < len(mapTile.Pix); i += 4 {
		mapTile.Pix[i] = 255
	}
	get := withLayer(func(tileKey) *image.NRGBA { return mapTile }, st, 18, l)
	img := image.NewNRGBA(image.Rect(0, 0, 2400, 1400))
	v := view{Lat: 44.6, Lon: 33.5, Zoom: 12}
	drawTiles(img, v, get) // склейки — в памяти
	drawPoints(img, st, v, 18, l)
	i := 0
	for b.Loop() {
		i++
		vv := v.pan(float64(i%40), 0)
		drawTiles(img, vv, get)
		drawPoints(img, st, vv, 18, l) // треть объектов — точки, поверх
	}
}

func BenchmarkObjLayerSync(b *testing.B) {
	objs := randomObjects(10000, 33.5, 44.6, 3)
	l := newObjLayer()
	l.sync(objs, nil, "s", "")
	i := 0
	for b.Loop() {
		i++
		objs[5].Rev = i + 10 // одна правка
		l.sync(objs, nil, "s", "")
	}
}

// Первый показ плотного района: все тайлы экрана с нуля (на всех ядрах).
func BenchmarkObjLayerCold(b *testing.B) {
	st := theme.New(true)
	objs := randomObjects(10000, 33.5, 44.6, 3)
	l := newObjLayer()
	l.sync(objs, nil, "s", "")
	v := view{Lat: 44.6, Lon: 33.5, Zoom: 12}
	keys := visibleTiles(v, 2400, 1400)
	for b.Loop() {
		l.mu.Lock()
		l.dropAll()
		l.mu.Unlock()
		l.prepare(st, keys, 18)
	}
}
