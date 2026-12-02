package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"

	"magicos/internal/theme"
)

// Быстрые метки в линии под секцией mode — картинкой kitty, как шкала
// облачности: квадратные кнопки 1…9, 0 (знаками квадрат не выходит — знак
// вдвое выше своей ширины) с прозрачным промежутком — сквозь него видна
// подложка окна. Цвета — кнопок темы (ButtonColors, MarkColors).

// MarksBarID — номер картинки меток (цвет её заполнителей).
const MarksBarID = 0x4D0E01

// Квадрат — во всю строку без полей сверху и снизу; промежуток — доля
// стороны; цифра — доля стороны по высоте строки шрифта.
const (
	marksPadY  = 1
	marksGap   = 0.35
	marksDigit = 0.85
)

// marksSide — сторона квадрата и промежуток в пикселях при клетке cw×ch.
func marksSide(ch int) (side, gap int) {
	side = ch - 2*marksPadY
	return side, max(int(float64(side)*marksGap+0.5), 2)
}

// marksCols — сколько знаков займёт ряд квадратов; 0 — клетка неизвестна.
func marksCols(cw, ch int) int {
	if cw <= 0 || ch <= 0 {
		return 0
	}
	side, gap := marksSide(ch)
	w := NMarks*side + (NMarks-1)*gap
	return (w + cw - 1) / cw
}

// marksBarImage — картинка ряда: квадраты по слотам (look — состояние и
// текущий ли), посередине marksCols знаков × строка.
func marksBarImage(st theme.Styles, look func(int) (theme.State, bool), cw, ch int) *image.NRGBA {
	cols := marksCols(cw, ch)
	img := image.NewNRGBA(image.Rect(0, 0, cols*cw, ch))
	side, gap := marksSide(ch)
	x0 := (cols*cw - (NMarks*side + (NMarks-1)*gap)) / 2
	labelMu.Lock() // лицо шрифта — одно на всех (и на фоновые кадры)
	defer labelMu.Unlock()
	face := theme.TermFace(false, float64(side)*marksDigit)
	for i := range NMarks {
		s, cur := look(i)
		bg, fg := st.ButtonColors(s, cur)
		if s != theme.Inactive && !cur {
			bg, fg = st.MarkColors(s)
		}
		x := x0 + i*(side+gap)
		fill(img, x, marksPadY, x+side, marksPadY+side, bg)
		if face == nil {
			continue
		}
		k := markKey(i)
		b, _ := font.BoundString(face, k)
		// Цифра — точно посередине квадрата по своим границам.
		dx := fixed.I(x+side/2) - (b.Min.X+b.Max.X)/2
		dy := fixed.I(marksPadY+side/2) - (b.Min.Y+b.Max.Y)/2
		d := font.Drawer{Dst: img, Src: image.NewUniform(fg), Face: face, Dot: fixed.Point26_6{X: dx, Y: dy}}
		d.DrawString(k)
	}
	return img
}

// syncMarksBar — метки видны (верхний блок) и изменились: отдать
// терминалу новую картинку (заполнители в линии уже на месте).
func (m model) syncMarksBar() tea.Cmd {
	cw, ch := m.gfx.cw, m.gfx.ch
	if m.mbar == nil || !m.layout().top || m.gfx.state != gfxOK || marksCols(cw, ch) == 0 {
		return nil
	}
	st := m.st
	key := fmt.Sprint(cw, ch, st.ButtonBg, st.ButtonBgOn, st.Gray[1])
	for i := range NMarks {
		s, cur := m.markLook(i)
		key += fmt.Sprint(s, cur)
	}
	if key == m.mbar.key {
		return nil
	}
	m.mbar.key = key
	var b bytes.Buffer
	if png.Encode(&b, marksBarImage(st, m.markLook, cw, ch)) != nil {
		return nil
	}
	return tea.Raw(theme.ImageVirtual(MarksBarID, marksCols(cw, ch), 1, b.Bytes()))
}
