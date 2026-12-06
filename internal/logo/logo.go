// Package logo — логотип MagicOS: установщик (cmd/install) и экран входа
// (cmd/greeter).
//
// Логотип — «MAGICOS» наклонными буквами из клеток: свой шрифт в пять
// рядов, клетка чуть выше своей ширины (logoCellH), вертикальные черты — в
// две клетки, углы букв срезаны на клетку. На буквах видна сетка клеток.
// Цвет — перелив сверху вниз от фиолетового (theme.LogoTop) ко второму
// акценту (theme.Accent2). Под буквами — подложка: те же клетки, сдвинутые
// вправо и вниз и нарисованные одними границами, тёмным оттенком цвета
// своей высоты (Shade).
//
// В kitty логотип — картинка (заполнители kitty, theme.Pics), растр — под
// настоящий размер знака в пикселях. Без картинок (консоль) — те же
// клетки знаками █, без наклона и подложки.
package logo

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"

	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// glyphs — буквы: 5 рядов клеток, # — закрашено.
var glyphs = map[rune][5]string{
	'M': {".########.", "##..##..##", "##..##..##", "##..##..##", "##..##..##"},
	'A': {".######.", "##....##", "########", "##....##", "##....##"},
	'G': {".#######", "##......", "##..####", "##....##", ".######."},
	'I': {"##", "##", "##", "##", "##"},
	'C': {".#######", "##......", "##......", "##......", ".#######"},
	'O': {".######.", "##....##", "##....##", "##....##", ".######."},
	'S': {".#######", "##......", ".######.", "......##", "#######."},
}

// ID — первый номер картинок логотипа у терминала (theme.NewPics).
const ID = 0x10C000

const (
	logoText    = "MAGICOS"
	logoGap     = 1    // клеток между буквами
	Rows        = 5    // рядов клеток (логотип знаками — столько строк)
	logoCellH   = 1.25 // высота клетки — в её ширинах
	logoMaxW    = 160  // самый широкий логотип в знаках
	logoMaxRows = 8    // и самый высокий
	logoSkew    = 0.3  // наклон: сдвиг вправо на пиксель высоты
	shadowDX    = 0.45 // сдвиг подложки — в ширинах клетки
	shadowDY    = 0.45
	lineW       = 0.08 // толщина границ клеток подложки — в ширинах клетки
	gridW       = 0.05 // толщина сетки на буквах
	ssSamples   = 3    // сглаживание: выборок на пиксель по каждой оси
)

// logoCells — клетки логотипа: [ряд][столбец], true — закрашено.
func logoCells() [Rows][]bool {
	var c [Rows][]bool
	for i, r := range logoText {
		g := glyphs[r]
		for y := range Rows {
			if i > 0 {
				c[y] = append(c[y], make([]bool, logoGap)...)
			}
			for _, ch := range g[y] {
				c[y] = append(c[y], ch == '#')
			}
		}
	}
	return c
}

// logoUnits — размер картинки в ширинах клетки: буквы, наклон, подложка.
func logoUnits() (w, h float64) {
	cols := float64(len(logoCells()[0]))
	h0 := logoCellH * Rows
	return cols + h0*logoSkew + shadowDX + lineW + 0.2, h0 + shadowDY + lineW + 0.2
}

// Box — место логотипа-картинки в знаках: не шире w и не выше h; cw×ch —
// размер знака в пикселях. ok — размер знака известен и место есть.
func Box(cw, ch, w, h int) (cols, rows int, ok bool) {
	if cw <= 0 || ch <= 0 || w < 20 || h < 2 {
		return 0, 0, false
	}
	uw, uh := logoUnits()
	cols = min(w, logoMaxW)
	u := float64(cols*cw) / uw
	rows = int(math.Ceil(u * uh / float64(ch)))
	if top := min(h, logoMaxRows); rows > top { // не влезает по высоте — уже
		rows = top
		u = float64(rows*ch) / uh
		cols = int(math.Ceil(u * uw / float64(cw)))
	}
	return cols, rows, cols >= 20
}

// Spec — картинка логотипа в месте w×h знаков (знак — cw×ch пикселей).
// ok — логотип сейчас картинка.
func Spec(st theme.Styles, cw, ch, w, h int) (theme.PicSpec, bool) {
	cols, rows, ok := Box(cw, ch, w, h)
	if !ok {
		return theme.PicSpec{}, false
	}
	key := fmt.Sprintf("%dx%d@%dx%d %v %v %v", cols, rows, cw, ch, st.Bg, st.LogoTop, st.Accent2)
	return theme.PicSpec{Key: key, Cols: cols, Rows: rows, Draw: func() []byte {
		var b bytes.Buffer
		png.Encode(&b, Draw(st, cols*cw, rows*ch))
		return b.Bytes()
	}}, true
}

// Lines — строки логотипа в месте w×h знаков: картинка (заполнители kitty;
// пока она не у терминала — пустые строки), клетки знаками или слово.
// pics — картинки логотипа у терминала (их передаёт Spec через pics.Sync);
// nil или cw, ch = 0 — без картинки.
func Lines(pics *theme.Pics, st theme.Styles, cw, ch, w, h int) []string {
	if spec, ok := Spec(st, cw, ch, w, h); ok && pics != nil {
		id := pics.View(spec.Key)
		out := make([]string, spec.Rows)
		for r := range out {
			if id == 0 {
				out[r] = strings.Repeat(" ", spec.Cols)
			} else {
				out[r] = theme.PlaceholderRow(id, r, spec.Cols)
			}
		}
		return out
	}
	return Chars(st, w, h)
}

// Chars — логотип знаками: клетка — знак █; не влезает — просто слово.
func Chars(st theme.Styles, w, h int) []string {
	c := logoCells()
	if len(c[0]) > w || Rows > h {
		return []string{lipgloss.NewStyle().Foreground(st.Accent2).Render(strings.ToLower(logoText))}
	}
	out := make([]string, Rows)
	for y, row := range c {
		ink := lipgloss.NewStyle().Foreground(theme.Mix(st.LogoTop, st.Accent2, float64(y)/(Rows-1)))
		var b strings.Builder
		for _, on := range row {
			if on {
				b.WriteString("█")
			} else {
				b.WriteString(" ")
			}
		}
		out[y] = ink.Render(b.String())
	}
	return out
}

// Draw рисует логотип в картинку w×h пикселей, по центру.
func Draw(st theme.Styles, w, h int) *image.NRGBA {
	cells := logoCells()
	nc := len(cells[0])
	uw, uh := logoUnits()
	u := min(float64(w)/uw, float64(h)/uh) // ширина клетки в пикселях
	ch := logoCellH * u                    // высота клетки
	h0 := Rows * ch                        // высота букв
	ox := (float64(w) - uw*u) / 2          // начало букв: по центру
	oy := (float64(h) - uh*u) / 2

	// in — точка (x, y) на закрашенной клетке; fx, fy — где внутри клетки.
	in := func(x, y float64) (ok bool, fx, fy float64) {
		y -= oy
		if y < 0 || y >= h0 {
			return false, 0, 0
		}
		x -= ox + (h0-y)*logoSkew
		if x < 0 {
			return false, 0, 0
		}
		col, row := int(x/u), int(y/ch)
		if col >= nc || !cells[row][col] {
			return false, 0, 0
		}
		return true, x - float64(col)*u, y - float64(row)*ch
	}
	lw := max(lineW*u, 1)
	gw := max(gridW*u, 1)
	// ink — цвет букв на высоте y (от верха букв).
	ink := func(y float64) color.Color { return theme.Mix(st.LogoTop, st.Accent2, min(max(y/h0, 0), 1)) }
	// edge — точка у границы клетки (на ширине t от неё).
	edge := func(fx, fy, t float64) bool { return fx < t || fy < t || fx > u-t || fy > ch-t }

	// sample — цвет точки; nil — прозрачно.
	sample := func(x, y float64) color.Color {
		if ok, fx, fy := in(x, y); ok {
			if fx < gw || fy < gw {
				return theme.Mix(ink(y-oy), st.Bg, theme.LogoGridAmount)
			}
			return ink(y - oy)
		}
		if ok, fx, fy := in(x-shadowDX*u, y-shadowDY*u); ok && edge(fx, fy, lw*0.6) {
			return st.Shade(ink(y - oy - shadowDY*u)) // подложка: границы клеток
		}
		return nil
	}

	return supersample(w, h, sample)
}

// supersample рисует картинку w×h пикселей: цвет каждого пикселя —
// среднее ssSamples×ssSamples проб sample (nil — прозрачно), края гладкие.
func supersample(w, h int, sample func(x, y float64) color.Color) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	const n = ssSamples * ssSamples
	for py := range h {
		for px := range w {
			var r, g, b, a float64
			for sy := range ssSamples {
				for sx := range ssSamples {
					c := sample(float64(px)+(float64(sx)+0.5)/ssSamples, float64(py)+(float64(sy)+0.5)/ssSamples)
					if c == nil {
						continue
					}
					cr, cg, cb, _ := c.RGBA()
					r, g, b, a = r+float64(cr), g+float64(cg), b+float64(cb), a+1
				}
			}
			if a == 0 {
				continue
			}
			i := img.PixOffset(px, py)
			img.Pix[i] = uint8(r / a / 257)
			img.Pix[i+1] = uint8(g / a / 257)
			img.Pix[i+2] = uint8(b / a / 257)
			img.Pix[i+3] = uint8(a / n * 255)
		}
	}
	return img
}
