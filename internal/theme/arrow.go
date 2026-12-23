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

// FoldMark — знак папки в дереве картинкой на две клетки w×h пикселей
// (PNG, 2w×h): сплошной треугольник, как GlyphFolded/GlyphUnfolded, но
// больше — вправо у свёрнутой, вниз (open) у раскрытой. Картинкой — потому
// что треугольники из шрифта мелкие. Без картинок — сами эти знаки.
func FoldMark(w, h int, c color.Color, open bool) []byte {
	cx, cy := float64(w)*MarkMidX, float64(h)*MarkMid
	a := markSide(w, h) * FoldSize / 2 // половина стороны
	d := a * math.Sqrt(3) / 2          // половина высоты треугольника
	return triangle(2*w, h, c, 0, 0, float64(2*w), float64(h), func(x, y float64) bool {
		u, v := x-cx, y-cy
		if open {
			u, v = v, u
		}
		return u >= -d && u <= d && math.Abs(v) <= a*(d-u)/(2*d)
	})
}

// Chevron — уголок «>» картинкой на две клетки w×h пикселей (PNG, 2w×h):
// курсор дерева; double — «>>», перемещение. Без картинок — GlyphRight,
// GlyphMove.
func Chevron(w, h int, c color.Color, double bool) []byte {
	p := NewPicture(2*w, h)
	drawChevron(p, float64(w)*MarkMidX, float64(h)*MarkMid, markSide(w, h), c, double)
	return encode(p)
}

// UpArrow — стрелка вверх тонкой линией картинкой на две клетки w×h
// пикселей (PNG, 2w×h): слой под своим файлом. Без картинок — GlyphUp.
func UpArrow(w, h int, c color.Color) []byte {
	side := markSide(w, h)
	cx, cy := float64(w)*MarkMidX, float64(h)*MarkMid
	t := math.Max(side*MarkStroke, 1.2) / 2 // половина толщины линии
	l, head := side/2-t, side*UpArrowHead
	return triangle(2*w, h, c, 0, 0, float64(2*w), float64(h), func(x, y float64) bool {
		u, v := cy-y, math.Abs(x-cx)
		return segDist(u, v, l, 0, l-head, head) <= t || segDist(u, v, -l, 0, l, 0) <= t
	})
}

// DropLine — место между двумя строками, куда ляжет перетаскиваемое:
// «>>» у левого края и линия от клетки from до правого, всего cells клеток
// (PNG, высота — одна клетка). Кладётся поверх кадра серединой на границу
// строк (ImageBetween).
func DropLine(w, h, cells, from int, c color.Color) []byte {
	p := NewPicture(w*cells, h)
	side, cy := markSide(w, h), float64(h)/2
	drawChevron(p, float64(w)*MarkMidX, cy, side, c, true)
	p.Line(float64(w*from), cy, float64(w*cells), cy, math.Max(side*MarkStroke, 1.2), 0, c)
	return encode(p)
}

// drawChevron кладёт на p уголок «>» (double — два подряд) серединой в
// (cx, cy).
func drawChevron(p *Picture, cx, cy, side float64, c color.Color, double bool) {
	t := math.Max(side*MarkStroke, 1.2) / 2
	a := side * ChevronSize // половина высоты и ширина уголка
	shift := 0.0            // от середины до каждого из двух
	if double {
		shift = side * 0.22
	}
	fillShape(p, c, 0, 0, float64(p.W), float64(p.H), func(x, y float64) bool {
		u, v := x-cx, math.Abs(y-cy)
		return segDist(u-shift, v, a/2, 0, -a/2, a) <= t || segDist(u+shift, v, a/2, 0, -a/2, a) <= t
	})
}

// OpenMark — знак открытого файла картинкой на две клетки w×h пикселей
// (PNG, 2w×h): ⧋, повёрнутый остриём вправо, — черта и контур
// треугольника.
func OpenMark(w, h int, c color.Color) []byte {
	side := markSide(w, h)
	cx, cy := float64(w)*MarkMidX, float64(h)*MarkMid
	t := math.Max(side*MarkStroke, 1.2) / 2
	a := side/2 - t
	bar, tip := cx-side/2+t, cx+side/2-t
	base := bar + 4.2*t
	return triangle(2*w, h, c, 0, 0, float64(2*w), float64(h), func(x, y float64) bool {
		v := math.Abs(y - cy)
		return segDist(x, v, base, 0, base, a) <= t || segDist(x, v, base, a, tip, 0) <= t ||
			segDist(x, v, bar, 0, bar, a) <= t
	})
}

// markSide — размер знака дерева в пикселях: по ширине двух клеток, но не
// выше строки.
func markSide(w, h int) float64 { return math.Min(float64(w)*MarkSize, float64(h)*0.8) }

// Размер знаков дерева: MarkSize — сторона в долях ширины клетки, MarkMidX —
// середина от левого края (в ширинах клетки), MarkMid — середина по высоте
// (как у строчных букв), MarkStroke — толщина линии в долях стороны.
// Пробные.
const (
	MarkSize    = 1.3
	MarkMidX    = 0.75
	MarkMid     = 0.52
	MarkStroke  = 0.13
	UpArrowHead = 0.36
	ChevronSize = 0.34
	FoldSize    = 0.8
)

// segDist — расстояние от точки до отрезка.
func segDist(x, y, x0, y0, x1, y1 float64) float64 {
	dx, dy := x1-x0, y1-y0
	k := ((x-x0)*dx + (y-y0)*dy) / (dx*dx + dy*dy)
	k = math.Max(0, math.Min(1, k))
	return math.Hypot(x-(x0+k*dx), y-(y0+k*dy))
}
