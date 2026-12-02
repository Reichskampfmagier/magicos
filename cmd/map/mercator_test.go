package main

import (
	"math"
	"testing"
)

func near(a, b, eps float64) bool { return math.Abs(a-b) <= eps }

// Известные точки: центр мира, углы, тайл OSM Киева.
func TestProject(t *testing.T) {
	for _, c := range []struct {
		lat, lon float64
		z        int
		x, y     float64
	}{
		{0, 0, 0, 128, 128},
		{MaxLat, -180, 0, 0, 0},
		{-MaxLat, 180, 1, 512, 512},
		// Киев: тайл z10 x=598.82 y=345.28 (формула вики OSM «Slippy map tilenames» через asinh).
		{50.4501, 30.5234, 10, 598.822 * TileSize, 345.283 * TileSize},
	} {
		x, y := project(c.lat, c.lon, c.z)
		if !near(x, c.x, 0.5) || !near(y, c.y, 0.5) {
			t.Errorf("%v,%v z%d: %.1f,%.1f want %.1f,%.1f", c.lat, c.lon, c.z, x, y, c.x, c.y)
		}
	}
}

// Туда и обратно — та же точка (до сантиметров на крупном зуме).
func TestProjectRoundTrip(t *testing.T) {
	for _, p := range [][2]float64{{50.45, 30.52}, {-33.87, 151.21}, {64.1, -21.9}, {0, -179.99}, {84, 0}} {
		for _, z := range []int{2, 10, 19} {
			x, y := project(p[0], p[1], z)
			lat, lon := unproject(x, y, z)
			if !near(lat, p[0], 1e-7) || !near(lon, p[1], 1e-7) {
				t.Errorf("%v z%d → %v,%v", p, z, lat, lon)
			}
		}
	}
}

// Мимо полюсов не уехать, через линию перемены дат — можно.
func TestPanLimits(t *testing.T) {
	v := view{Lat: 80, Lon: 179, Zoom: 3}
	v = v.pan(1e6, -1e6)
	if v.Lat > MaxLat+1e-9 || v.Lon < -180 || v.Lon >= 180 {
		t.Errorf("pan off the world: %+v", v)
	}
	w := view{Lat: 0, Lon: 179.9, Zoom: 10}.pan(500, 0)
	if w.Lon > 0 {
		t.Errorf("date line: lon %v, want wrapped to the west", w.Lon)
	}
}

// Сдвиг на пиксели: на пиксель зума z — ровно 360/worldSize градуса по
// долготе.
func TestPan(t *testing.T) {
	v := view{Lat: 50, Lon: 30, Zoom: 12}
	w := v.pan(256, 0)
	if !near(w.Lon-v.Lon, 256*360/worldSize(12), 1e-9) || !near(w.Lat, v.Lat, 1e-9) {
		t.Errorf("pan right: %+v → %+v", v, w)
	}
	if w := v.pan(0, 100); w.Lat >= v.Lat {
		t.Errorf("pan down: lat %v → %v", v.Lat, w.Lat)
	}
}

// Зум колесом: точка под указателем остаётся под ним; клавишами — центр
// на месте; пределы зума.
func TestZoomAt(t *testing.T) {
	v := view{Lat: 50.45, Lon: 30.52, Zoom: 12}
	dx, dy := 300.0, -120.0
	x, y := project(v.Lat, v.Lon, v.Zoom)
	plat, plon := unproject(x+dx, y+dy, v.Zoom)

	w := v.zoomAt(14, dx, dy)
	wx, wy := project(w.Lat, w.Lon, w.Zoom)
	qlat, qlon := unproject(wx+dx, wy+dy, w.Zoom)
	if w.Zoom != 14 || !near(qlat, plat, 1e-9) || !near(qlon, plon, 1e-9) {
		t.Errorf("point under the pointer moved: %v,%v → %v,%v", plat, plon, qlat, qlon)
	}
	if c := v.zoomAt(13, 0, 0); !near(c.Lat, v.Lat, 1e-9) || !near(c.Lon, v.Lon, 1e-9) {
		t.Errorf("keys zoom moved the centre: %+v", c)
	}
	if v.zoomAt(40, 0, 0).Zoom != MaxZoom || v.zoomAt(-3, 0, 0).Zoom != MinZoom {
		t.Errorf("zoom limits")
	}
}

func TestMetersPerPixel(t *testing.T) {
	// Экватор, z0: 40075 км на 256 пикселей.
	if m := metersPerPixel(0, 0); !near(m, 156543.03, 0.1) {
		t.Errorf("equator z0: %v", m)
	}
	if m := metersPerPixel(60, 10); !near(m, 156543.03/1024/2, 0.01) {
		t.Errorf("60°N z10: %v", m)
	}
}

// Линейка: круглая длина, не длиннее ScaleCells клеток и не короче их
// половины (иначе взялась бы следующая круглая).
func TestScaleBar(t *testing.T) {
	for z := MinZoom; z <= MaxZoom; z++ {
		cells, label := scaleBar(50.45, z, 10)
		if cells < 2 || cells > ScaleCells {
			t.Errorf("z%d: %d cells (%s)", z, cells, label)
		}
	}
	// z12 на 50.45°: клетка 10 пикселей ≈ 243 м, 10 клеток ≈ 2.4 км → 2 km.
	if cells, label := scaleBar(50.45, 12, 10); label != "2 km" || cells != 8 {
		t.Errorf("z12: %d cells, %q", cells, label)
	}
	if _, label := scaleBar(50.45, 19, 10); label != "10 m" { // 10 клеток ≈ 19 м
		t.Errorf("z19: %q", label)
	}
}
