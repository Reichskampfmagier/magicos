package main

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"path/filepath"

	xdraw "golang.org/x/image/draw"

	"magicos/internal/theme"
)

// Точка на карте: значок, картинка и текст — по настройкам точки (меню F).
//   - Картинка: center — вместо значка, top / bottom — над или под ним.
//   - Текст: bottom (обычно), top, center — вместо значка (так точка —
//     просто надпись).
//   - Текст и картинка с одной стороны: текст ближе к точке, картинка —
//     за ним.
//   - Размер (картинки и текста): standard — как значки и подписи карты
//     (текст тогда — среди подписей и не налезает на них); ×N — во столько
//     раз крупнее, на экране не меняется с зумом; метры — на местности,
//     растёт и уменьшается с зумом. Крупный текст рисуется прямо в карте.
//   - Рамка у картинки — пиксель, чёрная; у выделенной — ещё светлый
//     пиксель снаружи.
// Один рисовальщик и для тайлов, и для выделенной точки поверх.

// Пределы размеров на экране, пиксели: мельче — не видно (не рисуем).
// Картинка в памяти — не крупнее FixedImgMax, текст — FixedTextMax
// (память и время); крупнее они растягиваются при рисовании — растут
// дальше, только мягче. Совсем огромные — не растут (DrawMax).
const (
	FixedImgMin  = 4
	FixedImgMax  = 2048
	FixedTextMin = 5
	DrawMax      = 1 << 15
	pointGap     = 2.0 // между значком и картинкой (на клетку 18)
)

// Размер в стиле точки: 0 — standard, < 0 — ×N на экране, > 0 — метры.

// screenTimes — во сколько раз крупнее standard размер size; 0 — не
// экранный.
func screenTimes(size int) int { return max(-size, 0) }

// metersAt — сколько пикселей на зуме z займут meters на широте lat.
func metersAt(meters int, lat float64, z int) float64 {
	return float64(meters) / metersPerPixel(lat, z)
}

// imageSide — сторона картинки точки в пикселях; 0 — не рисовать.
func imageSide(s objStyle, scale, lat float64, z int) int {
	var px float64
	switch {
	case s.ImgSize == 0:
		return thumbPx(scale)
	case s.ImgSize < 0:
		px = float64(thumbPx(scale) * screenTimes(s.ImgSize))
	default:
		px = metersAt(s.ImgSize, lat, z)
	}
	if px < FixedImgMin {
		return 0
	}
	return int(math.Round(min(px, DrawMax)/4) * 4) // шагом 4 — меньше вариантов в памяти
}

// labelPx — высота шрифта подписи-имени объекта при масштабе scale.
func labelPx(scale float64) float64 {
	return math.Round(math.Round(scale*18) * labelScale[levelObject])
}

// textPx — высота крупного текста (×N или метры) в пикселях; 0 — не
// рисовать (или он — подписью).
func textPx(s objStyle, scale, lat float64, z int) float64 {
	var px float64
	switch {
	case s.TextSize == 0:
		return 0
	case s.TextSize < 0:
		px = labelPx(scale) * float64(screenTimes(s.TextSize))
	default:
		px = metersAt(s.TextSize, lat, z)
	}
	if px < FixedTextMin {
		return 0
	}
	return min(px, DrawMax)
}

// textHeight — высота строки шрифта (подъём и спуск) размером px.
func textHeight(bold bool, px float64) float64 {
	labelMu.Lock()
	defer labelMu.Unlock()
	face := theme.TermFace(bold, math.Round(px))
	if face == nil {
		return px
	}
	m := face.Metrics()
	return float64(m.Ascent+m.Descent) / 64
}

// pointView — точка, готовая к рисованию в пикселях.
type pointView struct {
	at      [2]float32
	c       color.Color  // цвет точки
	marker  bool         // круглый значок (нет — его заменяет картинка или текст)
	img     *image.NRGBA // не крупнее FixedImgMax
	side    int          // сторона картинки на экране
	imgPos  string       // center · top · bottom
	text    string
	textFg  color.Color
	textPx  float64     // крупный текст (рисуется здесь); 0 — нет (или он — подписью)
	textH   float64     // высота строки текста; 0 — текста нет
	textPos string      // center · top · bottom
	halo    color.Color // обводка букв
}

// newPointView — как нарисовать точку o (стиль s, текст label, картинка
// file) в пикселе at при масштабе scale на зуме z.
func newPointView(st theme.Styles, at [2]float32, s objStyle, label, file string, lat, scale float64, z int) pointView {
	v := pointView{at: at, c: drawColor(st.Map, s.Color), marker: true, text: label, textPos: or(s.TextPos, "bottom"),
		imgPos: or(s.ImgPos, "center"), halo: st.Map.LabelHalo}
	v.textFg = v.c
	if s.TextColor != "" {
		v.textFg = drawColor(st.Map, s.TextColor)
	}
	if file != "" {
		if side := imageSide(s, scale, lat, z); side > 0 {
			v.img, v.side = thumbs.get(file, min(side, FixedImgMax)), side
		}
	}
	if v.img != nil && v.imgPos == "center" {
		v.marker = false // вместо значка
	}
	if label != "" && v.textPos == "center" {
		v.marker = false // надпись вместо значка
	}
	if label != "" {
		v.textPx = textPx(s, scale, lat, z)
		switch {
		case v.textPx > 0:
			v.textH = textHeight(true, min(v.textPx, FixedTextMax)) * max(v.textPx/FixedTextMax, 1)
		case s.TextSize == 0:
			v.textH = textHeight(labelBold[levelObject], labelPx(scale))
		}
	}
	return v
}

// core — полувысота середины точки: значок, картинка или текст вместо
// него.
func (v pointView) core(scale float64) float64 {
	c := 0.0
	if v.marker {
		c = (objPointR + objEdgeW) * scale
	}
	if v.img != nil && v.imgPos == "center" {
		c = max(c, float64(v.side+2)/2)
	}
	if v.textH > 0 && v.textPos == "center" {
		c = max(c, v.textH/2)
	}
	return c
}

// textOff — сдвиг середины текста от точки по вертикали: > 0 — вниз.
// Так же ставит подпись раскладка подписей (placeLabels): поле 1 + 1.
func (v pointView) textOff(scale float64) float64 {
	d := v.core(scale) + v.textH/2 + 3
	switch v.textPos {
	case "center":
		return 0
	case "top":
		return -d
	}
	return d
}

// imgStart — насколько от точки начинается рамка картинки сверху или
// снизу: за значком, а если текст с той же стороны — за текстом.
func (v pointView) imgStart(scale float64) float64 {
	if v.textH > 0 && v.textPos == v.imgPos {
		return v.core(scale) + v.textH + 4
	}
	return v.core(scale) + pointGap*scale
}

// labelMark — сдвиг подписи от точки для раскладки подписей: > 0 — под
// точкой, < 0 — над ней, 0 — по центру.
func (v pointView) labelMark(scale float64) float64 {
	c := v.core(scale) + 1
	switch v.textPos {
	case "center":
		return 0
	case "top":
		return -c
	}
	return c
}

// draw — точка на dst (выделенная — с ободком у картинки, значок крупнее).
// Возвращает, где рисовала.
func (v pointView) draw(dst *image.RGBA, scale float64, edge color.Color, sel bool) image.Rectangle {
	var box image.Rectangle
	r := objPointR * scale
	if sel {
		r += objSelW * scale
	}
	if v.marker {
		z := newRaster()
		polyCircle(z, v.at, r+objEdgeW*scale)
		z.draw(dst, image.NewUniform(edge))
		z = newRaster()
		polyCircle(z, v.at, r)
		z.draw(dst, image.NewUniform(v.c))
		e := int(r+objEdgeW*scale) + 1
		box = image.Rect(int(v.at[0])-e, int(v.at[1])-e, int(v.at[0])+e+1, int(v.at[1])+e+1)
	}
	if v.img != nil {
		s := v.side
		cx, cy := int(v.at[0]), int(v.at[1])
		start := int(math.Round(v.imgStart(scale)))
		y0 := cy - s/2
		switch v.imgPos {
		case "top":
			y0 = cy - start - s - 1
		case "bottom":
			y0 = cy + start + 1
		}
		photo := image.Rect(cx-s/2, y0, cx-s/2+s, y0+s)
		frame := photo.Inset(-1) // рамка — пиксель, чёрная
		outer := frame
		if sel {
			outer = frame.Inset(-1)
			draw.Draw(dst, outer, image.NewUniform(color.White), image.Point{}, draw.Src)
		}
		draw.Draw(dst, frame, image.NewUniform(color.Black), image.Point{}, draw.Src)
		if s == v.img.Rect.Dx() {
			draw.Draw(dst, photo, v.img, image.Point{}, draw.Src)
		} else { // крупнее, чем в памяти: растянуть — только видимый кусок
			xdraw.ApproxBiLinear.Scale(dst, photo, v.img, v.img.Rect, xdraw.Src, nil)
		}
		box = box.Union(outer)
	}
	if v.textPx > 0 {
		if sp := fixedSprite(v.text, v.textPx, v.textFg, v.halo); sp != nil {
			f := max(v.textPx/FixedTextMax, 1) // крупнее, чем в памяти, — растянуть
			w, h := int(float64(sp.Rect.Dx())*f), int(float64(sp.Rect.Dy())*f)
			cx, cy := float64(v.at[0]), float64(v.at[1])+v.textOff(scale)
			r := image.Rect(0, 0, w, h).Add(image.Pt(int(cx)-w/2, int(math.Round(cy-float64(h)/2))))
			if f == 1 {
				draw.Draw(dst, r, sp, image.Point{}, draw.Over)
			} else {
				xdraw.ApproxBiLinear.Scale(dst, r, sp, sp.Rect, xdraw.Over, nil)
			}
			box = box.Union(r)
		}
	}
	return box
}

// pointPad — насколько точка со стилем s и текстом text в размере ×N
// выходит за свой пиксель, пиксели на клетку 18; 0 — не выходит дальше
// обычного (objMargin).
func pointPad(s objStyle, text string) float64 {
	img := ThumbSize * float64(screenTimes(s.ImgSize))
	txt := 0.0
	if text != "" {
		txt = 18 * labelScale[levelObject] * float64(screenTimes(s.TextSize)) * 1.3
	}
	if img == 0 && txt == 0 {
		return 0
	}
	w := txt * 0.4 * float64(len([]rune(text))) // полширины текста
	return max(img+txt, w) + objMargin
}

// pointFile — файл картинки точки o в папке dir; "" — нет.
func pointFile(o object, dir string) string {
	if o.Image == "" || dir == "" {
		return ""
	}
	return filepath.Join(dir, o.Image)
}
