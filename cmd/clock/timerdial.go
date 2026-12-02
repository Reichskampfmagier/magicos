package main

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"
	"time"

	"magicos/internal/theme"
)

// Циферблат выбранного таймера (схема clock_timer_screen_v1): круг — вся
// длительность таймера, шкала подписана в её единицах (секунды, минуты
// или часы), стрелка показывает, сколько прошло, а снаружи по кругу
// растёт дуга прошедшего. Внизу — длительность с единицей: «25 min».
// Размеры — в единицах схемы: циферблат от −TimerDialHalf до TimerDialHalf.
const TimerDialHalf = 96

// timerFace — что нужно для циферблата таймера; по нему же картинка
// узнаёт, что пора перерисоваться.
type timerFace struct {
	total  time.Duration
	left   int64 // остаток в секундах (по ним меняется стрелка)
	paused bool  // стрелка тусклее
}

// timerScale — разметка шкалы для длительности total: единица и подпись,
// длительность в единицах, шаг подписанных меток и мелких между ними.
func timerScale(total time.Duration) (unit string, du, step, minor float64) {
	sec := total.Seconds()
	unit, div := "s", 1.0
	switch {
	case sec >= 7200:
		unit, div = "h", 3600
	case sec >= 120:
		unit, div = "min", 60
	}
	du = sec / div
	step = 60
	for _, s := range []float64{1, 2, 5, 10, 15, 20, 30} {
		if du/s <= 12 {
			step = s
			break
		}
	}
	minor = step / 5
	if step == 2 {
		minor = 0.5
	}
	return unit, du, step, minor
}

// timerDialImage — циферблат таймера стороной size пикселей.
func timerDialImage(st theme.Styles, f timerFace, size int) *image.NRGBA {
	p := newPicture(size)
	k := float64(size) / (2 * TimerDialHalf)
	c := float64(size) / 2
	w := func(u float64) float64 { return max(u*k, 0.8) }
	pt := func(r, a float64) (float64, float64) {
		sin, cos := math.Sincos(a * math.Pi / 180)
		return c + r*sin*k, c - r*cos*k
	}
	ray := func(a, from, to, width float64, col color.Color) {
		ax, ay := pt(from, a)
		bx, by := pt(to, a)
		p.Line(ax, ay, bx, by, w(width), 0, col)
	}
	font := faceFont()
	label := func(s string, x, y, h float64, col color.Color) {
		if font == nil || !p.text(font, s, x, y, h*k, col) {
			p.digits(s, x, y, h*k, w(0.8), col)
		}
	}
	num := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

	// Кольца: тонкое — под шкалой, широкое тёмное снаружи — под дугой.
	p.Ring(c, c, 72*k, w(1), st.Gray[0])
	p.Ring(c, c, 77*k, w(2), st.Shade(st.Gray[0]))

	// Шкала: ноль — длинная яркая метка, подписанные — средние, мелкие —
	// короткие тёмные.
	unit, du, step, minor := timerScale(f.total)
	every := int(math.Round(step / minor))
	n := int(math.Floor(du/minor + 1e-9))
	for i := 0; i < n; i++ {
		v := float64(i) * minor
		a := v / du * 360
		switch {
		case i == 0:
			ray(a, 58, 72, 2, st.Gray[3])
		case i%every == 0:
			ray(a, 62, 72, 1.4, st.Gray[2])
		default:
			ray(a, 67, 72, 1, st.Shade(st.Gray[1]))
		}
		if i%every == 0 {
			x, y := pt(86, a)
			label(num(math.Round(v*100)/100), x, y, 10*0.73, st.Gray[0])
		}
	}
	label(num(math.Round(du*100)/100)+" "+unit, c, c+32*k, 10*0.73, st.Gray[1])

	// Дуга прошедшего по широкому кольцу.
	total := f.total.Seconds()
	e := 0.0
	if total > 0 {
		e = min(max((total-float64(f.left))/total, 0), 1) * 360
	}
	if e > 0.05 {
		p.shape(c-79*k, c-79*k, c+79*k, c+79*k, st.Gray[1], func(x, y float64) bool {
			dx, dy := (x-c)/k, (y-c)/k
			r := math.Hypot(dx, dy)
			if r < 76 || r > 78 {
				return false
			}
			a := math.Atan2(dx, -dy) * 180 / math.Pi
			if a < 0 {
				a += 360
			}
			return a <= e
		})
	}

	// Стрелка — на прошедшем, на паузе тусклее.
	col := st.Gray[3]
	if f.paused {
		col = st.Gray[2]
	}
	var pts [][2]float64
	for _, q := range [][2]float64{{67, e}, {2.4, e + 90}, {12, e + 180}, {2.4, e - 90}} {
		x, y := pt(q[0], q[1])
		pts = append(pts, [2]float64{x, y})
	}
	p.polygon(pts, col)
	p.box(c, c, 6*k, col)
	return p.Image()
}

// watchFace — что нужно для циферблата секундомера.
type watchFace struct {
	tenths int64       // прошло, в десятых секунды (по ним меняется стрелка)
	state  theme.State // Active — идёт, Paused — пауза, Inactive — сброшен
}

// watchDialImage — циферблат секундомера (схема clock_stopwatch_screen_v1)
// стороной size пикселей: большая стрелка — секунды (по десятым), внизу
// маленький циферблат минут. Метки и цифры секунд — внутри кольца.
func watchDialImage(st theme.Styles, f watchFace, size int) *image.NRGBA {
	p := newPicture(size)
	k := float64(size) / (2 * TimerDialHalf)
	c := float64(size) / 2
	w := func(u float64) float64 { return max(u*k, 0.8) }
	pt := func(ox, oy, r, a float64) (float64, float64) {
		sin, cos := math.Sincos(a * math.Pi / 180)
		return c + (ox+r*sin)*k, c + (oy-r*cos)*k
	}
	ray := func(ox, oy, a, from, to, width float64, col color.Color) {
		ax, ay := pt(ox, oy, from, a)
		bx, by := pt(ox, oy, to, a)
		p.Line(ax, ay, bx, by, w(width), 0, col)
	}
	font := faceFont()

	p.Ring(c, c, 72*k, w(1), st.Gray[0])
	for i := range 60 {
		a := float64(i) * 6
		switch {
		case i%15 == 0:
			ray(0, 0, a, 60, 72, 2, st.Gray[3])
		case i%5 == 0:
			ray(0, 0, a, 63, 72, 1.4, st.Gray[1])
		default:
			ray(0, 0, a, 67, 72, 1, st.Shade(st.Gray[1]))
		}
	}
	for s := 0; s < 60; s += 5 {
		col := st.Gray[1]
		if s%15 == 0 {
			col = st.Gray[2]
		}
		x, y := pt(0, 0, 52, float64(s)*6)
		label := fmt.Sprintf("%02d", s)
		if font == nil || !p.text(font, label, x, y, 10*0.73*k, col) {
			p.digits(label, x, y, 10*0.73*k, w(0.8), col)
		}
	}

	// Минуты — маленький циферблат на 30 ниже центра.
	sec := float64(f.tenths) / 10
	minute := math.Mod(sec/60, 60) * 6
	sx, sy := pt(0, 30, 0, 0)
	p.Ring(sx, sy, 13*k, w(1), st.Gray[0])
	for j := range 12 {
		from, col := 10.5, st.Gray[0]
		if j%3 == 0 {
			from, col = 9, st.Gray[1]
		}
		ray(0, 30, float64(j)*30, from, 13, 1, col)
	}
	ray(0, 30, minute+180, 0, 3, 1, st.Gray[2])
	ray(0, 30, minute, 0, 11, 1, st.Gray[2])
	p.box(sx, sy, 2*k, st.Gray[2])

	// Секундная стрелка: идёт — ярко, пауза — тусклее, сброшен — серая.
	col := st.Gray[3]
	switch f.state {
	case theme.Paused:
		col = st.Gray[2]
	case theme.Inactive:
		col = st.Gray[1]
	}
	a := math.Mod(sec, 60) * 6
	var pts [][2]float64
	for _, q := range [][2]float64{{68, a}, {2.2, a + 90}, {16, a + 180}, {2.2, a - 90}} {
		x, y := pt(0, 0, q[0], q[1])
		pts = append(pts, [2]float64{x, y})
	}
	p.polygon(pts, col)
	p.box(c, c, 6*k, col)
	return p.Image()
}
