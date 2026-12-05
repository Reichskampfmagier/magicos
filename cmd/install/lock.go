package main

import (
	"bytes"
	"fmt"
	"image/color"
	"image/png"
	"math"
	"strings"

	"magicos/internal/theme"
)

// Замок в пункте user — значок из тонких линий, как рамки окна. Дужка —
// полоса из двух линий, корпус — прямоугольник; линии такой же толщины,
// как линии рамки у kitty, и цвета состояния сложности, как подпись под
// замком: сильный пароль — зелёные, слабый — красные, пароля нет — цвета
// рамки (theme.Line). Внутри
// корпуса — пять дисков: у каждого контур и столбик ячеек своего цвета,
// ячейки посередине ярче (диск — цилиндр). Диски — сложность пароля
// (strength.go): зелёный — ступень пройдена, красный — нет; пока пароля
// нет — все тёмные. Под замком — сложность словом.
//
// Геометрия — в координатах поля 60×80, вписанного в картинку; линии
// прижаты к пикселям, чтобы были чёткими. Ячейка замка отгорожена от поля
// линией (user.go). В kitty — картинка (theme.Pics) под настоящий размер
// знака; без картинок замка нет, а диски — знаками в строке сложности.

const (
	lockID   = 0x10C100
	lockRows = 7  // высота замка в строках
	lockPad  = 2  // воздух по бокам замка в ячейке, в знаках
	leftMinW = 36 // поле слева от ячейки замка — не уже, иначе замка нет

	lockW, lockH = 60.0, 80.0 // поле координат замка
)

// lockCols — ширина картинки замка в знаках.
func (m model) lockCols() int {
	return int(math.Ceil(lockW / lockH * float64(lockRows*m.ch) / float64(m.cw)))
}

// lockCell — ширина ячейки замка в знаках (с воздухом).
func (m model) lockCell() int { return m.lockCols() + 2*lockPad }

// lockFits — ячейка замка помещается справа в части шириной w (kitty,
// размер знака известен, полю хватает места).
func (m model) lockFits(w int) bool {
	return m.cw > 0 && m.ch > 0 && w-m.lockCell()-1 >= leftMinW
}

// dialColors — цвета пяти дисков: зелёные по сложности, остальные
// красные; пароля нет — все тёмные.
func (m model) dialColors() []color.Color {
	st := m.st
	pass := m.user.text[fieldPass]
	green := dialsGreen(strengthBits(pass, m.user.name()))
	out := make([]color.Color, len(strengthSteps))
	for i := range out {
		switch {
		case len(pass) == 0:
			out[i] = st.Faint(st.Gray[2])
		case i < green:
			out[i] = st.Active
		default:
			out[i] = st.Color(theme.Seen)
		}
	}
	return out
}

// lockSpec — картинка замка для терминала сейчас.
func (m model) lockSpec() theme.PicSpec {
	st, cw, ch, cols := m.st, m.cw, m.ch, m.lockCols()
	dials := m.dialColors()
	outline := m.lockOutline()
	key := fmt.Sprintf("%dx%d@%dx%d %v %v %v", cols, lockRows, cw, ch, dials, st.Bg, outline)
	return theme.PicSpec{Key: key, Cols: cols, Rows: lockRows, Draw: func() []byte {
		var b bytes.Buffer
		png.Encode(&b, drawLock(st, cols*cw, lockRows*ch, lineWidth(ch), outline, dials).Image())
		return b.Bytes()
	}}
}

// lockLines — строки замка: заполнители картинки; пока её нет у
// терминала — пустые.
func (m model) lockLines() []string {
	cols := m.lockCols()
	id := m.lock.View(m.lockSpec().Key)
	out := make([]string, lockRows)
	for r := range out {
		if id == 0 {
			out[r] = strings.Repeat(" ", cols)
		} else {
			out[r] = theme.PlaceholderRow(id, r, cols)
		}
	}
	return out
}

// lockOutline — цвет обводки замка: состояние сложности (как у подписи
// под ним); пока пароля нет — цвет рамки.
func (m model) lockOutline() color.Color {
	s, _ := m.strengthState()
	if s == theme.Inactive {
		return m.st.Line
	}
	return m.st.Color(s)
}

// lineWidth — толщина тонкой линии рамки у kitty в пикселях при высоте
// знака ch: около пункта (box_drawing_scale по умолчанию).
func lineWidth(ch int) float64 { return max(1, math.Round(float64(ch)/18)) }

// drawLock рисует замок в картинку w×h пикселей: обводка цвета line
// толщиной t пикселей; поле 60×80 по высоте, по ширине — по центру.
func drawLock(st theme.Styles, w, h int, t float64, line color.Color, dials []color.Color) *theme.Picture {
	p := theme.NewPicture(w, h)
	k := min(float64(w)/lockW, float64(h)/lockH)
	ox, oy := math.Round((float64(w)-lockW*k)/2), math.Round((float64(h)-lockH*k)/2)
	x := func(v float64) float64 { return ox + math.Round(v*k) }
	y := func(v float64) float64 { return oy + math.Round(v*k) }
	// box — контур прямоугольника толщиной t, внутри x0..x1, y0..y1.
	box := func(x0, y0, x1, y1 float64, c color.Color) {
		fillRect(p, x0, y0, x1, y0+t, c)
		fillRect(p, x0, y1-t, x1, y1, c)
		fillRect(p, x0, y0, x0+t, y1, c)
		fillRect(p, x1-t, y0, x1, y1, c)
	}

	// Дужка: полоса из двух линий — две полуокружности и четыре ножки до
	// корпуса.
	cx, cy := x(30), y(26)
	top := y(40) // верх корпуса
	for _, r := range []float64{17, 10} {
		rp := math.Round(r * k)
		p.Fill(cx-rp-t, cy-rp-t, cx+rp+t, cy, line, func(px, py float64) float64 {
			return theme.Edge(math.Abs(math.Hypot(px-cx, py-cy)-(rp-t/2)), t/2)
		})
		fillRect(p, cx-rp, cy, cx-rp+t, top, line)
		fillRect(p, cx+rp-t, cy, cx+rp, top, line)
	}
	// Полоса закрыта снизу корпусом; сверху между линиями — пусто.

	// Корпус.
	box(x(4), top, x(56), y(78), line)

	// Диски: контур и столбик ячеек.
	n := float64(len(dials))
	const dw, gap, cells = 7.0, 2.6, 7
	start := 30 - (n*dw+(n-1)*gap)/2
	y0, y1 := y(47), y(71)
	for i, c := range dials {
		x0 := x(start + float64(i)*(dw+gap))
		x1 := x(start + float64(i)*(dw+gap) + dw)
		box(x0, y0, x1, y1, c)
		in := t + max(1, math.Round(k*0.9)) // от контура до ячеек
		ch := (y1 - y0 - 2*in) / cells
		for j := range cells {
			v := (float64(j) + 0.5) / cells
			cc := theme.Mix(st.Shade(c), c, math.Pow(math.Sin(math.Pi*v), 1.5))
			a := math.Round(y0 + in + float64(j)*ch)
			b := math.Round(y0 + in + float64(j+1)*ch - max(1, math.Round(ch*0.3)))
			fillRect(p, x0+in, a, x1-in, b, cc)
		}
	}
	return p
}

// fillRect — залитый прямоугольник с гладкими краями.
func fillRect(p *theme.Picture, x0, y0, x1, y1 float64, c color.Color) {
	cov := func(v, a, b float64) float64 { return min(max(min(v-a, b-v)+0.5, 0), 1) }
	p.Fill(x0-1, y0-1, x1+1, y1+1, c, func(px, py float64) float64 { return cov(px, x0, x1) * cov(py, y0, y1) })
}
