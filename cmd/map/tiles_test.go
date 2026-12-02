package main

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

func TestVisibleTiles(t *testing.T) {
	// Карта 600×400 вокруг Киева на z12: тайлы вокруг, первый — под центром.
	v := view{Lat: 50.4333, Lon: 30.5167, Zoom: 12}
	ks := visibleTiles(v, 600, 400)
	cx, cy := project(v.Lat, v.Lon, v.Zoom)
	if first := ks[0]; first.x != int(cx)/TileSize || first.y != int(cy)/TileSize {
		t.Errorf("first %v, centre in %d/%d", first, int(cx)/TileSize, int(cy)/TileSize)
	}
	if n := len(ks); n < 6 || n > 12 {
		t.Errorf("%d tiles for 600×400", n)
	}
	// У линии перемены дат номера x — по кругу, без повторов и выхода за мир.
	ks = visibleTiles(view{Lat: 0, Lon: 179.99, Zoom: 3}, 1200, 600)
	seen := map[tileKey]bool{}
	for _, k := range ks {
		if k.x < 0 || k.x >= 8 || k.y < 0 || k.y >= 8 || seen[k] {
			t.Errorf("bad or repeated tile %v", k)
		}
		seen[k] = true
	}
	if !seen[tileKey{3, 0, 3}] || !seen[tileKey{3, 7, 3}] {
		t.Errorf("both sides of the date line expected: %v", ks)
	}
}

func TestTileURL(t *testing.T) {
	if u := tileURL(DefaultTileURL, tileKey{12, 2395, 1381}); u != "https://tile.openstreetmap.org/12/2395/1381.png" {
		t.Errorf("url %s", u)
	}
}

func TestExpiry(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	h := http.Header{}
	h.Set("Cache-Control", "public, max-age=3600")
	h.Set("Expires", "Wed, 02 Dec 2026 12:00:00 GMT")
	if e := expiry(h, now); !e.Equal(now.Add(time.Hour)) {
		t.Errorf("max-age first: %v", e)
	}
	h.Del("Cache-Control")
	if e := expiry(h, now); !e.Equal(now.Add(48 * time.Hour)) {
		t.Errorf("expires: %v", e)
	}
	if e := expiry(http.Header{}, now); !e.Equal(now.Add(TileTTL)) {
		t.Errorf("nothing said: %v", e)
	}
}

// tilePNG — тайл одного цвета.
func tilePNG(c color.Color) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, TileSize, TileSize))
	for i := range TileSize * TileSize {
		r, g, b, _ := c.RGBA()
		img.Pix[4*i], img.Pix[4*i+1], img.Pix[4*i+2], img.Pix[4*i+3] = uint8(r>>8), uint8(g>>8), uint8(b>>8), 255
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}

// Загрузка по правилам OSM: свой User-Agent, кеш на диске по заголовкам,
// условный перезапрос, 304 — тайл с диска, ошибка сервера — устаревший.
func TestFetch(t *testing.T) {
	body := tilePNG(color.White)
	var hits, conditional atomic.Int32
	status := atomic.Int32{}
	status.Store(http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("User-Agent") != UserAgent {
			t.Errorf("User-Agent %q", r.Header.Get("User-Agent"))
		}
		if r.Header.Get("Cache-Control") != "" || r.Header.Get("Pragma") != "" {
			t.Errorf("no-cache headers sent")
		}
		if r.URL.Path != "/12/2395/1381.png" {
			t.Errorf("path %s", r.URL.Path)
		}
		if r.Header.Get("If-None-Match") == `"v1"` {
			conditional.Add(1)
			w.Header().Set("Cache-Control", "max-age=60")
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if s := int(status.Load()); s != http.StatusOK {
			w.WriteHeader(s)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Cache-Control", "max-age=60")
		w.Write(body)
	}))
	defer srv.Close()

	dir := t.TempDir()
	s := newTileStore(srv.URL+"/{z}/{x}/{y}.png", dir)
	k := tileKey{12, 2395, 1381}
	now := time.Now()

	r := s.fetch(k, false, now)
	if r.err != nil || !r.network || !bytes.Equal(r.png, body) {
		t.Fatalf("first: %+v", r.err)
	}
	if _, err := os.Stat(filepath.Join(dir, "12", "2395", "1381.png")); err != nil {
		t.Fatalf("not on disk: %v", err)
	}
	// Свежий — с диска, без сети.
	if r = s.fetch(k, false, now.Add(30*time.Second)); r.network || hits.Load() != 1 {
		t.Errorf("fresh tile went to the network")
	}
	// Устарел — условный запрос, 304 — тот же тайл с диска.
	r = s.fetch(k, false, now.Add(2*time.Minute))
	if conditional.Load() != 1 || r.err != nil || !bytes.Equal(r.png, body) {
		t.Errorf("stale: conditional %d err %v", conditional.Load(), r.err)
	}
	// Офлайн — с диска, без сети, даже устаревший.
	before := hits.Load()
	if r = s.fetch(k, true, now.Add(time.Hour)); r.network || hits.Load() != before || r.png == nil {
		t.Errorf("offline: network %v png %v", r.network, r.png != nil)
	}
	// Сервер сломался — ошибка, но устаревший тайл есть.
	k2 := tileKey{12, 2395, 1381}
	os.Remove(filepath.Join(dir, "12", "2395", "1381.json")) // без ETag — не условный
	status.Store(http.StatusServiceUnavailable)
	if r = s.fetch(k2, false, now.Add(time.Hour)); r.err == nil || r.png == nil {
		t.Errorf("server error: err %v png %v", r.err, r.png != nil)
	}
	// Тайла нет нигде, офлайн — ошибка «offline».
	if r = s.fetch(tileKey{1, 0, 0}, true, now); r.err != errOffline {
		t.Errorf("offline, nothing cached: %v", r.err)
	}
}

// Не больше MaxFetch в пути; тайл в памяти не грузится снова.
func TestTake(t *testing.T) {
	s := newTileStore("", "")
	for i := range MaxFetch {
		if !s.take(tileKey{5, i, 0}) {
			t.Fatalf("take %d refused", i)
		}
	}
	if s.take(tileKey{5, 9, 0}) {
		t.Errorf("more than MaxFetch in flight")
	}
	s.put(tileKey{5, 0, 0}, image.NewNRGBA(image.Rect(0, 0, 1, 1)))
	if !s.take(tileKey{5, 9, 0}) || s.take(tileKey{5, 0, 0}) {
		t.Errorf("after put: free slot or loaded tile wrong")
	}
}

// Кеш больше предела — самые давние уходят.
func TestTrimCache(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-time.Hour)
	for i := range 10 {
		p := filepath.Join(dir, "5", "1", string(rune('a'+i))+".png")
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, make([]byte, 100), 0o644)
		os.Chtimes(p, old.Add(time.Duration(i)*time.Minute), old.Add(time.Duration(i)*time.Minute))
	}
	if err := trimCache(dir, 500, 300); err != nil {
		t.Fatal(err)
	}
	left, _ := filepath.Glob(filepath.Join(dir, "5", "1", "*.png"))
	if len(left) != 3 {
		t.Fatalf("%d left, want 3", len(left))
	}
	for _, p := range left {
		if c := filepath.Base(p)[0]; c < 'h' {
			t.Errorf("kept an old one: %s", p)
		}
	}
}

// Приглушение: белое — фон терминала, чёрное — чернила карты.
func TestTileShade(t *testing.T) {
	st := theme.New(true)
	shade := tileShade(st)
	for _, c := range []struct {
		in   color.Color
		want color.Color
	}{{color.White, st.Bg}, {color.Black, st.MapInk}} {
		img, err := decodeTile(tilePNG(c.in), shade)
		if err != nil {
			t.Fatal(err)
		}
		r1, g1, b1, _ := img.At(10, 10).RGBA()
		r2, g2, b2, _ := c.want.RGBA()
		if r1>>8 != r2>>8 || g1>>8 != g2>>8 || b1>>8 != b2>>8 {
			t.Errorf("%v → %v, want %v", c.in, img.At(10, 10), c.want)
		}
	}
}

// Тайл ложится на картинку туда, где он по проекции.
func TestDrawTiles(t *testing.T) {
	v := view{Lat: 50.4333, Lon: 30.5167, Zoom: 12}
	cx, cy := project(v.Lat, v.Lon, v.Zoom)
	k := tileKey{12, int(cx) / TileSize, int(cy) / TileSize}
	red := image.NewNRGBA(image.Rect(0, 0, TileSize, TileSize))
	for i := 0; i < len(red.Pix); i += 4 {
		red.Pix[i], red.Pix[i+3] = 255, 255
	}
	img := image.NewNRGBA(image.Rect(0, 0, 600, 400))
	drawTiles(img, v, func(q tileKey) *image.NRGBA {
		if q == k {
			return red
		}
		return nil
	})
	// Угол тайла на картинке.
	x := k.x*TileSize - int(cx-300+0.5)
	y := k.y*TileSize - int(cy-200+0.5)
	inside := func(px, py int) bool { return img.NRGBAAt(px, py).R == 255 }
	if !inside(max(x, 0)+1, max(y, 0)+1) || inside(x-1, y+5) && x > 0 {
		t.Errorf("tile not at %d,%d", x, y)
	}
	if !inside(300, 200) {
		t.Errorf("centre tile not under the centre")
	}
}

// (Пока в тестовой модели тайлы «в пути» — с закрытого адреса, — в
// подписи «loading»; поэтому проверяется само состояние.)
//
// Ответы меняют состояние источника: ok с временем, нет ответа — ровный
// оранжевый, ошибка — коралловый.
func TestSourceState(t *testing.T) {
	m := kittyModel(120, 35)
	m = upd(m, tileMsg{ok: true, res: fetchResult{network: true, took: 210 * time.Millisecond}})
	if m.src.state != theme.Active || m.src.took != 210*time.Millisecond {
		t.Errorf("ok: src %+v", m.src)
	}
	m = upd(m, tileMsg{res: fetchResult{network: true, err: timeoutErr{}}})
	if m.src.state != theme.Paused || m.src.err != "no answer" {
		t.Errorf("timeout: %+v", m.src)
	}
	m = upd(m, tileMsg{res: fetchResult{network: true, err: errors.New("tile server: 403 Forbidden")}})
	if m.src.state != theme.Error {
		t.Errorf("error: state %d", m.src.state)
	}
}

// Показ волной: первые RevealBatch ближних — сразу, остальные — по
// таймеру; показанные при сдвиге не мигают, ушедшие из окна забываются.
func TestReveal(t *testing.T) {
	m := kittyModel(120, 35)
	m.tiles = newTileStore("", "") // всё «есть в памяти», ничего не в пути
	w, h := m.mapPx()
	vis := visibleTiles(m.view, w, h)
	for _, k := range vis {
		m.tiles.put(k, image.NewNRGBA(image.Rect(0, 0, 1, 1)))
	}
	m, cmd := m.syncReveal()
	if cmd == nil || len(m.rev.shown) != RevealBatch {
		t.Fatalf("first batch: %d shown", len(m.rev.shown))
	}
	for _, k := range vis[:RevealBatch] {
		if !m.rev.shown[k] {
			t.Errorf("nearest %v not shown first", k)
		}
	}
	if _, again := m.syncReveal(); again != nil {
		t.Errorf("second wave started while ticking")
	}
	steps := 0
	for m.rev.ticking {
		m, _ = m.onReveal()
		steps++
	}
	if len(m.rev.shown) != len(vis) || steps != (len(vis)-1)/RevealBatch+1 {
		t.Errorf("after %d steps: %d of %d shown", steps, len(m.rev.shown), len(vis))
	}
	// Сдвиг на тайл вправо: старые остаются показанными, новые ждут волны.
	m.view = m.view.pan(TileSize, 0)
	pend := m.pendingTiles()
	if len(pend) != 0 {
		t.Errorf("not loaded yet, but pending: %v", pend)
	}
	w2, h2 := m.mapPx()
	for _, k := range visibleTiles(m.view, w2, h2) {
		if m.tiles.get(k) == nil {
			m.tiles.put(k, image.NewNRGBA(image.Rect(0, 0, 1, 1)))
			if m.rev.shown[k] {
				t.Errorf("new tile %v shown without the wave", k)
			}
		}
	}
	for k := range m.rev.shown {
		if !slices.Contains(visibleTiles(m.view, w2, h2), k) {
			t.Errorf("left tile %v still shown", k)
		}
	}
}

// После зума волна быстрее — до первого сдвига.
func TestZoomWave(t *testing.T) {
	m := kittyModel(120, 35)
	m = upd(m, tea.KeyPressMsg{Code: '+', Text: "+"})
	if !m.rev.zoomed {
		t.Fatal("zoom: wave not fast")
	}
	m = upd(m, tileMsg{}) // посторонние сообщения не сбрасывают
	if !m.rev.zoomed {
		t.Fatal("reset without a pan")
	}
	m = upd(m, tea.KeyPressMsg{Code: tea.KeyRight})
	if m.rev.zoomed {
		t.Error("pan: wave still fast")
	}
}

// Смена стиля: прежний тайл виден, пока не перерисован; перерисовать можно.
func TestRestyle(t *testing.T) {
	s := newTileStore("", "")
	k := tileKey{5, 1, 1}
	old := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	s.put(k, old)
	if s.take(k) {
		t.Fatal("fresh tile taken again")
	}
	s.restyle()
	if s.get(k) != old {
		t.Error("old tile gone before the new one")
	}
	if !s.take(k) {
		t.Fatal("stale tile not taken")
	}
	s.put(k, image.NewNRGBA(image.Rect(0, 0, 1, 1)))
	if s.get(k) == old || s.take(k) {
		t.Error("new tile not stored or taken again")
	}
}

// Стиль сменился, пока тайл шёл: пришедший — устаревший, его перезапросят;
// неудача после смены стиля — прежний тайл убирается (пусто, а не чужой).
func TestTileStyleRace(t *testing.T) {
	s := newTileStore("", "")
	k := tileKey{5, 1, 1}
	img := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	s.take(k)
	s.restyle() // другая дата, пока тайл в пути
	s.put(k, img)
	if s.get(k) == nil || !s.take(k) {
		t.Fatal("late tile not stale")
	}
	s.put(k, img) // свежий
	if s.take(k) {
		t.Error("fresh tile refetched")
	}
	s.restyle()
	s.take(k)
	s.put(k, nil)
	if s.get(k) != nil || len(s.order) != 0 {
		t.Errorf("stale tile kept after a failure: order %v", s.order)
	}
}
