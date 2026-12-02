package main

import (
	"image"
	"image/color"
	"math"
)

// Прочее на карте (слой misc, osmmisc.go) и здания. Линии рисуются в
// четыре приёма, каждый на своём месте среди слоёв (renderVector):
//   - на земле — полосы, рулёжки, пирсы, волноломы, плотины: под зданиями;
//   - ограды — стены, заборы, изгороди, обрывы (с зубцами): над зданиями;
//   - паромы — под дорогами;
//   - над всем — ЛЭП и канатные дороги.
// Точки — значки поверх всего: вершины, перевалы, станции, остановки,
// опоры ЛЭП. Подписи к ним — labels.go.

// miscWidths — толщина, штрих и промежуток (на зуме 14) прочих линий.
var miscWidths = map[string][3]float64{
	"runway":      {6, 0, 0},
	"taxiway":     {2, 0, 0},
	"pier":        {2.5, 0, 0},
	"breakwater":  {2, 0, 0},
	"dam":         {2.5, 0, 0},
	"wall":        {0.9, 0, 0},
	"fence":       {0.5, 0, 0},
	"hedge":       {1.2, 0, 0},
	"cliff":       {1, 0, 0},
	"ferry":       {1, 4, 3},
	"power":       {0.6, 0, 0},
	"power_minor": {0.4, 0, 0},
	"aerialway":   {0.8, 0, 0},
}

// Приёмы рисования прочих линий.
var (
	miscGround = []string{"taxiway", "runway", "pier", "breakwater", "dam"}
	miscFences = []string{"fence", "hedge", "wall", "cliff"}
	miscFerry  = []string{"ferry"}
	miscOver   = []string{"power_minor", "power", "aerialway"}
)

// Зумы прочего.
const (
	RunwayMarkZoom = 14 // осевая разметка полосы
	TickZoom       = 15 // зубцы обрыва, опоры канатной дороги
	ShadowZoom     = 16 // тени зданий
)

// misc — прочие линии слоя l из набора kinds.
func (p *painter) misc(l layer, kinds []string) {
	s := p.s
	for _, k := range kinds {
		c := s.c.Misc[k]
		w := miscWidths[k]
		ls := p.lines(l, func(f feature) bool { return f.str("kind") == k })
		if c == nil || len(ls) == 0 {
			continue
		}
		p.stroke(ls, c, w[0], w[1], w[2])
		switch {
		case k == "runway" && s.zoom >= RunwayMarkZoom:
			p.stroke(ls, s.c.Land, 0.4, 3, 3) // осевая разметка
		case k == "cliff" && s.zoom >= TickZoom:
			p.ticks(ls, c, 4, 2.2, false) // зубцы — вниз по склону (справа по линии)
		case k == "aerialway" && s.zoom >= TickZoom:
			p.ticks(ls, c, 40, 1.6, true) // опоры
		}
	}
}

// ticks — поперечные штрихи вдоль линий через step пикселей длиной n (на
// зуме 14): справа по ходу линии или (both) в обе стороны.
func (p *painter) ticks(ls [][][2]float32, c color.Color, step, n float64, both bool) {
	z := newRaster()
	k := float32(widthAt(n, p.s.zoom))
	w := float32(widthAt(0.6, p.s.zoom))
	any := false
	for _, pts := range ls {
		for _, a := range arrowsAlong(pts, float32(step)) {
			nx, ny := -a[3]*k, a[2]*k // вправо по ходу (y вниз)
			from := [2]float32{a[0], a[1]}
			if both {
				from = [2]float32{a[0] - nx, a[1] - ny}
			}
			if strokeLine(z, [][2]float32{from, {a[0] + nx, a[1] + ny}}, w, false) {
				any = true
			}
		}
	}
	if any {
		z.draw(p.img, image.NewUniform(c))
	} else {
		z.draw(p.img, nil)
	}
}

// buildingOrder — здания по видам снизу вверх.
var buildingOrder = []string{"minor", "", "industrial", "public", "religious"}

// Тень здания: смещение вправо-вниз на высоту/ShadowPerPx пикселей (на
// зуме 14), не больше ShadowMax; высота неизвестна — ShadowDefault метров.
const (
	ShadowPerPx   = 10.0
	ShadowMax     = 3.0
	ShadowDefault = 6
)

// buildings — здания слоя l: с ShadowZoom — тени, потом заливка по видам.
func (p *painter) buildings(l layer) {
	s := p.s
	poly := func(f feature) bool { return f.typ == geomPolygon && f.str("kind") == "building" }
	if s.zoom >= ShadowZoom && s.c.Shadow != nil {
		// Тени — по сдвигам, округлённым до полупикселя: одна заливка на сдвиг.
		shift := func(f feature) float32 {
			h, ok := f.num("height")
			if !ok || h <= 0 {
				h = ShadowDefault
			}
			d := widthAt(min(h/ShadowPerPx, ShadowMax), s.zoom)
			return float32(math.Round(d*2) / 2)
		}
		seen := map[float32]bool{}
		for _, f := range l.features {
			if poly(f) {
				seen[shift(f)] = true
			}
		}
		for d := range seen {
			p.fillShift(l, func(f feature) bool { return poly(f) && shift(f) == d }, image.NewUniform(s.c.Shadow), d, d)
		}
	}
	for _, b := range buildingOrder {
		p.fill(l, func(f feature) bool { return poly(f) && f.str("kind_detail") == b }, s.c.Buildings[b])
	}
}

// Значки точек: размер в пикселях (не растёт с зумом — как буквы).
const (
	PeakPx    = 7.0
	StationPx = 7.0
	HaltPx    = 5.0
	StopPx    = 3.5
	TowerPx   = 2.5
)

// points — значки точек слоя l.
func (p *painter) points(l layer) {
	s := p.s
	at := p.at(l)
	byColor := map[color.Color]*raster{}
	var order []color.Color
	shape := func(c color.Color) *raster {
		if z, ok := byColor[c]; ok {
			return z
		}
		z := newRaster()
		byColor[c] = z
		order = append(order, c)
		return z
	}
	for _, f := range l.features {
		if f.typ != geomPoint || len(f.parts) == 0 || len(f.parts[0]) == 0 {
			continue
		}
		k := f.str("kind")
		c := s.c.Misc[k]
		if c == nil {
			continue
		}
		if s.noPeaks && (k == "peak" || k == "saddle") {
			continue
		}
		q := at(f.parts[0][0])
		switch k {
		case "peak":
			triangle(shape(c), q, PeakPx)
		case "saddle":
			diamond(shape(c), q, PeakPx*0.6)
		case "station", "metro":
			// Станция — кружок с тёмной серединой: заметна и на путях.
			disc(shape(c), q, StationPx/2)
			disc(shape(s.c.Casing), q, StationPx/2-1.5)
		case "halt":
			disc(shape(c), q, HaltPx/2)
		case "tram_stop":
			disc(shape(c), q, StopPx/2)
		case "tower":
			if s.zoom >= TickZoom {
				diamond(shape(c), q, TowerPx)
			}
		}
	}
	for _, c := range order {
		byColor[c].draw(p.img, image.NewUniform(c))
	}
}

// triangle — треугольник вершиной вверх высотой h с центром в c.
func triangle(z pen, c [2]float32, h float32) {
	w := h * 0.6
	z.MoveTo(c[0], c[1]-h/2)
	z.LineTo(c[0]+w, c[1]+h/2)
	z.LineTo(c[0]-w, c[1]+h/2)
	z.ClosePath()
}

// diamond — ромб размером s с центром в c.
func diamond(z pen, c [2]float32, s float32) {
	h := s / 2
	z.MoveTo(c[0], c[1]-h)
	z.LineTo(c[0]+h, c[1])
	z.LineTo(c[0], c[1]+h)
	z.LineTo(c[0]-h, c[1])
	z.ClosePath()
}
