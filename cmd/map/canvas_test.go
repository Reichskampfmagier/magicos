package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func testCanvas() *canvas {
	return &canvas{name: "trip", groups: []string{"camps", "empty"}, nextID: 3, objs: []object{
		{ID: 1, Kind: kindPoint, Name: "Дом", Label: "дом", Group: "camps", Pts: []lonLat{{33.52, 44.6}}, Image: "a.jpg"},
		{ID: 2, Kind: kindLine, Pts: []lonLat{{33.5, 44.6}, {33.6, 44.7}}, Style: objStyle{Color: "red", Line: "dashed"}},
		{ID: 3, Kind: kindZone, Style: objStyle{Fill: 40, Hatch: true}, Parts: [][][]lonLat{
			{{{0, 0}, {1, 0}, {1, 1}, {0, 1}}, {{0.2, 0.2}, {0.4, 0.2}, {0.4, 0.4}}}, // с дырой
			{{{2, 2}, {3, 2}, {3, 3}}},
		}},
	}}
}

// GeoJSON туда и обратно: всё на месте; кольца в файле замкнуты (так
// требует GeoJSON), в памяти — нет.
func TestCanvasGeoJSON(t *testing.T) {
	c := testCanvas()
	b, err := c.marshal()
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Features []struct {
			Geometry struct {
				Type        string          `json:"type"`
				Coordinates json.RawMessage `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}
	json.Unmarshal(b, &raw)
	if g := raw.Features[2].Geometry; g.Type != "MultiPolygon" || !strings.HasPrefix(string(g.Coordinates), "[[[[0,0],[1,0],[1,1],[0,1],[0,0]]") {
		t.Errorf("zone in file: %s %s", g.Type, g.Coordinates)
	}
	got, err := parseCanvas("trip", b)
	if err != nil || !reflect.DeepEqual(got, c) {
		t.Errorf("round trip:\n%+v\n%+v\n%v", got, c, err)
	}
}

// Чужой GeoJSON: Polygon — зона из одной части, без id — номера по
// порядку после своих, непонятное — пропускается.
func TestCanvasForeign(t *testing.T) {
	b := []byte(`{"type":"FeatureCollection","features":[
		{"type":"Feature","geometry":{"type":"Polygon","coordinates":[[[0,0],[1,0],[1,1],[0,0]]]},"properties":{}},
		{"type":"Feature","geometry":{"type":"Point","coordinates":[5,6]},"properties":{"id":7,"name":"x"}},
		{"type":"Feature","geometry":{"type":"MultiPoint","coordinates":[[1,1]]},"properties":null}]}`)
	c, err := parseCanvas("f", b)
	if err != nil || len(c.objs) != 2 {
		t.Fatalf("%+v %v", c, err)
	}
	if z := c.objs[0]; z.Kind != kindZone || z.ID != 8 || len(z.Parts[0][0]) != 3 {
		t.Errorf("zone %+v", z)
	}
	if p := c.objs[1]; p.ID != 7 || p.Pts[0] != (lonLat{5, 6}) || c.nextID != 8 {
		t.Errorf("point %+v next %d", p, c.nextID)
	}
	if _, err := parseCanvas("f", []byte("nope")); err == nil {
		t.Error("not JSON accepted")
	}
}

func TestCanvasNames(t *testing.T) {
	for _, n := range []string{"", " ", ".", "..", "a/b", `a\b`, ".hidden", "a\nb", strings.Repeat("я", CanvasMax+1)} {
		if checkCanvasName(n) == nil {
			t.Errorf("%q accepted", n)
		}
	}
	for _, n := range []string{"trip", "Поход 2026", strings.Repeat("я", CanvasMax)} {
		if err := checkCanvasName(n); err != nil {
			t.Errorf("%q: %v", n, err)
		}
	}
}

// Файлы: новый, такой же — ошибка; переименование; копия с картинками;
// удаление; список по алфавиту.
func TestCanvasFiles(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	if _, err := newCanvas("b"); err != nil {
		t.Fatal(err)
	}
	if _, err := newCanvas("b"); err == nil {
		t.Error("duplicate name accepted")
	}
	c := testCanvas()
	c.name = "a"
	if err := c.save(); err != nil {
		t.Fatal(err)
	}
	img := filepath.Join(canvasesRoot(), "a", "images", "a.jpg")
	os.MkdirAll(filepath.Dir(img), 0o755)
	os.WriteFile(img, []byte("jpg"), 0o644)
	if names, _ := listCanvases(); !reflect.DeepEqual(names, []string{"a", "b"}) {
		t.Errorf("list %v", names)
	}
	if err := renameCanvas("a", "b"); err == nil {
		t.Error("rename onto existing")
	}
	if err := renameCanvas("a", "c"); err != nil || canvasExists("a") || !canvasExists("c") {
		t.Errorf("rename: %v", err)
	}
	to, err := duplicateCanvas("c")
	if err != nil || to != "c copy" {
		t.Fatalf("duplicate: %q %v", to, err)
	}
	if to2, _ := duplicateCanvas("c"); to2 != "c copy 2" {
		t.Errorf("second copy %q", to2)
	}
	if b, _ := os.ReadFile(filepath.Join(canvasesRoot(), "c copy", "images", "a.jpg")); string(b) != "jpg" {
		t.Error("image not copied")
	}
	if got, err := loadCanvas("c copy"); err != nil || len(got.objs) != 3 {
		t.Errorf("copy load: %v", err)
	}
	if err := deleteCanvas("c"); err != nil || canvasExists("c") {
		t.Errorf("delete: %v", err)
	}
	if deleteCanvas("..") == nil {
		t.Error("deleted ..")
	}
}

// Меню C: new — имя в строке, Enter — холст открыт и запомнен; rename;
// open — список; duplicate — пояснение; delete — вопрос, Enter.
func TestCanvasMenu(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	m := kittyModel(120, 35)
	if !strings.Contains(ansi.Strip(m.render()), "no canvas") {
		t.Error("no canvas not shown")
	}
	m = press(t, m, key('с'), key('n')) // c в русской раскладке
	for _, r := range "поход" {
		m = press(t, m, key(r))
	}
	m = press(t, m, enter)
	if m.canvasName() != "поход" || m.menu != menuNone || m.set.Canvas != "поход" || !canvasExists("поход") {
		t.Fatalf("new: %q menu %v", m.canvasName(), m.menu)
	}
	if !strings.Contains(ansi.Strip(m.render()), "поход") {
		t.Error("name not in the bottom line")
	}
	m = press(t, m, key('c'), key('r'), tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModCtrl})
	for _, r := range "trip" {
		m = press(t, m, key(r))
	}
	m = press(t, m, enter)
	if m.canvasName() != "trip" || !canvasExists("trip") || canvasExists("поход") {
		t.Errorf("rename: %q", m.canvasName())
	}
	m = press(t, m, key('d'))
	if it := m.canvasMenuItems()[3]; it.note != "copy: trip copy" {
		t.Errorf("duplicate note %q", it.note)
	}
	m = press(t, m, esc, key('c'), key('o'))
	if !reflect.DeepEqual(m.cvu.list, []string{"trip", "trip copy"}) || m.cvu.listSel != 0 {
		t.Fatalf("open list %v sel %d", m.cvu.list, m.cvu.listSel)
	}
	m = press(t, m, down, enter)
	if m.canvasName() != "trip copy" || m.menu != menuNone {
		t.Errorf("open: %q", m.canvasName())
	}
	m = press(t, m, key('c'), key('x'), key('x'))
	if m.cvu.ask != "delete?" {
		t.Fatalf("ask %q", m.cvu.ask)
	}
	m = press(t, m, enter)
	if m.cv != nil || canvasExists("trip copy") || m.set.Canvas != "" {
		t.Errorf("delete: %v", m.canvasName())
	}
	// Без холста rename и delete — только пояснение.
	m = press(t, m, key('r'))
	if m.cvu.editing || m.cvu.note != "no canvas" {
		t.Errorf("rename without canvas: %+v", m.cvu)
	}
	// Такое имя уже есть — ошибка у пункта, холст не открыт.
	m = press(t, m, key('n'))
	for _, r := range "trip" {
		m = press(t, m, key(r))
	}
	m = press(t, m, enter)
	if it := m.canvasMenuItems()[0]; !it.err || it.note != "already exists" || m.cv != nil {
		t.Errorf("existing: %+v", it)
	}
}
