package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// typeKeys — набрать текст по буквам.
func typeKeys(t *testing.T, m model, s string) model {
	for _, r := range s {
		m = press(t, m, key(r))
	}
	return m
}

// run — выполнить команду и всё, что из неё вышло, пока не придёт
// сообщение, которое ждём (want); остальное — в модель.
func run(t *testing.T, m model, cmd tea.Cmd, want func(tea.Msg) bool) model {
	t.Helper()
	msgs := make(chan tea.Msg, 64)
	var exec func(tea.Cmd)
	exec = func(c tea.Cmd) {
		if c == nil {
			return
		}
		go func() {
			msg := c()
			if b, ok := msg.(tea.BatchMsg); ok {
				for _, sub := range b {
					exec(sub)
				}
				return
			}
			msgs <- msg
		}()
	}
	exec(cmd)
	deadline := time.After(20 * time.Second)
	for {
		select {
		case msg := <-msgs:
			if _, pulse := msg.(pulseMsg); pulse {
				continue // мигание не нужно
			}
			mm, next := m.Update(msg)
			m = mm.(model)
			if want(msg) {
				return m
			}
			exec(next)
		case <-deadline:
			t.Fatal("timeout")
		}
	}
}

// testCatalog — каталог: Европа → Украина → Днепропетровская область
// (квадрат вокруг тестового города), Россия → Крым (у нас — в Украине).
func testCatalog(base string) []byte {
	sq := func(w, s, e, n float64) string {
		return fmt.Sprintf(`{"type":"MultiPolygon","coordinates":[[[[%v,%v],[%v,%v],[%v,%v],[%v,%v],[%v,%v]]]]}`,
			w, s, e, s, e, n, w, n, w, s)
	}
	f := func(id, name, parent, geom string) string {
		p := "null"
		if parent != "" {
			p = `"` + parent + `"`
		}
		return fmt.Sprintf(`{"type":"Feature","properties":{"id":%q,"name":%q,"parent":%s,"urls":{"pbf":"%s/%s.osm.pbf"}},"geometry":%s}`,
			id, name, p, base, id, geom)
	}
	return []byte(`{"type":"FeatureCollection","features":[` + strings.Join([]string{
		f("europe", "Europe", "", sq(-10, 35, 40, 70)),
		f("ukraine", "Ukraine", "europe", sq(22, 44, 40, 52)),
		f("russia", "Russia", "europe", sq(27, 41, 60, 70)),
		f("dnipro", "Dnipropetrovsk Oblast", "ukraine", sq(35.0, 48.4, 35.1, 48.5)),
		f("crimean-fed-district", "Crimean Federal District", "russia", sq(32.5, 44.4, 36.6, 46.2)),
	}, ",") + `]}`)
}

// catalogServer — сервер Geofabrik для тестов: каталог и файлы OSM
// (testOSM); считает запросы каталога.
func catalogServer(t *testing.T, hits *atomic.Int32) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != UserAgent {
			t.Errorf("User-Agent %q", r.Header.Get("User-Agent"))
		}
		switch {
		case r.URL.Path == "/index-v1.json":
			if hits != nil {
				hits.Add(1)
			}
			w.Write(testCatalog(srv.URL))
		case strings.HasSuffix(r.URL.Path, ".osm.pbf"):
			http.ServeContent(w, r, "x.osm.pbf", time.Time{}, bytes.NewReader(testOSM()))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// withCatalog — модель с панелью regions и загруженным каталогом с
// тестового сервера; области — в dir.
func withCatalog(t *testing.T, dir string) model {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	srv := catalogServer(t, nil)
	defer func(s string) { catalogSrc = s }(catalogSrc)
	catalogSrc = srv.URL + "/index-v1.json"
	c := mapClient
	t.Cleanup(func() { mapClient = c })
	mapClient = srv.Client()
	newRegions = func(settings) *vecSet { return openRegions(dir) }
	t.Cleanup(func() { newRegions = func(settings) *vecSet { return &vecSet{} } })
	m := sized(settings{}, 120, 35)
	mm, cmd := m.Update(key('m'))
	m = mm.(model)
	if !m.rg.on || m.focus != focusObjects || !m.rg.catBusy {
		t.Fatalf("m: on %v focus %d busy %v", m.rg.on, m.focus, m.rg.catBusy)
	}
	return run(t, m, cmd, func(msg tea.Msg) bool { _, ok := msg.(catalogMsg); return ok })
}

func TestParseCatalog(t *testing.T) {
	c, err := parseCatalog(testCatalog("http://x"))
	if err != nil {
		t.Fatal(err)
	}
	// Первой — планета (world.go) с тремя масштабами, потом каталог.
	if len(c.roots) != 2 || c.roots[0].ID != "world" || len(c.roots[0].Kids) != 3 ||
		c.roots[1].ID != "europe" || len(c.roots[1].Kids) != 2 {
		t.Fatalf("roots %+v", c.roots)
	}
	if w := c.byID["world/10m"]; w == nil || w.World != "10m" || w.fileID() != "world~10m" || w.Depth != 1 {
		t.Errorf("world 10m %+v", w)
	}
	ua := c.byID["ukraine"]
	if len(ua.Kids) != 2 || ua.Kids[0].Name != "Crimea" || ua.Kids[0].Depth != 2 || ua.Kids[1].ID != "dnipro" {
		t.Errorf("Ukraine: %+v", ua.Kids)
	}
	if len(c.byID["russia"].Kids) != 0 {
		t.Errorf("Crimea is still in Russia")
	}
	d := c.byID["dnipro"]
	if d.Box != [4]float64{35, 48.4, 35.1, 48.5} || d.PBF != "http://x/dnipro.osm.pbf" || !d.Poly.inside(35.05, 48.45) {
		t.Errorf("dnipro %+v", d)
	}
	if !d.match("dnipro") || !d.match("oblast") || d.match("kyiv") {
		t.Error("match")
	}
	if a := (&catArea{ID: "us/texas"}); a.fileID() != "us~texas" {
		t.Errorf("file id %q", a.fileID())
	}
}

// Каталог: свежий кеш — без сервера; старый — с сервера; сервер не
// отвечает — старый кеш.
func TestLoadCatalog(t *testing.T) {
	var hits atomic.Int32
	srv := catalogServer(t, &hits)
	url := srv.URL + "/index-v1.json"
	path := filepath.Join(t.TempDir(), "cat.json")
	now := time.Now()
	ctx := context.Background()
	if c, err := loadCatalog(ctx, srv.Client(), url, path, now); err != nil || c.byID["dnipro"] == nil || hits.Load() != 1 {
		t.Fatalf("first: %v, %d hits", err, hits.Load())
	}
	if _, err := loadCatalog(ctx, srv.Client(), url, path, now.Add(time.Hour)); err != nil || hits.Load() != 1 {
		t.Errorf("fresh cache: %v, %d hits", err, hits.Load())
	}
	if _, err := loadCatalog(ctx, srv.Client(), url, path, now.Add(CatalogMaxAge+time.Hour)); err != nil || hits.Load() != 2 {
		t.Errorf("stale cache: %v, %d hits", err, hits.Load())
	}
	if c, err := loadCatalog(ctx, srv.Client(), srv.URL+"/gone.json", path, now.Add(CatalogMaxAge+time.Hour)); err != nil || c == nil {
		t.Errorf("server down: %v", err)
	}
	if _, err := loadCatalog(ctx, srv.Client(), srv.URL+"/gone.json", filepath.Join(t.TempDir(), "none"), now); err == nil {
		t.Error("no cache, no server — no error")
	}
}

func TestRegionsPanel(t *testing.T) {
	m := withCatalog(t, t.TempDir())
	if !strings.Contains(ansi.Strip(m.render()), "Europe") {
		t.Fatalf("no catalog on screen")
	}
	// Поиск: буквы — в поле, даже q и h.
	m = press(t, m, key('/'))
	m = typeKeys(t, m, "qh")
	if string(m.rg.query) != "qh" || !m.rg.editing {
		t.Fatalf("query %q", string(m.rg.query))
	}
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModCtrl})
	m = typeKeys(t, m, "crim")
	m = press(t, m, enter)
	rows := m.regionRows()
	if len(rows) != 3 || rows[0].a.ID != "europe" || rows[1].a.ID != "ukraine" || rows[2].a.Name != "Crimea" {
		t.Fatalf("search: %+v", rows)
	}
	// Без поиска: → раскрывает, ← — сворачивает, с закрытой — к родителю.
	m.rg.query = nil
	m.rg.sel = "europe"
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyRight}, down, down, tea.KeyPressMsg{Code: tea.KeyRight})
	if !m.rg.open["europe"] || !m.rg.open["ukraine"] || len(m.regionRows()) != 6 { // World, Europe, Russia, Ukraine, Crimea, Dnipro
		t.Fatalf("→: %v, %d rows", m.rg.open, len(m.regionRows()))
	}
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyLeft})
	if m.rg.open["ukraine"] || m.rg.sel != "ukraine" {
		t.Errorf("← on open: %v %s", m.rg.open, m.rg.sel)
	}
	m = press(t, m, tea.KeyPressMsg{Code: tea.KeyLeft})
	if m.rg.open["europe"] || m.rg.sel != "europe" {
		t.Errorf("← on closed: %v %s", m.rg.open, m.rg.sel)
	}
	// Enter — область на карте.
	m.rg.sel = "europe"
	m = press(t, m, enter)
	if m.view.Lat < 40 || m.view.Lat > 65 || m.view.Lon < 0 || m.view.Lon > 30 {
		t.Errorf("enter: view %+v", m.view)
	}
	// M снова — objects.
	mm, _ := m.Update(key('m'))
	if m = mm.(model); m.rg.on || m.rightName() != "objects" {
		t.Errorf("m again: still regions")
	}
}

// Скачивание: F — размер — «download? …» — Enter — файл OSM и тайлы;
// X — «delete?» — Enter — обоих нет.
func TestRegionDownload(t *testing.T) {
	dir := t.TempDir()
	m := withCatalog(t, dir)
	m.rg.open["europe"], m.rg.open["ukraine"] = true, true
	m.rg.sel = "dnipro"
	a := m.rg.cat.byID["dnipro"]
	mm, cmd := m.Update(key('f'))
	m = mm.(model)
	if st, note := m.areaState(a); st != theme.Progress || note != "…" {
		t.Fatalf("measuring: %d %q", st, note)
	}
	m = run(t, m, cmd, func(msg tea.Msg) bool { _, ok := msg.(sizeMsg); return ok })
	if m.rg.ask != "download?" || m.rg.dl == nil || m.rg.dl.size != uint64(len(testOSM())) {
		t.Fatalf("no question: %q %v", m.rg.ask, m.rg.errs)
	}
	if mm, _ = m.Update(key('f')); mm.(model).rg.ask != "download?" {
		t.Errorf("second f changed the question")
	}
	mm, cmd = m.Update(enter)
	m = mm.(model)
	m = run(t, m, cmd, func(msg tea.Msg) bool { _, ok := msg.(dlDoneMsg); return ok })
	for _, f := range []string{"dnipro.pmtiles", "dnipro.osm.pbf"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil || m.rg.errs["dnipro"] != "" {
			t.Fatalf("%s: %v %q", f, err, m.rg.errs["dnipro"])
		}
	}
	if st, _ := m.areaState(a); st != theme.Active || len(m.vec.sources) != 1 {
		t.Errorf("state %d, %d sources", st, len(m.vec.sources))
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".*")); len(left) != 0 {
		t.Errorf("temp files left: %v", left)
	}
	// Удалить: X — вопрос, Esc — снять, X — снова, Enter — удалить.
	m = press(t, m, key('x'))
	if m.rg.ask != "delete?" {
		t.Fatalf("x: %q", m.rg.ask)
	}
	m = press(t, m, esc)
	if m.rg.ask != "" {
		t.Fatalf("esc kept the question")
	}
	m = press(t, m, key('x'), enter)
	if left, _ := filepath.Glob(filepath.Join(dir, "*")); len(left) != 0 || len(m.vec.sources) != 0 {
		t.Errorf("not deleted: %v", left)
	}
}

// Вопрос снимается любой другой клавишей — и она работает.
func TestRegionAskDropped(t *testing.T) {
	m := withCatalog(t, t.TempDir())
	m.rg.open["europe"] = true
	m.rg.sel, m.rg.ask = "europe", "delete?"
	m = press(t, m, down)
	if m.rg.ask != "" || m.rg.sel == "europe" {
		t.Errorf("down: ask %q sel %s", m.rg.ask, m.rg.sel)
	}
}
