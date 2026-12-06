package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/image/vector"

	"magicos/internal/theme"
)

// Индикатор со спутником справа в блоке image — картинкой kitty на обе
// строки блока, рисунок из макета. Цвет — состояние снимка, как значок
// строки imagery в api: серый — снимка нет, зелёный — есть, оранжевый —
// ищется или грузится, коралловый — ошибка. Волны под спутником у серого
// — тусклые. Места не хватает или графики нет — индикатора нет.

// SatIndID — номер картинки индикатора (цвет её заполнителей).
const SatIndID = 0x4D0E05

// Рисунок — в единицах макета (viewBox 100×76), линия — 1.6 единицы.
const satLine = 1.6

// satBounds — видимые края рисунка в единицах макета (x0, y0, x1, y1) с
// полтолщины линии: от панелей слева и справа, от шарика антенны до
// нижней волны. Поля картинки (picBox) — от них, а не от viewBox, у
// которого свои пустые поля.
var satBounds = [4]float64{4 - satLine/2, 8 - satLine/2, 96 + satLine/2, 69.5 + satLine/2}

// aspect — отношение ширины к высоте у краёв b.
func aspect(b [4]float64) float64 { return (b[2] - b[0]) / (b[3] - b[1]) }

// Картинки в секциях (спутник, разъём) стоят справа в своём отсеке:
// слева от него — пробел, справа — линия до
// следующей секции. Линии рамки идут посередине знака, поэтому от
// картинки до линии над блоком и под ним — половина высоты знака и
// PicPad, а по бокам поле добирается до того же: PicPad + (ch − cw)/2
// внутри знаков отсека. Так поля со всех сторон видны одинаковыми у всех
// картинок. Знаков отсека — целое число: если рисунок в них не влезает
// с такими полями, он чуть меньше по высоте (поля сверху и снизу шире).

// PicPad — поле картинок сверх половины знака, пикселей.
const PicPad = 0

// picMinText — самое узкое место под текст рядом с картинкой; меньше —
// секция без картинки.
const picMinText = 8

// picBox — где картинка с отношением сторон aspect (ширина к высоте)
// внутри своих знаков: cols знаков × TopH строк, рисунок w×h от (x, y),
// посередине. cols = 0 — клетка неизвестна.
func picBox(cw, ch int, aspect float64) (cols int, x, y, w, h float64) {
	if cw <= 0 || ch <= 0 {
		return 0, 0, 0, 0, 0
	}
	H := float64(TopH * ch)
	h = H - 2*PicPad
	w = h * aspect
	side := float64(PicPad) + float64(ch-cw)/2
	cols = max(int(math.Round((w+2*side)/float64(cw))), 1)
	if room := float64(cols*cw) - 2*side; room < w {
		w, h = room, room/aspect
	}
	return cols, (float64(cols*cw) - w) / 2, (H - h) / 2, w, h
}

// picCols — сколько знаков отсека под картинку у секции s шириной w (без
// знака курсора); 0 — картинки нет: графики нет, у секции её нет или
// тесно.
func (m model) picCols(s section, w int) int {
	if m.gfx.state != gfxOK {
		return 0
	}
	cols := 0
	switch s {
	case secImage:
		cols = satCols(m.gfx.cw, m.gfx.ch)
	case secSocket:
		cols = socketCols(m.gfx.cw, m.gfx.ch)
	}
	if cols == 0 || w < picMinText+1+cols {
		return 0
	}
	return cols
}

// satCols — сколько знаков займёт индикатор; 0 — клетка неизвестна.
func satCols(cw, ch int) int {
	cols, _, _, _, _ := picBox(cw, ch, aspect(satBounds))
	return cols
}

// satSent — какая картинка индикатора уже в терминале. Общая для копий
// модели — указатель.
type satSent struct{ key string }

// satRows — секция image с индикатором справа: rows — строки секции, w —
// её ширина. Нет места или графики — rows как есть.
func (m model) satRows(st theme.Styles, rows []string, w int) []string {
	return m.sideRows(st, rows, w, secImage, SatIndID)
}

// sideRows — строки секции s шириной w с картинкой id справа на все
// строки блока, за пробелом; длинный текст обрезается. Картинки нет
// (picCols) — rows как есть.
func (m model) sideRows(st theme.Styles, rows []string, w int, s section, id uint32) []string {
	cols := m.picCols(s, w)
	if cols == 0 {
		return rows
	}
	room := w - cols - 1 // и пробел перед картинкой
	out := make([]string, TopH)
	for i := range out {
		r := ""
		if i < len(rows) {
			r = rows[i]
		}
		out[i] = pad(r, room) + " " + theme.PlaceholderCells(id, i, 0, cols)
	}
	return out
}

// satState — состояние снимка для индикатора.
func (m model) satState() theme.State {
	s, _ := m.imageryState()
	return s
}

// satImage — картинка индикатора: cols знаков × TopH строк, рисунок
// цвета c у правого края (picBox).
func satImage(c, dim color.Color, cw, ch int) *image.NRGBA {
	b := satBounds
	cols, ox, oy, _, ph := picBox(cw, ch, aspect(b))
	w, h := cols*cw, TopH*ch
	k := ph / (b[3] - b[1]) // пикселей на единицу макета
	lw := float32(max(satLine*k, 1))
	pt := func(x, y float64) (float32, float32) { return float32(ox + (x-b[0])*k), float32(oy + (y-b[1])*k) }

	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	paint := func(segs [][4]float64, col color.Color) {
		r := vector.NewRasterizer(w, h)
		for _, s := range segs {
			strokeSeg(r, pt, s, lw)
		}
		r.Draw(img, img.Bounds(), image.NewUniform(col), image.Point{})
	}
	var body [][4]float64
	rect := func(x, y, rw, rh float64) {
		body = append(body, [4]float64{x, y, x + rw, y}, [4]float64{x + rw, y, x + rw, y + rh},
			[4]float64{x + rw, y + rh, x, y + rh}, [4]float64{x, y + rh, x, y})
	}
	line := func(x0, y0, x1, y1 float64) { body = append(body, [4]float64{x0, y0, x1, y1}) }

	rect(42, 20, 16, 22)                 // корпус
	for _, x := range []float64{4, 64} { // панели: рамка, три стойки, середина
		rect(x, 25, 32, 12)
		for _, dx := range []float64{8, 16, 24} {
			line(x+dx, 25, x+dx, 37)
		}
		line(x, 31, x+32, 31)
	}
	line(36, 31, 42, 31) // штанги к панелям
	line(58, 31, 64, 31)
	line(50, 20, 50, 12) // антенна вверх
	line(45, 42, 45, 48) // антенна вниз: скоба и штырь
	line(45, 48, 55, 48)
	line(55, 48, 55, 42)
	line(50, 48, 50, 52)
	body = append(body, arc(50, 10, 2)...) // шарик антенны
	paint(body, c)

	// Волны — квадратичные дуги: Q от (41,58) через (50,64) к (59,58) и
	// от (36,65) через (50,74) к (64,65).
	waves := append(quad(41, 58, 50, 64, 59, 58), quad(36, 65, 50, 74, 64, 65)...)
	paint(waves, dim)
	return img
}

// strokeSeg — отрезок s толщиной lw в r: прямоугольник вдоль отрезка с
// выступом в полтолщины на концах (квадратные концы, как в макете).
func strokeSeg(r *vector.Rasterizer, pt func(x, y float64) (float32, float32), s [4]float64, lw float32) {
	x0, y0 := pt(s[0], s[1])
	x1, y1 := pt(s[2], s[3])
	dx, dy := x1-x0, y1-y0
	l := float32(math.Hypot(float64(dx), float64(dy)))
	if l == 0 {
		return
	}
	ux, uy := dx/l*lw/2, dy/l*lw/2 // вдоль, полтолщины
	nx, ny := -uy, ux              // поперёк
	r.MoveTo(x0-ux+nx, y0-uy+ny)
	r.LineTo(x1+ux+nx, y1+uy+ny)
	r.LineTo(x1+ux-nx, y1+uy-ny)
	r.LineTo(x0-ux-nx, y0-uy-ny)
	r.ClosePath()
}

// arc — окружность (cx, cy, rad) отрезками.
func arc(cx, cy, rad float64) [][4]float64 {
	const n = 12
	out := make([][4]float64, n)
	for i := range n {
		a0, a1 := 2*math.Pi*float64(i)/n, 2*math.Pi*float64(i+1)/n
		out[i] = [4]float64{cx + rad*math.Cos(a0), cy + rad*math.Sin(a0), cx + rad*math.Cos(a1), cy + rad*math.Sin(a1)}
	}
	return out
}

// quad — квадратичная кривая от (x0,y0) через опору (qx,qy) к (x1,y1)
// отрезками.
func quad(x0, y0, qx, qy, x1, y1 float64) [][4]float64 {
	const n = 10
	at := func(t float64) (float64, float64) {
		u := 1 - t
		return u*u*x0 + 2*u*t*qx + t*t*x1, u*u*y0 + 2*u*t*qy + t*t*y1
	}
	out := make([][4]float64, n)
	px, py := x0, y0
	for i := 1; i <= n; i++ {
		x, y := at(float64(i) / n)
		out[i-1] = [4]float64{px, py, x, y}
		px, py = x, y
	}
	return out
}

// satColors — цвет рисунка и волн: состояние снимка; у серого волны
// тусклые (в макете — 35%), у остальных — того же цвета.
func satColors(st theme.Styles, s theme.State) (c, dim color.Color) {
	if s == theme.Inactive {
		return st.Gray[0], theme.Mix(st.Bg, st.Gray[0], 0.35)
	}
	c = st.Color(s)
	return c, c
}

// syncSat — индикатор изменился: отдать терминалу новую картинку
// (заполнители в тексте уже на месте).
func (m model) syncSat() tea.Cmd {
	cw, ch := m.gfx.cw, m.gfx.ch
	if m.sat == nil || m.gfx.state != gfxOK || satCols(cw, ch) == 0 {
		return nil
	}
	c, dim := satColors(m.st, m.satState())
	key := fmt.Sprint(cw, ch, c, dim)
	if key == m.sat.key {
		return nil
	}
	var b bytes.Buffer
	if png.Encode(&b, satImage(c, dim, cw, ch)) != nil {
		return nil
	}
	m.sat.key = key
	return tea.Raw(theme.ImageVirtual(SatIndID, satCols(cw, ch), TopH, b.Bytes()))
}
