package main

import (
	"math"
	"testing"
)

// TestIconExtents — края видимой части значка (iconHalfW, iconTop…,
// iconBot…) совпадают с рисунком: корпуса с контуром, круг с контуром,
// штыри. Прорези цвета фона не в счёт.
func TestIconExtents(t *testing.T) {
	for _, c := range []struct {
		open            bool
		halfW, top, bot float64
	}{
		{false, iconHalfWShut, iconTopShut, iconBotShut},
		{true, iconHalfW, iconTopOpen, iconBotOpen},
	} {
		pinY := -248.0
		if c.open {
			pinY = -288
		}
		visible := func(x, y float64) bool {
			if math.Hypot(x, y) <= 144+iconLine/2 || sdHousings(x, y) <= iconLine/2 {
				return true
			}
			for _, tr := range pinTurns {
				rx, ry := rot(x, y, tr)
				if sdBox(rx, ry, -11, pinY, 22, 164) <= 0 {
					return true
				}
			}
			return false
		}
		const step = 0.5
		x0, x1, y0, y1 := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
		for x := -320.0; x <= 320; x += step {
			for y := -320.0; y <= 320; y += step {
				if visible(x, y) {
					x0, x1, y0, y1 = min(x0, x), max(x1, x), min(y0, y), max(y1, y)
				}
			}
		}
		near := func(a, b float64) bool { return math.Abs(a-b) <= step }
		if !near(-x0, c.halfW) || !near(x1, c.halfW) || !near(y0, c.top) || !near(y1, c.bot) {
			t.Errorf("open=%v: x %.2f..%.2f y %.2f..%.2f, want ±%.2f, %.2f..%.2f", c.open, x0, x1, y0, y1, c.halfW, c.top, c.bot)
		}
	}
}
