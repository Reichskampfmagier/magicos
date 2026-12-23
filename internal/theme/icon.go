package theme

import (
	"image/color"
	"math"
)

// Icon — значок линиями одной толщины, как в SVG автора: поле Box×Box,
// толщина Stroke, ломаные Lines (кривые уже разбиты на отрезки). Замкнутая
// ломаная кончается своей первой точкой.
type Icon struct {
	Box, Stroke float64
	Lines       [][][2]float64
	Straight    bool // только прямые: линии ставятся ровно на пиксели
}

// Размер значка на двух клетках: доли их ширины и высоты строки. Пробные.
const (
	IconWidth  = 0.85
	IconHeight = 0.8
	IconFill   = 0.25 // плотность заливки внутри контура
)

// IconMark — значок ic картинкой на две клетки w×h пикселей (PNG, 2w×h), у
// левого края. Замкнутый контур внутри залит тем же цветом, тусклее. Концы
// линий прямые, как в SVG.
func IconMark(w, h int, c color.Color, ic Icon) []byte {
	side := math.Min(2*float64(w)*IconWidth, float64(h)*IconHeight)
	s := side / ic.Box
	oy := float64(h)*MarkMid - side/2
	width := math.Max(ic.Stroke*s, 1)
	at := func(v, off float64) float64 { return off + v*s }
	if ic.Straight { // мелкий значок без этого мутный: линия размазана на два пикселя
		width = math.Round(width)
		at = func(v, off float64) float64 { return math.Round(off+v*s-width/2) + width/2 }
	}
	lines := make([][][2]float64, len(ic.Lines))
	for i, l := range ic.Lines {
		for _, p := range l {
			lines[i] = append(lines[i], [2]float64{at(p[0], 0), at(p[1], oy)})
		}
	}
	p := NewPicture(2*w, h)
	p.Fill(0, 0, float64(2*w), float64(h), c, func(x, y float64) float64 {
		for _, l := range lines {
			if n := len(l); n > 2 && l[0] == l[n-1] && insideLine(l, x, y) {
				return IconFill
			}
		}
		return 0
	})
	fillShape(p, c, 0, 0, float64(2*w), float64(h), func(x, y float64) bool {
		for _, l := range lines {
			if onLine(l, x, y, width/2) {
				return true
			}
		}
		return false
	})
	return encode(p)
}

// insideLine — точка внутри замкнутой ломаной.
func insideLine(l [][2]float64, x, y float64) bool {
	in := false
	for i := 1; i < len(l); i++ {
		a, b := l[i-1], l[i]
		if (a[1] > y) != (b[1] > y) && x < a[0]+(y-a[1])*(b[0]-a[0])/(b[1]-a[1]) {
			in = !in
		}
	}
	return in
}

// onLine — точка на ломаной с полутолщиной t: углы заполнены, а свободные
// концы обрезаны прямо.
func onLine(l [][2]float64, x, y, t float64) bool {
	n := len(l)
	closed := n > 2 && l[0] == l[n-1]
	for i := 1; i < n; i++ {
		a, b := l[i-1], l[i]
		dx, dy := b[0]-a[0], b[1]-a[1]
		d := math.Hypot(dx, dy)
		if d == 0 {
			continue
		}
		along, off := ((x-a[0])*dx+(y-a[1])*dy)/d, math.Abs((x-a[0])*dy-(y-a[1])*dx)/d
		if off <= t && along >= 0 && along <= d {
			return true
		}
		if (i < n-1 || closed) && corner(x-b[0], y-b[1], t) {
			return true
		}
	}
	return false
}

// corner — точка в углу ломаной: квадрат толщиной в линию, у прямого угла
// он острый, как в SVG.
func corner(dx, dy, t float64) bool { return math.Abs(dx) <= t && math.Abs(dy) <= t }
