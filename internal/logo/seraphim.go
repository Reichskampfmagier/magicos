package logo

import (
	"bytes"
	_ "embed"
	"image"
	"image/color"
	_ "image/png"
	"sync"
)

// Сер афим — макет из docs (серебряный глаз): картинка как есть, заливку
// крыльев с переходом кодом не воспроизвести. PNG внедрён в сборку. Фон
// макета (0b0a0d) при даунскейле становится прозрачным: границ прямоугольника
// не видно на любом фоне терминала. Заливка идёт от краёв картинки: белые
// контуры крыльев не пропускают её внутрь, так что тёмные внутренности
// крыльев (они близки к фону, но не равны) остаются на месте.
//
//go:embed seraphim.png
var seraphimPNG []byte

var seraphimOnce struct {
	sync.Once
	src image.Image
}

// seraphimImage — исходная картинка серафима: декод один раз.
func seraphimImage() image.Image {
	seraphimOnce.Do(func() {
		img, _, err := image.Decode(bytes.NewReader(seraphimPNG))
		if err != nil {
			panic("logo: seraphim.png: " + err.Error())
		}
		seraphimOnce.src = cropBackground(img)
	})
	return seraphimOnce.src
}

// bgKeep — сколько пикселей фона макета оставить вокруг рисунка при
// обрезке: угол картинки остаётся фоном (по нему clearBackground узнаёт
// фон), а после даунскейла угловая клетка не захватывает рисунок.
const bgKeep = 4

// cropBackground — картинка без полей фона макета вокруг рисунка (решение
// автора 2026-12-10: в окне superfetch поля давали пустоты у рамки).
// Фон — цвет угла, рисунок — всё, что дальше от него, чем bgTol; вокруг
// рисунка остаётся bgKeep пикселей фона.
func cropBackground(img image.Image) image.Image {
	sub, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return img
	}
	b := img.Bounds()
	br, bg, bb, _ := img.At(b.Min.X, b.Min.Y).RGBA()
	far := func(x, y int) bool {
		r, g, bl, _ := img.At(x, y).RGBA()
		return max3(abs(int(r>>8)-int(br>>8)), abs(int(g>>8)-int(bg>>8)), abs(int(bl>>8)-int(bb>>8))) > bgTol
	}
	art := image.Rectangle{}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if far(x, y) {
				art = art.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	if art.Empty() {
		return img
	}
	return sub.SubImage(art.Inset(-bgKeep).Intersect(b))
}

// SeraphimSize — размеры холста серафима в пикселях: под них вызывающий
// подбирает размер блока в клетках, чтобы картинка не растянулась.
func SeraphimSize() (w, h int) {
	b := seraphimImage().Bounds()
	return b.Dx(), b.Dy()
}

// SeraphimCols — сколько клеток в ширину нужно под серафим, чтобы он не
// растянулся: холст sw×sh, клетка cw×ch пикселей, rows строк.
// cols*cw : rows*ch = sw : sh.
func SeraphimCols(rows, cw, ch int) int {
	sw, sh := SeraphimSize()
	if rows <= 0 || cw <= 0 || ch <= 0 || sh <= 0 {
		return 1
	}
	// cols = sw*rows*ch / (cw*sh), с округлением.
	return (sw*rows*ch + cw*sh/2) / (cw * sh)
}

// Seraphim — даунскейл серафима до cols*cw × rows*ch пикселей: цвет
// пикселя — среднее по своей площадке исходника (box-фильтр). Растяжения
// нет, если cols взят из SeraphimCols: блок заполняется картинкой точно.
func Seraphim(cols, cw, rows, ch int) image.Image {
	src := seraphimImage()
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dw, dh := cols*cw, rows*ch
	if sw <= 0 || sh <= 0 || dw <= 0 || dh <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := range dh {
		y0 := y * sh / dh
		y1 := (y + 1) * sh / dh
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := range dw {
			x0 := x * sw / dw
			x1 := (x + 1) * sw / dw
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var r, g, bl, a, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					cr, cg, cb, ca := src.At(b.Min.X+sx, b.Min.Y+sy).RGBA()
					r += uint64(cr)
					g += uint64(cg)
					bl += uint64(cb)
					a += uint64(ca)
					n++
				}
			}
			if n > 0 {
				dst.Set(x, y, color.RGBA64{
					R: uint16(r / n), G: uint16(g / n),
					B: uint16(bl / n), A: uint16(a / n),
				})
			}
		}
	}
	clearBackground(dst)
	return dst
}

// bgTol — допуск близости к фону макета: пиксели фона и мягкого перехода
// вокруг крыльев считаются фоном и становятся прозрачными. Белый контур
// крыльев далёк от фона — заливка в крылья не идёт.
const bgTol = 24

// clearBackground — заливка фона от краёв картинки: пиксели, близкие к фону
// (цвет угла), становятся прозрачными (A=0) — под ними терминал показывает
// свой фон, границы прямоугольника не видно. Заливка только от краёв:
// внутренности крыльев, закрытые контуром, не трогаются, даже если они
// близки к фону.
func clearBackground(img *image.RGBA) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return
	}
	bg := img.RGBAAt(0, 0)
	near := func(x, y int) bool {
		c := img.RGBAAt(x, y)
		return max3(abs(int(c.R)-int(bg.R)), abs(int(c.G)-int(bg.G)), abs(int(c.B)-int(bg.B))) <= bgTol
	}
	seen := make([]bool, w*h)
	q := make([]int, 0, w*h/4)
	push := func(x, y int) {
		i := y*w + x
		if seen[i] {
			return
		}
		seen[i] = true
		if near(x, y) {
			q = append(q, i)
		}
	}
	for x := 0; x < w; x++ {
		push(x, 0)
		push(x, h-1)
	}
	for y := 0; y < h; y++ {
		push(0, y)
		push(w-1, y)
	}
	for len(q) > 0 {
		i := q[len(q)-1]
		q = q[:len(q)-1]
		x, y := i%w, i/w
		img.SetRGBA(x, y, color.RGBA{})
		if x > 0 {
			push(x-1, y)
		}
		if x < w-1 {
			push(x+1, y)
		}
		if y > 0 {
			push(x, y-1)
		}
		if y < h-1 {
			push(x, y+1)
		}
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func max3(a, b, c int) int { return max(max(a, b), c) }
