package main

import (
	"fmt"
	"image"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"

	"magicos/internal/theme"
)

// upd — сообщение в модель; команды не выполняются.
func upd(m model, msg tea.Msg) model {
	mm, _ := m.Update(msg)
	return mm.(model)
}

// kittyModel — окно w×h в терминале, который умеет картинки (клетка 10×20).
func kittyModel(w, h int) model {
	m := sized(settings{}, w, h)
	m = upd(m, uv.CellSizeEvent{Width: 10, Height: 20})
	m = upd(m, uv.KittyGraphicsEvent{Options: kitty.Options{ID: QueryID}, Payload: []byte("OK")})
	return upd(m, uv.PrimaryDeviceAttributesEvent{62, 22})
}

// deliver — нарисовать кадр в пути и отдать его модели, как будто он
// дошёл до терминала.
func deliver(t *testing.T, m model) model {
	t.Helper()
	f := m.gfx.pending
	if f.id == 0 {
		t.Fatal("no frame on the way")
	}
	return upd(m, buildFrame(m.st, f, m.gfx.cw, m.gfx.ch, false, noTiles))
}

func TestGfxProbe(t *testing.T) {
	m := kittyModel(120, 35)
	l := m.layout()
	if m.gfx.state != gfxOK || m.gfx.shm {
		t.Fatalf("state %d shm %v", m.gfx.state, m.gfx.shm)
	}
	p := m.gfx.pending
	if p.cols != l.mapW || p.rows != l.mapH {
		t.Fatalf("frame %d×%d, map %d×%d", p.cols, p.rows, l.mapW, l.mapH)
	}
	m = deliver(t, m)
	if m.gfx.shown != p || m.gfx.pending.id != 0 {
		t.Fatalf("shown %+v pending %+v", m.gfx.shown, m.gfx.pending)
	}
	// На месте карты — заполнители этого кадра, строка за строкой (подпись
	// OSM — в самой картинке).
	rows := m.mapRows(m.st, l)
	for r, row := range rows {
		if ansi.Strip(row) != ansi.Strip(theme.PlaceholderCells(p.id, r, 0, l.mapW)) {
			t.Fatalf("row %d is not the image", r)
		}
	}
}

// Терминал без картинок: ответил только на DA1 — или вовсе молчит.
func TestGfxNone(t *testing.T) {
	for name, msg := range map[string]tea.Msg{
		"da1 only": uv.PrimaryDeviceAttributesEvent{1},
		"silent":   gfxTimeoutMsg{},
	} {
		m := upd(sized(settings{}, 120, 35), msg)
		if m.gfx.state != gfxNone || m.gfx.pending.id != 0 {
			t.Errorf("%s: state %d, pending %+v", name, m.gfx.state, m.gfx.pending)
		}
		if !strings.Contains(ansi.Strip(m.render()), "kitty graphics protocol") {
			t.Errorf("%s: no text-mode message", name)
		}
	}
}

// Новый размер или спрятанная панель — новый кадр под новое место. Кадр,
// который дошёл после смены размера, не показывается.
func TestGfxResize(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // V сохраняет настройки — не в настоящий дом
	m := deliver(t, kittyModel(120, 35))
	first := m.gfx.shown

	m = upd(m, tea.WindowSizeMsg{Width: 150, Height: 40})
	stale := m.gfx.pending
	if stale.id == 0 || stale.cols != m.layout().mapW {
		t.Fatalf("resize: pending %+v, map %d wide", stale, m.layout().mapW)
	}
	m = upd(m, tea.WindowSizeMsg{Width: 100, Height: 30}) // пока кадр в пути
	m = deliver(t, m)                                     // дошёл кадр под 150×40
	if m.gfx.shown != first {
		t.Fatalf("stale frame shown: %+v", m.gfx.shown)
	}
	want := m.gfx.pending // и сразу начат кадр под 100×30
	if want.cols != m.layout().mapW || want.rows != m.layout().mapH {
		t.Fatalf("next frame %+v, map %d×%d", want, m.layout().mapW, m.layout().mapH)
	}
	m = deliver(t, m)
	if m.gfx.shown != want {
		t.Fatalf("shown %+v, want %+v", m.gfx.shown, want)
	}

	// Пока новый кадр рисуется, прежний виден в своих клетках, кадр
	// не вылезает за место карты.
	m = upd(m, tea.WindowSizeMsg{Width: 90, Height: 25})
	for i, l := range strings.Split(m.render(), "\n")[:24] {
		if lipgloss.Width(l) != 90 {
			t.Fatalf("line %d is %d wide", i, lipgloss.Width(l))
		}
	}

	// V прятанием панели меняет место карты — новый кадр.
	m = deliver(t, m)
	before := m.gfx.shown
	m = press(t, m, key('v'), key('o'))
	if m.gfx.pending.cols <= before.cols {
		t.Errorf("objects hidden: next frame %+v, before %+v", m.gfx.pending, before)
	}
}

// Меню поверх картинки: справа от меню картинка продолжается со своих
// столбцов, строки — ширины карты.
func TestGfxMenuOverImage(t *testing.T) {
	m := deliver(t, kittyModel(120, 35))
	m.menu = menuPanels
	l := m.layout()
	rows := m.mapRows(m.st, l)
	box := m.menuBox(m.st)
	bw := lipgloss.Width(box[0])
	for r, row := range rows {
		if lipgloss.Width(row) != l.mapW {
			t.Fatalf("row %d is %d wide", r, lipgloss.Width(row))
		}
		if r >= len(box) {
			continue
		}
		tail := ansi.Strip(ansi.TruncateLeft(row, 1+bw, ""))
		if want := ansi.Strip(theme.PlaceholderCells(m.gfx.shown.id, r, 1+bw, l.mapW)); tail != want {
			t.Fatalf("row %d: image after the menu starts at the wrong column", r)
		}
	}
}

// Через общую память: в потоке — только имя объекта, сам объект — в
// /dev/shm, пока его не забрал терминал.
func TestGfxShm(t *testing.T) {
	f := frame{id: FirstFrame + 900, cols: 20, rows: 5}
	msg := buildFrame(theme.New(true), f, 10, 20, true, noTiles)
	raw, ok := msg.(tea.RawMsg)
	if !ok {
		t.Fatalf("got %T %v", msg, msg)
	}
	seq := raw.Msg.(framePayload).seq
	name := theme.ShmName(fmt.Sprintf("img%d", f.id))
	defer theme.RemoveShm(name)
	if !strings.Contains(seq, "t=s") || !strings.Contains(seq, "f=32,s=200,v=100") || len(seq) > 200 {
		t.Errorf("sequence: %q", seq)
	}
	if fi, err := os.Stat("/dev/shm" + name); err != nil || fi.Size() != 200*100*4 {
		t.Errorf("shm object %s: %v", name, err)
	}
}

// noTiles — тайлов в памяти нет.
var noTiles = mapSrc{get: func(tileKey) *image.NRGBA { return nil }}

// Картинка карты: ровно под клетки, прицел красный в центре, где тайлов
// нет — прозрачно.
func TestMapImage(t *testing.T) {
	st := theme.New(true)
	img := mapImage(st, view{Lat: 50.4333, Lon: 30.5167, Zoom: 12}, 60, 30, 10, 20, noTiles)
	if b := img.Bounds(); b.Dx() != 600 || b.Dy() != 600 {
		t.Fatalf("size %v", b)
	}
	red := func(x, y int) bool {
		r, g, _, _ := img.At(x, y).RGBA()
		return r>>8 > g>>8+80
	}
	if !red(300, 300) || !red(300, 300-30) || !red(300+30, 300) {
		t.Errorf("no red crosshair in the centre")
	}
	if red(300, 300-12) {
		t.Errorf("no gap between the centre and the arms")
	}
	if _, _, _, a := img.At(50, 50).RGBA(); a != 0 {
		t.Errorf("no tiles, but not transparent")
	}
	// Подпись OSM — внизу справа, буквами в картинке.
	ink := 0
	for y := 560; y < 600; y++ {
		for x := 300; x < 600; x++ {
			if _, _, _, a := img.At(x, y).RGBA(); a > 0 {
				ink++
			}
		}
	}
	if ink < 100 {
		t.Errorf("no attribution in the corner: %d pixels", ink)
	}
}
