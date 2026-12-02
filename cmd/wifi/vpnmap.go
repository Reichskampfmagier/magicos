package main

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"

	"golang.org/x/image/vector"

	"magicos/internal/geo"
	"magicos/internal/theme"
)

// Карта VPN — справа от списка на вкладке vpn (docs/specs/wifi.md, «Карта
// VPN»): контуры стран, наша страна и страна сервера закрашены цветом
// состояния. Только ради красоты, точность — до страны.

// mapPhase — что с VPN.
type mapPhase int

const (
	mapOff        mapPhase = iota // VPN нет: мы — зелёные
	mapConnecting                 // включается: мы ещё зелёные, сервер мигает оранжевым
	mapOn                         // включён: сервер зелёный, мы — оранжевые ровно
	mapStopping                   // выключается: сервер мигает оранжевым, мы ещё оранжевые
	mapFailed                     // не включился: мы зелёные, сервер коралловый
)

// mapSpec — всё, от чего зависит картинка карты.
type mapSpec struct {
	home, server string // коды стран; "" — не знаем
	phase        mapPhase
	lit          bool // мигающее сейчас горит
	reveal       int  // кадр раскрытия 1…mapFrames; 0 — карта целиком
	w, h, ch     int  // размер картинки и высота знака в пикселях
	theme        theme.Styles
}

func (s mapSpec) key() string {
	return fmt.Sprintf("%s>%s/%d/%t/%d/%dx%d/%d/%v", s.home, s.server, s.phase, s.lit, s.reveal, s.w, s.h, s.ch, s.theme.Bg)
}

// viewKey — от чего зависит вид карты: известные страны в фокусе и
// размер. Смена — раскрытие заново; неизвестная страна вида не меняет.
func (s mapSpec) viewKey() string {
	var known []string
	for _, c := range s.focus() {
		if c != "" && !slices.Contains(known, c) {
			known = append(known, c)
		}
	}
	return fmt.Sprintf("%v/%dx%d", known, s.w, s.h)
}

// fills — цвет каждой закрашенной страны; мигающее погашено — страны нет.
func (s mapSpec) fills() map[string]color.Color {
	st := s.theme
	f := map[string]color.Color{}
	set := func(code string, c color.Color) {
		if code != "" {
			f[code] = c
		}
	}
	blink := func(code string) {
		if s.lit {
			set(code, st.Progress)
		}
	}
	switch s.phase {
	case mapOff:
		set(s.home, st.Active)
	case mapConnecting:
		set(s.home, st.Active)
		blink(s.server)
	case mapOn:
		set(s.home, st.Paused)
		set(s.server, st.Active) // сервер в нашей же стране — она просто зелёная
	case mapStopping:
		set(s.home, st.Paused)
		blink(s.server)
	case mapFailed:
		set(s.home, st.Active)
		set(s.server, st.Palette.Error)
	}
	return f
}

// Вид карты.
const (
	mapPad     = 0.35 // запас вокруг двух стран — доля их размаха
	mapMinSpan = 24.0 // самый мелкий размах вида, градусов: страна видна с соседями
	mapLatMin  = -58.0
	mapLatMax  = 80.0
)

// mapView — область карты в «плоских» градусах: долгота умножена на косинус
// средней широты, иначе страны вдали от экватора растянуты вширь.
type mapView struct {
	x0, y0, x1, y1 float64 // x — долгота·k, y — широта; y1 сверху
	k              float64 // косинус средней широты
}

// countryBox — границы самого большого кольца страны (материк: без Аляски у США,
// без Гвианы у Франции); ok — страна есть.
func countryBox(code string) (lon0, lat0, lon1, lat1 float64, ok bool) {
	for _, c := range geo.Countries() {
		if c.Code != code || code == "" {
			continue
		}
		best := -1.0
		for _, r := range c.Rings {
			a, b, cc, d := ringBox(r)
			if s := (cc - a) * (d - b); s > best {
				best, lon0, lat0, lon1, lat1 = s, a, b, cc, d
			}
		}
		return lon0, lat0, lon1, lat1, best >= 0
	}
	return 0, 0, 0, 0, false
}

func ringBox(r []geo.Point) (lon0, lat0, lon1, lat1 float64) {
	lon0, lat0, lon1, lat1 = 180, 90, -180, -90
	for _, p := range r {
		lon0, lon1 = min(lon0, float64(p.Lon)), max(lon1, float64(p.Lon))
		lat0, lat1 = min(lat0, float64(p.Lat)), max(lat1, float64(p.Lat))
	}
	return
}

// focus — на чём карта держит внимание: без VPN — на нашей стране, с
// VPN (и пока он включается, выключается или не включился) — на нашей
// стране и стране сервера вместе. Смена фазы — новая картинка: карта
// просто перерисовывается с другим видом.
func (s mapSpec) focus() []string {
	if s.phase == mapOff {
		return []string{s.home}
	}
	return []string{s.home, s.server}
}

// mapFrame — вид, где видны все страны codes, под пропорции картинки w×h;
// ни одной известной — весь мир.
func mapFrame(codes []string, w, h int) mapView {
	lon0, lat0, lon1, lat1 := 180.0, 90.0, -180.0, -90.0
	any := false
	for _, code := range codes {
		if a, b, c, d, ok := countryBox(code); ok {
			lon0, lat0, lon1, lat1 = min(lon0, a), min(lat0, b), max(lon1, c), max(lat1, d)
			any = true
		}
	}
	pad := mapPad
	if !any { // ни одной страны — весь мир, без запаса
		lon0, lat0, lon1, lat1, pad = -170, mapLatMin, 190, mapLatMax, 0
	}
	k := math.Cos((lat0 + lat1) / 2 * math.Pi / 180)
	cx, cy := (lon0+lon1)/2*k, (lat0+lat1)/2
	sw := max((lon1-lon0)*k*(1+2*pad), mapMinSpan)
	sh := max((lat1-lat0)*(1+2*pad), mapMinSpan*0.6)
	// Под пропорции картинки: дотянуть узкую сторону.
	if a := float64(w) / float64(h); sw/sh < a {
		sw = sh * a
	} else {
		sh = sw / a
	}
	return mapView{cx - sw/2, cy - sh/2, cx + sw/2, cy + sh/2, k}
}

// px — точка на картинке w×h.
func (v mapView) px(p geo.Point, w, h int) geo.XY {
	return geo.XY{
		X: (float64(p.Lon)*v.k - v.x0) / (v.x1 - v.x0) * float64(w),
		Y: (v.y1 - float64(p.Lat)) / (v.y1 - v.y0) * float64(h),
	}
}

// visible — кольцо задевает вид.
func (v mapView) visible(r []geo.Point) bool {
	lon0, lat0, lon1, lat1 := ringBox(r)
	return lon1*v.k >= v.x0 && lon0*v.k <= v.x1 && lat1 >= v.y0 && lat0 <= v.y1
}

// Линии и точки — в пикселях экрана (картинка — ровно под ячейки знаков,
// в настоящих пикселях: theme.CellSize).
const (
	mapLine   = 1.0 // толщина границ и берегов: самая тонкая
	mapSimp   = 0.4 // упрощение контура перед рисованием: точки ближе — лишние
	mapIsland = 3.0 // кольцо меньше этого по обеим сторонам — остров: точка без контура
	mapDot    = 0.9 // радиус точки острова
)

// mapImage — картинка карты. Слои снизу вверх: суша (еле видная серая),
// закрашенные страны, границы и острова (серые), острова закрашенных стран
// и кружки мелких закрашенных стран.
func mapImage(s mapSpec) *image.RGBA {
	st := s.theme
	img := image.NewRGBA(image.Rect(0, 0, s.w, s.h)) // прозрачная: под ней фон терминала
	v := mapFrame(s.focus(), s.w, s.h)
	fills := s.fills()
	mark := max(3, float64(s.ch)/5) // радиус кружка мелкой закрашенной страны

	land := vector.NewRasterizer(s.w, s.h)
	lines := newCover(s.w, s.h) // серое: границы, берега, острова
	type hotLayer struct {
		fill *vector.Rasterizer
		dots *cover
		c    color.Color
	}
	var hot []hotLayer
	for _, c := range geo.Countries() {
		col, filled := fills[c.Code]
		var h *hotLayer
		if filled {
			h = &hotLayer{vector.NewRasterizer(s.w, s.h), newCover(s.w, s.h), col}
		}
		bx0, by0, bx1, by1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
		for _, r := range c.Rings {
			if !v.visible(r) {
				continue
			}
			pts := make([]geo.XY, len(r))
			rx0, ry0, rx1, ry1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
			for i, p := range r {
				q := v.px(p, s.w, s.h)
				pts[i] = q
				rx0, ry0, rx1, ry1 = min(rx0, q.X), min(ry0, q.Y), max(rx1, q.X), max(ry1, q.Y)
			}
			bx0, by0, bx1, by1 = min(bx0, rx0), min(by0, ry0), max(bx1, rx1), max(by1, ry1)
			pts = geo.SimplifyRing(pts, mapSimp)
			if rx1-rx0 < mapIsland && ry1-ry0 < mapIsland || len(pts) < 3 {
				dots := lines
				if h != nil {
					dots = h.dots
				}
				dots.disc((rx0+rx1)/2, (ry0+ry1)/2, mapDot)
				continue
			}
			mapRing(land, pts)
			if h != nil {
				mapRing(h.fill, pts)
			}
			for i := range pts {
				lines.line(pts[i], pts[(i+1)%len(pts)], mapLine)
			}
		}
		if h == nil || bx1 < bx0 {
			continue
		}
		if bx1-bx0 < 2*mark && by1-by0 < 2*mark { // страна меньше кружка — кружком
			h.dots.disc((bx0+bx1)/2, (by0+by1)/2, mark)
		}
		hot = append(hot, *h)
	}
	land.Draw(img, img.Bounds(), image.NewUniform(st.Tint[theme.Inactive]), image.Point{})
	for _, h := range hot {
		h.fill.Draw(img, img.Bounds(), image.NewUniform(h.c), image.Point{})
	}
	lines.paint(img, st.Gray[0])
	for _, h := range hot {
		h.dots.paint(img, h.c)
	}
	if s.reveal > 0 {
		reveal(img, s)
	}
	return img
}

// Раскрытие карты — как загружающаяся картинка: проявляется полосами
// сверху вниз, по строке терминала за кадр, с резким краем и ровной
// скоростью.
const mapFrames = mapRows // кадров по theme.PulseFrame: полсекунды

func reveal(img *image.RGBA, s mapSpec) {
	shown := s.h * s.reveal / mapFrames
	for y := shown; y < s.h; y++ {
		clear(img.Pix[img.PixOffset(0, y):][:4*s.w])
	}
}

// mapRing — кольцо в растеризатор (заливка по ненулевому правилу).
func mapRing(z *vector.Rasterizer, r []geo.XY) {
	z.MoveTo(float32(r[0].X), float32(r[0].Y))
	for _, p := range r[1:] {
		z.LineTo(float32(p.X), float32(p.Y))
	}
	z.ClosePath()
}

// cover — сглаженный слой одного цвета: доля покрытия каждого пикселя.
// Фигуры складываются по наибольшему покрытию, а не суммой: на стыках
// отрезков и там, где линии сходятся, нет тёмных узлов и утолщений.
type cover struct {
	w, h int
	a    []float64
}

func newCover(w, h int) *cover { return &cover{w, h, make([]float64, w*h)} }

// shape — покрытие fn (по расстоянию от центра пикселя) в прямоугольнике.
func (c *cover) shape(x0, y0, x1, y1 float64, fn func(x, y float64) float64) {
	ix0, iy0 := max(int(math.Floor(x0)), 0), max(int(math.Floor(y0)), 0)
	ix1, iy1 := min(int(math.Ceil(x1)), c.w-1), min(int(math.Ceil(y1)), c.h-1)
	for y := iy0; y <= iy1; y++ {
		for x := ix0; x <= ix1; x++ {
			if a := fn(float64(x)+0.5, float64(y)+0.5); a > c.a[y*c.w+x] {
				c.a[y*c.w+x] = a
			}
		}
	}
}

// line — отрезок ab толщиной lw со скруглёнными концами.
func (c *cover) line(a, b geo.XY, lw float64) {
	r := lw/2 + 1
	c.shape(min(a.X, b.X)-r, min(a.Y, b.Y)-r, max(a.X, b.X)+r, max(a.Y, b.Y)+r, func(x, y float64) float64 {
		return theme.Edge(geo.SegDist(geo.XY{X: x, Y: y}, a, b), lw/2)
	})
}

// disc — круг радиуса r.
func (c *cover) disc(cx, cy, r float64) {
	c.shape(cx-r-1, cy-r-1, cx+r+1, cy+r+1, func(x, y float64) float64 {
		return theme.Edge(math.Hypot(x-cx, y-cy), r)
	})
}

// paint — положить слой цветом col поверх img.
func (c *cover) paint(img *image.RGBA, col color.Color) {
	cr, cg, cb, ca := col.RGBA()
	src := [4]float64{float64(cr) / 257, float64(cg) / 257, float64(cb) / 257, float64(ca) / 257}
	for i, a := range c.a {
		if a <= 0 {
			continue
		}
		px := img.Pix[4*i : 4*i+4]
		for j := range 4 {
			px[j] = uint8(math.Round(src[j]*a + float64(px[j])*(1-a*src[3]/255)))
		}
	}
}
