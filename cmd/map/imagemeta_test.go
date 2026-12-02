package main

import (
	"image"
	"image/color"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Ответ identify: запись — та, чей снимок виден на зуме; дата — ГГГГ-ММ-ДД;
// мелкий зум без даты — только поставщик.
func TestParseMeta(t *testing.T) {
	b := []byte(`{"results":[
		{"layerId":9,"attributes":{"SRC_DATE":20250616,"SRC_RES":0.34,"MinMapLevel":19,"MaxMapLevel":19,"NICE_DESC":"Vantor"}},
		{"layerId":10,"attributes":{"SRC_DATE":20240501,"SRC_RES":0.5,"MinMapLevel":"12","MaxMapLevel":"18","NICE_DESC":"Maxar"}},
		{"layerId":17,"attributes":{"SRC_DATE":"Null","SRC_RES":15,"MinMapLevel":0,"MaxMapLevel":11,"NICE_DESC":"Earthstar Geographics"}}]}`)
	for _, c := range []struct {
		z         int
		date, src string
	}{{19, "2025-06-16", "Vantor 0.34 m"}, {15, "2024-05-01", "Maxar 0.5 m"}, {8, "", "Earthstar Geographics 15 m"}} {
		m, err := parseMeta(b, c.z)
		if err != nil || m.date != c.date || m.src != c.src {
			t.Errorf("z%d: %+v %v", c.z, m, err)
		}
	}
	if _, err := parseMeta([]byte(`{"error":{"code":400,"message":"Invalid layer"}}`), 10); err == nil || err.Error() != "Invalid layer" {
		t.Errorf("error: %v", err)
	}
}

// Прозрачность: 100 — как есть (копия), 50 — посередине между снимком и
// фоном; исходник не меняется.
func TestVeil(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	copy(src.Pix, []uint8{200, 100, 0, 255, 0, 0, 0, 255})
	bg := color.RGBA{0, 0, 100, 255}
	if v := veil(src, bg, 100); v.NRGBAAt(0, 0) != src.NRGBAAt(0, 0) || &v.Pix[0] == &src.Pix[0] {
		t.Error("100%")
	}
	v := veil(src, bg, 50)
	if c := v.NRGBAAt(0, 0); c.R != 100 || c.G != 50 || c.B != 50 || c.A != 255 {
		t.Errorf("50%%: %v", c)
	}
	if src.Pix[0] != 200 {
		t.Error("source changed")
	}
}

// Снимок второй раз — из памяти, без сети.
func TestImageryCache(t *testing.T) {
	tile := jpegTile(t)
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		w.Write(tile)
	}))
	defer srv.Close()
	im := &imagery{tmpl: srv.URL + "/{z}/{y}/{x}", client: srv.Client()}
	a := im.fetchUp(tileKey{5, 1, 1})
	b := im.fetchUp(tileKey{5, 1, 1})
	if a.err != nil || b.img != a.img || asked != 1 {
		t.Errorf("asked %d", asked)
	}
}

// Прозрачность снимка постоянная: гибрид — HybridOpacity, спутник — 100 %.
func TestOpacityByMode(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := sized(settings{Mode: "hybrid"}, 120, 35)
	if o := m.look().opacity; o != HybridOpacity {
		t.Errorf("hybrid: %d", o)
	}
	m = sized(settings{Mode: "satellite"}, 120, 35)
	if o := m.look().opacity; o != SatelliteOpacity {
		t.Errorf("satellite: %d", o)
	}
}
