package main

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"

	"magicos/internal/theme"
)

// Объекты холста на кадре карты — поверх тайлов и подписей, под прицелом.
// Каждая фигура — цветом из палитры рисования с тёмной обводкой
// (DrawEdge): читается и на карте, и на снимке. Выбранный объект — толще,
// с вершинами. Рисуемая фигура — вершины, отрезки и пунктир от последней
// вершины к прицелу (у зоны — и к первой).

// Размеры — на клетку высотой 18 пикселей (k = ch/18).
const (
	objLineW  = 2.4 // линия
	objEdgeW  = 1.6 // обводка с каждой стороны
	objSelW   = 1.6 // выбранная — толще на столько
	objPointR = 4.5 // точка
	objVertex = 3.0 // вершина выбранной и рисуемой фигуры (половина стороны)
)

// drawSnap — что рисовать на кадре: объекты холста, выбранный, рисуемая
// фигура (копии — кадр рисуется в фоне).
type drawSnap struct {
	objs   []object // поверх слоя: выбранный (остальные — в слое)
	sel    int
	draft  *drawing
	layer  *objLayer // объекты тайлами; nil — нет
	mids   bool      // у выбранного — середины рёбер (клик — новая вершина)
	vsel   *vref     // выбранная вершина (режим вершин); nil — нет
	multi  bool      // objs — все выделенные (толще, без вершин)
	imgDir string    // картинки точек холста
}

// orientPx — кольцо в пикселях обходом по часовой (outer) или против.
func orientPx(r [][2]float32, outer bool) [][2]float32 {
	a := 0.0
	for i := 0; i+1 < len(r); i++ {
		a += float64(r[i][0])*float64(r[i+1][1]) - float64(r[i+1][0])*float64(r[i][1])
	}
	if (a > 0) == outer {
		return r
	}
	out := make([][2]float32, len(r))
	for i, p := range r {
		out[len(r)-1-i] = p
	}
	return out
}

// snapBox — где на кадре w×h фигуры (с запасом на обводку и вершины);
// пусто — все за краем.
func snapBox(v view, w, h, k float64, s drawSnap) image.Rectangle {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	add := func(p lonLat) {
		x, y := framePixel(v, w, h, p)
		x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
	}
	for _, o := range s.objs {
		for _, p := range o.Pts {
			add(p)
		}
		for _, part := range o.Parts {
			for _, r := range part {
				for _, p := range r {
					add(p)
				}
			}
		}
	}
	if d := s.draft; d != nil && len(d.pts) > 0 {
		for _, p := range d.pts {
			add(p)
		}
		x0, y0, x1, y1 = min(x0, w/2), min(y0, h/2), max(x1, w/2), max(y1, h/2) // пунктир к прицелу
	}
	if x0 > x1 {
		return image.Rectangle{}
	}
	m := (objPointR + objSelW + 2*objEdgeW + objVertex) * k * 2
	for _, o := range s.objs {
		if o.Kind == kindPoint && o.Image != "" { // картинка над или под значком, между ними — подпись
			m = max(m, (objMargin+objSelW+2)*k)
		}
	}
	r := image.Rect(int(math.Floor(x0-m)), int(math.Floor(y0-m)), int(math.Ceil(x1+m)), int(math.Ceil(y1+m)))
	return r.Intersect(image.Rect(0, 0, int(w), int(h)))
}

// over — слой RGBA (альфа умножена) поверх кадра NRGBA на месте слоя.
func over(dst *image.NRGBA, src *image.RGBA) { overAt(dst, src, image.Point{}) }

// overAt — то же, слой сдвинут на at. Свой цикл: общий draw.Draw для такой
// пары считает каждый пиксель через интерфейсы и на большом кадре тормозит.
func overAt(dst *image.NRGBA, src *image.RGBA, at image.Point) {
	r := src.Rect.Add(at).Intersect(dst.Rect)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		si := src.PixOffset(r.Min.X-at.X, y-at.Y)
		di := dst.PixOffset(r.Min.X, y)
		for x := r.Min.X; x < r.Max.X; x, si, di = x+1, si+4, di+4 {
			// Альфа умножена: пустой пиксель — четыре нуля. Пустые — парами.
			for x+1 < r.Max.X && binary.LittleEndian.Uint64(src.Pix[si:si+8]) == 0 {
				x, si, di = x+2, si+8, di+8
			}
			if x >= r.Max.X {
				break
			}
			sa := uint32(src.Pix[si+3])
			if sa == 0 {
				continue
			}
			s, d := src.Pix[si:si+4:si+4], dst.Pix[di:di+4:di+4]
			if sa == 255 {
				d[0], d[1], d[2], d[3] = s[0], s[1], s[2], 255
				continue
			}
			da := uint32(d[3])
			if da == 255 { // под фигурой карта: без деления на итоговую непрозрачность
				inv := 255 - sa
				d[0] = uint8(uint32(s[0]) + (uint32(d[0])*inv+127)/255)
				d[1] = uint8(uint32(s[1]) + (uint32(d[1])*inv+127)/255)
				d[2] = uint8(uint32(s[2]) + (uint32(d[2])*inv+127)/255)
				continue
			}
			oa := sa + da*(255-sa)/255 // итоговая непрозрачность
			for c := range 3 {
				pc := uint32(s[c]) + uint32(d[c])*da/255*(255-sa)/255 // с умноженной альфой
				d[c] = uint8(min(pc*255/oa, 255))
			}
			d[3] = uint8(oa)
		}
	}
}

// drawColor — цвет по имени из палитры; нет такого — первый.
func drawColor(c theme.MapColors, name string) color.Color {
	for _, nc := range c.Draw {
		if nc.Name == name {
			return nc.C
		}
	}
	if len(c.Draw) > 0 {
		return c.Draw[0].C
	}
	return color.White
}

// drawObjects — объекты и рисуемая фигура на картинке кадра img вида v.
func drawObjects(img *image.NRGBA, st theme.Styles, v view, k float64, s drawSnap) {
	if len(s.objs) == 0 && s.draft == nil {
		return
	}
	w, h := float64(img.Rect.Dx()), float64(img.Rect.Dy())
	box := snapBox(v, w, h, k, s)
	for _, o := range s.objs { // крупные картинка и текст — весь кадр
		if o.Kind == kindPoint && (o.Style.ImgSize != 0 || o.Style.TextSize != 0) {
			box = image.Rect(0, 0, int(w), int(h))
		}
	}
	if box.Empty() {
		return // всё за краем кадра
	}
	layer := image.NewRGBA(box) // только вокруг фигур: кадр бывает в миллионы пикселей
	at := func(p lonLat) [2]float32 {
		x, y := framePixel(v, w, h, p)
		return [2]float32{float32(x), float32(y)}
	}
	line := func(pts []lonLat, closedRing bool) [][2]float32 {
		out := make([][2]float32, 0, len(pts)+1)
		for _, p := range pts {
			out = append(out, at(p))
		}
		if closedRing && len(out) > 0 {
			out = append(out, out[0])
		}
		return out
	}
	edge := st.Map.DrawEdge
	stroke := func(ls [][][2]float32, c color.Color, lw float64, dash bool) {
		z := newRaster()
		any := false
		for _, l := range ls {
			parts := [][][2]float32{l}
			if dash {
				parts = dashed(l, float32(6*k), float32(4*k))
			}
			for _, q := range parts {
				if strokeLineIn(z, q, float32(lw), !dash, float32(w), float32(h)) {
					any = true
				}
			}
		}
		if any {
			z.draw(layer, image.NewUniform(c))
		}
	}
	// Линия с обводкой: сначала тёмная пошире, потом цвет.
	outlined := func(ls [][][2]float32, c color.Color, lw float64, style string) {
		stroke(ls, edge, lw+2*objEdgeW*k, false)
		switch style {
		case "dashed":
			ls2 := [][][2]float32{}
			for _, l := range ls {
				ls2 = append(ls2, dashed(l, float32(10*k), float32(6*k))...)
			}
			stroke(ls2, c, lw, false)
		case "dotted":
			ls2 := [][][2]float32{}
			for _, l := range ls {
				ls2 = append(ls2, dashed(l, float32(lw), float32(lw*2))...)
			}
			stroke(ls2, c, lw, false)
		default:
			stroke(ls, c, lw, false)
		}
	}
	square := func(p [2]float32, r float64, c color.Color) {
		z := newRaster()
		r32 := float32(r)
		z.MoveTo(p[0]-r32, p[1]-r32)
		z.LineTo(p[0]+r32, p[1]-r32)
		z.LineTo(p[0]+r32, p[1]+r32)
		z.LineTo(p[0]-r32, p[1]+r32)
		z.ClosePath()
		z.draw(layer, image.NewUniform(c))
	}
	vertices := func(pts []lonLat, c color.Color) {
		for _, p := range pts {
			q := at(p)
			square(q, (objVertex+objEdgeW)*k, edge)
			square(q, objVertex*k, c)
		}
	}

	for _, o := range s.objs {
		c := drawColor(st.Map, o.Style.Color)
		lw := objLineW * k
		sel := o.ID == s.sel || s.multi // выделенный — толще
		handles := sel && !s.multi      // вершины — у одного выделенного
		if sel {
			lw += objSelW * k
		}
		switch o.Kind {
		case kindPoint: // как в тайле, выделенная — крупнее и с ободком у картинки
			newPointView(st, at(o.Pts[0]), o.Style, o.Label, pointFile(o, s.imgDir), o.Pts[0][1], k, v.Zoom).draw(layer, k, edge, sel)
		case kindText: // надпись — подписью; выбранная — с меткой в своей точке
			if sel {
				vertices(o.Pts, c)
			}
		case kindLine:
			outlined([][][2]float32{line(o.Pts, false)}, c, lw, o.Style.Line)
			if handles {
				vertices(o.Pts, c)
			}
		case kindZone:
			// Кольца в пикселях: внешние и дыры — обходом в разные стороны,
			// тогда заливка и штриховка вычитают дыры.
			var shape [][][2]float32
			for _, part := range o.Parts {
				for i, r := range part {
					if l := line(r, true); len(l) >= 4 {
						shape = append(shape, orientPx(l, i == 0))
					}
				}
			}
			if o.Style.Fill > 0 {
				z := newRaster()
				for _, l := range shape {
					z.MoveTo(l[0][0], l[0][1])
					for _, q := range l[1:] {
						z.LineTo(q[0], q[1])
					}
					z.ClosePath()
				}
				z.draw(layer, image.NewUniform(fillColor(c, o.Style.Fill)))
			}
			if o.Style.Hatch {
				cx, cy := project(v.Lat, v.Lon, v.Zoom)
				hatch(layer, shape, c, k, cx-w/2, cy-h/2)
			}
			outlined(shape, c, lw, o.Style.Line)
			if handles {
				for _, part := range o.Parts {
					for _, r := range part {
						vertices(r, c)
					}
				}
			}
		}
	}

	// Выбранный: середины рёбер — полые квадраты (клик — новая вершина);
	// выбранная вершина — крупнее и светлее.
	if s.mids {
		for _, o := range s.objs {
			c := drawColor(st.Map, o.Style.Color)
			for _, e := range edges(o) {
				q := at(midpoint(o, e))
				square(q, (objVertex+objEdgeW)*k, edge)
				square(q, objVertex*k, c)
				square(q, (objVertex-1.2)*k, edge)
			}
			if s.vsel != nil && len(vertexRefs(o)) > 0 {
				q := at(o.vtx(*s.vsel))
				square(q, (objVertex+objSelW+objEdgeW)*k, edge)
				square(q, (objVertex+objSelW)*k, st.Map.Draw[len(st.Map.Draw)-1].C)
			}
		}
	}
	if d := s.draft; d != nil {
		c := drawColor(st.Map, "")
		lw := objLineW * k
		if len(d.pts) > 0 {
			outlined([][][2]float32{line(d.pts, false)}, c, lw, "")
			// Пунктир от последней вершины к прицелу, у зоны — и к первой.
			cross := [2]float32{float32(w / 2), float32(h / 2)}
			rubber := [][][2]float32{{at(d.pts[len(d.pts)-1]), cross}}
			if d.kind == kindZone && len(d.pts) >= 2 {
				rubber = append(rubber, [][2]float32{cross, at(d.pts[0])})
			}
			stroke(rubber, edge, lw+2*objEdgeW*k/2, true)
			stroke(rubber, c, lw/2+0.5, true)
			vertices(d.pts, c)
		}
	}
	over(img, layer)
}
