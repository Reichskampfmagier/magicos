package main

import (
	"image/color"
	"math"
	"strings"
	"time"

	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Аналоговый циферблат на экране времени — обычным текстом, точками
// Брайля: в каждом знаке 2×4 точки. Знак вдвое выше, чем шире, поэтому
// точки выходят квадратными, и круг — круглым, если циферблат вдвое шире,
// чем выше (в знаках). Для терминала без картинок; в kitty циферблат —
// картинка (dialimg.go). Всё серое: кольцо и метки тусклее, стрелки ярче.

// Слои циферблата: у знака один цвет, и берётся цвет верхнего слоя.
const (
	layerNone = iota
	layerRing
	layerTick
	layerHand
	layerSecond
)

// DialMinRows — меньше этого циферблат не рисуется: стрелки не различить.
const DialMinRows = 5

// braille — точка (x, y) внутри знака → её бит в знаке Брайля.
var braille = [4][2]uint8{{0x01, 0x08}, {0x02, 0x10}, {0x04, 0x20}, {0x40, 0x80}}

// canvas — поле точек Брайля rows×cols знаков.
type canvas struct {
	rows, cols int
	dots       [][]uint8 // биты точек каждого знака
	layer      [][]uint8 // верхний слой в знаке
}

func newCanvas(rows, cols int) *canvas {
	c := &canvas{rows: rows, cols: cols, dots: make([][]uint8, rows), layer: make([][]uint8, rows)}
	for i := range rows {
		c.dots[i], c.layer[i] = make([]uint8, cols), make([]uint8, cols)
	}
	return c
}

// set ставит точку (x, y) — в точках, от левого верхнего угла.
func (c *canvas) set(x, y float64, layer uint8) {
	xi, yi := int(math.Round(x)), int(math.Round(y))
	if xi < 0 || yi < 0 || xi >= 2*c.cols || yi >= 4*c.rows {
		return
	}
	r, col := yi/4, xi/2
	c.dots[r][col] |= braille[yi%4][xi%2]
	c.layer[r][col] = max(c.layer[r][col], layer)
}

// ray — отрезок из центра (cx, cy) под углом a (0 — вверх, по часовой) от
// расстояния from до to.
func (c *canvas) ray(cx, cy, a, from, to float64, layer uint8) {
	sin, cos := math.Sincos(a)
	for d := from; d <= to; d += 0.5 {
		c.set(cx+d*sin, cy-d*cos, layer)
	}
}

// render — знаки поля, раскрашенные по слоям.
func (c *canvas) render(colors map[uint8]color.Color) string {
	lines := make([]string, c.rows)
	for r := range c.rows {
		var b strings.Builder
		for col := 0; col < c.cols; {
			l := c.layer[r][col]
			run := col
			var s strings.Builder
			for ; run < c.cols && c.layer[r][run] == l; run++ {
				if c.dots[r][run] == 0 {
					s.WriteRune(' ')
				} else {
					s.WriteRune(rune(0x2800 + int(c.dots[r][run])))
				}
			}
			if l == layerNone {
				b.WriteString(s.String())
			} else {
				b.WriteString(lipgloss.NewStyle().Foreground(colors[l]).Render(s.String()))
			}
			col = run
		}
		lines[r] = b.String()
	}
	return strings.Join(lines, "\n")
}

// dial — циферблат высотой rows знаков (шириной 2·rows) на момент t.
func dial(st theme.Styles, t time.Time, rows int) string {
	c := newCanvas(rows, 2*rows)
	size := float64(4 * rows) // столько точек в высоту и в ширину
	cx, cy := (size-1)/2, (size-1)/2
	r := size/2 - 1

	// Кольцо.
	for i, n := 0, int(8*r); i < n; i++ {
		c.ray(cx, cy, 2*math.Pi*float64(i)/float64(n), r, r, layerRing)
	}
	// Метки часов; на 12, 3, 6 и 9 — длиннее.
	for h := range 12 {
		from := 0.86
		if h%3 == 0 {
			from = 0.76
		}
		c.ray(cx, cy, 2*math.Pi*float64(h)/12, r*from, r*0.94, layerTick)
	}

	sec := float64(t.Second())
	mins := float64(t.Minute()) + sec/60
	hour := float64(t.Hour()%12) + mins/60
	// Часовая и минутная — потолще: несколько параллельных отрезков, тем
	// толще, чем больше циферблат.
	half := max(size/100, 0.5) // полтолщины, в точках
	thick := func(a, length float64) {
		sin, cos := math.Sincos(a)
		for off := -half; off <= half; off += 0.5 {
			c.ray(cx+off*cos, cy+off*sin, a, 0, length, layerHand)
		}
	}
	thick(2*math.Pi*hour/12, r*0.5)
	thick(2*math.Pi*mins/60, r*0.75)
	c.ray(cx, cy, 2*math.Pi*sec/60, 0, r*0.85, layerSecond)

	return c.render(map[uint8]color.Color{
		layerRing:   st.Gray[1],
		layerTick:   st.Gray[2],
		layerHand:   st.Gray[3],
		layerSecond: st.Gray[2],
	})
}
