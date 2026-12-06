package logo

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"sync"

	"magicos/internal/theme"
)

// Блик (shine sweep) — анимация логотипа на экране входа, как в аниме:
// по наклону букв слева направо один раз проходят рядом две почти белые
// полосы с чёткими краями: впереди широкая, в букву, за ней — вдвое уже
// (shineGlints).
// В полосах буквы почти белые, сетка клеток — совсем белая (грани
// стекла), подложка вспыхивает. Цвет и доли — в internal/theme
// (LogoShine*).
//
// Кадры рисуются заранее и уходят в терминал разом (ShineSpecs), потом
// экран только переключает их: каждый кадр — копия неподвижного логотипа,
// в которой перерисована лишь полоса.

const (
	shineW    = 8.0 // ширина главной (первой) полосы — в клетках (с букву: буквы в 8–10 клеток)
	shineFlat = 0.8 // ровная середина полос — доля полуширины: края чёткие
)

// glint — одна полоса блика: ширина, зазор перед ней (от предыдущей) — в
// клетках, сила.
type glint struct{ w, gap, k float64 }

// shineGlints — полосы блика, от первой (она впереди, правее) к
// последней: идут рядом, одной группой — широкая и за ней вдвое уже.
var shineGlints = []glint{
	{w: shineW, k: 1},
	{w: 4, gap: 4, k: 0.95},
}

// glintCenters — середины полос (в клетках) относительно середины
// первой: остальные — левее, блик идёт вправо.
func glintCenters() []float64 {
	out := make([]float64, len(shineGlints))
	edge := 0.0 // левый край предыдущей полосы
	for i, g := range shineGlints {
		if i == 0 {
			edge = -g.w / 2
			continue
		}
		out[i] = edge - g.gap - g.w/2
		edge = out[i] - g.w/2
	}
	return out
}

// glintCs — середины полос (glintCenters), посчитанные один раз: shine
// зовут на каждую пробу каждого пикселя.
var glintCs = glintCenters()

// noShine — середина блика, при которой его нет.
var noShine = math.Inf(-1)

// stripe — сила полосы шириной w с серединой c в точке xu: 1 в середине,
// у самых краёв быстро гаснет.
func stripe(xu, c, w float64) float64 {
	d := math.Abs(xu-c) / (w / 2)
	switch {
	case d >= 1:
		return 0
	case d <= shineFlat:
		return 1
	}
	return (1 + math.Cos((d-shineFlat)/(1-shineFlat)*math.Pi)) / 2
}

// shineTail — насколько блик (все полосы) тянется влево от середины
// первой полосы, в пикселях.
func (p painter) shineTail() float64 {
	cs, last := glintCs, shineGlints[len(shineGlints)-1]
	return (-cs[len(cs)-1] + last.w/2) * p.u
}

// shine — сила блика в точке xu при середине первой полосы c: самая
// сильная из полос в этой точке.
func (p painter) shine(xu, c float64) float64 {
	k := 0.0
	for i, cc := range glintCs {
		g := shineGlints[i]
		k = max(k, g.k*stripe(xu, c+cc*p.u, g.w*p.u))
	}
	return k
}

// shineStart — начальная скорость блика, доля средней. Дальше блик
// равноускоренно разгоняется (в конце — 2 − shineStart средней). С нуля
// начинать нельзя: полоса замирала бы на краю первой буквы, и это
// выглядело как вспышка перед бликом.
const shineStart = 0.4

// shineAt — середина блика в момент t (0 — полоса ещё левее букв, 1 —
// уже правее): блик всё время ускоряется.
func (p painter) shineAt(t float64) float64 {
	t = shineStart*t + (1-shineStart)*t*t
	half := shineW * p.u / 2
	return -half + t*(float64(p.nc)*p.u+half+p.shineTail())
}

// shineFrame — кадр блика в момент t: копия base, перерисована полоса.
func (p painter) shineFrame(base *image.NRGBA, t float64) *image.NRGBA {
	img := image.NewNRGBA(base.Rect)
	copy(img.Pix, base.Pix)
	c := p.shineAt(t)
	half := shineW * p.u / 2
	w, h := base.Rect.Dx(), base.Rect.Dy()
	sample := func(x, y float64) color.Color { return p.sample(x, y, c) }
	for py := range h {
		// Где в этой строке пикселей может быть полоса: на буквах и на
		// подложке (она сдвинута вправо и вниз), с запасом в пиксель.
		y := float64(py) - p.oy
		x0 := c - p.shineTail() + p.ox + (p.h0-y-1)*logoSkew - 1
		x1 := c + half + p.ox + shadowDX*p.u + (p.h0-y+1+shadowDY*p.u)*logoSkew + 1
		for px := max(int(x0), 0); px < min(int(math.Ceil(x1)), w); px++ {
			if p.touched(px, py, c) { // остальное — как у неподвижного логотипа, пиксель в пиксель
				setPixel(img, px, py, ssSamples, sample)
			}
		}
	}
	return img
}

// touched — блик касается пикселя (px, py) при середине c: на буквах или
// на подложке, хотя бы в одном его углу (полосы шире пикселя). Кадр
// перерисовывает только такие пиксели: остальные остаются ровно как у
// неподвижного логотипа, иначе края букв рядом с полосой чуть менялись бы
// и логотип мерцал в начале блика.
func (p painter) touched(px, py int, c float64) bool {
	for _, d := range [4][2]float64{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
		x, y := float64(px)+d[0], float64(py)+d[1]
		for _, sh := range [2][2]float64{{0, 0}, {shadowDX * p.u, shadowDY * p.u}} {
			yy := y - sh[1] - p.oy
			xu := x - sh[0] - p.ox - (p.h0-yy)*logoSkew
			if p.shine(xu, c) > 0 {
				return true
			}
		}
	}
	return false
}

// ShineSpecs — n кадров блика для места w×h знаков (знак — cw×ch
// пикселей); ключи — от ключа неподвижного логотипа (Spec). ok — логотип
// сейчас картинка.
func ShineSpecs(st theme.Styles, cw, ch, w, h, n int) ([]theme.PicSpec, bool) {
	spec, ok := Spec(st, cw, ch, w, h)
	if !ok || n < 2 {
		return nil, false
	}
	pw, ph := spec.Cols*cw, spec.Rows*ch
	// Все кадры — сразу, на всех ядрах: первый же Draw ждёт их, остальные
	// берут готовое.
	frames := sync.OnceValue(func() [][]byte {
		p := newPainter(st, pw, ph)
		base := Draw(st, pw, ph)
		out := make([][]byte, n)
		var wg sync.WaitGroup
		for i := range out {
			wg.Go(func() {
				var b bytes.Buffer
				png.Encode(&b, p.shineFrame(base, float64(i)/float64(n-1)))
				out[i] = b.Bytes()
			})
		}
		wg.Wait()
		return out
	})
	out := make([]theme.PicSpec, n)
	for i := range out {
		out[i] = theme.PicSpec{Key: fmt.Sprintf("%s shine %d/%d", spec.Key, i, n), Cols: spec.Cols, Rows: spec.Rows,
			Draw: func() []byte { return frames()[i] }}
	}
	return out, true
}
