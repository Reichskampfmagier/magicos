package main

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"golang.org/x/image/vector"
)

// Штриховка зоны — пунктирные линии под 45° внутри зоны. Узор считается в
// пикселях мира (ox, oy — где левый верхний угол картинки), поэтому на
// стыках тайлов и у выбранной зоны поверх слоя он не сбивается.

// Размеры штриховки на клетку 18 пикселей.
const (
	hatchStep = 9   // между линиями
	hatchOn   = 4.5 // штрих
	hatchOff  = 3.5 // промежуток
	hatchW    = 1.4 // толщина
)

// hatch — штриховка цветом c внутри колец rings (пиксели картинки dst,
// обход внешних и дыр — в разные стороны) на dst; scale — клетка/18.
func hatch(dst *image.RGBA, rings [][][2]float32, c color.Color, scale, ox, oy float64) {
	r := dst.Rect
	if r.Empty() || len(rings) == 0 {
		return
	}
	w, h := r.Dx(), r.Dy()
	poly := image.NewAlpha(r)
	z := vector.NewRasterizer(w, h)
	any := false
	for _, ring := range rings {
		if len(ring) < 3 {
			continue
		}
		z.MoveTo(ring[0][0]-float32(r.Min.X), ring[0][1]-float32(r.Min.Y))
		for _, p := range ring[1:] {
			z.LineTo(p[0]-float32(r.Min.X), p[1]-float32(r.Min.Y))
		}
		z.ClosePath()
		any = true
	}
	if !any {
		return
	}
	z.Draw(poly, r, image.Opaque, r.Min)

	// Линии gx + gy = const через hatchStep (по перпендикуляру), штрихи —
	// по s = gx − gy от нуля мира.
	step := hatchStep * scale * math.Sqrt2
	on, period := hatchOn*scale*math.Sqrt2, (hatchOn+hatchOff)*scale*math.Sqrt2
	half := hatchW * scale / 2
	gx0, gy0 := ox+float64(r.Min.X), oy+float64(r.Min.Y)
	gx1, gy1 := gx0+float64(w), gy0+float64(h)
	lines := vector.NewRasterizer(w, h)
	drawn := false
	for cc := math.Floor((gx0+gy0)/step) * step; cc <= gx1+gy1; cc += step {
		// Отрезок прямой gx + gy = cc внутри картинки: s от … до …
		sMin := max(2*gx0-cc, cc-2*gy1)
		sMax := min(2*gx1-cc, cc-2*gy0)
		for s := math.Floor(sMin/period) * period; s < sMax; s += period {
			a, b := max(s, sMin), min(s+on, sMax)
			if b <= a {
				continue
			}
			// Точки штриха в пикселях картинки.
			ax, ay := (cc+a)/2-gx0, (cc-a)/2-gy0
			bx, by := (cc+b)/2-gx0, (cc-b)/2-gy0
			n := half / math.Sqrt2 // нормаль к (1,−1)/√2 — (1,1)/√2
			lines.MoveTo(float32(ax+n), float32(ay+n))
			lines.LineTo(float32(bx+n), float32(by+n))
			lines.LineTo(float32(bx-n), float32(by-n))
			lines.LineTo(float32(ax-n), float32(ay-n))
			lines.ClosePath()
			drawn = true
		}
	}
	if !drawn {
		return
	}
	mask := image.NewAlpha(r)
	lines.Draw(mask, r, image.Opaque, r.Min)
	for i := range mask.Pix {
		mask.Pix[i] = uint8(uint32(mask.Pix[i]) * uint32(poly.Pix[i]) / 255)
	}
	draw.DrawMask(dst, r, image.NewUniform(c), image.Point{}, mask, r.Min, draw.Over)
}
