package main

import (
	"image"
	"math"

	"golang.org/x/image/vector"
)

// raster — фигура для растеризатора: команды копятся вместе с
// охватывающим прямоугольником, а при выводе растеризатор берётся
// размером с этот прямоугольник, не с тайл. Заливка мелкого (дорога,
// значок) так проходит малую часть тайла. Растеризаторы переиспользуются
// (rasterPool): их буферы большие.
type raster struct {
	cmds           []rasterCmd
	x0, y0, x1, y1 float32
}

// rasterCmd — команда фигуры: 0 — MoveTo, 1 — LineTo, 2 — ClosePath.
type rasterCmd struct {
	op   uint8
	x, y float32
}

// pen — то, во что рисуются фигуры.
type pen interface {
	MoveTo(x, y float32)
	LineTo(x, y float32)
	ClosePath()
}

// rasterPool — растеризаторы, готовые к работе.
var rasterPool = make(chan *vector.Rasterizer, 64)

// newRaster — пустая фигура.
func newRaster() *raster {
	return &raster{x0: math.MaxFloat32, y0: math.MaxFloat32, x1: -math.MaxFloat32, y1: -math.MaxFloat32}
}

func (r *raster) grow(x, y float32) {
	r.x0, r.y0, r.x1, r.y1 = min(r.x0, x), min(r.y0, y), max(r.x1, x), max(r.y1, y)
}

func (r *raster) MoveTo(x, y float32) { r.grow(x, y); r.cmds = append(r.cmds, rasterCmd{0, x, y}) }
func (r *raster) LineTo(x, y float32) { r.grow(x, y); r.cmds = append(r.cmds, rasterCmd{1, x, y}) }
func (r *raster) ClosePath()          { r.cmds = append(r.cmds, rasterCmd{op: 2}) }

// draw — фигуру на dst картинкой src (nil — не рисовать), только в
// пределах её прямоугольника.
func (r *raster) draw(dst *image.RGBA, src image.Image) {
	if src == nil || len(r.cmds) == 0 {
		return
	}
	box := image.Rect(int(math.Floor(float64(r.x0)))-1, int(math.Floor(float64(r.y0)))-1,
		int(math.Ceil(float64(r.x1)))+1, int(math.Ceil(float64(r.y1)))+1).Intersect(dst.Rect)
	if box.Empty() {
		return
	}
	var z *vector.Rasterizer
	select {
	case z = <-rasterPool:
		z.Reset(box.Dx(), box.Dy())
	default:
		z = vector.NewRasterizer(box.Dx(), box.Dy())
	}
	ox, oy := float32(box.Min.X), float32(box.Min.Y)
	for _, c := range r.cmds {
		switch c.op {
		case 0:
			z.MoveTo(c.x-ox, c.y-oy)
		case 1:
			z.LineTo(c.x-ox, c.y-oy)
		default:
			z.ClosePath()
		}
	}
	z.Draw(dst, box, src, box.Min)
	select {
	case rasterPool <- z:
	default:
	}
}
