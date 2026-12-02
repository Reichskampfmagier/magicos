package main

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

var kyiv = view{Lat: 50.4333, Lon: 30.5167, Zoom: 12}

// navModel — окно в kitty с видом v и пиксельной мышью.
func navModel(v view) model {
	m := kittyModel(120, 35)
	m.view = v
	return upd(m, tea.ModeReportMsg{Mode: ansi.ModeMouseExtSgrPixel, Value: ansi.ModeSet})
}

func TestArrows(t *testing.T) {
	m := navModel(kyiv)
	w, h := m.mapPx()
	for _, c := range []struct {
		key    tea.KeyPressMsg
		dx, dy float64
	}{
		{tea.KeyPressMsg{Code: tea.KeyRight}, w / PanStep, 0},
		{tea.KeyPressMsg{Code: tea.KeyLeft}, -w / PanStep, 0},
		{tea.KeyPressMsg{Code: tea.KeyDown}, 0, h / PanStep},
		{tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModShift}, 0, -h / PanStepFast},
	} {
		got := upd(m, c.key).view
		if want := m.view.pan(c.dx, c.dy); !near(got.Lat, want.Lat, 1e-9) || !near(got.Lon, want.Lon, 1e-9) {
			t.Errorf("%v: %+v, want %+v", c.key, got, want)
		}
	}
	// Зум: + и −, в любой записи терминала.
	for _, k := range []tea.KeyPressMsg{{Code: '+', Text: "+"}, {Code: '=', Mod: tea.ModShift, Text: "+"}} {
		if z := upd(m, k).view.Zoom; z != 13 {
			t.Errorf("%v: zoom %d", k, z)
		}
	}
	if z := upd(m, tea.KeyPressMsg{Code: '-', Text: "-"}).view.Zoom; z != 11 {
		t.Errorf("-: zoom %d", z)
	}
	// Фокус на панели — стрелки не двигают карту.
	m = press(t, m, tab)
	if v := upd(m, tea.KeyPressMsg{Code: tea.KeyRight}).view; v != kyiv {
		t.Errorf("objects focused: map moved to %+v", v)
	}
}

// Перетаскивание: движение только запоминает указатель (кадр тот же),
// по таймеру карта догоняет его целиком; отпускание — сразу под указатель.
func TestDrag(t *testing.T) {
	m := navModel(kyiv)
	m = upd(m, tea.MouseClickMsg{X: 300, Y: 300, Button: tea.MouseLeft})
	ver := m.ver
	var tick tea.Cmd
	for x := 301; x <= 400; x++ { // сотня сообщений — по пикселю
		mm, cmd := m.Update(tea.MouseMotionMsg{X: x, Y: 300 - (x-300)/2, Button: tea.MouseLeft})
		m = mm.(model)
		if cmd != nil {
			if tick != nil {
				t.Fatalf("second tick at x=%d", x)
			}
			tick = cmd
		}
	}
	if m.view != kyiv || m.ver != ver {
		t.Fatalf("motion changed the frame: %+v ver %d→%d", m.view, ver, m.ver)
	}
	if tick == nil {
		t.Fatal("no tick")
	}
	m = upd(m, dragTickMsg{})
	want := kyiv.pan(-100, 50)
	if !near(m.view.Lat, want.Lat, 1e-9) || !near(m.view.Lon, want.Lon, 1e-9) {
		t.Errorf("drag: %+v, want %+v", m.view, want)
	}
	// Ещё движение и сразу отпускание — карта под указателем без таймера.
	m = upd(m, tea.MouseMotionMsg{X: 420, Y: 250, Button: tea.MouseLeft})
	m = upd(m, tea.MouseReleaseMsg{X: 430, Y: 250, Button: tea.MouseLeft})
	want = kyiv.pan(-130, 50)
	if m.drag != nil || !near(m.view.Lat, want.Lat, 1e-9) || !near(m.view.Lon, want.Lon, 1e-9) {
		t.Errorf("release: %+v, want %+v", m.view, want)
	}
	// Отпустили — движение больше не двигает.
	before := m.view
	if m = upd(m, tea.MouseMotionMsg{X: 500, Y: 250}); m.view != before {
		t.Errorf("moved after release")
	}
	// Нажатие мимо карты не начинает перетаскивание; колесо не зумит.
	m = upd(m, tea.MouseClickMsg{X: 5, Y: 30, Button: tea.MouseLeft})
	if m.drag != nil {
		t.Errorf("drag started on the frame")
	}
	if z := upd(m, tea.MouseWheelMsg{X: 300, Y: 300, Button: tea.MouseWheelUp}).view.Zoom; z != kyiv.Zoom {
		t.Errorf("wheel zoomed to %d", z)
	}
}

// Кадр берётся готовым, пока ничего видимого не менялось.
func TestViewCache(t *testing.T) {
	m := navModel(kyiv)
	a := m.View()
	if b := m.View(); b.Content != a.Content {
		t.Fatal("same state, different frame")
	}
	m = upd(m, tea.KeyPressMsg{Code: tea.KeyRight})
	if b := m.View(); b.Content == a.Content {
		t.Error("map moved, frame not rebuilt")
	}
}

func TestStartView(t *testing.T) {
	saved := view{Lat: 10, Lon: 200, Zoom: 40} // испорченный файл: долгота за 180, зум за пределом
	if v := startView(settings{View: &saved}); v.Lon != -160 || v.Zoom != MaxZoom || v.Lat != 10 {
		t.Errorf("saved: %+v", v)
	}
	if v := startView(settings{}); v.Zoom != HomeZoom && v.Zoom != MinZoom {
		t.Errorf("first run: %+v", v)
	}
}

// Координаты — всегда одной ширины.
func TestCoordsWidth(t *testing.T) {
	want := utf8.RuneCountInString(coords(0, 0))
	for _, p := range [][2]float64{{50.43333, 30.51667}, {-33.9, 151.2}, {0.00001, -179.99999}, {-85.05, -0.5}} {
		c := coords(p[0], p[1])
		if n := utf8.RuneCountInString(c); n != want {
			t.Errorf("%v: %q is %d wide, want %d", p, c, n, want)
		}
	}
	m := navModel(kyiv)
	if s := ansi.Strip(m.render()); !strings.Contains(s, "50.43330 N  30.51670 E") || !strings.Contains(s, "z 12") {
		t.Errorf("bottom line has no coordinates and zoom")
	}
}

// Зум правой кнопкой: вверх — крупнее, вниз — мельче, на ZoomSteps (с
// Ctrl — на шаг, с Alt — на ZoomFastSteps); дрожание руки не считается;
// карта при этом не двигается.
func TestZoomGesture(t *testing.T) {
	for _, c := range []struct {
		name string
		to   int
		zoom int
	}{
		{"up", 250, kyiv.Zoom + ZoomSteps},
		{"far up", 20 * 8, kyiv.Zoom + ZoomSteps}, // один жест — одна порция
		{"down", 360, kyiv.Zoom - ZoomSteps},
		{"shake", 310, kyiv.Zoom},
	} {
		m := navModel(kyiv)
		m = upd(m, tea.MouseClickMsg{X: 300, Y: 300, Button: tea.MouseRight})
		m = upd(m, tea.MouseMotionMsg{X: 300, Y: c.to, Button: tea.MouseRight})
		m = upd(m, tea.MouseReleaseMsg{X: 300, Y: c.to, Button: tea.MouseRight})
		if m.view.Zoom != c.zoom || m.zoomFrom != nil || m.drag != nil {
			t.Errorf("%s: zoom %d, want %d", c.name, m.view.Zoom, c.zoom)
		}
		if !near(m.view.Lat, kyiv.Lat, 1e-9) || !near(m.view.Lon, kyiv.Lon, 1e-9) {
			t.Errorf("%s: centre moved: %+v", c.name, m.view)
		}
	}
	// С Ctrl — на один шаг.
	for _, c := range []struct {
		to, zoom int
	}{{250, kyiv.Zoom + 1}, {360, kyiv.Zoom - 1}} {
		m := navModel(kyiv)
		m = upd(m, tea.MouseClickMsg{X: 300, Y: 300, Button: tea.MouseRight, Mod: tea.ModCtrl})
		m = upd(m, tea.MouseReleaseMsg{X: 300, Y: c.to, Button: tea.MouseRight, Mod: tea.ModCtrl})
		if m.view.Zoom != c.zoom {
			t.Errorf("ctrl to %d: zoom %d, want %d", c.to, m.view.Zoom, c.zoom)
		}
	}
	// С Alt — на ZoomFastSteps.
	m := navModel(kyiv)
	m = upd(m, tea.MouseClickMsg{X: 300, Y: 300, Button: tea.MouseRight, Mod: tea.ModAlt})
	if m = upd(m, tea.MouseReleaseMsg{X: 300, Y: 250, Button: tea.MouseRight, Mod: tea.ModAlt}); m.view.Zoom != kyiv.Zoom+ZoomFastSteps {
		t.Errorf("alt: zoom %d", m.view.Zoom)
	}
	// У края зумов — упор.
	m = navModel(view{Lat: kyiv.Lat, Lon: kyiv.Lon, Zoom: MaxZoom - 1})
	m = upd(m, tea.MouseClickMsg{X: 300, Y: 300, Button: tea.MouseRight})
	if m = upd(m, tea.MouseReleaseMsg{X: 300, Y: 250, Button: tea.MouseRight}); m.view.Zoom != MaxZoom {
		t.Errorf("past max: %d", m.view.Zoom)
	}
	// Правая кнопка мимо карты — ничего.
	m = navModel(kyiv)
	m = upd(m, tea.MouseClickMsg{X: 5, Y: 30, Button: tea.MouseRight})
	if m = upd(m, tea.MouseReleaseMsg{X: 300, Y: 10, Button: tea.MouseRight}); m.view != kyiv {
		t.Errorf("outside the map: %+v", m.view)
	}
}

// Прыжки копятся, Backspace на карте возвращает по одному; сдвиг — не
// прыжок; без прыжков Backspace ничего не меняет.
func TestJumpBack(t *testing.T) {
	m := navModel(kyiv)
	bs := tea.KeyPressMsg{Code: tea.KeyBackspace}
	if got := upd(m, bs).view; got != kyiv {
		t.Errorf("no jumps: %+v", got)
	}
	a := view{Lat: 44.6, Lon: 33.5, Zoom: 14}
	b := view{Lat: 45, Lon: 34, Zoom: 8}
	m = m.jump(a)
	m = upd(m, tea.KeyPressMsg{Code: tea.KeyRight}) // сдвиг после прыжка
	moved := m.view
	m = m.jump(b)
	m = m.jump(b) // к тому же виду — не прыжок
	if len(m.back) != 2 {
		t.Fatalf("back %v", m.back)
	}
	if m = upd(m, bs); m.view != moved {
		t.Errorf("first back: %+v, want %+v", m.view, moved)
	}
	if m = upd(m, bs); m.view != kyiv {
		t.Errorf("second back: %+v", m.view)
	}
	if m = upd(m, bs); m.view != kyiv || len(m.back) != 0 {
		t.Errorf("third back: %+v %v", m.view, m.back)
	}
	for range MaxBack + 5 {
		m = m.jump(view{Lat: m.view.Lat + 0.01, Lon: 30, Zoom: 10})
	}
	if len(m.back) != MaxBack {
		t.Errorf("history %d", len(m.back))
	}
}
