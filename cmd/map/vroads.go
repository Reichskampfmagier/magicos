package main

import (
	"image"
	"image/color"
	"math"
	"strings"

	"magicos/internal/theme"
)

// Дороги и железные дороги (слой roads). Рисуются по уровням: тоннели
// (бледно, без обводки), на земле, мосты (поверх, с краями по обе
// стороны). Внутри уровня — сначала все обводки, потом линии от мелких к
// крупным, потом железные дороги, потом стрелки одностороннего движения.

// lineStyle — как рисовать вид линий (толщины — на зуме 14, в пикселях):
// цвет, толщина, тёмная обводка под линией (её полная толщина; 0 — без),
// пунктир (штрих и промежуток; 0 — сплошная).
type lineStyle struct {
	c         color.Color
	w, casing float64
	dash, gap float64
}

// lineWidths — толщины по акцентам: [вид][акцент] = {толщина, обводка,
// штрих, промежуток}. Виды — как в theme.MapColors.Lines.
var lineWidths = map[string][3][4]float64{
	//            normal               rail                 roads
	"motorway":  {{3.0, 5.4, 0, 0}, {1.6, 0, 0, 0}, {4.2, 6.8, 0, 0}},
	"trunk":     {{2.6, 4.8, 0, 0}, {1.5, 0, 0, 0}, {3.8, 6.2, 0, 0}},
	"primary":   {{2.2, 4.0, 0, 0}, {1.3, 0, 0, 0}, {3.0, 5.0, 0, 0}},
	"secondary": {{1.9, 3.5, 0, 0}, {1.1, 0, 0, 0}, {2.6, 4.4, 0, 0}},
	"tertiary":  {{1.6, 3.0, 0, 0}, {1.0, 0, 0, 0}, {2.2, 3.8, 0, 0}},
	"local":     {{1.2, 2.4, 0, 0}, {0.8, 0, 0, 0}, {1.6, 3.0, 0, 0}},
	"street":    {{0.8, 0, 0, 0}, {0.5, 0, 0, 0}, {1.0, 0, 0, 0}},
	"track":     {{0.9, 0, 3, 2}, {0, 0, 0, 0}, {1.1, 0, 3, 2}},
	"path":      {{0.7, 0, 1.5, 1.5}, {0, 0, 0, 0}, {0.9, 0, 1.5, 1.5}},
	"steps":     {{1.8, 0, 0.5, 0.7}, {0, 0, 0, 0}, {2.0, 0, 0.5, 0.7}},
	"rail":      {{1.6, 3.0, 0, 0}, {2.4, 4.4, 0, 0}, {1.2, 0, 0, 0}},
	"railtie":   {{1.0, 0, 4, 4}, {6.6, 0, 1.3, 3.7}, {0, 0, 0, 0}},
	"narrow":    {{1.2, 2.2, 0, 0}, {1.8, 3.4, 0, 0}, {0.9, 0, 0, 0}},
	"yard":      {{0.8, 0, 0, 0}, {1.3, 0, 0, 0}, {0.7, 0, 0, 0}},
	"tram":      {{0.8, 0, 0, 0}, {1.4, 0, 0, 0}, {0.7, 0, 0, 0}},
	"light":     {{1.0, 0, 0, 0}, {1.6, 0, 0, 0}, {0.8, 0, 0, 0}},
	"subway":    {{1.0, 0, 3, 2}, {2.2, 3.8, 0, 0}, {0.8, 0, 3, 2}},
	"disused":   {{0.8, 0, 2, 3}, {1.0, 0, 2, 3}, {0.6, 0, 2, 3}},
	"platform":  {{2.4, 0, 0, 0}, {2.4, 0, 0, 0}, {2.0, 0, 0, 0}},
}

// railOrder — железные дороги снизу вверх: главные пути — поверх всего.
var railOrder = []string{"platform", "disused", "yard", "tram", "light", "subway", "narrow", "rail"}

// LinkScale — съезды и развязки (вид с «~link») тоньше своей дороги.
const LinkScale = 0.7

// roadOrder — дороги снизу вверх: крупные — поверх мелких, съезд — под
// своей дорогой.
var roadOrder = []string{
	"path", "steps", "track", "street", "local",
	"tertiary~link", "tertiary", "secondary~link", "secondary", "primary~link", "primary",
	"trunk~link", "trunk", "motorway~link", "motorway",
}

// Зумы дорог.
const (
	PathZoom   = 15 // тропы, лестницы, велодорожки
	OnewayZoom = 16 // стрелки одностороннего движения
)

// RailGlowW — толщина ореола железной дороги в акценте rail.
const RailGlowW = 10

// style — вид линий name в текущем акценте; цвет nil — не рисовать.
func (s vecStyle) style(name string) lineStyle {
	base, link := strings.CutSuffix(name, "~link")
	w := lineWidths[base][s.emph]
	st := lineStyle{w: w[0], casing: w[1], dash: w[2], gap: w[3]}
	if base == "railtie" {
		st.c = s.c.RailTie[s.emph]
	} else {
		st.c = s.c.Lines[base][s.emph]
	}
	if link {
		st.w, st.casing = st.w*LinkScale, st.casing*LinkScale
	}
	return st
}

// roadClass — вид дороги для рисовалки на зуме z; "" — не дорога или
// ещё не видна.
func roadClass(f feature, z int) string {
	d := f.str("kind_detail")
	base, link := strings.CutSuffix(d, "_link")
	switch base {
	case "motorway", "trunk", "primary", "secondary", "tertiary":
		if link {
			return base + "~link"
		}
		return base
	case "residential", "unclassified", "road", "living_street":
		return "local"
	case "service", "pedestrian", "busway":
		return "street"
	case "track":
		return "track"
	case "steps":
		if z >= PathZoom {
			return "steps"
		}
	case "footway", "path", "cycleway", "bridleway", "corridor":
		if z >= PathZoom {
			return "path"
		}
	}
	return ""
}

// railClass — вид железной дороги на зуме z; "" — не она.
func railClass(f feature, z int) string {
	if f.str("kind") != "rail" {
		return ""
	}
	switch f.str("kind_detail") {
	case "subway":
		return "subway"
	case "tram":
		return "tram"
	case "light_rail", "monorail", "funicular", "miniature":
		return "light"
	case "narrow_gauge":
		return "narrow"
	case "disused", "construction":
		return "disused"
	case "platform":
		if z >= PathZoom {
			return "platform"
		}
		return ""
	}
	if f.str("service") != "" { // станционные пути, разъезды
		return "yard"
	}
	return "rail"
}

// isPath — вид пешеходный: тропа или лестница (скрываются вместе, меню N).
func isPath(class string) bool { return class == "path" || class == "steps" }

// roadLevel — уровень линии: -1 тоннель, 0 на земле, 1 мост.
func roadLevel(f feature) int {
	switch {
	case f.tags["is_tunnel"] == true:
		return -1
	case f.tags["is_bridge"] == true:
		return 1
	}
	return 0
}

// TunnelFade — насколько видна дорога в тоннеле (доля её цвета на суше).
const TunnelFade = 0.4

// Мост: края — по столько пикселей (на зуме 14) с каждой стороны шире
// дороги, между краем и дорогой — полоска фона.
const (
	BridgeEdgeW = 1.0
	BridgeGapW  = 0.5
)

// roads — дороги и железные дороги слоя l.
func (p *painter) roads(l layer) {
	for lvl := -1; lvl <= 1; lvl++ {
		p.roadLevel(l, lvl)
	}
}

// roadLevel — линии одного уровня (roadLevel). В акценте rail железные
// дороги в тоннелях (метро) рисуются как на земле — поверх дорог.
func (p *painter) roadLevel(l layer, lvl int) {
	s := p.s
	railLevel := func(f feature) int {
		if s.emph == emphRail {
			return max(roadLevel(f), 0)
		}
		return roadLevel(f)
	}
	got := map[string][][][2]float32{}
	for _, n := range roadOrder {
		if s.noPaths && isPath(n) {
			continue
		}
		got[n] = p.lines(l, func(f feature) bool {
			return f.str("kind") != "rail" && roadLevel(f) == lvl && roadClass(f, s.zoom) == n
		})
	}
	for _, n := range railOrder {
		got[n] = p.lines(l, func(f feature) bool { return railLevel(f) == lvl && railClass(f, s.zoom) == n })
	}
	// В тоннеле — бледно и без обводок.
	fade := func(c color.Color) color.Color {
		if c == nil || lvl >= 0 {
			return c
		}
		return theme.Mix(s.c.Land, c, TunnelFade)
	}
	// Мост: края, потом полоска фона — шире самой широкой части линии.
	if lvl > 0 {
		for _, n := range append(append([]string{}, roadOrder...), railOrder...) {
			st := s.style(n)
			if st.c == nil || len(got[n]) == 0 {
				continue
			}
			w := max(st.w, st.casing)
			p.stroke(got[n], s.c.BridgeEdge, w+2*(BridgeEdgeW+BridgeGapW), 0, 0)
			p.stroke(got[n], s.c.Casing, w+2*BridgeGapW, 0, 0)
		}
	}
	// Сначала все обводки, потом линии: обводка не ложится на соседнюю дорогу.
	if lvl >= 0 {
		for _, n := range roadOrder {
			if st := s.style(n); st.c != nil {
				p.stroke(got[n], s.c.Casing, st.casing, 0, 0)
			}
		}
	}
	for _, n := range roadOrder {
		st := s.style(n)
		p.stroke(got[n], fade(st.c), st.w, st.dash, st.gap)
	}
	// Железные дороги — поверх: ореол главных путей (в акценте rail),
	// потом по видам — обводка и линия, у главных путей — штрихи.
	if s.emph == emphRail && lvl >= 0 {
		p.stroke(got["rail"], s.c.RailGlow, RailGlowW, 0, 0)
	}
	for _, n := range railOrder {
		st := s.style(n)
		if lvl >= 0 {
			p.stroke(got[n], s.c.Casing, st.casing, 0, 0)
		}
		p.stroke(got[n], fade(st.c), st.w, st.dash, st.gap)
	}
	if t := s.style("railtie"); lvl >= 0 {
		p.stroke(got["rail"], t.c, t.w, t.dash, t.gap)
	}
	if s.zoom >= OnewayZoom && lvl >= 0 {
		p.oneway(l, lvl)
	}
}

// Стрелки одностороннего движения: шаг вдоль дороги (пиксели картинки),
// длина «плеча» и толщина (на зуме 14). Стрелка шире узкой дороги:
// заливка — светлая, цвета своей дороги, контур (ArrowEdge) — тёмный, так
// она видна и на дороге, и за её краями.
const (
	ArrowStep = 40
	ArrowArm  = 2.0
	ArrowW    = 0.6
	ArrowEdge = 0.9 // контур с каждой стороны, пиксели
)

// oneway — стрелки на односторонних дорогах уровня lvl: «галочки»
// острием по ходу движения, светлые с тёмным контуром.
func (p *painter) oneway(l layer, lvl int) {
	s := p.s
	at := p.at(l)
	arm := float32(widthAt(ArrowArm, s.zoom))
	w := float32(widthAt(ArrowW, s.zoom))
	edge := newRaster()
	fill := map[color.Color]*raster{} // заливка — цветом своей дороги
	any := false
	for _, f := range l.features {
		dir, _ := f.num("oneway")
		cl := roadClass(f, s.zoom)
		if dir == 0 || f.typ != geomLine || roadLevel(f) != lvl || cl == "" || s.style(cl).c == nil || s.noPaths && isPath(cl) {
			continue
		}
		c := s.style(cl).c
		in := fill[c]
		if in == nil {
			in = newRaster()
			fill[c] = in
		}
		for _, line := range f.parts {
			pts := make([][2]float32, len(line))
			for i, q := range line {
				pts[i] = at(q)
			}
			for _, a := range arrowsAlong(pts, ArrowStep) {
				dx, dy := a[2]*float32(dir), a[3]*float32(dir)
				tip := [2]float32{a[0] + dx*arm/2, a[1] + dy*arm/2}
				back := [2]float32{tip[0] - dx*arm, tip[1] - dy*arm}
				nx, ny := -dy*arm*0.7, dx*arm*0.7
				v := [][2]float32{{back[0] + nx, back[1] + ny}, tip, {back[0] - nx, back[1] - ny}}
				if strokeLine(in, v, w, true) {
					strokeLine(edge, v, w+2*ArrowEdge, true)
					any = true
				}
			}
		}
	}
	if !any {
		return
	}
	edge.draw(p.img, image.NewUniform(s.c.Arrow))
	for c, in := range fill {
		in.draw(p.img, image.NewUniform(c))
	}
}

// arrowsAlong — точки на линии через каждые step пикселей (первая — на
// полшага от начала; линия короче шага — одна посередине) и направление
// линии в них: x, y, dx, dy.
func arrowsAlong(pts [][2]float32, step float32) [][4]float32 {
	var total float32
	for i := 0; i+1 < len(pts); i++ {
		total += dist32(pts[i], pts[i+1])
	}
	if total < step/3 {
		return nil
	}
	next := min(step/2, total/2)
	var out [][4]float32
	var done float32
	for i := 0; i+1 < len(pts); i++ {
		a, b := pts[i], pts[i+1]
		l := dist32(a, b)
		if l == 0 {
			continue
		}
		for next < done+l {
			t := (next - done) / l
			out = append(out, [4]float32{a[0] + (b[0]-a[0])*t, a[1] + (b[1]-a[1])*t, (b[0] - a[0]) / l, (b[1] - a[1]) / l})
			next += step
		}
		done += l
	}
	return out
}

// dist32 — расстояние между точками.
func dist32(a, b [2]float32) float32 {
	return float32(math.Hypot(float64(b[0]-a[0]), float64(b[1]-a[1])))
}
