package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"sync"

	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Полоски-картинки в одну строку — для терминала, который умеет картинки
// (kitty): шкала громкости в тонкой рамке, плотно облегающей полосы, и
// полоса секунд между временем и датой. Строкой текста так не нарисовать:
// рамка из знаков рамки выходит на три строки. Без картинок — знаками,
// попроще.

// Номера картинок в терминале (циферблат — DialImageID).
const (
	MeterImageID   = 2
	SecondsImageID = 3
	BandImageID    = 4
)

// deleteImages — команда убрать с экрана все картинки окна.
func deleteImages() string {
	return theme.DeleteImage(DialImageID) + theme.DeleteImage(MeterImageID) + theme.DeleteImage(SecondsImageID) +
		theme.DeleteImage(BandImageID)
}

// stripSpec — какая полоска нужна: номер картинки, ключ (меняется — значит,
// картинка другая) и как её нарисовать.
type stripSpec struct {
	id   uint32
	key  string
	draw func() image.Image

	under bool       // под текстом (theme.ImageUnder)
	shift theme.Spot // сдвиг картинки от места под неё (в знаках)
}

// stripCache — последние нарисованные полоски, по номеру картинки: кадр
// перерисовывается чаще, чем меняется полоска.
type stripCache struct {
	mu   sync.Mutex
	data map[uint32][]byte
	key  map[uint32]string // что нарисовано
	sent map[uint32]string // что уже показано в терминале
}

func newStripCache() *stripCache {
	return &stripCache{data: map[uint32][]byte{}, key: map[uint32]string{}, sent: map[uint32]string{}}
}

// fresh — полоска в PNG, если в терминале показана другая; nil — там уже она.
func (c *stripCache) fresh(s stripSpec) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sent[s.id] == s.key {
		return nil
	}
	if c.key[s.id] != s.key || c.data[s.id] == nil {
		var b bytes.Buffer
		png.Encode(&b, s.draw())
		c.key[s.id], c.data[s.id] = s.key, b.Bytes()
	}
	c.sent[s.id] = s.key
	return c.data[s.id]
}

// gone — картинки убрали из терминала: в следующий раз показать заново.
func (c *stripCache) gone() {
	c.mu.Lock()
	clear(c.sent)
	c.mu.Unlock()
}

// rect заливает пиксели x0..x1-1, y0..y1-1 цветом c.
func (p *picture) rect(x0, y0, x1, y1 int, c color.Color) {
	p.Fill(float64(x0), float64(y0), float64(x1-1), float64(y1-1), c, func(x, y float64) float64 {
		if x >= float64(x0) && x < float64(x1) && y >= float64(y0) && y < float64(y1) {
			return 1
		}
		return 0
	})
}

// Шкала громкости: доля высоты под полосы, отступ полос от рамки и
// толщина рамки — в пикселях (отступ — для шкалы в одну строку).
const (
	meterBarH = 0.55
	meterPad  = 2
	meterLine = 1
)

// meterCols — ширина шкалы громкости в одну строку, в знаках.
const meterCols = VolumeSteps + 2

// volumeMeter — шкала громкости в одну строку: короткие вертикальные
// полосы, по полосе на шаг VolumeStep (до громкости — яркие, дальше —
// тусклые), в тонкой рамке. id — номер места под картинку. Без картинок —
// полосы знаками, без рамки.
func (m model) volumeMeter(st theme.Styles, id int) (string, []bigText) {
	lit := min(max(m.volume/VolumeStep, 0), VolumeSteps)
	if !m.gfx || m.cellW <= 0 || m.cellH <= 0 {
		return " " + st.Selected.Render(strings.Repeat("▮", lit)) +
			st.Dim.Render(strings.Repeat("▮", VolumeSteps-lit)) + " ", nil
	}
	return m.meterStrip(st, lit, 1, id)
}

// meterStrip — место под картинку шкалы громкости размера scale (1 — в
// строку, 2 — вдвое больше во все стороны, для окна громкости) и сама
// картинка.
func (m model) meterStrip(st theme.Styles, lit, scale, id int) (string, []bigText) {
	cw, ch := m.cellW, m.cellH
	cols := VolumeSteps*scale + 2
	spec := stripSpec{
		id:   MeterImageID,
		key:  fmt.Sprint(cw, ch, lit, scale),
		draw: func() image.Image { return meterImage(st, lit, cw, ch, scale) },
	}
	return theme.ReserveBox(id, cols, scale), []bigText{{strip: &spec}}
}

// meterImage — картинка шкалы громкости: полосы плотно, с зазором в
// треть шага, рамка в пиксель — впритык вокруг полос, всё посередине
// картинки (VolumeSteps·scale+2 знаков шириной, scale строк высотой).
func meterImage(st theme.Styles, lit, cw, ch, scale int) image.Image {
	w, h := (VolumeSteps*scale+2)*cw, ch*scale
	p := newPictureWH(w, h)
	pad, line := meterPad*scale, meterLine
	step := max((w-cw-2*(line+pad))/VolumeSteps, 2)
	gap := max(step/3, 1)
	barH := max(int(float64(h)*meterBarH), 3)
	boxW := VolumeSteps*step - gap + 2*(pad+line)
	boxH := barH + 2*(pad+line)
	x0, y0 := (w-boxW)/2, (h-boxH)/2
	x1, y1 := x0+boxW, y0+boxH
	p.rect(x0, y0, x1, y0+line, st.Line)
	p.rect(x0, y1-line, x1, y1, st.Line)
	p.rect(x0, y0, x0+line, y1, st.Line)
	p.rect(x1-line, y0, x1, y1, st.Line)
	bx, by := x0+line+pad, y0+line+pad
	for i := range VolumeSteps {
		c := st.Gray[3]
		if i >= lit {
			c = st.Gray[0]
		}
		a := bx + i*step
		p.rect(a, by, a+step-gap, by+barH, c)
	}
	return p.Image()
}

// Полоса секунд: доля высоты строки под сегменты.
const secondsBarH = 0.18

// secondsBar — полоса секунд шириной w знаков: 60 сегментов, прошедшие
// секунды минуты горят зелёным (первый акцент), остальные тусклые. id — номер
// места под картинку. Без картинок — линией знаков.
func (m model) secondsBar(st theme.Styles, w, id int) (string, []bigText) {
	sec := m.now.Second()
	if !m.gfx || m.cellW <= 0 || m.cellH <= 0 {
		lit := sec * w / 60
		return lipgloss.NewStyle().Foreground(st.Accent).Render(strings.Repeat("━", lit)) +
			st.Dim.Render(strings.Repeat("━", w-lit)), nil
	}
	cw, ch := m.cellW, m.cellH
	spec := stripSpec{
		id:  SecondsImageID,
		key: fmt.Sprint(cw, ch, w, sec),
		draw: func() image.Image {
			pw := w * cw
			p := newPictureWH(pw, ch)
			h := max(int(float64(ch)*secondsBarH), 2)
			y0 := (ch - h) / 2
			// Все сегменты одной ширины с зазором в пиксель: на сегмент —
			// целое число пикселей, а полоса — посередине картинки.
			step := max(pw/60, 2)
			x0 := (pw - 60*step) / 2
			sw := step - 1
			for i := range 60 {
				a := x0 + i*step
				c := st.Accent
				if i >= sec {
					c = st.Gray[0]
				}
				p.rect(a, y0, a+sw, y0+h, c)
			}
			return p.Image()
		},
	}
	return theme.ReserveBox(id, w, 1), []bigText{{strip: &spec}}
}

// dayBand — фон клетки суток картинкой под текстом (w знаков, три строки):
// световой день и сон. Включено одно — на всю высоту, оба — день в
// верхней половине, сон в нижней. Место под картинку — один знак в начале
// строки шкалы (средней), отсюда сдвиг на строку вверх. 0 и nil — без
// картинок или закрашивать нечего: тогда фон знаками.
func (m model) dayBand(st theme.Styles, w int, night, day map[int]bool, id int) (rune, []bigText) {
	if !m.gfx || m.cellW <= 0 || m.cellH <= 0 || (len(night) == 0 && len(day) == 0) {
		return 0, nil
	}
	both := len(night) > 0 && len(day) > 0
	code := make([]byte, w) // что в каждом знаке: . — ничего, d — день, n — сон
	for p := range code {
		code[p] = '.'
		switch {
		case night[p] && day[p] && both:
			code[p] = 'b'
		case night[p]:
			code[p] = 'n'
		case day[p]:
			code[p] = 'd'
		}
	}
	cw, ch := m.cellW, m.cellH
	spec := stripSpec{
		id:    BandImageID,
		key:   fmt.Sprint(cw, ch, both, string(code)),
		under: true,
		shift: theme.Spot{Row: -1},
		draw: func() image.Image {
			h := 3 * ch
			p := newPictureWH(w*cw, h)
			top, bottom := 0, h
			if both {
				top, bottom = h/2, h/2
			}
			for i, c := range code {
				x0, x1 := i*cw, (i+1)*cw
				if c == 'd' || c == 'b' {
					p.rect(x0, 0, x1, bottom, st.Day)
				}
				if c == 'n' || c == 'b' {
					p.rect(x0, top, x1, h, st.Night)
				}
			}
			return p.Image()
		},
	}
	return []rune(theme.ReserveBox(id, 1, 1))[0], []bigText{{strip: &spec}}
}
