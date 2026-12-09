package main

import (
	"bytes"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

func jpegTile(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, TileSize, TileSize))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Ключи: файла нет — пусто; права шире 600 — ошибка; 600 — ключ.
func TestLoadKeys(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if k, err := loadKeys(); err != nil || k.Esri != "" {
		t.Fatalf("no file: %+v %v", k, err)
	}
	path := filepath.Join(home, KeysFile)
	os.MkdirAll(filepath.Dir(path), 0o700)
	os.WriteFile(path, []byte(`{"esri": " abc \n"}`), 0o644)
	if _, err := loadKeys(); err == nil || !strings.Contains(err.Error(), "600") {
		t.Errorf("644: %v", err)
	}
	os.Chmod(path, 0o600)
	if k, err := loadKeys(); err != nil || k.Esri != "abc" {
		t.Errorf("600: %+v %v", k, err)
	}
}

// Без своего адреса нужен ключ; со своим — ключ не нужен и не посылается.
func TestNewImagery(t *testing.T) {
	if im := newImagery(settings{}, keys{}, nil); im.err != errNoKey || im.tmpl != EsriURL {
		t.Errorf("no key: %+v", im)
	}
	if im := newImagery(settings{}, keys{Esri: "k"}, nil); im.err != nil || im.key != "k" {
		t.Errorf("key: %+v", im)
	}
	if im := newImagery(settings{ImageryURL: "http://x/{z}/{y}/{x}"}, keys{Esri: "k"}, nil); im.err != nil || im.key != "" {
		t.Errorf("own URL: %+v", im)
	}
}

// Снимок: ключ — параметром token, порядок {z}/{y}/{x}; ответ Esri с
// ошибкой (200 и JSON) — ошибка его словами; ошибка сети — без адреса
// (в нём ключ).
func TestImageryFetch(t *testing.T) {
	tile := jpegTile(t)
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Path + "?" + r.URL.RawQuery
		switch r.URL.Query().Get("token") {
		case "good":
			w.Write(tile)
		case "bad":
			w.Write([]byte(`{"error":{"code":498,"message":"Invalid token.","details":[]}}`))
		default:
			w.Write([]byte(`{"error":{"code":499,"message":"Token Required.","details":[]}}`))
		}
	}))
	defer srv.Close()
	im := &imagery{tmpl: srv.URL + "/tile/{z}/{y}/{x}", key: "good", client: srv.Client()}
	r := im.fetch(tileKey{10, 600, 355})
	if r.err != nil || r.img == nil || got != "/tile/10/355/600?token=good" {
		t.Fatalf("good: %v %q", r.err, got)
	}
	if c := r.img.NRGBAAt(5, 5); c.R < 180 || c.A != 255 {
		t.Errorf("pixel %v", c)
	}
	im.key = "bad"
	if r := im.fetch(tileKey{1, 0, 0}); r.err == nil || r.err.Error() != "invalid key" {
		t.Errorf("bad: %v", r.err)
	}
	im.key = ""
	if r := im.fetch(tileKey{1, 0, 0}); r.err == nil || r.err.Error() != "Token Required" {
		t.Errorf("none: %v", r.err)
	}
	srv.Close()
	im.key = "secret123"
	if r := im.fetch(tileKey{1, 0, 0}); r.err == nil || strings.Contains(r.err.Error(), "secret123") || strings.Contains(r.err.Error(), "token") {
		t.Errorf("network error shows the key: %v", r.err)
	}
}

// Режимы со снимком без ключа: строка imagery — «no key» оранжевым
// ровным; в satellite тайлы не грузятся; подпись — Esri.
func TestSatelliteNoKey(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := kittyModel(120, 35)
	m.mode = modeHybrid
	if s, n := m.imageryState(); s != theme.Paused || n != "no key" { // гибрид — тоже со снимком
		t.Errorf("hybrid: state %v %q", s, n)
	}
	m = press(t, m, key('r'), left, esc)
	if m.mode != modeSatellite {
		t.Fatalf("mode %d", m.mode)
	}
	if s, n := m.imageryState(); s != theme.Paused || n != "no key" {
		t.Errorf("satellite: %v %q", s, n)
	}
	if _, cmd := m.syncTiles(); cmd != nil {
		t.Error("loads without a key")
	}
	if m.mapSrc().attr != EsriAttribution {
		t.Error("attribution")
	}
}

// Снимок в режиме satellite — в памяти, без подписей мест; ответ — в
// состояние imagery.
func TestSatelliteTile(t *testing.T) {
	tile := jpegTile(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(tile) }))
	defer srv.Close()
	store := newTileStore("", "")
	im := &imagery{tmpl: srv.URL + "/{z}/{y}/{x}", client: srv.Client()}
	k := tileKey{kyiv.Zoom, 1, 2} // зум — как у вида модели
	store.take(k)
	msg := loadTile(store, nil, im, k, nil, theme.MapColors{}, look{}).(tileMsg)
	if !msg.ok || !msg.sat || store.get(k) == nil || store.labels(k) != nil {
		t.Fatalf("tile: %+v", msg)
	}
	m := kittyModel(120, 35)
	m = upd(m, msg)
	if m.isrc.state != theme.Active {
		t.Errorf("state %v", m.isrc.state)
	}
}

// Меню P: ключ вставкой, Enter — файл с правами 600, снимки — с новым
// ключом; на экране — только точки; X, Enter — удалить.
func TestKeysMenu(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	m := kittyModel(120, 35)
	m = press(t, m, key('з')) // p в русской раскладке
	if m.menu != menuKeys {
		t.Fatal("menu not open")
	}
	m = press(t, m, enter)
	m = upd(m, tea.PasteMsg{Content: "  AAPK-secret-1234 \nnext line"})
	if !m.ky.editing || string(m.ky.text) != "AAPK-secret-1234" {
		t.Fatalf("field %q", string(m.ky.text))
	}
	if out := ansi.Strip(m.render()); strings.Contains(out, "secret") || !strings.Contains(out, "••••") {
		t.Errorf("key on screen or no dots")
	}
	mm, cmd := m.Update(enter)
	m = run(t, mm.(model), cmd, func(msg tea.Msg) bool { _, ok := msg.(keysSavedMsg); return ok })
	info, err := os.Stat(filepath.Join(home, KeysFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("file: %v %v", info, err)
	}
	if k, _ := loadKeys(); k.Esri != "AAPK-secret-1234" {
		t.Errorf("saved %q", k.Esri)
	}
	if m.im.key != "AAPK-secret-1234" || m.im.err != nil {
		t.Errorf("imagery not updated: %+v", m.im)
	}
	if it := m.keysItems()[0]; !it.on || it.note != "set" {
		t.Errorf("item %+v", it)
	}
	// Esc в поле — ключ прежний.
	m = press(t, m, key('f'), key('x'), esc)
	if m.ky.editing || m.ky.keys.Esri != "AAPK-secret-1234" {
		t.Errorf("esc: %+v", m.ky)
	}
	// X, Enter — удалить.
	m = press(t, m, key('x'))
	if m.ky.ask != "delete?" {
		t.Fatalf("ask %q", m.ky.ask)
	}
	mm, cmd = m.Update(enter)
	m = run(t, mm.(model), cmd, func(msg tea.Msg) bool { _, ok := msg.(keysSavedMsg); return ok })
	if k, _ := loadKeys(); k.Esri != "" || m.im.err != errNoKey {
		t.Errorf("not deleted: %q %v", k.Esri, m.im.err)
	}
}

// Снимка на этом зуме нет (404) — кусок тайла крупнее, растянутый; нет и
// там — ошибка. Неудачный тайл не перезапрашивается FailRetry.
func TestImageryUp(t *testing.T) {
	// Тайл 17/x/y — левая половина белая, правая чёрная; на 18 и 19 — 404.
	src := image.NewRGBA(image.Rect(0, 0, TileSize, TileSize))
	for y := range TileSize {
		for x := range TileSize / 2 {
			o := src.PixOffset(x, y)
			src.Pix[o], src.Pix[o+1], src.Pix[o+2], src.Pix[o+3] = 255, 255, 255, 255
		}
		for x := TileSize / 2; x < TileSize; x++ {
			src.Pix[src.PixOffset(x, y)+3] = 255
		}
	}
	var b bytes.Buffer
	jpeg.Encode(&b, src, &jpeg.Options{Quality: 95})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/17/20/10" { // {z}/{y}/{x}
			w.Write(b.Bytes())
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	im := &imagery{tmpl: srv.URL + "/{z}/{y}/{x}", client: srv.Client()}
	// 19/(4·10+3)/(4·20) — в тайле 17/10/20 правая четверть: чёрный.
	r := im.fetchUp(tileKey{19, 43, 80})
	if r.err != nil || r.img == nil {
		t.Fatalf("up: %v", r.err)
	}
	if c := r.img.NRGBAAt(128, 128); c.R > 60 {
		t.Errorf("not the right part: %v", c)
	}
	// 19/(4·10)/(4·20) — левая четверть: белый.
	if c := im.fetchUp(tileKey{19, 40, 80}).img.NRGBAAt(128, 128); c.R < 200 {
		t.Errorf("left part: %v", c)
	}
	// Нигде нет — ошибка «no image here».
	if r := im.fetchUp(tileKey{19, 4000, 80}); r.err != errNoTile {
		t.Errorf("nowhere: %v", r.err)
	}
	// Неудача — повтора нет до FailRetry; смена стиля — можно снова.
	store := newTileStore("", "")
	k := tileKey{19, 4000, 80}
	store.take(k)
	store.put(k, nil)
	if store.take(k) {
		t.Error("failed tile retried at once")
	}
	store.restyle()
	if !store.take(k) {
		t.Error("not retried after restyle")
	}
}
