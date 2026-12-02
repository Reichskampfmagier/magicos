package theme

import (
	stdimage "image"
	"image/color"
	"math"
)

// Picture — картинка с прозрачным фоном, куда фигуры кладутся поверх
// друг друга со сглаженными краями: из неё утилиты делают картинки для
// терминала (циферблат clock, антенна wifi). Цвета хранятся с уже
// умноженной прозрачностью (так их проще смешивать).
type Picture struct {
	W, H       int
	r, g, b, a []float64
}

// NewPicture — пустая картинка w×h пикселей.
func NewPicture(w, h int) *Picture {
	n := w * h
	return &Picture{w, h, make([]float64, n), make([]float64, n), make([]float64, n), make([]float64, n)}
}

// Fill кладёт цвет c поверх в прямоугольнике x0..x1, y0..y1; cover — какая
// доля пикселя с центром (x, y) покрыта фигурой (0–1).
func (p *Picture) Fill(x0, y0, x1, y1 float64, c color.Color, cover func(x, y float64) float64) {
	cr, cg, cb, _ := c.RGBA()
	fr, fg, fb := float64(cr)/0xffff, float64(cg)/0xffff, float64(cb)/0xffff
	ix0, iy0 := max(int(math.Floor(x0)), 0), max(int(math.Floor(y0)), 0)
	ix1, iy1 := min(int(math.Ceil(x1)), p.W-1), min(int(math.Ceil(y1)), p.H-1)
	for y := iy0; y <= iy1; y++ {
		for x := ix0; x <= ix1; x++ {
			a := cover(float64(x)+0.5, float64(y)+0.5)
			if a <= 0 {
				continue
			}
			i := y*p.W + x
			p.r[i] = fr*a + p.r[i]*(1-a)
			p.g[i] = fg*a + p.g[i]*(1-a)
			p.b[i] = fb*a + p.b[i]*(1-a)
			p.a[i] = a + p.a[i]*(1-a)
		}
	}
}

// Edge — покрытие пикселя краем фигуры: d — расстояние от центра пикселя
// до середины линии, half — половина толщины линии.
func Edge(d, half float64) float64 { return min(max(half+0.5-d, 0), 1) }

// Line — отрезок толщиной w с прямыми срезанными концами, продлённый за
// концы на ext (половина толщины — чтобы черты сходились в углах без
// выщербин).
func (p *Picture) Line(ax, ay, bx, by, w, ext float64, c color.Color) {
	l := math.Hypot(bx-ax, by-ay)
	if l == 0 {
		return
	}
	ux, uy := (bx-ax)/l, (by-ay)/l
	ax, ay, bx, by, l = ax-ux*ext, ay-uy*ext, bx+ux*ext, by+uy*ext, l+2*ext
	half := w / 2
	p.Fill(min(ax, bx)-half-1, min(ay, by)-half-1, max(ax, bx)+half+1, max(ay, by)+half+1, c,
		func(x, y float64) float64 {
			along := (x-ax)*ux + (y-ay)*uy  // вдоль отрезка
			across := (y-ay)*ux - (x-ax)*uy // поперёк
			return min(max(min(along, l-along)+0.5, 0), 1) * Edge(math.Abs(across), half)
		})
}

// Ring — окружность радиуса r толщиной w с центром (cx, cy).
func (p *Picture) Ring(cx, cy, r, w float64, c color.Color) {
	p.Fill(cx-r-w, cy-r-w, cx+r+w, cy+r+w, c, func(x, y float64) float64 {
		return Edge(math.Abs(math.Hypot(x-cx, y-cy)-r), w/2)
	})
}

// Image — готовая картинка.
func (p *Picture) Image() *stdimage.NRGBA {
	img := stdimage.NewNRGBA(stdimage.Rect(0, 0, p.W, p.H))
	for i := range p.a {
		a := p.a[i]
		if a <= 0 {
			continue
		}
		img.Pix[4*i] = uint8(math.Round(p.r[i] / a * 255))
		img.Pix[4*i+1] = uint8(math.Round(p.g[i] / a * 255))
		img.Pix[4*i+2] = uint8(math.Round(p.b[i] / a * 255))
		img.Pix[4*i+3] = uint8(math.Round(a * 255))
	}
	return img
}
