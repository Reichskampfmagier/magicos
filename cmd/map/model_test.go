package main

import (
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// press — нажать клавиши по очереди; команды выполняются сразу (сохранение
// настроек).
func press(t *testing.T, m model, keys ...tea.KeyPressMsg) model {
	t.Helper()
	for _, k := range keys {
		mm, cmd := m.Update(k)
		m = mm.(model)
		if cmd != nil {
			if msg := cmd(); msg != nil {
				if _, quit := msg.(tea.QuitMsg); !quit {
					mm, _ = m.Update(msg)
					m = mm.(model)
				}
			}
		}
	}
	return m
}

func key(code rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code, Text: string(code)} }

var (
	tab      = tea.KeyPressMsg{Code: tea.KeyTab}
	shiftTab = tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	enter    = tea.KeyPressMsg{Code: tea.KeyEnter}
	down     = tea.KeyPressMsg{Code: tea.KeyDown}
	left     = tea.KeyPressMsg{Code: tea.KeyLeft}
	right    = tea.KeyPressMsg{Code: tea.KeyRight}
	esc      = tea.KeyPressMsg{Code: tea.KeyEscape}
)

func sized(set settings, w, h int) model {
	mm, _ := newModel(set, nil).Update(tea.WindowSizeMsg{Width: w, Height: h})
	return mm.(model)
}

func TestFocusCycle(t *testing.T) {
	m := sized(settings{}, 120, 35)
	want := []focus{focusObjects, focusMap, focusObjects}
	for i, f := range want {
		if m = press(t, m, tab); m.focus != f {
			t.Fatalf("tab %d: focus %d, want %d", i+1, m.focus, f)
		}
	}
	if m = press(t, m, shiftTab); m.focus != focusMap {
		t.Errorf("shift+tab: focus %d, want map", m.focus)
	}

	// Спрятанная панель пропускается.
	m = sized(settings{HideObjects: true}, 120, 35)
	if m = press(t, m, tab); m.focus != focusMap {
		t.Errorf("objects hidden: tab → %d, want map", m.focus)
	}
	// Панели не влезли — фокус только на карте.
	m = sized(settings{}, 50, 15)
	if m = press(t, m, tab); m.focus != focusMap {
		t.Errorf("no room: tab → %d, want map", m.focus)
	}
}

// Меню V прячет и возвращает панели, выбор запоминается в файле.
func TestPanelsMenu(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := sized(settings{}, 120, 35)

	m = press(t, m, key('v'), key('o')) // буква пункта — сразу, меню остаётся
	if !m.set.HideObjects || m.menu != menuPanels || m.layout().objects {
		t.Fatalf("v o: hide objects %v, menu %v", m.set.HideObjects, m.menu)
	}
	if m = press(t, m, esc); m.menu != menuNone {
		t.Fatalf("esc: menu %v", m.menu)
	}
	m = press(t, m, key('v'), key('t'), esc)
	if !m.set.HideTop || m.layout().top {
		t.Fatalf("v t: hide top %v", m.set.HideTop)
	}
	if m.err != "" {
		t.Fatalf("save: %s", m.err)
	}
	if s, err := loadSettings(); err != nil || !reflect.DeepEqual(s, m.set) {
		t.Fatalf("saved %+v (%v), want %+v", s, err, m.set)
	}

	// Русская раскладка: м — это v, щ — это o; с Shift — так же.
	m = press(t, m, key('м'), key('Щ'), esc)
	if m.set.HideObjects {
		t.Errorf("м Щ: objects still hidden")
	}

	// Фокус на панели, которую спрятали, уходит на карту.
	m = press(t, m, tab)
	if m.focus != focusObjects {
		t.Fatalf("tab: focus %d", m.focus)
	}
	m = press(t, m, key('v'), key('o'))
	if m.focus != focusMap {
		t.Errorf("objects hidden with focus: focus %d, want map", m.focus)
	}

	// Esc закрывает меню и ничего не меняет.
	before := m.set
	m = press(t, m, key('v'), esc)
	if m.menu != menuNone || !reflect.DeepEqual(m.set, before) {
		t.Errorf("v esc: menu %v, settings %+v → %+v", m.menu, before, m.set)
	}
}

// E — выбор акцента в верхнем блоке: ←→ меняют сразу (по кругу), выбор
// запоминается; на русской раскладке у — это e.
func TestEmphPick(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := sized(settings{}, 120, 35)
	m = press(t, m, key('у'))
	if !m.pick.on || m.pick.sec != secEmph {
		t.Fatalf("e: pick %+v", m.pick)
	}
	style := m.tiles.style
	m = press(t, m, right)
	if m.emph != emphRail || !m.pick.on || m.tiles.style == style {
		t.Fatalf("right: emph %d pick %+v restyled %v", m.emph, m.pick, m.tiles.style != style)
	}
	if s, err := loadSettings(); err != nil || s.Emph != emphRail {
		t.Errorf("not saved: %+v %v", s, err)
	}
	m = press(t, m, down, left, left) // строка одна: ↓ ничего не меняет
	if m.emph != emphRoads || m.pick.row != 0 {
		t.Errorf("left left: emph %d row %d", m.emph, m.pick.row)
	}
	m = press(t, m, esc)
	if m.pick.on || !strings.Contains(ansi.Strip(m.render()), "roads") {
		t.Errorf("esc: pick %+v", m.pick)
	}
	if n := newModel(settings{Emph: emphRoads}, nil); n.emph != emphRoads {
		t.Errorf("restart: emph %d", n.emph)
	}
	if n := newModel(settings{Emph: 7}, nil); n.emph != emphRoads {
		t.Errorf("broken setting: emph %d", n.emph)
	}
}

// R — режим и источник: ←→ — режим, ↓ — строка source; другая клавиша закрывает выбор и работает; выбор запоминается.
func TestModePick(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if n := sized(settings{}, 120, 35); n.mode != modeMap { // впервые — просто карта
		t.Fatalf("default mode %d", n.mode)
	}
	m := sized(settings{Mode: "hybrid"}, 120, 35)
	m = press(t, m, key('r'), right)
	if m.mode != modeMap {
		t.Errorf("map mode: %d", m.mode)
	}
	m = press(t, m, down)
	if m.pick.row != 1 {
		t.Errorf("row %d", m.pick.row)
	}
	m = press(t, m, right) // esri → sentinel
	if imageryNames[m.imagery] != "sentinel" || m.mode != modeMap {
		t.Errorf("source: %d mode %d", m.imagery, m.mode)
	}
	if out := ansi.Strip(m.render()); !strings.Contains(out, "esri") || !strings.Contains(out, "sentinel") {
		t.Error("source row not drawn")
	}
	m = press(t, m, right) // по кругу — снова esri
	if imageryNames[m.imagery] != "esri" {
		t.Errorf("wrap: %d", m.imagery)
	}
	m = press(t, m, key('e')) // к акценту
	if m.pick.sec != secEmph || m.pick.row != 0 {
		t.Errorf("e: %+v", m.pick)
	}
	m = press(t, m, key('v')) // другая клавиша — выход и меню V
	if m.pick.on || m.menu != menuPanels {
		t.Errorf("v: pick %+v menu %v", m.pick, m.menu)
	}
	if s, _ := loadSettings(); s.Mode != "map" {
		t.Errorf("not saved: %+v", s)
	}
	if n := newModel(settings{Mode: "satellite"}, nil); n.mode != modeSatellite {
		t.Errorf("restart: mode %d", n.mode)
	}
}

// Верхний блок спрятан — выбор в окне поверх карты.
func TestPickBox(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := sized(settings{HideTop: true}, 120, 35)
	m = press(t, m, key('r'))
	out := ansi.Strip(m.render())
	if !strings.Contains(out, "mode") || !strings.Contains(out, "satellite") || !strings.Contains(out, "esri") {
		t.Errorf("no box:\n%s", out)
	}
}

// Меню N: тропы и вершины прячутся на самих тайлах — тайлы
// перерисовываются, меню остаётся открытым.
func TestHidePathsPeaks(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := sized(settings{}, 120, 35)
	style := m.tiles.style
	m = press(t, m, key('n'), key('p'), key('e'))
	if lk := m.look(); !lk.noPaths || !lk.noPeaks || m.menu != menuNames || m.tiles.style == style {
		t.Fatalf("n p e: look %+v, menu %v, restyled %v", lk, m.menu, m.tiles.style != style)
	}
	style = m.tiles.style
	m = press(t, m, key('s')) // подписи улиц — тайлы не трогаем
	if m.tiles.style != style {
		t.Error("street names restyled tiles")
	}
}
