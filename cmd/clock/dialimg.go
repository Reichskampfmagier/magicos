package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"magicos/internal/theme"
)

// Циферблат картинкой — для терминала, который умеет картинки (kitty):
// гладкие линии вместо точек Брайля (вид — см. dialImage). Рисуется заново раз в секунду точно
// под размер знака терминала. Фон прозрачный — под ним фон терминала.
// Цвета — из темы, только серые: кольцо и метки тусклее, стрелки ярче.

// DialImageID — номер картинки циферблата в терминале.
const DialImageID = 1

// dialSpec — какой циферблат нужен: размер стороны в пикселях и момент.
type dialSpec struct {
	size  int
	t     time.Time
	st    theme.Styles
	marks []dialMark // предстоящее на кольце минут (upcoming.go)
	timer *timerFace // не часы, а циферблат таймера (timerdial.go)
	watch *watchFace // не часы, а циферблат секундомера (timerdial.go)
}

// dialCache — последний нарисованный циферблат: кадр перерисовывается чаще,
// чем раз в секунду (мигание), а картинка меняется только с секундой.
type dialCache struct {
	mu   sync.Mutex
	key  string // размер, секунда и предстоящее
	data []byte
	sent string // что уже показано в терминале; пустое — ничего
}

// fresh — картинка циферблата в PNG, если в терминале показана другая
// (иная секунда или размер); nil — показывать нечего, там уже она.
func (c *dialCache) fresh(d dialSpec) []byte {
	key := fmt.Sprint(d.size, d.t.Unix(), d.marks)
	if d.timer != nil {
		key = fmt.Sprint(d.size, *d.timer)
	}
	if d.watch != nil {
		key = fmt.Sprint(d.size, *d.watch)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sent == key {
		return nil
	}
	if c.key != key || c.data == nil {
		var b bytes.Buffer
		switch {
		case d.timer != nil:
			png.Encode(&b, timerDialImage(d.st, *d.timer, d.size))
		case d.watch != nil:
			png.Encode(&b, watchDialImage(d.st, *d.watch, d.size))
		default:
			png.Encode(&b, dialImage(d.st, d.t, d.size, d.marks))
		}
		c.key, c.data = key, b.Bytes()
	}
	c.sent = key
	return c.data
}

// gone — картинку убрали из терминала: в следующий раз показать заново.
func (c *dialCache) gone() {
	c.mu.Lock()
	c.sent = ""
	c.mu.Unlock()
}

// picture — холст темы (theme.Picture) со своими фигурами циферблата.
type picture struct{ *theme.Picture }

func newPicture(size int) *picture { return newPictureWH(size, size) }

// newPictureWH — прямоугольная картинка w×h.
func newPictureWH(w, h int) *picture { return &picture{theme.NewPicture(w, h)} }

// faceFont — шрифт терминала для цифр циферблата: системный моноширинный
// (kitty по умолчанию берёт его же), путь подсказывает fontconfig.
// Разбирается один раз; nil — не нашёлся, тогда цифры чертами.
var faceFont = sync.OnceValue(func() *opentype.Font {
	out, err := exec.Command("fc-match", "-f", "%{file}", "monospace").Output()
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(strings.TrimSpace(string(out)))
	if err != nil {
		return nil
	}
	if f, err := opentype.Parse(data); err == nil {
		return f
	}
	if c, err := opentype.ParseCollection(data); err == nil && c.NumFonts() > 0 {
		if f, err := c.Font(0); err == nil {
			return f
		}
	}
	return nil
})

// text — надпись шрифтом f, цифры высотой h, с центром (cx, cy). false —
// не вышло.
func (p *picture) text(f *opentype.Font, s string, cx, cy, h float64, c color.Color) bool {
	// У цифр высота — примерно 0,73 кегля; точный размер — по рамке надписи.
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: h / 0.73, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		return false
	}
	defer face.Close()
	b, _ := font.BoundString(face, s)
	w, ht := (b.Max.X - b.Min.X).Ceil(), (b.Max.Y - b.Min.Y).Ceil()
	if w <= 0 || ht <= 0 {
		return false
	}
	mask := image.NewAlpha(image.Rect(0, 0, w, ht))
	d := font.Drawer{Dst: mask, Src: image.Opaque, Face: face, Dot: fixed.Point26_6{X: -b.Min.X, Y: -b.Min.Y}}
	d.DrawString(s)
	x0, y0 := int(math.Round(cx-float64(w)/2)), int(math.Round(cy-float64(ht)/2))
	p.Fill(float64(x0), float64(y0), float64(x0+w-1), float64(y0+ht-1), c, func(x, y float64) float64 {
		return float64(mask.AlphaAt(int(x)-x0, int(y)-y0).A) / 255
	})
	return true
}

// segments — цифры чертами, как на семисегментном табло: в рамке 1×2
// (x вправо, y вниз), каждая черта — от (x0, y0) до (x1, y1).
var segments = map[rune][][4]float64{
	'1': {{1, 0, 1, 2}},
	'2': {{0, 0, 1, 0}, {1, 0, 1, 1}, {0, 1, 1, 1}, {0, 1, 0, 2}, {0, 2, 1, 2}},
	'3': {{0, 0, 1, 0}, {1, 0, 1, 2}, {0, 1, 1, 1}, {0, 2, 1, 2}},
	'6': {{0, 0, 1, 0}, {0, 0, 0, 2}, {0, 1, 1, 1}, {1, 1, 1, 2}, {0, 2, 1, 2}},
	'9': {{0, 0, 1, 0}, {0, 0, 0, 1}, {1, 0, 1, 2}, {0, 1, 1, 1}, {0, 2, 1, 2}},
}

// digits — число text чертами высотой h с центром (cx, cy), толщина w.
func (p *picture) digits(text string, cx, cy, h, w float64, c color.Color) {
	dw := h / 2  // ширина цифры
	gap := h / 3 // между цифрами
	n := float64(len(text))
	x0 := cx - (n*dw+(n-1)*gap)/2
	y0 := cy - h/2
	for i, r := range text {
		x := x0 + float64(i)*(dw+gap)
		for _, s := range segments[r] {
			p.Line(x+s[0]*dw, y0+s[1]*h/2, x+s[2]*dw, y0+s[3]*h/2, w, w/2, c)
		}
	}
}

// polygon — выпуклый многоугольник pts (по часовой или против),
// сглаженный: доля пикселя считается по 4×4 точкам внутри него.
func (p *picture) polygon(pts [][2]float64, c color.Color) {
	x0, y0, x1, y1 := pts[0][0], pts[0][1], pts[0][0], pts[0][1]
	for _, q := range pts {
		x0, y0, x1, y1 = min(x0, q[0]), min(y0, q[1]), max(x1, q[0]), max(y1, q[1])
	}
	inside := func(x, y float64) bool {
		sign := 0.0
		for i, a := range pts {
			b := pts[(i+1)%len(pts)]
			cr := (b[0]-a[0])*(y-a[1]) - (b[1]-a[1])*(x-a[0])
			if cr != 0 {
				if sign != 0 && (cr > 0) != (sign > 0) {
					return false
				}
				sign = cr
			}
		}
		return true
	}
	p.Fill(x0-1, y0-1, x1+1, y1+1, c, func(x, y float64) float64 {
		n := 0
		for i := range 4 {
			for j := range 4 {
				if inside(x-0.5+(float64(i)+0.5)/4, y-0.5+(float64(j)+0.5)/4) {
					n++
				}
			}
		}
		return float64(n) / 16
	})
}

// shape — фигура, заданная правилом in (точка внутри?), в прямоугольнике
// x0..x1, y0..y1; края сглажены: доля пикселя — по 4×4 точкам.
func (p *picture) shape(x0, y0, x1, y1 float64, c color.Color, in func(x, y float64) bool) {
	p.Fill(x0-1, y0-1, x1+1, y1+1, c, func(x, y float64) float64 {
		n := 0
		for i := range 4 {
			for j := range 4 {
				if in(x-0.5+(float64(i)+0.5)/4, y-0.5+(float64(j)+0.5)/4) {
					n++
				}
			}
		}
		return float64(n) / 16
	})
}

// Луна: средний синодический месяц и новолуние, от которого считаются фазы
// (6 января 2000, 18:14 UTC).
const (
	lunarMonth = 29.530588853 * 24 * float64(time.Hour)
	newMoonRef = 947182440 // Unix, с
)

// moonAge — возраст Луны в долях месяца: 0 — новолуние, 0,5 — полнолуние.
func moonAge(t time.Time) float64 {
	a := float64(t.Sub(time.Unix(newMoonRef, 0))) / lunarMonth
	return a - math.Floor(a)
}

// craters — пятна на Луне: центр и радиус в долях её радиуса.
var craters = [][3]float64{
	{-0.30, -0.25, 0.24}, {0.28, 0.12, 0.17}, {-0.05, 0.42, 0.13},
	{0.36, -0.38, 0.10}, {-0.45, 0.22, 0.09},
}

// moon — Луна радиуса r с центром (cx, cy) в фазе на момент t: как её видно
// в северном полушарии (растущая освещена справа). Тёмная часть — чуть
// светлее фона, чтобы был виден круг; на освещённой — пятна.
func (p *picture) moon(st theme.Styles, cx, cy, r float64, t time.Time) {
	age := moonAge(t)
	k := math.Cos(2 * math.Pi * age)
	// lit — освещена ли точка (u, v) в долях радиуса.
	lit := func(u, v float64) bool {
		if u*u+v*v > 1 {
			return false
		}
		edge := math.Sqrt(1-v*v) * k // где проходит граница света и тени
		if age < 0.5 {
			return u > edge // растущая: справа
		}
		return u < -edge // убывающая: слева
	}
	norm := func(x, y float64) (float64, float64) { return (x - cx) / r, (y - cy) / r }
	x0, y0, x1, y1 := cx-r, cy-r, cx+r, cy+r
	p.shape(x0, y0, x1, y1, st.Shade(st.Gray[0]), func(x, y float64) bool {
		u, v := norm(x, y)
		return u*u+v*v <= 1
	})
	p.shape(x0, y0, x1, y1, st.Gray[2], func(x, y float64) bool { return lit(norm(x, y)) })
	p.shape(x0, y0, x1, y1, st.Gray[1], func(x, y float64) bool {
		u, v := norm(x, y)
		if !lit(u, v) {
			return false
		}
		for _, c := range craters {
			if du, dv := u-c[0], v-c[1]; du*du+dv*dv <= c[2]*c[2] {
				return true
			}
		}
		return false
	})
}

// box — квадрат со стороной side с центром (cx, cy), края сглажены.
func (p *picture) box(cx, cy, side float64, c color.Color) {
	h := side / 2
	p.Fill(cx-h-1, cy-h-1, cx+h+1, cy+h+1, c, func(x, y float64) float64 {
		ov := func(v, lo, hi float64) float64 { return min(max(min(v+0.5, hi)-max(v-0.5, lo), 0), 1) }
		return ov(x, cx-h, cx+h) * ov(y, cy-h, cy+h)
	})
}

// Циферблат (вариант C из схемы clock_analog_dial_detailed_b_vs_c):
// кольцо и внутреннее кольцо, между ними — дорожка минут с яркой
// текущей минутой; длинные метки на 12, 3, 6, 9, короткие — на
// остальных часах; цифры часов внутри, цифры минут (00, 05, …) снаружи;
// секундная стрелка — вместе с остальными, тонкая, с противовесом; в
// левом нижнем углу — Луна в текущей фазе, в своей круглой рамке.
// Размеры — в единицах схемы: циферблат от −DialHalf до DialHalf.
const DialHalf = 88

// Луна в углу циферблата: центр (−MoonAt, MoonAt), радиус рамки и самой
// Луны — в единицах схемы. Рамка не задевает цифр минут.
const (
	MoonAt     = 72
	MoonFrame  = 14
	MoonRadius = 11
)

// dialImage — циферблат стороной size пикселей на момент t. Всё серое, по
// яркости: самое яркое — стрелки, метки четвертей и текущая минута.
func dialImage(st theme.Styles, t time.Time, size int, marks []dialMark) *image.NRGBA {
	p := newPicture(size)
	k := float64(size) / (2 * DialHalf) // пикселей в единице схемы
	c := float64(size) / 2
	w := func(u float64) float64 { return max(u*k, 0.8) } // толщина, не тоньше 0,8 пикселя
	// pt — точка на расстоянии r от (ox, oy) под углом a градусов от 12 часов.
	pt := func(ox, oy, r, a float64) (float64, float64) {
		sin, cos := math.Sincos(a * math.Pi / 180)
		return c + (ox+r*sin)*k, c + (oy-r*cos)*k
	}
	ray := func(ox, oy, a, from, to, width float64, col color.Color) {
		ax, ay := pt(ox, oy, from, a)
		bx, by := pt(ox, oy, to, a)
		p.Line(ax, ay, bx, by, w(width), 0, col)
	}

	// Кольца и метки часов.
	p.Ring(c, c, 72*k, w(1), st.Gray[0])
	p.Ring(c, c, 66*k, w(1), st.Gray[0])
	for i := 0; i < 60; i += 5 {
		if i%15 == 0 {
			ray(0, 0, float64(i)*6, 57, 72, 2, st.Gray[3])
		} else {
			ray(0, 0, float64(i)*6, 61, 66, 1.4, st.Gray[1])
		}
	}

	// Предстоящее: клетки кольца между метками закрашены цветом вида —
	// под метками, чтобы клетки оставались отделены друг от друга.
	for _, mk := range marks {
		a0, a1 := float64(mk.cell)*6, float64(mk.cell+1)*6
		p.shape(c-72*k, c-72*k, c+72*k, c+72*k, mk.c, func(x, y float64) bool {
			dx, dy := (x-c)/k, (y-c)/k
			r := math.Hypot(dx, dy)
			if r < 66 || r > 72 {
				return false
			}
			a := math.Atan2(dx, -dy) * 180 / math.Pi // от 12 часов по часовой
			if a < 0 {
				a += 360
			}
			return a >= a0 && a < a1
		})
	}

	// Дорожка минут: все метки одного цвета, текущая минута — яркая. На
	// метках четвертей дорожки нет.
	sec := float64(t.Second())
	minute := t.Minute()
	for i := range 60 {
		if i%15 == 0 {
			continue
		}
		col := st.Gray[1]
		if i == minute {
			col = st.Gray[3]
		}
		ray(0, 0, float64(i)*6, 66, 72, 1, col)
	}

	// Цифры: часы внутри, минуты снаружи.
	f := faceFont()
	label := func(s string, r, a, h float64, col color.Color) {
		x, y := pt(0, 0, r, a)
		if f == nil || !p.text(f, s, x, y, h*k, col) {
			p.digits(s, x, y, h*k, w(0.8), col)
		}
	}
	for h := 1; h <= 12; h++ {
		col := st.Gray[1]
		if h%3 == 0 {
			col = st.Gray[2]
		}
		label(strconv.Itoa(h), 47, float64(h)*30, 11*0.73, col)
	}
	for m := 0; m < 60; m += 5 {
		label(fmt.Sprintf("%02d", m), 80, float64(m)*6, 8*0.73, st.Gray[0])
	}

	// Луна — в левом нижнем углу, за цифрами минут, в своей рамке.
	mx, my := pt(-MoonAt, MoonAt, 0, 0)
	p.Ring(mx, my, MoonFrame*k, w(1), st.Gray[0])
	p.moon(st, mx, my, MoonRadius*k, t)

	// Стрелки — ромбы с хвостом: острие, бока, хвост.
	hand := func(length, half, tail, a float64) {
		var pts [][2]float64
		for _, q := range [][2]float64{{length, a}, {half, a + 90}, {tail, a + 180}, {half, a - 90}} {
			x, y := pt(0, 0, q[0], q[1])
			pts = append(pts, [2]float64{x, y})
		}
		p.polygon(pts, st.Gray[3])
	}
	mins := float64(minute) + sec/60
	hour := float64(t.Hour()%12) + mins/60
	hand(42, 3.2, 10, hour*30)
	hand(67, 2.4, 12, mins*6)
	p.box(c, c, 6*k, st.Gray[3])

	// Секундная — поверх всех: тонкая, через центр, с противовесом.
	ray(0, 0, sec*6+180, 0, 16, 1, st.Gray[2])
	ray(0, 0, sec*6, 0, 70, 1, st.Gray[2])
	ray(0, 0, sec*6+180, 10, 18, 3, st.Gray[2])
	p.box(c, c, 3*k, st.Gray[2])
	return p.Image()
}
