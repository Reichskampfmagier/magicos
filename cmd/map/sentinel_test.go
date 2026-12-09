package main

import (
	"fmt"
	"image/color"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Каталог: сцены по дням, у одного дня — меньшая облачность, новые первыми;
// сцены без облачности пропускаются.
func TestParseScenes(t *testing.T) {
	b := []byte(`{"features":[
		{"properties":{"datetime":"2025-11-01T08:48:00Z","eo:cloud_cover":40.5}},
		{"properties":{"datetime":"2025-11-26T08:47:43Z","eo:cloud_cover":60.8}},
		{"properties":{"datetime":"2025-11-01T08:48:03Z","eo:cloud_cover":0.2}},
		{"properties":{"datetime":"2025-10-20T08:48:03Z"}}]}`)
	sc, err := parseScenes(b)
	want := []scene{{"2025-11-26", 60.8}, {"2025-11-01", 0.2}}
	if err != nil || len(sc) != 2 || sc[0] != want[0] || sc[1] != want[1] {
		t.Errorf("%v %v", sc, err)
	}
}

// Дата: выбранная остаётся, пока она над точкой и не облачнее порога;
// иначе — самая новая подходящая; нет такой — «no clear scenes».
func TestPickS2Date(t *testing.T) {
	m := kittyModel(120, 35)
	m.keys.Sentinel = "id"
	m.s2.scenes = []scene{{"2025-11-26", 60}, {"2025-11-16", 20}, {"2025-11-01", 0.2}}
	m = m.pickS2Date()
	if m.s2.date != "2025-11-16" || m.s2.im == nil || m.s2.im.err != nil {
		t.Fatalf("newest clear: %q %+v", m.s2.date, m.s2.im)
	}
	m.s2.date = "2025-11-01"
	if m = m.pickS2Date(); m.s2.date != "2025-11-01" {
		t.Errorf("kept: %q", m.s2.date)
	}
	m.set.CloudMax = 10
	m.s2.date = "2025-11-16"
	if m = m.pickS2Date(); m.s2.date != "2025-11-01" {
		t.Errorf("threshold: %q", m.s2.date)
	}
	m.s2.scenes = []scene{{"2025-11-26", 60}}
	if m = m.pickS2Date(); m.s2.date != "" || m.s2.im.err != errNoScenes {
		t.Errorf("none: %q %v", m.s2.date, m.s2.im.err)
	}
}

// Тайл Sentinel: WMTS на дату, ID — в пути адреса, номер тайла — на месте.
func TestSentinelURL(t *testing.T) {
	im := newSentinel("abc-123", "2025-11-01", nil)
	u := tileURL(im.tmpl, tileKey{12, 2429, 1479})
	for _, part := range []string{S2WMTS + "abc-123?", "LAYER=TRUE-COLOR-S2L2A", "TIME=2025-11-01", "SHOWLOGO=false",
		"TILEMATRIXSET=PopularWebMercator256", "TILEMATRIX=12&TILECOL=2429&TILEROW=1479"} {
		if !strings.Contains(u, part) {
			t.Errorf("no %q in %s", part, u)
		}
	}
	if newSentinel("", "2025-11-01", nil).err != errNoKey || newSentinel("id", "", nil).err != errNoScenes {
		t.Error("errors")
	}
}

// Ошибка OGC приходит XML — её текст, а не «not an image».
func TestServiceError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<?xml version='1.0'?><ServiceExceptionReport><ServiceException code="x">Configuration not found</ServiceException></ServiceExceptionReport>`))
	}))
	defer srv.Close()
	im := &imagery{tmpl: srv.URL + "/{z}/{x}/{y}", client: srv.Client()}
	if r := im.fetch(tileKey{1, 0, 0}); r.err == nil || r.err.Error() != "Configuration not found" {
		t.Errorf("%v", r.err)
	}
}

// Строка imagery у Sentinel: нет ID — «no key»; ждём каталог — мигает;
// нет снимков — оранжевый ровный; подпись — Copernicus с годом снимка.
func TestSentinelState(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := kittyModel(160, 35) // блок image виден
	m = press(t, m, key('r'), left, down, right, esc)
	if !m.sentinelOn() {
		t.Fatal("not sentinel")
	}
	if s, n := m.imageryState(); s != theme.Paused || n != "no key" {
		t.Errorf("no key: %v %q", s, n)
	}
	m.keys.Sentinel = "id"
	m.s2.busy = true
	if s, n := m.imageryState(); s != theme.Progress || n != "searching" {
		t.Errorf("busy: %v %q", s, n)
	}
	m.s2.busy = false
	m.s2.scenes = []scene{{"2024-06-01", 90}}
	m = m.pickS2Date()
	if s, n := m.imageryState(); s != theme.Paused || n != "no clear scenes" {
		t.Errorf("cloudy: %v %q", s, n)
	}
	m.s2.scenes = []scene{{"2024-06-01", 5}}
	m = m.pickS2Date()
	if a := m.attribution(); !strings.Contains(a, "Copernicus Sentinel data 2024") || !strings.Contains(a, Attribution) {
		t.Errorf("attribution %q", a)
	}
	if out := ansi.Strip(m.render()); !strings.Contains(out, "5% scene") {
		t.Error("clouds not shown")
	}
}

// S у Sentinel: строка date — ←→ по снимкам не облачнее порога (← старше,
// по краям упор); строка clouds — порог шагом CloudStep, новый порог —
// самый новый подходящий снимок; шкала — до порога, с меткой снимка. У
// Esri S выбирать нечего.
func TestS2Pick(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := kittyModel(160, 35)
	if m = press(t, m, key('s')); m.pick.on {
		t.Error("esri: nothing to pick")
	}
	m = press(t, m, key('r'), left, down, right, esc)
	m.keys.Sentinel = "id"
	m.s2.scenes = []scene{{"2026-11-26", 56}, {"2026-11-08", 12}, {"2026-11-01", 0.2}, {"2026-10-20", 25}}
	m = m.pickS2Date()
	if m.s2.date != "2026-11-08" {
		t.Fatalf("start %q", m.s2.date)
	}
	m = press(t, m, key('s'), left)
	if m.s2.date != "2026-11-01" {
		t.Errorf("older: %q", m.s2.date)
	}
	m = press(t, m, left, left, left)
	if m.s2.date != "2026-10-20" {
		t.Errorf("oldest: %q", m.s2.date)
	}
	m = press(t, m, right)
	if m.s2.date != "2026-11-01" {
		t.Errorf("newer: %q", m.s2.date)
	}
	m = press(t, m, down) // курсор — у строки clouds, а не source
	if m.pickLead(secImage, 2) == " " || m.pickLead(secImage, 1) != " " {
		t.Error("cursor not on clouds")
	}
	m = press(t, m, right, right, right) // порог 60 — новее подходящий
	if m.cloudMax() != 60 || m.s2.date != "2026-11-26" {
		t.Errorf("threshold 60: %d %q", m.cloudMax(), m.s2.date)
	}
	for range 10 {
		m = press(t, m, left)
	}
	if m.cloudMax() != CloudStep || m.s2.date != "2026-11-01" {
		t.Errorf("threshold min: %d %q", m.cloudMax(), m.s2.date)
	}
	if m.set.CloudMax != CloudStep { // в файл — saveSet, как у остальных настроек
		t.Errorf("not in settings: %d", m.set.CloudMax)
	}
	// Шкала (без графики — знаками): 12 % — две зелёные ячейки, до 30 % —
	// оранжевая, дальше тусклые.
	st := theme.New(true)
	m.gfx.state = gfxNone
	bar := m.cloudBar(st, 30, 12)
	if ansi.Strip(bar) != "▕▬▬▬▬▬▬▬▬▬▬▏ ≤30%  12% scene" {
		t.Errorf("bar %q", ansi.Strip(bar))
	}
	green := lipgloss.NewStyle().Foreground(st.Color(theme.Active)).Render("▬")
	orange := lipgloss.NewStyle().Foreground(st.Color(theme.Paused)).Render("▬")
	dim := st.Dim.Render("▬")
	if want := green + green + orange + strings.Repeat(dim, 7); !strings.Contains(bar, want) {
		t.Errorf("colors: %q", bar)
	}
	// Картинка: те же цвета ячеек, рамка цветом линий.
	img := cloudBarImage(st, 2, 3, 10, 20)
	if img.Rect.Dx() != cloudBarCols*10 || img.Rect.Dy() != 20 {
		t.Errorf("size %v", img.Rect)
	}
	has := map[string]bool{}
	for y := range 20 {
		for x := range cloudBarCols * 10 {
			has[fmt.Sprint(img.NRGBAAt(x, y))] = true
		}
	}
	for name, c := range map[string]color.Color{"green": st.Color(theme.Active), "orange": st.Color(theme.Paused), "dim": st.Gray[0], "frame": st.Line} {
		if !has[fmt.Sprint(color.NRGBAModel.Convert(c))] {
			t.Errorf("no %s in the image", name)
		}
	}
}
