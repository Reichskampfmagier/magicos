package main

import (
	"fmt"
	"math"
	"strings"

	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Масштабная линейка в нижней линии рамки: отрезок круглой длины (1, 2 или
// 5 × 10ⁿ метров) не длиннее ScaleCells клеток, на широте прицела.
//
//	├─────┤ 500 m

// ScaleCells — самая длинная линейка в клетках.
const ScaleCells = 10

// scaleBar — длина линейки в клетках и её подпись для зума z на широте lat
// при клетке cw пикселей.
func scaleBar(lat float64, z, cw int) (cells int, label string) {
	cellM := metersPerPixel(lat, z) * float64(cw) // метров в клетке
	maxM := cellM * ScaleCells
	nice := 1.0
	for _, step := range []float64{1, 2, 5} {
		for p := 0.0; p < 8; p++ {
			if d := step * math.Pow(10, p); d <= maxM && d > nice {
				nice = d
			}
		}
	}
	cells = max(1, int(math.Round(nice/cellM)))
	if nice >= 1000 {
		return cells, fmt.Sprintf("%g km", nice/1000)
	}
	return cells, fmt.Sprintf("%g m", nice)
}

// scaleItem — линейка для нижней линии рамки.
func (m model) scaleItem(st theme.Styles) string {
	cw, _ := m.cell()
	cells, label := scaleBar(m.view.Lat, m.view.Zoom, cw)
	bar := lipgloss.NewStyle().Foreground(st.Gray[2]).Render("├" + strings.Repeat("─", max(cells-2, 0)) + "┤")
	return " " + bar + " " + st.Row.Render(label) + " "
}
