package main

import (
	"fmt"

	tea "charm.land/bubbletea/v2"
	"image"
	"image/color"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// at — пиксель картинки в точке (x, y) поля макета 120×100.
func at(img *image.NRGBA, x, y float64) color.NRGBA {
	ch := img.Rect.Dy() / antRows
	k, ox, oy := fit(img.Rect.Dx(), antHeight(ch))
	return img.NRGBAAt(int(ox+x*k), int(oy+y*k))
}

func pic(k kind, lvl int, glow float64) *image.NRGBA {
	return antennaImage(antSpec{kind: k, lvl: lvl, glow: glow, w: antCols(10, 21) * 10, ch: 21, theme: theme.New(true)})
}

func same(a color.NRGBA, b color.Color) bool {
	r, g, bb, _ := b.RGBA()
	return a.A == 0xFF && a.R == uint8(r>>8) && a.G == uint8(g>>8) && a.B == uint8(bb>>8)
}

func TestAntennaImage(t *testing.T) {
	st := theme.New(true)
	green, red, coral := st.Color(theme.Active), st.Color(theme.Off), st.Color(theme.Error)
	dark := st.Faint(st.Gray[2])

	// Подключено, 3 дуги из 4: излучатель-квадрат, дуги 1–3 зелёные, 4-я тёмная.
	img := pic(kConnected, 3, 1)
	if !same(at(img, 60, 26), green) {
		t.Errorf("emitter: %v", at(img, 60, 26))
	}
	for i, r := range []float64{9, 16, 23, 30} {
		want := green
		if i == 3 {
			want = dark
		}
		if px := at(img, 60+r, 26); !same(px, want) {
			t.Errorf("right arc %d: %v", i+1, px)
		}
		if px := at(img, 60-r, 26); !same(px, want) {
			t.Errorf("left arc %d: %v", i+1, px)
		}
	}
	if !same(at(img, 48.4, 84), green) { // левая нога у земли
		t.Errorf("leg: %v", at(img, 48.4, 84))
	}

	// Выключено: крест вместо квадрата (центр креста — цвет, угол квадрата — пусто), дуг нет.
	img = pic(kOff, 0, 1)
	if !same(at(img, 60, 26), red) {
		t.Errorf("off emitter: %v", at(img, 60, 26))
	}
	if at(img, 60, 23.3).A != 0 { // верх квадрата: у креста там пусто
		t.Errorf("off: square drawn: %v", at(img, 60, 23.3))
	}
	if at(img, 90, 26).A != 0 {
		t.Errorf("off: arc drawn")
	}

	// Ошибка: «!» коралловым, дуг нет.
	img = pic(kFailed, 0, 1)
	if !same(at(img, 60, 20), coral) || !same(at(img, 60, 27.6), coral) || at(img, 90, 26).A != 0 {
		t.Errorf("error: bar %v dot %v arc %v", at(img, 60, 20), at(img, 60, 27.6), at(img, 90, 26))
	}

	// Подключение: дуги тёмные, мачта в тусклом кадре — тусклее.
	img = pic(kConnecting, 0, pulseLow)
	if !same(at(img, 90, 26), dark) {
		t.Errorf("connecting arcs: %v", at(img, 90, 26))
	}
	if want := theme.Mix(st.Bg, st.Color(theme.Progress), pulseLow); !same(at(img, 60, 26), want) {
		t.Errorf("dim mast: %v, want %v", at(img, 60, 26), want)
	}
}

func TestGlow(t *testing.T) {
	if glowOf(0) != pulseLow || glowOf(pulseFrames-1) != 1 {
		t.Fatal("glow range")
	}
	start := time.UnixMilli(1_600_000_000_000) // кратно периоду
	if glowAt(start) != pulseFrames-1 || glowAt(start.Add(pulsePeriod/2)) != 0 {
		t.Fatalf("glowAt: %d %d", glowAt(start), glowAt(start.Add(pulsePeriod/2)))
	}
}

// deliver выполняет команду sync и отдаёт результат антенне, как это
// делает Bubble Tea: сначала печатает, потом присылает сообщение.
func deliver(t *testing.T, a *antenna, cmd tea.Cmd) antPayload {
	t.Helper()
	if cmd == nil {
		t.Fatal("nothing to send")
	}
	raw, ok := cmd().(tea.RawMsg)
	if !ok {
		t.Fatal("sync must produce tea.Raw")
	}
	a.delivered(raw)
	return raw.Msg.(antPayload)
}

// У каждой картинки свой номер; номер появляется в кадре только после
// того, как картинка ушла в терминал.
func TestAntennaSync(t *testing.T) {
	a := &antenna{graphics: true, cw: 10, ch: 20}
	a.reset()
	st := theme.New(true)
	now := time.UnixMilli(0)
	conn := status{kind: kConnected}
	d := diag{RSSI: -60, HasRSSI: true}

	if v := a.view(st, conn, d, true, now); v.graphics {
		t.Fatal("placeholders before any picture was sent")
	}
	cmd := a.sync(st, conn, d, true)
	if a.sync(st, conn, d, true) != nil {
		t.Fatal("asked to send the same picture twice while in flight")
	}
	p := deliver(t, a, cmd)
	if len(p.ids) != 1 || strings.Count(p.data, "U=1,i=") != 1 {
		t.Fatalf("first: %+v", p.ids)
	}
	green := a.view(st, conn, d, true, now)
	if !green.graphics || green.id != p.ids[0] {
		t.Fatalf("view: %+v", green)
	}

	d.RSSI = -61 // тот же уровень (good) — та же картинка
	if a.sync(st, conn, d, true) != nil {
		t.Fatal("resent on same level")
	}

	// Выключили: новая картинка — новый номер. Пока она в пути, в кадре
	// прежняя; дошла — в кадре новый номер (строки меняются — kitty
	// перерисует их, а не оставит старую вышку).
	off := status{kind: kOff}
	cmd = a.sync(st, off, d, false)
	if v := a.view(st, off, d, false, now); v.id != green.id {
		t.Fatal("new id shown before its picture was sent")
	}
	p = deliver(t, a, cmd)
	red := a.view(st, off, d, false, now)
	if red.id == green.id || red.id != p.ids[0] {
		t.Fatalf("off must get its own id: green %d red %d", green.id, red.id)
	}
	// Снова подключились — картинка уже есть, передавать не нужно.
	if a.sync(st, conn, d, true) != nil || a.view(st, conn, d, true, now).id != green.id {
		t.Fatal("known picture sent again")
	}

	// Подключение — все кадры пульсации сразу, один раз, у каждого свой номер.
	cing := status{kind: kConnecting}
	p = deliver(t, a, a.sync(st, cing, diag{}, false))
	if len(p.ids) != pulseFrames {
		t.Fatalf("frames: %d", len(p.ids))
	}
	if a.sync(st, cing, diag{}, false) != nil {
		t.Fatal("frames resent")
	}
	f0, f1 := a.view(st, cing, diag{}, false, now), a.view(st, cing, diag{}, false, now.Add(pulsePeriod/2))
	if f0.id == f1.id || !f0.graphics {
		t.Fatalf("pulse frames share an id: %d", f0.id)
	}

	a.cw = 20 // шрифт стал крупнее — картинки другие
	if a.sync(st, conn, d, true) == nil {
		t.Fatal("cell size change not sent")
	}
	if !strings.Contains(a.forget(), fmt.Sprintf("i=%d,", green.id)) {
		t.Fatal("forget")
	}

	// Без графики — ничего не передаём.
	b := &antenna{}
	b.reset()
	if b.sync(st, conn, d, true) != nil {
		t.Fatal("sent without graphics")
	}
}

// С графикой ячейка — заполнители, строки не шире окна.
func TestRenderWithGraphics(t *testing.T) {
	s := derive(snap("connected"), nil)
	out := render(screen{st: theme.New(true), now: time.UnixMilli(0), s: s, width: 120, radio: true,
		av: antView{graphics: true, id: antID}, list: listInput{s: s}})
	for i, l := range strings.Split(out, "\n") {
		if w := ansi.StringWidth(l); w > blockW {
			t.Errorf("line %d is %d wide", i, w)
		}
	}
	if n := strings.Count(out, "\U0010EEEE"); n != antColsDefault*antRows {
		t.Errorf("placeholders: %d, want %d", n, antColsDefault*antRows)
	}
	if !strings.Contains(out, "\x1b[38;2;161;126;0m") { // цвет = номер картинки 0xA17E00
		t.Error("placeholder color is not the image id")
	}
}

// Антенна стоит на нижнем краю ячейки и занимает всю высоту; земли нет.
func TestAntennaFills(t *testing.T) {
	img := pic(kConnected, 4, 1)
	w, h := img.Rect.Dx(), img.Rect.Dy()
	rowHas := func(img *image.NRGBA, y int) (n int) {
		for x := range w {
			if img.NRGBAAt(x, y).A > 0x80 {
				n++
			}
		}
		return n
	}
	bottom := h - 1 // нижний ряд — только ноги
	if n := rowHas(img, bottom); n == 0 || n > w/4 {
		t.Errorf("legs on the bottom row: %d pixels", n)
	}
	top := 0
	for top < h && rowHas(img, top) == 0 {
		top++
	}
	if top > 2 {
		t.Errorf("empty rows on top: %d", top)
	}
	// Без дуг мачта на том же месте: картинка не прыгает при выключении.
	if off := pic(kOff, 0, 1); rowHas(off, bottom) != rowHas(img, bottom) {
		t.Error("mast moved when arcs are gone")
	}
}

// Ширина ячейки — по размеру знака: воздух по бокам — от antPad знаков,
// но меньше antPad+1.
func TestAntCols(t *testing.T) {
	for _, c := range []struct{ cw, ch int }{{9, 19}, {10, 21}, {18, 38}, {8, 20}, {12, 22}} {
		n := antCols(c.cw, c.ch)
		w := n * c.cw
		k, _, oy := fit(w, antHeight(c.ch))
		spare := (float64(w) - (fieldX1-fieldX0)*k) / 2 // с каждой стороны
		if spare < float64(antPad*c.cw)-0.01 || spare >= float64((antPad+1)*c.cw) || oy+fieldY0*k > 1 {
			t.Errorf("cell %dx%d: %d cols, spare %.1fpx, top gap %.1fpx", c.cw, c.ch, n, spare, oy+fieldY0*k)
		}
	}
	if antCols(0, 0) != antColsDefault {
		t.Error("unknown cell size")
	}
}

// Сценарий бага: подключено, выключили — в кадре должна оказаться другая
// картинка (другой номер в заполнителях), с первого же раза.
func TestAntennaFollowsPowerOff(t *testing.T) {
	m := newModel(&fake{})
	m.ant = &antenna{graphics: true, cw: 10, ch: 20}
	m.ant.reset()
	// feed — сообщение в модель и все её команды, как в Bubble Tea:
	// tea.Raw печатается и приходит обратно в Update.
	var feed func(msg tea.Msg)
	feed = func(msg tea.Msg) {
		mm, cmd := m.Update(msg)
		m = mm.(model)
		var run func(c tea.Cmd)
		run = func(c tea.Cmd) {
			if c == nil {
				return
			}
			done := make(chan tea.Msg, 1)
			go func() { done <- c() }()
			select {
			case out := <-done:
				switch out := out.(type) {
				case tea.BatchMsg:
					for _, c := range out {
						run(c)
					}
				case tea.RawMsg:
					feed(out)
				}
			case <-time.After(50 * time.Millisecond): // таймеры и ожидание снимка — не ждём
			}
		}
		run(cmd)
	}
	idIn := func() string {
		re := regexp.MustCompile("\x1b\\[38;2;([0-9;]+)m\U0010EEEE")
		got := re.FindStringSubmatch(m.View().Content)
		if got == nil {
			t.Fatal("no placeholders in the frame")
		}
		return got[1]
	}
	feed(stateMsg{snap: snap("connected")})
	feed(diagMsg{dev: snap("connected").Devices[0].Path, d: diag{RSSI: -50, HasRSSI: true}})
	before := idIn()
	feed(stateMsg{snap: offSnap()})
	if after := idIn(); after == before {
		t.Fatalf("antenna stayed the same after turning off: %s", after)
	}
}
