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
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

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
		return Placeholders(pics, spec.Key, spec.Cols, spec.Rows)
	}
	return Chars(st, w, h)
}

// Placeholders — строки картинки key размером cols×rows знаков
// (заполнители kitty); пока она не у терминала — прежняя или пусто.
func Placeholders(pics *theme.Pics, key string, cols, rows int) []string {
	id := pics.View(key)
	out := make([]string, rows)
	for r := range out {
		if id == 0 {
			out[r] = strings.Repeat(" ", cols)
		} else {
			out[r] = theme.PlaceholderRow(id, r, cols)
		}
	}
	return out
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
	p := newPainter(st, w, h)
	return supersample(w, h, func(x, y float64) color.Color { return p.sample(x, y, noShine) })
}

// painter — геометрия и цвета логотипа в картинке w×h пикселей.
type painter struct {
	st                theme.Styles
	cells             [Rows][]bool
	nc                int
	u, ch, h0, ox, oy float64 // клетка, высота клетки и букв, начало букв
	lw, gw            float64 // толщина границ подложки и сетки
}

func newPainter(st theme.Styles, w, h int) painter {
	cells := logoCells()
	uw, uh := logoUnits()
	u := min(float64(w)/uw, float64(h)/uh) // ширина клетки в пикселях
	p := painter{st: st, cells: cells, nc: len(cells[0]), u: u, ch: logoCellH * u}
	p.h0 = Rows * p.ch
	p.ox, p.oy = (float64(w)-uw*u)/2, (float64(h)-uh*u)/2
	p.lw, p.gw = max(lineW*u, 1), max(gridW*u, 1)
	return p
}

// in — точка (x, y) на закрашенной клетке; fx, fy — где внутри клетки,
// xu — где по ширине букв без наклона (вдоль наклона букв xu постоянна).
func (p painter) in(x, y float64) (ok bool, fx, fy, xu float64) {
	y -= p.oy
	if y < 0 || y >= p.h0 {
		return false, 0, 0, 0
	}
	x -= p.ox + (p.h0-y)*logoSkew
	if x < 0 {
		return false, 0, 0, 0
	}
	col, row := int(x/p.u), int(y/p.ch)
	if col >= p.nc || !p.cells[row][col] {
		return false, 0, 0, 0
	}
	return true, x - float64(col)*p.u, y - float64(row)*p.ch, x
}

// ink — цвет букв на высоте y (от верха букв).
func (p painter) ink(y float64) color.Color {
	return theme.Mix(p.st.LogoTop, p.st.Accent2, min(max(y/p.h0, 0), 1))
}

// sample — цвет точки при блике с серединой в c (по xu; noShine — без
// блика); nil — прозрачно.
func (p painter) sample(x, y, c float64) color.Color {
	st := p.st
	if ok, fx, fy, xu := p.in(x, y); ok {
		ink := p.ink(y - p.oy)
		k := p.shine(xu, c)
		if fx < p.gw || fy < p.gw { // сетка клеток: в блике — белая, как грани стекла
			return theme.Mix(theme.Mix(ink, st.Bg, theme.LogoGridAmount), st.LogoShine, theme.LogoShineGridAmount*k)
		}
		return theme.Mix(ink, st.LogoShine, theme.LogoShineAmount*k)
	}
	edge := func(fx, fy, t float64) bool { return fx < t || fy < t || fx > p.u-t || fy > p.ch-t }
	if ok, fx, fy, xu := p.in(x-shadowDX*p.u, y-shadowDY*p.u); ok && edge(fx, fy, p.lw*0.6) {
		ink := p.ink(y - p.oy - shadowDY*p.u)
		k := p.shine(xu, c)
		return theme.Mix(st.Shade(ink), st.LogoShine, theme.LogoShineShadowAmount*k) // подложка: границы клеток
	}
	return nil
}

// supersample рисует картинку w×h пикселей: цвет каждого пикселя —
// среднее ssSamples×ssSamples проб sample (nil — прозрачно), края гладкие.
// Строки пикселей рисуются параллельно, на всех ядрах: логотип должен
// появиться сразу вместе с остальным экраном.
func supersample(w, h int, sample func(x, y float64) color.Color) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for py := int(next.Add(1) - 1); py < h; py = int(next.Add(1) - 1) {
				for px := range w {
					setPixel(img, px, py, ssSamples, sample)
				}
			}
		})
	}
	wg.Wait()
	return img
}

// setPixel — пиксель (px, py): среднее ss×ss проб sample.
func setPixel(img *image.NRGBA, px, py, ss int, sample func(x, y float64) color.Color) {
	n := float64(ss * ss)
	fs := float64(ss)
	var r, g, b, a float64
	for sy := range ss {
		for sx := range ss {
			c := sample(float64(px)+(float64(sx)+0.5)/fs, float64(py)+(float64(sy)+0.5)/fs)
			if c == nil {
				continue
			}
			cr, cg, cb, _ := c.RGBA()
			r, g, b, a = r+float64(cr), g+float64(cg), b+float64(cb), a+1
		}
	}
	i := img.PixOffset(px, py)
	if a == 0 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 0, 0, 0, 0
		return
	}
	img.Pix[i] = uint8(r / a / 257)
	img.Pix[i+1] = uint8(g / a / 257)
	img.Pix[i+2] = uint8(b / a / 257)
	img.Pix[i+3] = uint8(a / n * 255)
}
