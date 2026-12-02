package main

import (
	"math"
	"testing"
)

// Берег поперёк области с запада на восток: суша слева по ходу — север
// (на экране сверху). Остров внутри — тоже суша; лагуна (обратный обход)
// — дыра в нём.
func TestLandRings(t *testing.T) {
	region := [][]wpt{orient([]wpt{{0, 0}, {1, 0}, {1, 1}, {0, 1}, {0, 0}}, true)}
	coast := &member{1, 2, []wpt{{-0.1, 0.5}, {0.5, 0.52}, {1.1, 0.5}}}
	// Остров: суша слева — обход против часовой на экране.
	island := &member{3, 3, []wpt{{0.6, 0.7}, {0.6, 0.9}, {0.8, 0.9}, {0.8, 0.7}, {0.6, 0.7}}}
	land := landRings([]*member{coast, island}, region)
	in := func(p wpt) bool {
		n := 0
		for _, r := range land {
			if inRing(p, r) {
				n++
			}
		}
		return n%2 == 1
	}
	for _, c := range []struct {
		p    wpt
		land bool
	}{{wpt{0.5, 0.25}, true}, {wpt{0.5, 0.75}, false}, {wpt{0.7, 0.8}, true}, {wpt{0.95, 0.95}, false}} {
		if in(c.p) != c.land {
			t.Errorf("%v: land %v, want %v (rings %v)", c.p, in(c.p), c.land, land)
		}
	}
	for _, r := range land {
		if ringArea(r) <= 0 {
			t.Errorf("land ring not outer: %v", r)
		}
	}
	var a float64
	for _, r := range land {
		a += ringArea(r)
	}
	if math.Abs(a-(0.51+0.04)) > 0.02 {
		t.Errorf("land area %v", a)
	}
}

// Большой контур делением на четвертинки — те же тайлы и те же части,
// что и обрезка каждым тайлом целиком.
func TestQuadClip(t *testing.T) {
	var ring []wpt
	for i := range 400 { // круг из 400 точек: тайлов и точек много
		a := -float64(i) / 400 * 2 * math.Pi
		ring = append(ring, wpt{0.5 + 0.3*math.Cos(a), 0.5 + 0.3*math.Sin(a)})
	}
	ring = append(ring, ring[0])
	ring = orient(ring, true)
	f := vfeat{layer: "earth", typ: geomPolygon, parts: [][]wpt{ring}}
	f.box = bound(f.parts)
	const z = 5
	got := cutZoom([]vfeat{f}, z, 0, 1<<z-1)
	n := 0
	for tx := range 1 << z {
		for ty := range 1 << z {
			want := clipToTile(geomPolygon, f.parts, z, tx, ty)
			g := got[[2]int{tx, ty}]
			if len(want) == 0 {
				if len(g) != 0 {
					t.Errorf("%d/%d: extra %v", tx, ty, g)
				}
				continue
			}
			n++
			if w := area32(want); len(g) != 1 || math.Abs(area32(g[0].parts)-w) > 0.02*math.Abs(w)+2000 { // на мелком зуме контур упрощён
				t.Errorf("%d/%d: got %v, want %v", tx, ty, g, want)
			}
		}
	}
	if n < 100 {
		t.Errorf("only %d tiles", n)
	}
}

// area32 — площадь колец в координатах тайла.
func area32(parts [][][2]int32) float64 {
	var s float64
	for _, r := range parts {
		for i := 0; i+1 < len(r); i++ {
			s += float64(r[i][0])*float64(r[i+1][1]) - float64(r[i+1][0])*float64(r[i][1])
		}
	}
	return s / 2
}

// Куски берега склеиваются по общим концам в любом порядке; сомкнувшиеся
// — в кольца.
func TestMergeOpen(t *testing.T) {
	a := []wpt{{0, 0}, {1, 0}}
	b := []wpt{{1, 0}, {2, 0}}
	c := []wpt{{2, 0}, {3, 0}}
	closed, rest := mergeOpen([][]wpt{b, c, a})
	if len(closed) != 0 || len(rest) != 1 || len(rest[0]) != 4 || rest[0][0] != a[0] || rest[0][3] != c[1] {
		t.Errorf("chain: %v %v", closed, rest)
	}
	r1, r2, r3 := []wpt{{0, 0}, {1, 0}}, []wpt{{1, 0}, {1, 1}}, []wpt{{1, 1}, {0, 0}}
	if closed, rest := mergeOpen([][]wpt{r2, r3, r1}); len(closed) != 1 || len(rest) != 0 {
		t.Errorf("ring: %v %v", closed, rest)
	}
}
