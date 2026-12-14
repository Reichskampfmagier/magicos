package theme

import (
	"bytes"
	"image/color"
	"image/png"
	"math"
)

// ArrowHead — наконечник стрелки «──▶» картинкой на одну клетку w×h
// пикселей (PNG): небольшой треугольник остриём вправо, по середине
// высоты клетки — там же, где kitty рисует линию «─». Основание —
// у левого края, линия упирается прямо в него. Картинкой — потому что
// треугольники, которые kitty рисует сам, во всю высоту клетки, а
// стрелки из шрифта мельче и садятся ниже линии. Показывается через
// Unicode placeholders (ImageVirtual, PlaceholderRow).
func ArrowHead(w, h int, c color.Color) []byte {
	cy := float64(h) / 2
	tip := float64(w) * ArrowTip
	half := float64(w) * ArrowHalf
	return triangle(w, h, c, 0, cy-half, tip, cy+half, func(x, y float64) bool {
		return x >= 0 && x <= tip && math.Abs(y-cy) <= half*(1-x/tip)
	})
}

// triangle — картинка w×h с фигурой inside в рамках x0..x1, y0..y1 (PNG).
func triangle(w, h int, c color.Color, x0, y0, x1, y1 float64, inside func(x, y float64) bool) []byte {
	p := NewPicture(w, h)
	fillShape(p, c, x0, y0, x1, y1, inside)
	return encode(p)
}

// fillShape кладёт на p фигуру inside в рамках x0..x1, y0..y1 со
// сглаженными краями (n×n проб на пиксель).
func fillShape(p *Picture, c color.Color, x0, y0, x1, y1 float64, inside func(x, y float64) bool) {
	const n = 4
	p.Fill(x0, y0, x1, y1, c, func(x, y float64) float64 {
		in := 0
		for i := range n {
			for j := range n {
				if inside(x-0.5+(float64(i)+0.5)/n, y-0.5+(float64(j)+0.5)/n) {
					in++
				}
			}
		}
		return float64(in) / (n * n)
	})
}

func encode(p *Picture) []byte {
	var b bytes.Buffer
	png.Encode(&b, p.Image())
	return b.Bytes()
}

// Размер наконечника в долях ширины клетки: остриё — на ArrowTip от
// левого края, высота — 2·ArrowHalf. Пробные.
const (
	ArrowTip  = 0.7
	ArrowHalf = 0.4
)

// SortArrow — стрелка направления сортировки картинкой на одну клетку w×h
// пикселей (PNG): толстое древко и широкий наконечник, вниз (down) или
// вверх. Картинкой — потому что стрелки из шрифта мелкие (⬇ в
// моноширинном шрифте нет, он берётся из запасного) или тонкие (↓, ⇓).
// Без картинок — знак GlyphDesc/GlyphAsc.
func SortArrow(w, h int, c color.Color, down bool) []byte {
	fw, fh := float64(w), float64(h)
	cx := fw / 2
	top, bot := fh*SortArrowTop, fh*SortArrowBottom
	headH := (bot - top) * SortArrowHead
	headHalf, shaftHalf := fw*SortArrowHalf, fw*SortArrowShaft
	base := bot - headH // основание наконечника, если стрелка вниз
	inside := func(x, y float64) bool {
		if !down {
			y = top + bot - y // вверх — та же стрелка, отражённая
		}
		if y < top || y > bot {
			return false
		}
		if y <= base {
			return math.Abs(x-cx) <= shaftHalf // древко
		}
		return math.Abs(x-cx) <= headHalf*(bot-y)/headH // наконечник
	}
	return triangle(w, h, c, 0, top, fw, bot, inside)
}

// Размер стрелки сортировки в долях клетки: от SortArrowTop до
// SortArrowBottom высоты (как заглавная буква), наконечник — SortArrowHead
// длины стрелки, полуширина наконечника и древка — доли ширины. Пробные.
const (
	SortArrowTop    = 0.22
	SortArrowBottom = 0.78
	SortArrowHead   = 0.5
	SortArrowHalf   = 0.46
	SortArrowShaft  = 0.15
)
