package main

import (
	"image"
	"math"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// dragFrameSrc — кадр большого монитора: сплошь тайлы, выделенная зона из
// 200 вершин (заливка, штриховка, ручки вершин) — её тащат за вершину.
func dragFrameSrc() (theme.Styles, view, mapSrc) {
	st := theme.New(true)
	v := view{Lat: 44.6, Lon: 33.5, Zoom: 15}
	tile := image.NewNRGBA(image.Rect(0, 0, TileSize, TileSize))
	for i := range tile.Pix {
		tile.Pix[i] = uint8(i)
	}
	var ring []lonLat
	for i := range 200 {
		a := float64(i) / 200 * 2 * math.Pi
		ring = append(ring, lonLat{33.5 + 0.01*math.Cos(a), 44.6 + 0.007*math.Sin(a)})
	}
	z := object{ID: 1, Kind: kindZone, Style: objStyle{Fill: 25, Hatch: true}, Parts: [][][]lonLat{{ring}}}
	at := vref{0, 0, 3}
	s := drawSnap{objs: []object{z}, sel: 1, mids: true, vsel: &at}
	return st, v, mapSrc{get: func(tileKey) *image.NRGBA { return tile }, draw: s}
}

// Кадр 2400×1408 при перетаскивании вершины — с передачей через общую
// память: около 10 мс (02.12.2026) — не он тормозит.
func BenchmarkFrameDrag(b *testing.B) {
	st, v, src := dragFrameSrc()
	f := frame{cols: 240, rows: 64, v: v, id: FirstFrame + 1000}
	for b.Loop() {
		buildFrame(st, f, 10, 22, true, src)
	}
}

// Тащат вершину: кадры — не чаще DragFrame; лишний — отложен, и после
// паузы рисуется последнее положение.
func TestVertexDragFrameRate(t *testing.T) {
	m := zoneModel(t)
	w, h := m.mapPx()
	x0, y0 := termPx(m, w/2-100, h/2-100)
	m = upd(m, tea.MouseClickMsg{X: x0, Y: y0, Button: tea.MouseLeft})
	if !m.vdrag {
		t.Fatal("not dragging a vertex")
	}
	if m.gfx.pending.id != 0 {
		m = deliver(t, m)
	}
	m = upd(m, tea.MouseMotionMsg{X: x0 + 20, Y: y0, Button: tea.MouseLeft})
	if m.gfx.pending.id == 0 && !m.gfx.waiting {
		t.Fatal("no frame for the move")
	}
	if m.gfx.pending.id != 0 {
		m = deliver(t, m) // этот — сразу (прошлый был давно)
	}
	m = upd(m, tea.MouseMotionMsg{X: x0 + 40, Y: y0, Button: tea.MouseLeft})
	if m.gfx.pending.id != 0 || !m.gfx.waiting {
		t.Fatalf("frame too soon: pending %d waiting %v", m.gfx.pending.id, m.gfx.waiting)
	}
	time.Sleep(DragFrame)
	m = upd(m, frameTickMsg{})
	if m.gfx.pending.id == 0 || m.gfx.waiting {
		t.Fatal("postponed frame not started")
	}
}
