package main

// miniature.go — миниатюра конфигурации ПК: плата с сокетами, планками
// памяти, видеокартами и накопителями. Рисуется в рантайме (image.RGBA →
// PNG) и показывается через kitty-заполнители (theme.Pics), как серафим.
// Геометрия — из макета superfetch_miniature_generator_v4.html: все
// расстояния и размеры — оттуда же, константами ниже.
//
// Цвета — только серые темы (theme.Palette.Gray), своих нет. Девять
// оттенков макета сжаты в четыре уровня:
//
//	Gray[0] quiet   — рамка платы, пунктирные зоны, пустые гнёзда и планки
//	Gray[1] detail  — рёбра видеокарты, чипы накопителей
//	Gray[2] lit     — активные заливки (кристалл сокета, занятая планка)
//	Gray[3] bright  — рамки деталей (сокет, видеокарта, кронштейн)
//
// Фон платы и подложки деталей (body) прозрачные: терминал показывает свой
// фон, границей прямоугольник не виден — как у серафима.

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"

	"magicos/internal/theme"
)

// Геометрия платы — константы макета (строка 120 HTML).
const (
	miniP     = 16   // P: отступ содержимого от края платы
	miniROW   = 112  // ROW: длина планки памяти
	miniS     = 60   // S: сторона сокета
	miniSG    = 24   // SG: зазор между сокетом и планками
	miniRG2   = 20   // RG2: зазор между планками вертикальными и повёрнутыми
	miniNG    = 60   // NG: зазор между сокетами в ряду
	miniRG    = 40   // RG: зазор между рядами сокетов
	miniBG    = 20   // BG: зазор между верхом и низом платы
	miniBW    = 5    // BW: толщина планки
	miniPITCH = 8    // PITCH: шаг планок
	miniCH    = 6    // CH: надбавка высоты каждые две повёрнутые планки
	miniGL    = 224  // GL: длина видеокарты
	miniGT    = 34   // GT: высота видеокарты
	miniGG    = 10   // GG: зазор между видеокартами
	miniDZ    = 86   // DZ: ширина зоны накопителей
	miniZG    = 24   // ZG: зазор между зонами низа
	miniHMIN  = 120  // HMIN: минимальная высота нижних зон
	miniDG    = 6    // DG: зазор между накопителями
	miniK     = 0.84 // K: масштаб накопителей
)

// MiniConfig — что рисовать. Три числа — конфигурация (цифры флага -md:
// сокёты, слоты, планки на сокет); железо — из коллекторов (видеокарты,
// накопители).
type MiniConfig struct {
	Sockets, Slots, Sticks int
	GPUs                   int
	Drives                 []string // «nvme», «ssd», «hdd» — по накопителю
}

// mdParams — порядок параметров флага -md: каждая цифра — один параметр
// конфигурации. Флаг растёт вместе с ними: новый параметр — запись здесь и
// поле в MiniConfig, цифра во флаге и строка использования появятся сами.
var mdParams = []struct {
	name string
	set  func(*MiniConfig, int)
}{
	{"sockets", func(c *MiniConfig, n int) { c.Sockets = n }},
	{"slots", func(c *MiniConfig, n int) { c.Slots = n }},
	{"sticks", func(c *MiniConfig, n int) { c.Sticks = n }},
}

// parseMD разбирает значение флага -md: цифры по порядку mdParams, через
// дефис. Цифр ровно столько, сколько параметров, каждая — одна. Пустая
// строка — флаг не задан: конфигурация не тронута.
func parseMD(s string, c *MiniConfig) error {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, "-")
	if len(parts) != len(mdParams) {
		return fmt.Errorf("-md: need %d digits (%s)", len(mdParams), mdNames())
	}
	for i, p := range parts {
		if len(p) != 1 || p[0] < '0' || p[0] > '9' {
			return fmt.Errorf("-md: %s is not a digit: %q", mdParams[i].name, p)
		}
		mdParams[i].set(c, int(p[0]-'0'))
	}
	return nil
}

// mdNames — имена параметров по порядку: строка использования -md.
func mdNames() string {
	names := make([]string, len(mdParams))
	for i, p := range mdParams {
		names[i] = p.name
	}
	return strings.Join(names, "-")
}

// miniLayout — раскладка миниатюры: все промежуточные размеры (строки
// 126–137 макета). Ею пользуются и рисование, и расчёт клеток.
type miniLayout struct {
	cols, rows, W, H, topH, inner, rowH, nv, rot, rotH, vertW, nodeW int
	botH                                                             float64
}

// miniLayoutOf — раскладка для конфигурации.
func miniLayoutOf(c MiniConfig) miniLayout {
	var L miniLayout
	L.cols, L.rows = 1, 1
	if c.Sockets > 1 {
		L.cols = 2
	}
	if c.Sockets > 2 {
		L.rows = 2
	}
	L.nv = min(2, c.Slots) // вертикальных планок в гнезде не больше двух
	L.vertW = L.nv*miniPITCH - (miniPITCH - miniBW)
	L.rot = max(0, c.Slots-2) // повёрнутых планок
	if L.rot > 0 {
		L.rotH = L.rot*miniPITCH - (miniPITCH - miniBW) + ((L.rot+1)/2-1)*miniCH
	}
	L.rowH = max(miniROW, L.rotH)
	L.nodeW = miniS + miniSG + L.vertW
	if L.rot > 0 {
		L.nodeW += miniRG2 + miniROW
	}
	topMinW := L.nodeW
	if c.Sockets > 1 {
		topMinW = 2*L.nodeW + miniNG
	}
	L.topH = L.rows*L.rowH + (L.rows-1)*miniRG

	gpuH := 0
	if c.GPUs > 0 {
		gpuH = c.GPUs*miniGT + (c.GPUs-1)*miniGG
	}
	dH := 0.0
	if n := len(c.Drives); n > 0 {
		for _, kind := range c.Drives {
			_, h := driveSize(kind)
			dH += h
		}
		dH += float64(n-1) * miniDG
	}
	L.botH = max(float64(miniHMIN), float64(gpuH), dH)

	L.inner = max(topMinW, miniDZ+miniZG+miniGL)
	L.W = L.inner + 2*miniP
	L.H = round(float64(miniP) + float64(L.topH) + miniBG + L.botH + float64(miniP))
	return L
}

// miniSize — размер холста миниатюры в пикселях. По нему считается,
// сколько клеток занимает миниатюра.
func miniSize(c MiniConfig) (int, int) {
	L := miniLayoutOf(c)
	return L.W, L.H
}

// drawMiniature рисует миниатюру платы и возвращает PNG.
func drawMiniature(c MiniConfig, pal theme.Palette) []byte {
	L := miniLayoutOf(c)
	img := image.NewRGBA(image.Rect(0, 0, L.W, L.H))
	cv := miniCanvas{img: img}
	quiet, detail, lit, bright := pal.Gray[0], pal.Gray[1], pal.Gray[2], pal.Gray[3]

	yB := float64(miniP + L.topH + miniBG) // низ платы: видеокарты и накопители
	xG := float64(miniP + L.inner - miniGL)

	// Плата: фон прозрачный, рамка тусклая (строка 144).
	cv.frame(0, 0, float64(L.W), float64(L.H), quiet)

	// Зоны: пунктирные рамки (строка 146). Подписей зон нет — текст
	// придёт этапом иконок.
	cv.dashed(miniP, miniP, float64(L.inner), float64(L.topH), quiet)
	cv.dashed(miniP, yB, miniDZ, L.botH, quiet)
	cv.dashed(xG, yB, miniGL, L.botH, quiet)

	// Сокёты и планки (строки 147–154).
	order := miniFillOrder(c.Slots) // сначала нечётные гнёзда, потом чётные
	sticks := max(0, min(c.Sticks, len(order)))

	sock := func(x, y float64, on bool) {
		sy := y + float64(L.rowH-miniS)/2
		if on {
			cv.frame(x, sy, miniS, miniS, bright) // подложка (body) прозрачная
			cv.fill(x+miniS*.22, sy+miniS*.22, miniS*.56, miniS*.56, lit)
		} else {
			cv.dashed(x, sy, miniS, miniS, quiet)
		}
	}
	bank := func(bx, y float64, on bool) {
		set := map[int]bool{}
		if on {
			for _, s := range order[:sticks] {
				set[s] = true
			}
		}
		vy := y + float64(L.rowH-miniROW)/2
		for s := 0; s < L.nv; s++ {
			xx := bx + float64(s)*miniPITCH
			if set[s] {
				cv.fill(xx, vy, miniBW, miniROW, lit)
			} else {
				cv.frame(xx, vy, miniBW, miniROW, quiet)
			}
		}
		if L.rot > 0 {
			rx := bx + float64(L.vertW) + miniRG2
			ry := vy + miniROW - float64(L.rotH)
			for j := 0; j < L.rot; j++ {
				s := j + 2
				yy := ry + float64(j)*miniPITCH + float64(j/2)*miniCH
				if set[s] {
					cv.fill(rx, yy, miniROW, miniBW, lit)
				} else {
					cv.frame(rx, yy, miniROW, miniBW, quiet)
				}
			}
		}
	}

	if c.Sockets == 1 {
		sock(miniP, miniP, true)
		bank(miniP+miniS+miniSG, miniP, true)
	} else {
		for i := 0; i < L.cols*L.rows; i++ {
			cc, r := i%L.cols, i/L.cols
			x := float64(miniP)
			if cc == 1 {
				x = float64(miniP + L.inner - L.nodeW)
			}
			yy := float64(miniP + r*(L.rowH+miniRG))
			on := i < c.Sockets
			sock(x, yy, on)
			bank(x+miniS+miniSG, yy, on)
		}
	}

	// Видеокарты (строка 155): полоса GL×GT, кронштейн слева, рёбра
	// каждые 5px.
	for i := 0; i < c.GPUs; i++ {
		yy := yB + float64(i)*(miniGT+miniGG)
		cv.frame(xG, yy, miniGL, miniGT, bright)
		cv.fill(xG-3, yy-2, 3, miniGT+4, bright)
		for fx := xG + 8; fx < xG+miniGL-6; fx += 5 {
			cv.vline(fx, yy+4, yy+miniGT-4, detail)
		}
	}

	// Накопители (строки 156–160).
	y := yB
	for _, kind := range c.Drives {
		w, h := driveSize(kind)
		if h <= 0 {
			continue // неизвестный тип — пропускаем
		}
		cv.frame(miniP, y, w, h, bright)
		switch kind {
		case "nvme":
			cv.fill(miniP, y+h*.2, max(2, w*.05), h*.6, detail)
			for q := 0; q < 3; q++ {
				cv.fill(miniP+w*(.22+float64(q)*.24), y+h*.25, w*.16, h*.5, detail)
			}
		case "ssd", "hdd":
			ch, cy := 0.0, 0.0
			if kind == "ssd" {
				ch = max(2, h*.45)
				cy = y + (h-ch)/2
			} else {
				ch = miniK * 5
				cy = y + h - ch - miniK*3
			}
			cv.fill(miniP+miniK*8, cy, miniK*21, ch, detail)
			cv.fill(miniP+miniK*33, cy, miniK*12.5, ch, detail)
		}
		y += h + miniDG
	}

	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

// miniPNG — миниатюра ровно под область заполнителя: холст w×h пикселей
// (cols*cw × rows*ch), нативная миниатюра в левом верхнем углу, остальное
// прозрачно. kitty тянет картинку на всю область заполнителя, поэтому при
// точном размере масштаб 1:1 — пиксель в пиксель, без растяжения.
func miniPNG(c MiniConfig, pal theme.Palette, w, h int) []byte {
	src := drawMiniature(c, pal)
	nat, err := png.Decode(bytes.NewReader(src))
	if err != nil {
		return src // нарисовать не вышло — покажем что есть
	}
	canvas := image.NewRGBA(image.Rect(0, 0, w, h))
	b := nat.Bounds()
	for y := 0; y < b.Dy() && y < h; y++ {
		for x := 0; x < b.Dx() && x < w; x++ {
			canvas.Set(x, y, nat.At(x, y))
		}
	}
	var out bytes.Buffer
	png.Encode(&out, canvas)
	return out.Bytes()
}

// driveSize — размеры накопителя в пикселях (строки 132–134 макета, ×K).
func driveSize(kind string) (w, h float64) {
	switch kind {
	case "nvme":
		return 80 * miniK, 22 * miniK
	case "ssd":
		return 70 * miniK, 7 * miniK
	case "hdd":
		return 102 * miniK, 26 * miniK
	}
	return 0, 0
}

// miniFillOrder — порядок заполнения гнёзд планок: сначала нечётные,
// потом чётные (fillOrder, строка 124 макета). У нечётного числа
// нечётных на один больше — как в макете (c < n/2 там дробное).
func miniFillOrder(n int) []int {
	out := make([]int, 0, n+1)
	for c := 0; 2*c < n; c++ {
		out = append(out, 2*c+1)
	}
	for c := 0; 2*c < n; c++ {
		out = append(out, 2*c)
	}
	return out
}

// miniCanvas — рисование по image.RGBA. Примитивы повторяют SVG-функции
// макета (sr, fr, vl): координаты — float, округление как Math.round.
type miniCanvas struct{ img *image.RGBA }

func round(f float64) int { return int(math.Round(f)) }

// fill — fr: залитый прямоугольник, не меньше 1×1 пикселя.
func (cv miniCanvas) fill(x, y, w, h float64, col color.Color) {
	x0, y0 := round(x), round(y)
	x1, y1 := round(x+w), round(y+h)
	for py := y0; py < max(y1, y0+1); py++ {
		for px := x0; px < max(x1, x0+1); px++ {
			cv.img.Set(px, py, col)
		}
	}
}

// frame — рамка 1px (sr со штрихом): край прямоугольника.
func (cv miniCanvas) frame(x, y, w, h float64, col color.Color) {
	x0, y0 := round(x), round(y)
	x1, y1 := round(x+w), round(y+h)
	if x1 <= x0 || y1 <= y0 {
		return
	}
	for px := x0; px < x1; px++ {
		cv.img.Set(px, y0, col)
		cv.img.Set(px, y1-1, col)
	}
	for py := y0; py < y1; py++ {
		cv.img.Set(x0, py, col)
		cv.img.Set(x1-1, py, col)
	}
}

// dashed — пунктирная рамка (stroke-dasharray 3 3): обход периметра
// по часовой стрелке от левого верхнего угла, фаза непрерывна.
func (cv miniCanvas) dashed(x, y, w, h float64, col color.Color) {
	x0, y0 := round(x), round(y)
	x1, y1 := round(x+w), round(y+h)
	W, H := x1-x0, y1-y0
	if W <= 0 || H <= 0 {
		return
	}
	p := 0
	dash := func() bool { on := p%6 < 3; p++; return on }
	for px := x0; px < x1; px++ { // верх
		if dash() {
			cv.img.Set(px, y0, col)
		}
	}
	for py := y0 + 1; py < y1; py++ { // право
		if dash() {
			cv.img.Set(x1-1, py, col)
		}
	}
	for px := x1 - 2; px >= x0; px-- { // низ
		if dash() {
			cv.img.Set(px, y1-1, col)
		}
	}
	for py := y1 - 2; py > y0; py-- { // лево
		if dash() {
			cv.img.Set(x0, py, col)
		}
	}
}

// vline — vl: вертикальная линия, колонка x, строки y1..y2-1.
func (cv miniCanvas) vline(x float64, y1, y2 float64, col color.Color) {
	x0 := round(x)
	a, b := round(y1), round(y2)
	for py := a; py < b; py++ {
		cv.img.Set(x0, py, col)
	}
}
