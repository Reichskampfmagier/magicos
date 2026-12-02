package main

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"magicos/internal/theme"
)

// Картинка карты: тайлы, какие уже есть (drawTiles), подписи (labels.go),
// посередине — прицел, в углу — подпись OSM.

// mapSrc — откуда кадр берёт тайлы: картинка и подписи показанного тайла
// (nil — нет), какие группы подписей включены.
type mapSrc struct {
	get    func(tileKey) *image.NRGBA
	labels func(tileKey) []placeLabel
	show   [nNames]bool
	attr   string   // подпись источника в углу; "" — OSM
	draw   drawSnap // объекты холста и рисуемая фигура (drawobj.go)
	marks  marks    // быстрые метки — на карте (marks.go)
}

// mapImage — картинка вида v на место cols×rows клеток по cw×ch пикселей.
// Центр вида — в центре картинки. Где тайлов нет — прозрачно: под ней фон
// терминала.
func mapImage(st theme.Styles, v view, cols, rows, cw, ch int, src mapSrc) *image.NRGBA {
	w, h := cols*cw, rows*ch
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	if l := src.draw.layer; l != nil {
		l.prepare(st, visibleTiles(v, float64(w), float64(h)), ch)
	}
	drawTiles(img, v, withLayer(src.get, st, ch, src.draw.layer)) // объекты — в тайлах, под подписями
	k := float64(ch) / 18
	busy := crosshairBoxes(float64(w/2), float64(h/2), k)
	spots := markSpots(src.marks, v, w, h, k)
	busy = append(busy, markBoxes(spots, k)...)
	if src.attr == "" {
		src.attr = Attribution
	}
	attr, attrOK := attributionBox(w, h, ch, src.attr)
	if attrOK {
		busy = append(busy, attr)
	}
	labels := src.labels
	if l := src.draw.layer; l != nil { // имена объектов — с подписями карты
		mapLabels := labels
		labels = func(k tileKey) []placeLabel {
			var out []placeLabel
			if mapLabels != nil {
				out = mapLabels(k)
			}
			return append(append([]placeLabel(nil), out...), l.labels(st, k, ch)...)
		}
	}
	if labels != nil {
		drawLabels(img, st, ch, layoutLabels(v, w, h, ch, src.show, busy, labels))
	}
	drawPoints(img, st, v, ch, src.draw.layer) // точки — поверх подписей
	drawObjects(img, st, v, k, src.draw)
	crosshair(img, st, float64(w/2), float64(h/2), k)
	drawMarks(img, st, spots, k) // поверх прицела: текущая — в его центре
	if attrOK {
		drawAttribution(img, st, ch, attr, src.attr)
	}
	return img
}

// crosshairBoxes — место прицела (см. crosshair), куда подписи не ставятся:
// середина с уголками и лучи.
func crosshairBoxes(cx, cy, k float64) []box {
	r, mid := 49*k, 22*k
	return []box{{cx, cy, mid, mid, 0}, {cx, cy, r, 3 * k, 0}, {cx, cy, 3 * k, r, 0}}
}

// crosshair — прицел, как в макете: четыре луча с разрывом у центра,
// уголки вокруг центра и точка в нём. Красный с тёмной обводкой, чтобы
// читался и на снимке. k — масштаб: в макете строка высотой 18 пикселей.
func crosshair(img *image.NRGBA, st theme.Styles, cx, cy, k float64) {
	const (
		gap     = 22  // разрыв от центра до луча
		arm     = 24  // длина луча
		corner  = 16  // уголки: отступ от центра
		cornerL = 7   // длина плеча уголка
		line    = 1.6 // толщина линии
		outline = 3.4 // толщина обводки
		dot     = 1.1 // радиус точки в центре
	)
	r := (gap + arm + outline) * k
	size := int(2*r) + 2
	pic := theme.NewPicture(size, size)
	c := size / 2         // пиксель центра на маленькой картинке
	o := float64(c) + 0.5 // центр — посередине пикселя: тонкие линии в пиксель, а не на стыке двух

	var segs [][4]float64
	for _, d := range [][2]float64{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} { // лучи
		segs = append(segs, [4]float64{d[0] * gap, d[1] * gap, d[0] * (gap + arm), d[1] * (gap + arm)})
	}
	for _, sx := range []float64{-1, 1} { // уголки
		for _, sy := range []float64{-1, 1} {
			x, y := sx*corner, sy*corner
			segs = append(segs,
				[4]float64{x, y, x - sx*cornerL, y},
				[4]float64{x, y, x, y - sy*cornerL})
		}
	}
	for _, pass := range []struct {
		w float64
		c color.Color
	}{{outline, st.Bg}, {line, st.Crosshair}} {
		w := max(pass.w*k, 1)
		for _, sg := range segs {
			pic.Line(o+sg[0]*k, o+sg[1]*k, o+sg[2]*k, o+sg[3]*k, w, w/2, pass.c)
		}
	}
	pic.Fill(o-3*k, o-3*k, o+3*k, o+3*k, st.Crosshair, func(x, y float64) float64 {
		return theme.Edge(math.Hypot(x-o, y-o), dot*k)
	})

	at := image.Pt(int(cx)-c, int(cy)-c)
	draw.Draw(img, image.Rectangle{at, at.Add(image.Pt(size, size))}, pic.Image(), image.Point{}, draw.Over)
}

// fill — сплошной прямоугольник x0..x1, y0..y1 (обрезается по картинке).
func fill(img *image.NRGBA, x0, y0, x1, y1 int, c color.Color) {
	draw.Draw(img, image.Rect(x0, y0, x1, y1).Intersect(img.Rect), image.NewUniform(c), image.Point{}, draw.Src)
}
