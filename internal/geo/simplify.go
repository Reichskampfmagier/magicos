package geo

import "math"

// XY — точка на плоскости: градусы (tools/geodata) или пиксели (карта).
type XY struct{ X, Y float64 }

// SimplifyRing — упростить замкнутое кольцо (Дуглас — Пекер): ни одна
// выброшенная точка не дальше tol от того, что осталось. Кольцо — без
// повтора первой точки в конце (повтор убирается).
func SimplifyRing(r []XY, tol float64) []XY {
	if len(r) > 1 && r[0] == r[len(r)-1] {
		r = r[:len(r)-1]
	}
	if len(r) < 3 {
		return append([]XY{}, r...)
	}
	// Делим кольцо в самой дальней от первой точке и упрощаем две ломаные.
	far, fd := 0, -1.0
	for i, p := range r {
		if d := math.Hypot(p.X-r[0].X, p.Y-r[0].Y); d > fd {
			far, fd = i, d
		}
	}
	a := simplifyLine(r[:far+1], tol)
	b := simplifyLine(append(append([]XY{}, r[far:]...), r[0]), tol)
	return append(a[:len(a)-1], b[:len(b)-1]...)
}

// simplifyLine — ломаная; концы остаются.
func simplifyLine(p []XY, tol float64) []XY {
	if len(p) < 3 {
		return append([]XY{}, p...)
	}
	idx, dmax := 0, -1.0
	for i := 1; i < len(p)-1; i++ {
		if d := SegDist(p[i], p[0], p[len(p)-1]); d > dmax {
			idx, dmax = i, d
		}
	}
	if dmax <= tol {
		return []XY{p[0], p[len(p)-1]}
	}
	a := simplifyLine(p[:idx+1], tol)
	return append(a[:len(a)-1], simplifyLine(p[idx:], tol)...)
}

// SegDist — расстояние от p до отрезка ab.
func SegDist(p, a, b XY) float64 {
	dx, dy := b.X-a.X, b.Y-a.Y
	if dx == 0 && dy == 0 {
		return math.Hypot(p.X-a.X, p.Y-a.Y)
	}
	t := ((p.X-a.X)*dx + (p.Y-a.Y)*dy) / (dx*dx + dy*dy)
	t = math.Max(0, math.Min(1, t))
	return math.Hypot(p.X-(a.X+t*dx), p.Y-(a.Y+t*dy))
}
