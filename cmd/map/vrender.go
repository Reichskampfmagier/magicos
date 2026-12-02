package main

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	"magicos/internal/theme"
)

// Свой рендер векторного тайла в картинку TileSize×TileSize. Слои снизу
// вверх: суша, море и суша поверх него (coast.go), площади земли
// (vareas.go), вода, пирсы и плотины, полосы
// аэродромов, здания, ограды, границы, заповедники, паромы, дороги и
// железные дороги по уровням — тоннели, на земле, мосты (vroads.go), ЛЭП
// и канатные дороги, значки точек (vmisc.go).
// Цвета — theme.MapColors.
//
// Линии — многоугольниками в растеризаторе (x/image/vector): каждый
// отрезок — прямоугольник, на стыках — многоугольник-«круг»; все обходятся
// в одну сторону, поэтому перекрытия не дают дыр.

// Акцент (меню E): одни и те же линии рисуются по-разному.
const (
	emphNormal = 0
	emphRail   = 1
	emphRoads  = 2
)

// subTile — какой кусок тайла рисовать: при зуме крупнее, чем есть в
// данных, берётся тайл-предок, и рисуется его часть (s×s частей, часть ox, oy).
type subTile struct{ s, ox, oy int }

// look — как показывать карту: акцент и что скрыто (меню N).
type look struct {
	emph    int
	noPaths bool        // тропы, лестницы, велодорожки и их имена
	noPeaks bool        // вершины и перевалы — значки и подписи
	overlay bool        // гибрид: только линии на прозрачном, под ними — снимок
	opacity int         // снимок: прозрачность, % (imagemeta.go)
	bg      color.Color // фон, на котором снимок лежит
}

// vecStyle — чем и как рисовать.
type vecStyle struct {
	c       theme.MapColors
	emph    int
	zoom    int // зум, на котором тайл будет показан
	noPaths bool
	noPeaks bool
	overlay bool // только линии (дороги, железные дороги, границы) на прозрачном
}

// waterWidths — толщины линий воды по видам (на зуме 14); вид "" — все
// прочие (ручьи, канавы).
var waterWidths = []struct {
	kind string
	w    float64
}{{"coastline", 1.4}, {"river", 2.2}, {"canal", 1.6}, {"tidal_channel", 1.2}, {"stream", 0.9}, {"", 0.6}}

// waterWidth — виды с отдельной толщиной.
var waterWidth = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range waterWidths {
		if w.kind != "" {
			m[w.kind] = true
		}
	}
	return m
}()

// widthAt — толщина на зуме z: крупнее зум — толще линия.
func widthAt(w float64, z int) float64 {
	return w * min(max(math.Pow(1.35, float64(z-14)), 0.35), 4)
}

// painter — картинка тайла и кисти для неё.
type painter struct {
	img *image.RGBA // RGBA: у растеризатора для неё быстрый путь
	s   vecStyle
	sub subTile
}

// at — перевод точек слоя l в пиксели картинки.
func (p *painter) at(l layer) func(pt) [2]float32 {
	k := float64(TileSize) * float64(p.sub.s) / l.extent
	return func(q pt) [2]float32 {
		return [2]float32{float32(q.X*k - float64(p.sub.ox*TileSize)), float32(q.Y*k - float64(p.sub.oy*TileSize))}
	}
}

// fillWith — площади слоя l, которые keep оставляет, картинкой src
// (цветом или узором).
func (p *painter) fillWith(l layer, keep func(feature) bool, src image.Image) {
	p.fillShift(l, keep, src, 0, 0)
}

// fillShift — то же, со сдвигом на dx, dy пикселей (тени).
func (p *painter) fillShift(l layer, keep func(feature) bool, src image.Image, dx, dy float32) {
	z := newRaster()
	at0 := p.at(l)
	at := func(q pt) [2]float32 { r := at0(q); return [2]float32{r[0] + dx, r[1] + dy} }
	any := false
	for _, f := range l.features {
		if f.typ != geomPolygon || !keep(f) {
			continue
		}
		for _, ring := range f.parts {
			if len(ring) < 3 {
				continue
			}
			q := at(ring[0])
			z.MoveTo(q[0], q[1])
			for _, r := range ring[1:] {
				q := at(r)
				z.LineTo(q[0], q[1])
			}
			z.ClosePath()
			any = true
		}
	}
	if any {
		z.draw(p.img, src)
	} else {
		z.draw(p.img, nil)
	}
}

// fill — площади слоя l, которые keep оставляет, цветом c.
func (p *painter) fill(l layer, keep func(feature) bool, c color.Color) {
	if c != nil {
		p.fillWith(l, keep, image.NewUniform(c))
	}
}

// lines — линии слоя l, которые keep оставляет, в пикселях картинки.
func (p *painter) lines(l layer, keep func(feature) bool) [][][2]float32 {
	at := p.at(l)
	var out [][][2]float32
	for _, f := range l.features {
		if f.typ != geomLine || !keep(f) {
			continue
		}
		for _, line := range f.parts {
			pts := make([][2]float32, len(line))
			for i, q := range line {
				pts[i] = at(q)
			}
			out = append(out, pts)
		}
	}
	return out
}

// rings — края площадей слоя l, которые keep оставляет, линиями.
func (p *painter) rings(l layer, keep func(feature) bool) [][][2]float32 {
	at := p.at(l)
	var out [][][2]float32
	for _, f := range l.features {
		if f.typ != geomPolygon || !keep(f) {
			continue
		}
		for _, r := range f.parts {
			pts := make([][2]float32, len(r)+1)
			for i, q := range r {
				pts[i] = at(q)
			}
			pts[len(r)] = pts[0]
			out = append(out, pts)
		}
	}
	return out
}

// stroke — линии толщиной w (на зуме 14) цветом c, пунктиром, если
// dash > 0.
func (p *painter) stroke(ls [][][2]float32, c color.Color, w, dash, gap float64) {
	z := widthAt(1, p.s.zoom)
	p.strokePx(ls, c, w*z, dash*z, gap*z)
}

// strokePx — то же, толщина и штрих сразу в пикселях.
func (p *painter) strokePx(ls [][][2]float32, c color.Color, w, dash, gap float64) {
	if c == nil || w <= 0 || len(ls) == 0 {
		return
	}
	z := newRaster()
	any := false
	zw := float32(w)
	for _, pts := range ls {
		parts := [][][2]float32{pts}
		if dash > 0 {
			parts = dashed(pts, float32(dash), float32(gap))
		}
		for _, q := range parts {
			if strokeLine(z, q, zw, dash == 0) {
				any = true
			}
		}
	}
	if any {
		z.draw(p.img, image.NewUniform(c))
	} else {
		z.draw(p.img, nil)
	}
}

// borderStyle — как рисуется граница уровня. Толщина — на зуме 14, но
// не тоньше wMin пикселей: граница видна и на всей планете.
type borderStyle struct {
	w, wMin   float64
	dash, gap float64 // штрих и промежуток, пиксели (0 — сплошная)
	a         float64 // яркость: доля цвета границ
}

// borderStyles — страны сплошной линией, области пунктиром, районы —
// тонким частым пунктиром, бледнее.
var borderStyles = map[string]borderStyle{
	"2": {w: 1.6, wMin: 1.3, a: 1},
	"4": {w: 1.2, wMin: 1.1, dash: 6, gap: 4, a: 0.8},
	"6": {w: 1, wMin: 1, dash: 2, gap: 3, a: 0.6},
}

// borders — административные границы, крупные поверх мелких.
func (p *painter) borders(l layer) {
	for _, lvl := range []string{"6", "4", "2"} {
		b := borderStyles[lvl]
		c := theme.Mix(p.s.c.Land, p.s.c.Border, b.a)
		ls := p.lines(l, func(f feature) bool { return f.str("admin_level") == lvl })
		p.strokePx(ls, c, max(widthAt(b.w, p.s.zoom), b.wMin), b.dash, b.gap)
	}
}

// renderVector — тайл из слоёв ls в картинку TileSize×TileSize.
func renderVector(ls []layer, s vecStyle, sub subTile) *image.NRGBA {
	img := image.NewRGBA(image.Rect(0, 0, TileSize, TileSize))
	p := &painter{img: img, s: s, sub: sub}
	byName := map[string]layer{}
	for _, l := range ls {
		byName[l.name] = l
	}
	if s.overlay {
		return renderOverlay(p, byName)
	}
	draw.Draw(img, img.Rect, image.NewUniform(s.c.Land), image.Point{}, draw.Src)
	all := func(feature) bool { return true }
	landuse, hasLand := byName["landuse"]
	misc, hasMisc := byName["misc"]
	ocean := func(f feature) bool { return f.str("kind") == "ocean" }
	// Море — вся область, суша из береговых линий — поверх (coast.go).
	if l, ok := byName["water"]; ok {
		p.fill(l, ocean, s.c.Ocean)
	}
	if l, ok := byName["earth"]; ok {
		p.fill(l, all, s.c.Land)
	}
	if hasLand {
		p.areas(landuse, false)
	}
	if l, ok := byName["water"]; ok {
		p.fill(l, func(f feature) bool { return !ocean(f) }, s.c.Water)
		for _, w := range waterWidths {
			is := func(f feature) bool { return f.str("kind") == w.kind && f.tags["is_tunnel"] != true }
			if w.kind == "" { // остальное — как ручей
				is = func(f feature) bool { return !waterWidth[f.str("kind")] && f.tags["is_tunnel"] != true }
			}
			c, ww := s.c.Water, w.w
			if w.kind == "coastline" { // берег — не тоньше пикселя и на мелком зуме
				c, ww = s.c.Coast, max(ww, 1.2/widthAt(1, s.zoom))
			}
			p.stroke(p.lines(l, is), c, ww, 0, 0)
		}
		// Вода в трубе — тонким пунктиром.
		p.stroke(p.lines(l, func(f feature) bool { return f.tags["is_tunnel"] == true }), s.c.Water, 0.6, 2, 2)
	}
	if hasLand {
		p.areas(landuse, true) // пирсы, плотины — поверх воды
	}
	if hasMisc {
		p.misc(misc, miscGround)
	}
	if l, ok := byName["buildings"]; ok && s.zoom >= 14 {
		p.buildings(l)
	}
	if hasMisc {
		p.misc(misc, miscFences)
	}
	if l, ok := byName["boundaries"]; ok {
		p.borders(l)
	}
	if hasLand {
		p.reserves(landuse)
	}
	if hasMisc {
		p.misc(misc, miscFerry)
	}
	if l, ok := byName["roads"]; ok {
		p.roads(l)
	}
	if hasMisc {
		p.misc(misc, miscOver)
		p.points(misc)
	}
	// Тайл непрозрачный (под всем — суша): байты RGBA и NRGBA совпадают.
	return &image.NRGBA{Pix: img.Pix, Stride: img.Stride, Rect: img.Rect}
}

// renderOverlay — тайл гибрида: на прозрачном только границы и дороги с
// железными дорогами (со стрелками и обводкой); суша, вода, площади и
// здания — на снимке под ним.
func renderOverlay(p *painter, byName map[string]layer) *image.NRGBA {
	if l, ok := byName["boundaries"]; ok {
		p.borders(l)
	}
	if l, ok := byName["roads"]; ok {
		p.roads(l)
	}
	// Края полупрозрачные: RGBA (с умноженной альфой) → NRGBA честно.
	out := image.NewNRGBA(p.img.Rect)
	draw.Draw(out, out.Rect, p.img, image.Point{}, draw.Src)
	return out
}

// dashed — линия, разрезанная на штрихи длиной on с промежутками off.
func dashed(pts [][2]float32, on, off float32) [][][2]float32 {
	var out [][][2]float32
	var cur [][2]float32
	drawing, left := true, on
	for i := 0; i+1 < len(pts); i++ {
		a, b := pts[i], pts[i+1]
		dx, dy := b[0]-a[0], b[1]-a[1]
		l := float32(math.Hypot(float64(dx), float64(dy)))
		pos := float32(0)
		for l-pos > left {
			pos += left
			p := [2]float32{a[0] + dx*pos/l, a[1] + dy*pos/l}
			if drawing {
				if len(cur) == 0 {
					cur = append(cur, a)
				}
				out = append(out, append(cur, p))
				cur = nil
				left = off
			} else {
				cur = [][2]float32{p}
				left = on
			}
			drawing = !drawing
		}
		left -= l - pos
		if drawing {
			if len(cur) == 0 {
				cur = append(cur, a)
			}
			cur = append(cur, b)
		}
	}
	if len(cur) > 1 {
		out = append(out, cur)
	}
	return out
}

// strokeLine добавляет в растеризатор линию толщиной w: прямоугольник на
// каждый отрезок и, если round, «круг» на каждый стык и конец (у штрихов
// пунктира концы прямые). Обход у всех один. false — линия не попала в тайл.
func strokeLine(z pen, pts [][2]float32, w float32, round bool) bool {
	return strokeLineIn(z, pts, w, round, TileSize, TileSize)
}

// strokeLineIn — то же для картинки W×H: отрезки, которые её не задевают,
// пропускаются.
func strokeLineIn(z pen, pts [][2]float32, w float32, round bool, W, H float32) bool {
	if len(pts) < 2 {
		return false
	}
	h := w / 2
	in := func(a, b [2]float32) bool {
		return max(a[0], b[0]) > -w && min(a[0], b[0]) < W+w && max(a[1], b[1]) > -w && min(a[1], b[1]) < H+w
	}
	any := false
	for i := 0; i+1 < len(pts); i++ {
		a, b := pts[i], pts[i+1]
		if !in(a, b) {
			continue
		}
		dx, dy := b[0]-a[0], b[1]-a[1]
		l := float32(math.Hypot(float64(dx), float64(dy)))
		if l == 0 {
			continue
		}
		nx, ny := -dy/l*h, dx/l*h
		z.MoveTo(a[0]+nx, a[1]+ny)
		z.LineTo(b[0]+nx, b[1]+ny)
		z.LineTo(b[0]-nx, b[1]-ny)
		z.LineTo(a[0]-nx, a[1]-ny)
		z.ClosePath()
		any = true
	}
	if !any {
		return false
	}
	if round && h >= 0.75 { // стыки заметны только у толстых линий
		for _, p := range pts {
			if in(p, p) {
				disc(z, p, h)
			}
		}
	}
	return true
}

// disc — восьмиугольник радиуса r (вместо круга), обход — как у отрезков.
func disc(z pen, c [2]float32, r float32) {
	for i := range 8 {
		a := -float64(i) * math.Pi / 4 // в ту же сторону, что прямоугольники отрезков
		x, y := c[0]+r*float32(math.Cos(a)), c[1]+r*float32(math.Sin(a))
		if i == 0 {
			z.MoveTo(x, y)
		} else {
			z.LineTo(x, y)
		}
	}
	z.ClosePath()
}
