package main

import (
	"image"
	"testing"

	"magicos/internal/theme"
)

// Замеры отрисовки объектов на большом кадре: одна точка — доли
// миллисекунды (слой — только вокруг фигур), зона на весь кадр — заливка.
func BenchmarkDrawObjects(b *testing.B) {
	st := theme.New(true)
	img := image.NewNRGBA(image.Rect(0, 0, 2400, 1400))
	v := view{Lat: 44.6, Lon: 33.5, Zoom: 15}
	s := drawSnap{objs: []object{{ID: 1, Kind: kindPoint, Pts: []lonLat{{33.501, 44.6}}}}, sel: 1}
	for b.Loop() {
		drawObjects(img, st, v, 1.2, s)
	}
}

func BenchmarkDrawBigZone(b *testing.B) {
	st := theme.New(true)
	img := image.NewNRGBA(image.Rect(0, 0, 2400, 1400))
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255 // под зоной — карта
	}
	v := view{Lat: 44.6, Lon: 33.5, Zoom: 15}
	z := object{ID: 1, Kind: kindZone, Style: objStyle{Fill: 25}, Parts: [][][]lonLat{{{{33.4, 44.5}, {33.6, 44.5}, {33.6, 44.7}, {33.4, 44.7}}}}}
	s := drawSnap{objs: []object{z}, sel: 1}
	for b.Loop() {
		drawObjects(img, st, v, 1.2, s)
	}
}
