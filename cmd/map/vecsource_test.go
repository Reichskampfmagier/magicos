package main

import (
	"bytes"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"magicos/internal/theme"
)

// testRegion — файл региона в памяти: один тайл z14 (testMVT: дорога и
// квадрат воды в левом верхнем углу).
func testRegion(t *testing.T) (*vecSource, tileKey) {
	t.Helper()
	k := tileKey{14, 9580, 5524}
	id := zxyToID(k.z, k.x, k.y)
	pm, err := openPMTiles(bytes.NewReader(buildArchive(map[uint64][]byte{id: testMVT()}, []uint64{id}, false)))
	if err != nil {
		t.Fatal(err)
	}
	pm.h.maxZoom = 14
	pm.h.minLon, pm.h.minLat, pm.h.maxLon, pm.h.maxLat = -180, -85, 180, 85
	return &vecSource{pm: pm}, k
}

func sameColor(a, b color.Color) bool {
	r1, g1, b1, _ := a.RGBA()
	r2, g2, b2, _ := b.RGBA()
	return r1>>8 == r2>>8 && g1>>8 == g2>>8 && b1>>8 == b2>>8
}

func TestVectorRender(t *testing.T) {
	v, k := testRegion(t)
	c := theme.New(true).Map
	img, _, err := v.render(k, c, look{})
	if err != nil || img == nil {
		t.Fatalf("render: %v", err)
	}
	// Квадрат воды 0…100 из 4096 — левый верхний угол (~6 пикселей); по
	// его верху идёт дорога с обводкой — смотрим ниже неё.
	if !sameColor(img.At(4, 5), c.Water) {
		t.Errorf("no water at 4,5: %v", img.At(4, 5))
	}
	if !sameColor(img.At(200, 200), c.Land) {
		t.Errorf("no land at 200,200: %v", img.At(200, 200))
	}
	// Зум крупнее файла — четверть предка, увеличенная: вода на весь угол.
	child := tileKey{15, k.x * 2, k.y * 2}
	big, _, err := v.render(child, c, look{})
	if err != nil || big == nil || !sameColor(big.At(10, 10), c.Water) || sameColor(big.At(20, 20), c.Water) {
		t.Errorf("overzoom: %v, water at 10,10 %v, at 20,20 %v", err, big.At(10, 10), big.At(20, 20))
	}
	// Тайла в файле нет — nil без ошибки.
	if img, _, err := v.render(tileKey{14, 0, 0}, c, look{}); img != nil || err != nil {
		t.Errorf("outside the region: %v %v", img != nil, err)
	}
}

// Внутри региона — вектор, снаружи — растр (тут сервер закрыт — ошибка сети).
func TestLoadTileRegion(t *testing.T) {
	v, k := testRegion(t)
	s := newTileStore("http://127.0.0.1:1/{z}/{x}/{y}.png", "")
	shade := tileShade(theme.New(true))
	c := theme.New(true).Map
	set := &vecSet{sources: []*vecSource{v}}
	if msg := loadTile(s, set, nil, k, shade, c, look{}).(tileMsg); !msg.ok || !msg.vector || s.get(k) == nil {
		t.Errorf("inside: %+v", msg)
	}
	out := tileKey{14, 0, 0}
	s.take(out)
	if msg := loadTile(s, set, nil, out, shade, c, look{}).(tileMsg); msg.vector || msg.res.err == nil {
		t.Errorf("outside went vector: %+v", msg)
	}
}

func TestOpenRegion(t *testing.T) {
	dir := t.TempDir()
	if v, err := openRegion(filepath.Join(dir, "none.pmtiles")); v != nil || err != nil {
		t.Errorf("missing file: %v %v", v, err)
	}
	bad := filepath.Join(dir, "bad.pmtiles")
	os.WriteFile(bad, []byte("not a map"), 0o644)
	if _, err := openRegion(bad); err == nil {
		t.Errorf("garbage accepted")
	}
	good := filepath.Join(dir, "UKR-321.pmtiles")
	id := zxyToID(14, 1, 1)
	os.WriteFile(good, buildArchive(map[uint64][]byte{id: testMVT()}, []uint64{id}, false), 0o644)
	if v, err := openRegion(good); v == nil || err != nil || v.id != "UKR-321" {
		t.Errorf("good file: %v", err)
	}
	// Недокачанное удаляется.
	tmp := filepath.Join(dir, ".UA.pmtiles.123")
	os.WriteFile(tmp, []byte("half"), 0o644)
	// Набор: хорошая открыта, испорченная — ошибка, но не мешает.
	s := openRegions(dir)
	if _, ok := s.has("UKR-321"); !ok || len(s.sources) != 1 || s.err == "" {
		t.Errorf("set: %d sources, err %q", len(s.sources), s.err)
	}
	if _, err := os.Stat(tmp); err == nil {
		t.Errorf("unfinished download left")
	}
	if s := openRegions(filepath.Join(dir, "none")); len(s.sources) != 0 || s.err != "" {
		t.Errorf("no dir: %+v", s)
	}
}
