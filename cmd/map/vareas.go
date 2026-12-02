package main

import (
	"image"
	"image/color"
	"sync"
)

// Площади земли (слой landuse): заливка цветом theme.MapArea и, с зума
// PatternZoom, узор поверх неё. Узоры — картинки размером с тайл, сетка
// узора делит TileSize без остатка: на стыке тайлов узор не сбивается.

// PatternZoom — с какого зума рисуются узоры (мельче — просто заливка).
const PatternZoom = 13

// areaOrder — порядок заливки снизу вверх: широкое и бледное (город,
// поля) — под зеленью, мелкое и яркое (площадки, кладбища) — сверху.
var areaOrder = []string{
	"airport", "residential", "commercial", "industrial", "civic", "military", "quarry",
	"farmland", "orchard", "allotments", "grass", "park", "scrub", "forest",
	"cemetery", "pitch", "sand", "rock", "glacier", "wetland", "apron", "runway", "platform",
}

// areaOver — виды, которые рисуются поверх воды (areas с over).
var areaOver = []string{"pier", "dam"}

// areaMarks — узор вида площади.
var areaMarks = map[string]string{
	"scrub":      "dots",
	"orchard":    "grid",
	"allotments": "grid",
	"cemetery":   "cross",
	"wetland":    "reeds",
	"rock":       "dots",
	"quarry":     "hatch",
	"military":   "hatch",
}

// areaEdges — виды, у которых с зума EdgeZoom обведён край цветом узора:
// у площадок — как разметка.
var areaEdges = map[string]bool{"pitch": true, "military": true}

// EdgeZoom — с какого зума обводятся края площадок.
const EdgeZoom = 15

// markPixels — пиксели узора name внутри клетки size×size: узор
// повторяется клетками, в каждом втором ряду клеток — со сдвигом на
// полклетки, чтобы не было «строя».
func markPixels(name string) (size int, px [][2]int, shift bool) {
	switch name {
	case "dots": // редкие точки: кусты, камни
		return 8, [][2]int{{0, 0}}, true
	case "grid": // ровные ряды точек: сады, огороды
		return 6, [][2]int{{0, 0}}, false
	case "cross": // крестики
		return 16, [][2]int{{2, 0}, {2, 1}, {2, 2}, {2, 3}, {2, 4}, {1, 1}, {3, 1}}, true
	case "reeds": // короткие штрихи с «травинкой»: болото
		return 16, [][2]int{{0, 3}, {1, 3}, {2, 3}, {3, 3}, {4, 3}, {5, 3}, {2, 2}, {2, 1}, {4, 2}}, true
	case "hatch": // косая штриховка
		var p [][2]int
		for i := range 8 {
			p = append(p, [2]int{i, 7 - i})
		}
		return 8, p, false
	}
	return 0, nil, false
}

// patternCache — готовые картинки узоров по имени и цвету.
var (
	patternCache = map[patternKey]*image.NRGBA{}
	patternMu    sync.Mutex
)

type patternKey struct {
	name string
	c    color.NRGBA
}

// pattern — узор name цветом c на картинке TileSize×TileSize (прозрачной
// между пикселями узора). Тайлы рисуются в нескольких горутинах сразу —
// кеш под patternMu.
func pattern(name string, c color.Color) *image.NRGBA {
	key := patternKey{name, color.NRGBAModel.Convert(c).(color.NRGBA)}
	patternMu.Lock()
	defer patternMu.Unlock()
	if img, ok := patternCache[key]; ok {
		return img
	}
	img := image.NewNRGBA(image.Rect(0, 0, TileSize, TileSize))
	size, px, shift := markPixels(name)
	if size > 0 {
		for cy := 0; cy < TileSize/size; cy++ {
			dx := 0
			if shift && cy%2 == 1 {
				dx = size / 2
			}
			for cx := 0; cx < TileSize/size; cx++ {
				for _, p := range px {
					img.SetNRGBA((cx*size+dx+p[0])%TileSize, cy*size+p[1], key.c)
				}
			}
		}
	}
	patternCache[key] = img
	return img
}

// areas — площади земли слоя l: заливка, узоры, края площадок; over —
// те, что поверх воды (пирсы, плотины), иначе — остальные.
func (p *painter) areas(l layer, over bool) {
	order := areaOrder
	if over {
		order = areaOver
	}
	for _, kind := range order {
		a := p.s.c.Areas[kind]
		is := func(f feature) bool { return f.str("kind") == kind }
		p.fill(l, is, a.Fill)
		if m := areaMarks[kind]; m != "" && a.Mark != nil && p.s.zoom >= PatternZoom {
			p.fillWith(l, is, pattern(m, a.Mark))
		}
		if areaEdges[kind] && a.Mark != nil && p.s.zoom >= EdgeZoom {
			p.stroke(p.rings(l, is), a.Mark, 0.8, 0, 0)
		}
	}
}

// Заповедники и нацпарки — пунктиром по краю, без заливки.
const (
	ReserveW    = 1.0
	ReserveDash = 4.0
	ReserveGap  = 3.0
)

// reserves — края заповедников слоя l.
func (p *painter) reserves(l layer) {
	c := p.s.c.Areas["reserve"].Mark
	p.stroke(p.rings(l, func(f feature) bool { return f.str("kind") == "reserve" }), c, ReserveW, ReserveDash, ReserveGap)
}
