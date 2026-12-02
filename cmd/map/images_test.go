package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// pngFile — картинка w×h (левая половина — красная) в файле path.
func pngFile(t *testing.T, path string, w, h int) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w / 2 {
			img.Set(x, y, color.NRGBA{255, 0, 0, 255})
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Копия в images/: имя — как у файла, занято — «имя 2»; не картинка, нет
// файла — ошибка; «~» — домашняя папка.
func TestImportImage(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	newCanvas("c")
	pngFile(t, filepath.Join(home, "pics", "дом.png"), 10, 10)
	n1, err := importImage("c", "~/pics/дом.png")
	n2, err2 := importImage("c", filepath.Join(home, "pics", "дом.png"))
	if err != nil || err2 != nil || n1 != "дом.png" || n2 != "дом 2.png" {
		t.Fatalf("%q %v %q %v", n1, err, n2, err2)
	}
	if _, err := os.Stat(filepath.Join(imagesDir("c"), "дом 2.png")); err != nil {
		t.Error("not copied")
	}
	os.WriteFile(filepath.Join(home, "x.txt"), []byte("hello"), 0o644)
	if _, err := importImage("c", "~/x.txt"); err == nil || err.Error() != "not an image" {
		t.Errorf("text: %v", err)
	}
	if _, err := importImage("c", "~/nope.png"); err == nil {
		t.Error("missing file")
	}
}

// Tab: общее начало подходящих имён, папка — с «/», варианты.
func TestCompletePath(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"photo1.jpg", "photo2.png", "other.png"} {
		os.WriteFile(filepath.Join(dir, n), nil, 0o644)
	}
	os.Mkdir(filepath.Join(dir, "photos"), 0o755)
	got, opts := completePath(dir + "/ph")
	if got != dir+"/photo" || strings.Join(opts, " ") != "photo1.jpg photo2.png photos/" {
		t.Errorf("%q %v", got, opts)
	}
	if got, _ := completePath(dir + "/ot"); got != dir+"/other.png" {
		t.Errorf("single: %q", got)
	}
	if got, _ := completePath(dir + "/photos"); got != dir+"/photos/" {
		t.Errorf("dir: %q", got)
	}
}

// Вписывание: картинка 100×50 в 40×40 — по центру, сверху и снизу — фон.
func TestLoadPicFit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.png")
	pngFile(t, path, 100, 50)
	bg := color.NRGBA{1, 2, 3, 255}
	img, err := loadPic(path, 40, 40, bg)
	if err != nil {
		t.Fatal(err)
	}
	if c := img.NRGBAAt(20, 2); c != bg {
		t.Errorf("top %v", c)
	}
	if c := img.NRGBAAt(5, 20); c.R < 200 || c.G > 50 {
		t.Errorf("left %v", c)
	}
	if c := img.NRGBAAt(35, 20); c.R > 50 {
		t.Errorf("right %v", c)
	}
}

// F → image: путь, Enter — копия и ссылка; U — без картинки; F → open —
// на месте карты, Esc — назад.
func TestPointImage(t *testing.T) {
	m := drawModel(t)
	home := os.Getenv("HOME")
	pngFile(t, filepath.Join(home, "дом.png"), 30, 20)
	m = press(t, m, key('a'), key('p'), tab, key('f'), key('i'))
	m = typeText(t, m, "~/дом.png")
	m = press(t, m, enter)
	o, _, _ := m.selected()
	if o.Image != "дом.png" || m.err != "" {
		t.Fatalf("image %q err %q", o.Image, m.err)
	}
	if _, err := os.Stat(filepath.Join(imagesDir(m.cv.name), "дом.png")); err != nil {
		t.Fatal("not copied")
	}
	m = press(t, m, esc)
	m = press(t, m, key('f'), key('v'))
	if m.picView == "" || m.menu != menuNone {
		t.Fatalf("open: %q", m.picView)
	}
	if rows := m.mapRows(m.st, m.layout()); !strings.Contains(rows[0], "\U0010EEEE") {
		t.Error("view not drawn with placeholders")
	}
	m = press(t, m, esc)
	if m.picView != "" {
		t.Error("esc")
	}
	m = press(t, m, key('u'))
	if o, _, _ = m.selected(); o.Image != "" {
		t.Errorf("undo: %q", o.Image)
	}
	// Не картинка — ошибка, объект прежний.
	os.WriteFile(filepath.Join(home, "x.txt"), []byte("x"), 0o644)
	m = press(t, m, key('f'), key('i'))
	m = typeText(t, m, "~/x.txt")
	m = press(t, m, enter)
	if o, _, _ = m.selected(); o.Image != "" || !strings.Contains(m.err, "not an image") {
		t.Errorf("bad file: %q %q", o.Image, m.err)
	}
}

// Картинка на месте карты: сначала — загрузка в фоне, потом — в терминал,
// один раз.
func TestViewUpload(t *testing.T) {
	m := drawModel(t)
	pngFile(t, filepath.Join(os.Getenv("HOME"), "p.png"), 30, 20)
	m = press(t, m, key('a'), key('p'), tab, key('f'), key('i'))
	m = typeText(t, m, "~/p.png")
	m = press(t, m, enter, key('v'))
	if m.picView == "" {
		t.Fatal("not open")
	}
	m.pics = newPicState() // загрузку из нажатий тест не выполнял — с нуля
	load := m.syncPics()
	if load == nil {
		t.Fatal("no load")
	}
	// Готова — окно само отдаёт её терминалу (после сообщения о готовности).
	run(t, m, load, func(msg tea.Msg) bool { _, ok := msg.(picMsg); return ok })
	if m.pics.sent[ViewID] == "" {
		t.Fatalf("not uploaded: errs %v ready %d", m.pics.errs, len(m.pics.ready))
	}
	if m.syncPics() != nil {
		t.Error("uploaded twice")
	}
}

// Точка с картинкой — миниатюра на тайле точек (а не круг) в чёрной рамке
// в пиксель; файла нет — обычный значок. Квадрат — обрезка по центру.
func TestThumbOnMap(t *testing.T) {
	dir := t.TempDir()
	pngFile(t, filepath.Join(dir, "p.png"), 60, 30) // левая половина красная
	st := theme.New(true)
	p := lonLat{10, 10}
	objs := []object{{ID: 1, Rev: 1, Kind: kindPoint, Pts: []lonLat{p}, Image: "p.png", Style: objStyle{Color: "green"}}}
	l := newObjLayer()
	l.sync(objs, nil, "s", dir)
	x, y := project(p[1], p[0], 9)
	k := tileKey{9, int(x) / TileSize, int(y) / TileSize}
	img := l.tile(st, k, 18, true)
	if img == nil {
		t.Fatal("no tile")
	}
	cx, cy := int(x)%TileSize, int(y)%TileSize
	// Квадрат из середины 60×30 — 30×30, у него левая половина красная.
	if c := img.RGBAAt(cx-6, cy); c.R < 200 || c.G > 60 {
		t.Errorf("photo left %v", c)
	}
	if c := img.RGBAAt(cx+6, cy); c.R > 60 {
		t.Errorf("photo right %v", c)
	}
	g := drawColor(st.Map, "green")
	r, gg, _, _ := g.RGBA()
	half := thumbPx(1) / 2
	if c := img.RGBAAt(cx, cy-half-1); c != (color.RGBA{0, 0, 0, 255}) { // рамка — пиксель, чёрная
		t.Errorf("frame %v", c)
	}
	if c := img.RGBAAt(cx, cy-half-2); c.A != 0 {
		t.Errorf("frame wider than a pixel: %v", c)
	}
	// Нет файла — круг цвета точки в середине.
	objs[0].Image, objs[0].Rev = "нет.png", 2
	l.sync(objs, nil, "s", dir)
	img = l.tile(st, k, 18, true)
	if c := img.RGBAAt(cx, cy); c.R != uint8(r>>8) || c.G != uint8(gg>>8) {
		t.Errorf("fallback %v", c)
	}
}

// Другой холст — слой заново: номера и ревизии в холстах совпадают.
func TestLayerCanvasSwitch(t *testing.T) {
	a := []object{{ID: 1, Rev: 0, Kind: kindPoint, Pts: []lonLat{{10, 10}}}}
	b := []object{{ID: 1, Rev: 0, Kind: kindPoint, Pts: []lonLat{{-10, -10}}}}
	l := newObjLayer()
	l.sync(a, nil, "s", "/c/a/images")
	l.sync(b, nil, "s", "/c/b/images")
	if g := l.geoms[1]; g.box[0] > 0.5 {
		t.Errorf("old canvas geometry kept: %v", g.box)
	}
}
