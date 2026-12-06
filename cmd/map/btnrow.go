package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"golang.org/x/image/font"
	"golang.org/x/image/math/fixed"

	"magicos/internal/theme"
)

// Ряды кнопок верхнего блока (режим, источник снимков, акцент) — как в
// макете: текущая — светлая, залитая, текст цвета фона; остальные — в
// тонкой рамке цвета линии. Рамку вокруг кнопки высотой в строку знаками
// не нарисовать, поэтому ряд — картинка kitty, как быстрые метки
// (marksbar.go). Место то же, что у текста: кнопка — подпись и по знаку
// с краёв, между кнопками — знак. Без графики — тем же текстом: текущая
// светлая, остальные просто серые. Вид — только в map, у остальных утилит
// кнопки theme.Button.
//
// Кнопки нажимаются мышью: клик выбирает вариант, как ←→ в выборе R/E.

// btnRow — ряд кнопок.
type btnRow int

const (
	rowMode   btnRow = iota // satellite hybrid map
	rowSource               // esri sentinel
	rowEmph                 // normal rail roads
	nBtnRows
)

// btnRowID — номера картинок рядов (цвет их заполнителей).
var btnRowID = [nBtnRows]uint32{0x4D0E02, 0x4D0E03, 0x4D0E04}

// btnPadY — поле сверху и снизу кнопки, пикселей: ряды mode и source
// стоят друг над другом и не должны слипаться.
const btnPadY = 1

// btnSent — какие картинки рядов уже в терминале. Общая для копий модели —
// указатель.
type btnSent struct{ key [nBtnRows]string }

// names — варианты ряда.
func (r btnRow) names() []string {
	switch r {
	case rowMode:
		return modeNames
	case rowSource:
		return imageryNames
	}
	return emphNames
}

// cur — текущий вариант ряда.
func (m model) btnCur(r btnRow) int {
	switch r {
	case rowMode:
		return m.mode
	case rowSource:
		return m.imagery
	}
	return m.emph
}

// setBtn — выбрать вариант i ряда r (клик мышью).
func (m model) setBtn(r btnRow, i int) (model, tea.Cmd) {
	switch r {
	case rowMode:
		return m.setMode(i)
	case rowSource:
		return m.setImagery(i)
	}
	return m.setEmph(i)
}

// btnSpans — где в ряду каждая кнопка: [от, до) в знаках от начала ряда.
func btnSpans(names []string) [][2]int {
	out := make([][2]int, len(names))
	x := 0
	for i, n := range names {
		w := lipgloss.Width(n) + 2
		out[i] = [2]int{x, x + w}
		x += w + 1
	}
	return out
}

// btnCols — ширина ряда в знаках.
func btnCols(names []string) int {
	s := btnSpans(names)
	return s[len(s)-1][1]
}

// btnGfx — ряд рисуется картинкой.
func (m model) btnGfx() bool {
	return m.gfx.state == gfxOK && m.gfx.cw > 0 && m.gfx.ch > 0
}

// buttonsRow — ряд r строкой: заполнители картинки или текст.
func (m model) buttonsRow(st theme.Styles, r btnRow) string {
	names, cur := r.names(), m.btnCur(r)
	if m.btnGfx() {
		return theme.PlaceholderCells(btnRowID[r], 0, 0, btnCols(names))
	}
	on := lipgloss.NewStyle().Foreground(st.Bg).Background(st.Gray[3])
	b := make([]string, len(names))
	for i, n := range names {
		if i == cur {
			b[i] = on.Render(" " + n + " ")
		} else {
			b[i] = st.Row.Render(" " + n + " ")
		}
	}
	return strings.Join(b, " ")
}

// btnRowImage — картинка ряда: btnCols знаков × строка.
func btnRowImage(st theme.Styles, names []string, cur, cw, ch int) *image.NRGBA {
	spans := btnSpans(names)
	img := image.NewNRGBA(image.Rect(0, 0, btnCols(names)*cw, ch))
	labelMu.Lock() // лицо шрифта — одно на всех (и на фоновые кадры)
	defer labelMu.Unlock()
	face := theme.TermFace(false, float64(ch)) // знак — шириной с клетку, как в терминале
	y0, y1 := btnPadY, ch-btnPadY
	for i, n := range names {
		x0, x1 := spans[i][0]*cw, spans[i][1]*cw
		fg := st.Gray[2]
		if i == cur {
			fill(img, x0, y0, x1, y1, st.Gray[3])
			fg = st.Bg
		} else {
			fill(img, x0, y0, x1, y0+1, st.Line)
			fill(img, x0, y1-1, x1, y1, st.Line)
			fill(img, x0, y0, x0+1, y1, st.Line)
			fill(img, x1-1, y0, x1, y1, st.Line)
		}
		if face == nil {
			continue
		}
		// Подпись — по клеткам, как текст терминала, посередине по высоте.
		mt := face.Metrics()
		dy := fixed.I(ch/2) + (mt.Ascent-mt.Descent)/2
		d := font.Drawer{Dst: img, Src: image.NewUniform(fg), Face: face}
		for k, c := range []rune(n) {
			d.Dot = fixed.Point26_6{X: fixed.I(x0 + (k+1)*cw), Y: dy}
			d.DrawString(string(c))
		}
	}
	return img
}

// syncButtons — ряды изменились: отдать терминалу новые картинки
// (заполнители в тексте уже на месте).
func (m model) syncButtons() tea.Cmd {
	if m.btns == nil || !m.btnGfx() {
		return nil
	}
	st, cw, ch := m.st, m.gfx.cw, m.gfx.ch
	var out []tea.Cmd
	for r := range nBtnRows {
		names, cur := r.names(), m.btnCur(r)
		key := fmt.Sprint(cw, ch, cur, st.Gray, st.Line, st.Bg)
		if key == m.btns.key[r] {
			continue
		}
		var b bytes.Buffer
		if png.Encode(&b, btnRowImage(st, names, cur, cw, ch)) != nil {
			continue
		}
		m.btns.key[r] = key
		out = append(out, tea.Raw(theme.ImageVirtual(btnRowID[r], btnCols(names), 1, b.Bytes())))
	}
	return tea.Batch(out...)
}

// deleteButtons — убрать картинки рядов из терминала.
func deleteButtons() string {
	var b strings.Builder
	for _, id := range btnRowID {
		b.WriteString(theme.DeleteImage(id))
	}
	return b.String()
}

// btnAt — какая кнопка верхнего блока в клетке (col, row) окна.
func (m model) btnAt(col, row int) (btnRow, int, bool) {
	l := m.layout()
	if !l.top || row < 1 || row > TopH {
		return 0, 0, false
	}
	r := row - 1 // строка секции
	x := 1       // за рамкой
	for _, sp := range l.sections {
		if col >= x && col < x+sp.w {
			local := col - x - 1 // первый знак — курсор выбора
			var br btnRow
			switch {
			case sp.sec == secMode && r == 0:
				br = rowMode
			case sp.sec == secMode && r == 2:
				br, local = rowSource, local-sourceLabelW
			case sp.sec == secEmph && r == 0:
				br = rowEmph
			default:
				return 0, 0, false
			}
			for i, s := range btnSpans(br.names()) {
				if local >= s[0] && local < s[1] {
					return br, i, true
				}
			}
			return 0, 0, false
		}
		x += sp.w + 1 // и линия между секциями
	}
	return 0, 0, false
}

// btnMouse — клик левой кнопкой по кнопке верхнего блока; false — не по
// ней.
func (m model) btnMouse(msg tea.MouseMsg) (model, tea.Cmd, bool) {
	c, ok := msg.(tea.MouseClickMsg)
	if !ok || c.Button != tea.MouseLeft {
		return m, nil, false
	}
	col, row := m.cellOf(c.X, c.Y)
	r, i, ok := m.btnAt(col, row)
	if !ok {
		return m, nil, false
	}
	mm, cmd := m.setBtn(r, i)
	return mm, cmd, true
}
