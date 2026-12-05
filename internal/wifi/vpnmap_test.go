package wifi

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/geo"
	"magicos/internal/theme"
)

// Размер, как у карты в окне: 40×10 знаков по 10×22 пикселя.
const testMapW, testMapH, testCh = 400, 220, 22

func testSpec(home, server string, ph mapPhase, lit bool) mapSpec {
	return mapSpec{home: home, server: server, phase: ph, lit: lit, w: testMapW, h: testMapH, ch: testCh,
		theme: theme.New(true)}
}

func sameColor(a, b color.Color) bool {
	if a == nil || b == nil {
		return a == b
	}
	r1, g1, b1, a1 := a.RGBA()
	r2, g2, b2, a2 := b.RGBA()
	return r1 == r2 && g1 == g2 && b1 == b2 && a1 == a2
}

func TestMapFills(t *testing.T) {
	st := theme.New(true)
	for _, tc := range []struct {
		name         string
		spec         mapSpec
		home, server color.Color // nil — не закрашена
	}{
		{"off", testSpec("UA", "NL", mapOff, true), st.Active, nil},
		{"connecting lit", testSpec("UA", "NL", mapConnecting, true), st.Active, st.Progress},
		{"connecting dark", testSpec("UA", "NL", mapConnecting, false), st.Active, nil},
		{"on", testSpec("UA", "NL", mapOn, false), st.Paused, st.Active},
		{"stopping", testSpec("UA", "NL", mapStopping, true), st.Paused, st.Progress},
		{"failed", testSpec("UA", "NL", mapFailed, false), st.Active, st.Palette.Error},
	} {
		f := tc.spec.fills()
		if !sameColor(f["UA"], tc.home) || !sameColor(f["NL"], tc.server) {
			t.Errorf("%s: home %v server %v", tc.name, f["UA"], f["NL"])
		}
	}
	// Сервер в нашей стране — она зелёная.
	if f := testSpec("UA", "UA", mapOn, false).fills(); !sameColor(f["UA"], st.Active) {
		t.Errorf("same country: %v", f["UA"])
	}
	// Страны не знаем — ничего не закрашено.
	if f := testSpec("", "", mapOn, false).fills(); len(f) != 0 {
		t.Errorf("unknown: %v", f)
	}
}

// Без VPN карта смотрит на нашу страну, с VPN — на обе.
func TestMapFocus(t *testing.T) {
	w := func(v mapView) float64 { return v.x1 - v.x0 }
	off := mapFrame(testSpec("UA", "US", mapOff, false).focus(), testMapW, testMapH)
	on := mapFrame(testSpec("UA", "US", mapOn, false).focus(), testMapW, testMapH)
	if w(on) < 3*w(off) {
		t.Errorf("off %.0f° wide, on %.0f°: with VPN the view must take in the US", w(off), w(on))
	}
	for _, ph := range []mapPhase{mapConnecting, mapStopping, mapFailed} {
		if f := testSpec("UA", "US", ph, false).focus(); len(f) != 2 {
			t.Errorf("phase %d: focus %v", ph, f)
		}
	}
	// Без VPN сервера на карте нет: Нью-Йорк за краем.
	s := testSpec("UA", "US", mapOff, false)
	q := mapFrame(s.focus(), s.w, s.h).px(geo.Point{Lon: -74, Lat: 40.7}, s.w, s.h)
	if q.X >= 0 {
		t.Errorf("New York on the home view: %v", q)
	}
}

// mapAt — пиксель картинки в точке lon, lat.
func mapAt(t *testing.T, s mapSpec, img *image.RGBA, lon, lat float32) color.Color {
	t.Helper()
	q := mapFrame(s.focus(), s.w, s.h).px(geo.Point{Lon: lon, Lat: lat}, s.w, s.h)
	if q.X < 0 || q.Y < 0 || int(q.X) >= s.w || int(q.Y) >= s.h {
		t.Fatalf("(%v, %v) off the map: %v", lon, lat, q)
	}
	return img.At(int(q.X), int(q.Y))
}

func TestMapImage(t *testing.T) {
	st := theme.New(true)
	// Включён: Киев оранжевый, Амстердам зелёный, оба на карте.
	s := testSpec("UA", "NL", mapOn, false)
	img := mapImage(s)
	if c := mapAt(t, s, img, 30.52, 50.45); !sameColor(c, st.Paused) {
		t.Errorf("Kyiv: %v", c)
	}
	if c := mapAt(t, s, img, 5.3, 52.2); !sameColor(c, st.Active) {
		t.Errorf("Netherlands: %v", c)
	}
	// Мелкая страна — кружком: центр Люксембурга зелёный, хотя сам он меньше кружка.
	s = testSpec("UA", "LU", mapOn, false)
	img = mapImage(s)
	if c := mapAt(t, s, img, 6.13, 49.6); !sameColor(c, st.Active) {
		t.Errorf("Luxembourg: %v", c)
	}
	// Море прозрачное: под ним фон терминала.
	if c := mapAt(t, s, img, 15.5, 42.5); !sameColor(c, color.RGBA{}) { // посреди Адриатики
		t.Errorf("sea: %v", c)
	}
}

// MAP_PREVIEW=папка go test ./cmd/wifi -run Preview — картинки для глаз.
func TestMapPreview(t *testing.T) {
	dir := os.Getenv("MAP_PREVIEW")
	if dir == "" {
		t.Skip("MAP_PREVIEW not set")
	}
	for name, s := range map[string]mapSpec{
		"off":        testSpec("UA", "NL", mapOff, true),
		"us-off":     testSpec("UA", "US", mapOff, false),
		"connecting": testSpec("UA", "NL", mapConnecting, true),
		"on":         testSpec("UA", "NL", mapOn, false),
		"failed":     testSpec("UA", "NL", mapFailed, false),
		"lu":         testSpec("UA", "LU", mapOn, false),
		"sg":         testSpec("UA", "SG", mapOn, false),
		"us":         testSpec("UA", "US", mapOn, false),
		"nohome":     testSpec("", "", mapOff, false),
	} {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		png.Encode(f, mapImage(s))
		f.Close()
	}
}

// Окно с картой: справа от списка mapRows строк заполнителей, список
// вытянут до высоты карты, линия с вкладками — во всю ширину, подпись
// базы — в строке подсказок под картой.
func TestRenderWithMap(t *testing.T) {
	m := vpnTab(t, vpnFake(), "nl")
	m.width = blockW + mapGap + 40
	in := m.input()
	out := render(screen{st: theme.New(true), now: time.UnixMilli(0), s: m.status(), width: m.width,
		list: in, hints: m.hints(), vpn: m.vpn, mc: mapCell{id: mapID, cols: 40}})
	lines := strings.Split(strings.TrimSuffix(out, theme.Gap()), "\n")
	full := blockW + mapGap + 40
	withMap := 0
	for i, l := range lines {
		if strings.Contains(l, "\U0010EEEE") {
			withMap++
			if n := strings.Count(l, "\U0010EEEE"); n != 40 {
				t.Errorf("line %d: %d placeholders", i, n)
			}
			if w := ansi.StringWidth(l); w != full {
				t.Errorf("line %d is %d wide, want %d", i, w, full)
			}
		}
		if strings.Contains(l, "─ vpn ─") && ansi.StringWidth(l) != full {
			t.Errorf("tab line is %d wide, want %d", ansi.StringWidth(l), full)
		}
	}
	if withMap != mapRows {
		t.Errorf("%d map rows, want %d:\n%s", withMap, mapRows, out)
	}
	last := lines[len(lines)-1]
	if !strings.HasSuffix(ansi.Strip(last), mapCredit) || ansi.StringWidth(last) != full {
		t.Errorf("hint line %q", ansi.Strip(last))
	}
}

// Карта — только на вкладке vpn, без формы добавления и в широком терминале.
func TestMapShown(t *testing.T) {
	m := vpnTab(t, vpnFake(), "nl")
	m.vmap = &vpnMap{graphics: true, cw: 10, ch: 22, where: map[string]string{}, asking: map[string]bool{}, pics: theme.NewPics(mapID)}
	c := m.vmap.cols()
	if c != 40 { // 10 строк по 22 пикселя, ширина к высоте 1.8, знак 10 пикселей
		t.Fatalf("cols %d", c)
	}
	m.width = blockW + mapGap + c
	if !m.mapShown() {
		t.Error("not shown on a wide terminal")
	}
	m.width--
	if m.mapShown() {
		t.Error("shown on a narrow terminal")
	}
	m.width++
	m.vpn.add = &vpnAdd{}
	if m.mapShown() {
		t.Error("shown over the add form")
	}
	m.vpn.add = nil
	m.tab = tabKnown
	if m.mapShown() {
		t.Error("shown on another tab")
	}
	m.vmap.graphics = false
	m.tab = tabVPN
	if m.mapShown() {
		t.Error("shown without graphics")
	}
}

// Фаза карты — по включённому подключению; страна сервера — по его адресу.
func TestMapSpecFromRow(t *testing.T) {
	st := theme.New(true)
	v := &vpnMap{home: "UA", cw: 10, ch: 22, graphics: true, where: map[string]string{"198.51.100.7:51820": "NL"}}
	r := vpnRow{name: "nl", endpoint: "198.51.100.7:51820"}
	for _, tc := range []struct {
		state, op string
		want      mapPhase
	}{
		{"active", "", mapOn},
		{"activating", "", mapConnecting},
		{"inactive", "start", mapConnecting},
		{"deactivating", "", mapStopping},
		{"failed", "", mapFailed},
	} {
		r.state, r.op = tc.state, tc.op
		s := v.spec(st, r, true, time.UnixMilli(0))
		if s.phase != tc.want || s.server != "NL" || s.home != "UA" {
			t.Errorf("%s/%s: phase %d server %q", tc.state, tc.op, s.phase, s.server)
		}
	}
	if s := v.spec(st, vpnRow{}, false, time.UnixMilli(0)); s.phase != mapOff || s.server != "" {
		t.Errorf("no vpn: %+v", s.phase)
	}
	// Мигает — две картинки, обе фазы.
	r.state, r.op = "activating", ""
	if w := v.want(st, r, true); len(w) != 2 || w[0].Key == w[1].Key {
		t.Errorf("connecting: %d pictures", len(w))
	}
	r.state = "active"
	if w := v.want(st, r, true); len(w) != 1 {
		t.Errorf("on: %d pictures", len(w))
	}
}

func TestCountryOf(t *testing.T) {
	if _, err := os.Stat(geo.DBPath); err != nil {
		t.Skip("no database:", geo.DBPath)
	}
	for ep, want := range map[string]string{"8.8.8.8:53": "US", "[2a00:1450:4001::1]:443": "DE", "10.0.0.1:51820": ""} {
		if got := countryOf(ep); got != want {
			t.Errorf("%s: %q, want %q", ep, got, want)
		}
	}
}

// Раскрытие: при появлении карты и при смене вида; отсчёт — когда все
// кадры у терминала; потом — обычная карта. Мигание вид не меняет.
func TestMapReveal(t *testing.T) {
	v := &vpnMap{home: "UA", graphics: true, cw: 10, ch: 22, where: map[string]string{}, asking: map[string]bool{}, pics: theme.NewPics(mapID)}
	st := theme.New(true)
	t0 := time.UnixMilli(1_000_000)
	off := v.spec(st, vpnRow{}, false, t0)
	sendAll := func() {
		if cmd := v.pics.Sync(v.want(st, vpnRow{}, false)); cmd != nil {
			v.pics.Delivered(cmd().(tea.RawMsg))
		}
	}

	v.step(off, true, t0)
	if !v.revealing() || !v.start.IsZero() {
		t.Fatal("no reveal when the map appears")
	}
	if len(v.want(st, vpnRow{}, false)) != mapFrames+1 {
		t.Errorf("want %d pictures", len(v.want(st, vpnRow{}, false)))
	}
	if c := v.view(st, vpnRow{}, false, t0); c.id != 0 {
		t.Error("frames are not at the terminal, but something is shown")
	}
	sendAll()
	v.step(off, true, t0)
	if v.start != t0 {
		t.Fatal("countdown did not start when frames arrived")
	}
	first := v.view(st, vpnRow{}, false, t0).id
	mid := v.view(st, vpnRow{}, false, t0.Add(5*theme.PulseFrame)).id
	if first == 0 || first == mid {
		t.Errorf("frames: %x then %x", first, mid)
	}
	end := t0.Add(mapFrames * theme.PulseFrame)
	v.step(off, true, end)
	if v.revealing() {
		t.Fatal("reveal did not end")
	}
	if c := v.view(st, vpnRow{}, false, end); c.id != v.pics.ID(off.key()) {
		t.Error("after the reveal — not the plain map")
	}

	// Тот же вид (мигание, другая фаза без сервера) — без раскрытия.
	v.step(v.spec(st, vpnRow{name: "x", state: "activating"}, true, end), true, end)
	if v.revealing() {
		t.Error("reveal without a view change")
	}
	// Сервер известен и VPN включается — вид шире: раскрытие заново.
	v.where["1.2.3.4:1"] = "NL"
	on := v.spec(st, vpnRow{name: "x", endpoint: "1.2.3.4:1", state: "activating"}, true, end)
	v.step(on, true, end)
	if !v.revealing() {
		t.Error("no reveal on a new view")
	}
	// Карту скрыли — при новом показе раскрытие с нуля, без прежней карты.
	v.step(on, false, end)
	if v.revealing() || v.pics.Shown() != 0 {
		t.Error("hidden map keeps state")
	}
	v.step(on, true, end)
	if !v.revealing() {
		t.Error("no reveal when the map appears again")
	}
}

// Кадр i — верхние i строк из mapRows, ниже пусто.
func TestRevealBands(t *testing.T) {
	s := testSpec("UA", "NL", mapOn, true)
	s.reveal = 3
	img := mapImage(s)
	band := s.h * 3 / mapFrames
	empty := func(y int) bool {
		for x := range s.w {
			if img.RGBAAt(x, y).A != 0 {
				return false
			}
		}
		return true
	}
	if empty(band-1) || !empty(band) || !empty(s.h-1) {
		t.Errorf("rows %d/%d: %t %t", band-1, band, empty(band-1), empty(band))
	}
}

// MAP_PREVIEW=папка go test ./cmd/wifi -run RevealPreview — кадры раскрытия.
func TestMapRevealPreview(t *testing.T) {
	dir := os.Getenv("MAP_PREVIEW")
	if dir == "" {
		t.Skip("MAP_PREVIEW not set")
	}
	for i := 1; i <= mapFrames; i++ {
		s := testSpec("UA", "NL", mapOn, true)
		s.reveal = i
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("reveal%02d.png", i)))
		if err != nil {
			t.Fatal(err)
		}
		png.Encode(f, mapImage(s))
		f.Close()
	}
}
