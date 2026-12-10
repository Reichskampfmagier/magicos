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
//	Gray[0] quiet   — рамка платы, пустые сокеты (пунктир), гнёзда и планки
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
	"image/draw"
	"image/png"
	"math"
	"math/rand"
	"strings"

	"magicos/internal/theme"
)

// Геометрия платы — размеры макета (строка 120 HTML), уменьшенные на 40%
// (решение автора), плюс раскладка решения автора: сокет в верхнем левом
// углу (сетка как в макете), планки — вертикальные штрихи справа от
// сокета, видеокарты столбиком слева под верхней зоной, M.2 полосой между
// верхней зоной и столбиком видеокарт, SATA столбиком за правой границей.
const (
	miniP     = 10    // P: отступ содержимого от края платы
	miniROW   = 67    // ROW: длина планки памяти
	miniS     = 36    // S: сторона сокета
	miniSG    = 14    // SG: зазор между сокетом и планками
	miniNG    = 36    // NG: зазор между сокетами в ряду
	miniRG    = 24    // RG: зазор между рядами сокетов
	miniBG    = 12    // BG: зазор между верхом и низом платы
	miniBW    = 3     // BW: толщина планки
	miniPITCH = 5     // PITCH: шаг планок
	miniGL    = 134   // GL: длина большой видеокарты
	miniGG    = 6     // GG: зазор между видеокартами
	miniBR    = 2     // BR: толщина кронштейна видеокарты (слева)
	miniMG    = 6     // MG: зазор вокруг полосы M.2 (меньше BG — полоса ближе к зонам)
	miniSOFF  = 5     // одиночный сокет чуть ниже центра гнёзд планок
	miniHMIN  = 72    // HMIN: минимальная высота нижней зоны
	miniDG    = 4     // DG: зазор между накопителями
	miniOV    = 4     // OV: столбик дисков залезает на плату на эти пиксели
	miniMARG  = 2     // MARG: отступ миниатюры от краёв окна при сжатии, в клетках
	miniK     = 0.504 // K: масштаб накопителей (0.84 макета × 0.6 — общий масштаб)
	miniHR    = 2     // HR: радиус крепёжного отверстия: влезает в самый узкий зазор (MG)
)

// miniHole — центр крепёжного отверстия на плате, в пикселях макета.
type miniHole struct{ x, y float64 }

// holeCols — колонки крепёжных отверстий по форм-фактору, доли ширины
// платы от заднего края (левого, с разъёмами) до переднего (решение
// автора 2026-12-11: у каждого форм-фактора свои). Плата на один сокет —
// ATX (244 мм: колонки на 6, 157 и 238 мм), на два — E-ATX / SSI-EEB
// (330 мм: колонки ATX и ещё одна у переднего края), на три и четыре —
// SSI-MEB (418 мм, колонки реже). Крайние колонки — посередине поля платы
// miniP, у самого края.
func holeCols(sockets int) []float64 {
	switch {
	case sockets >= 3:
		return []float64{0, 0.37, 0.57, 1}
	case sockets == 2:
		return []float64{0, 0.48, 0.72, 1}
	default:
		return []float64{0, 0.64, 1}
	}
}

// miniHoles — крепёжные отверстия платы. Колонки — по форм-фактору
// (holeCols), ряды — по свободным полосам платы, где нет деталей: поле у
// верхнего края, зазор между рядами сокетов (на три-четыре сокета), зазор
// под верхней зоной и поле у нижнего края. Поэтому у платы на один сокет
// 3×3 отверстия, на два — 4×3, на три-четыре — 4×4, и ни одно не ложится
// на деталь.
func miniHoles(c MiniConfig, L miniLayout) []miniHole {
	boardW := float64(L.inner + 2*miniP)
	edge := float64(miniP) / 2
	rows := []float64{edge}
	if L.rows > 1 {
		rows = append(rows, float64(miniP+L.rowH)+miniRG/2.0)
	}
	gapTop, _ := L.gaps()
	rows = append(rows, float64(miniP+L.topH)+gapTop/2, float64(L.H)-edge)
	var out []miniHole
	for _, y := range rows {
		for _, f := range holeCols(c.Sockets) {
			x := edge + f*(boardW-2*edge)
			out = append(out, miniHole{x, y})
		}
	}
	return out
}

// gpuSize — класс дискретной видеокарты по дефолтному потреблению
// (решение автора): большая — от 200 W, средняя — от 100 W, маленькая —
// до 100 W. Класс задаёт силуэт карты в миниатюре (SVG автора,
// power-tiers.svg): длина, высота и детали — оттуда.
type gpuSize int

const (
	gpuSmall gpuSize = iota
	gpuMedium
	gpuBig
)

// gpuSizeOf — класс по дефолтному потреблению: ≥200 W — большая,
// 100–199 — средняя, <100 — маленькая (ровные 200 и 100 — верхний класс).
// Нет данных — средняя: неверный класс лучше пропавшей карты.
func gpuSizeOf(watts float64, ok bool) gpuSize {
	if !ok {
		return gpuMedium
	}
	switch {
	case watts >= 200:
		return gpuBig
	case watts >= 100:
		return gpuMedium
	default:
		return gpuSmall
	}
}

// gpuGeom — силуэт карты из SVG автора (power-tiers.svg). Числа —
// координаты SVG, масштаб k=miniGL/522. Ступенька — линия кожуха (лево,
// право и x перегиба), база — линия, до которой идут рёбра. У маленькой
// карты пластина и язычок разъёма снизу (plugX/plugW/plugH), рёбер нет.
type gpuGeom struct {
	len, h                    float64
	stepL, stepR, stepX, base float64
	finX, finStep             float64
	plugX, plugW, plugH       float64
}

func gpuGeomOf(g gpuSize) gpuGeom {
	const k = miniGL / 522.0 // дробное деление: miniGL и 522 — целые константы
	switch g {
	case gpuBig: // 522×117, ступенька 29→39 на x=318, база 95, рёбра с шагом 32.6
		return gpuGeom{522 * k, 117 * k, 29 * k, 39 * k, 318 * k, 95 * k, 16 * k, 32.6 * k, 0, 0, 0}
	case gpuSmall: // пластина 344×13, язычок 142×34 снизу на x=46
		return gpuGeom{344 * k, 13 * k, 0, 0, 0, 0, 0, 0, 46 * k, 142 * k, 34 * k}
	default: // 344×88, ступенька 29→39 на x=117, база 66, рёбра с шагом 31
		return gpuGeom{344 * k, 88 * k, 29 * k, 39 * k, 117 * k, 66 * k, 16 * k, 31 * k, 0, 0, 0}
	}
}

// gpuCell — ячейка карты в столбике: высота карты; у маленькой —
// пластина плюс язычок снизу.
func gpuCell(g gpuSize) float64 {
	s := gpuGeomOf(g)
	if g == gpuSmall {
		return s.h + s.plugH
	}
	return s.h
}

// MiniConfig — что рисовать. Три числа — конфигурация (цифры флага -md:
// сокёты, слоты, планки на сокет); железо — из коллекторов (видеокарты,
// накопители).
type MiniConfig struct {
	Sockets, Slots, Sticks int
	GPUs                   []gpuSize // по одной на дискретную карту
	Drives                 []string  // «nvme», «ssd», «hdd» — по накопителю
	IGPUs                  []int     // встроенные видеокарты: номер сокета каждой; nil — взять из системы
	RAM                    []int     // тип каждой планки, сокет за сокетом; не сходится с числом планок — все одинаковые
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

// stripBareMD — одиночный «-md» (или «--md», «-md=», «--md=») среди
// аргументов: флаг без значения — случайная сборка. Пакет flag на одиночном
// флаге падает («flag needs an argument»), поэтому токен вырезается до
// парсинга. Возвращает остальные аргументы и признак случайного режима.
func stripBareMD(args []string) ([]string, bool) {
	rest := make([]string, 0, len(args))
	random := false
	for _, a := range args {
		switch a {
		case "-md", "--md", "-md=", "--md=":
			random = true
		default:
			rest = append(rest, a)
		}
	}
	return rest, random
}

// randomMini — случайная сборка для -md без значения: сокёты, слоты,
// планки и их типы, карты, встроенная видеокарта и накопители — случайные.
// Границы правдоподобные: до четырёх сокетов (раскладка — сетка 2×2),
// слоты чётные от 2 до 12, планок не больше слотов, типов планок до двух,
// карт до трёх, накопителей до четырёх.
func randomMini() MiniConfig {
	c := MiniConfig{
		Sockets: 1 + rand.Intn(4),
		Slots:   []int{2, 4, 6, 8, 12}[rand.Intn(5)],
	}
	c.Sticks = rand.Intn(c.Slots + 1)
	for n := rand.Intn(4); n > 0; n-- {
		c.GPUs = append(c.GPUs, gpuSize(rand.Intn(int(gpuBig)+1)))
	}
	kinds := []string{"nvme", "ssd", "hdd"}
	for n := rand.Intn(5); n > 0; n-- {
		c.Drives = append(c.Drives, kinds[rand.Intn(len(kinds))])
	}
	// Планки одного или двух типов; встроенная видеокарта — через раз,
	// в случайном сокете.
	types := 1 + rand.Intn(2)
	for n := c.Sockets * c.Sticks; n > 0; n-- {
		c.RAM = append(c.RAM, rand.Intn(types))
	}
	c.IGPUs = []int{}
	if rand.Intn(2) == 0 {
		c.IGPUs = append(c.IGPUs, rand.Intn(c.Sockets))
	}
	return c
}

// miniLayout — раскладка миниатюры: все промежуточные размеры. Ею
// пользуются и рисование, и расчёт клеток.
type miniLayout struct {
	cols, rows, W, H, topH, inner, rowH, vertW, nodeW int
	botH, m2W, m2H, sataW, sataH                      float64
}

// miniLayoutOf — раскладка для конфигурации. Плата: верхняя зона с сеткой
// сокетов и планок, полоса M.2 под ней, столбик видеокарт под полосой;
// ряд SATA — за правой границей платы, холст шире на него.
func miniLayoutOf(c MiniConfig) miniLayout {
	var L miniLayout
	L.cols, L.rows = 1, 1
	if c.Sockets > 1 {
		L.cols = 2
	}
	if c.Sockets > 2 {
		L.rows = 2
	}
	// Все планки вертикальные: по Slots штрихов на сокет.
	L.vertW = max(0, c.Slots*miniPITCH-(miniPITCH-miniBW))
	L.rowH = miniROW
	L.nodeW = miniS + miniSG + L.vertW
	topMinW := float64(L.nodeW)
	if c.Sockets > 1 {
		topMinW = 2*float64(L.nodeW) + miniNG
	}
	L.topH = L.rows*L.rowH + (L.rows-1)*miniRG

	// Столбик видеокарт: у левого края, под верхней зоной. Высота — сумма
	// ячеек классов (gpuCell) с зазорами GG между ними.
	gpuColW := 0.0
	gpuH := 0.0
	if n := len(c.GPUs); n > 0 {
		gpuColW = miniGL
		for i, g := range c.GPUs {
			gpuH += gpuCell(g)
			if i > 0 {
				gpuH += miniGG
			}
		}
	}

	// Ряд M.2: nvme бок о бок полосой между верхней зоной и столбиком
	// видеокарт.
	nvme := 0
	m2H := 0.0
	for _, kind := range c.Drives {
		if kind == "nvme" {
			nvme++
			if _, h := driveSize(kind); h > m2H {
				m2H = h
			}
		}
	}
	if nvme > 0 {
		w, _ := driveSize("nvme")
		L.m2W = float64(nvme)*w + float64(nvme-1)*miniDG
	}
	L.m2H = m2H

	// Столбик SATA и прочих: за правой границей платы, один под другим:
	// ширина — у самого широкого, высота — сумма с зазорами DG.
	sataW, sataH := 0.0, 0.0
	nSata := 0
	for _, kind := range c.Drives {
		w, h := driveSize(kind)
		if kind == "nvme" || h <= 0 {
			continue
		}
		nSata++
		sataH += h
		if w > sataW {
			sataW = w
		}
	}
	if nSata > 1 {
		sataH += float64(nSata-1) * miniDG
	}
	L.sataW, L.sataH = sataW, sataH

	// Низ платы — под самый высокий столбик: видеокарт или накопителей.
	L.botH = max(float64(miniHMIN), gpuH, sataH)

	// Высота платы: верхняя зона, полоса M.2 (с зазорами MG до и после),
	// низ. Ширина платы — максимум из верхней зоны, столбика видеокарт и
	// полосы M.2; когда содержимого мало, плата квадратом (1:1): ширина не
	// уже высоты, иначе без дисков она неестественно узкая.
	gapTop, gapBot := float64(miniBG), 0.0
	if L.m2H > 0 {
		gapTop, gapBot = miniMG, miniMG
	}
	L.H = round(float64(miniP) + float64(L.topH) + gapTop + L.m2H + gapBot + L.botH + float64(miniP))

	inner := topMinW
	if gpuColW > inner {
		inner = gpuColW
	}
	if L.m2W > inner {
		inner = L.m2W
	}
	if float64(L.H)-2*miniP > inner {
		inner = float64(L.H) - 2*miniP
	}
	L.inner = round(inner)

	boardW := L.inner + 2*miniP
	L.W = boardW
	if sataW > 0 {
		L.W = boardW - miniOV + round(sataW)
	}
	return L
}

// gaps — зазор над полосой M.2 и под ней: когда полосы нет, зазор один —
// BG между верхней зоной и низом платы.
func (L miniLayout) gaps() (top, bot float64) {
	if L.m2H > 0 {
		return miniMG, miniMG
	}
	return miniBG, 0
}

// miniSize — размер холста миниатюры в пикселях. По нему считается,
// сколько клеток занимает миниатюра.
func miniSize(c MiniConfig) (int, int) {
	L := miniLayoutOf(c)
	return L.W, L.H
}

// miniScale — масштаб, при котором миниатюра натурального размера W×H
// помещается в окно maxW×maxH: если помещается — 1 (не увеличиваем),
// иначе — отношение, сжимающее под окно. Сторона нулевая или отрицательная
// ограничением не считается: окно ещё не сообщило размер.
func miniScale(W, H, maxW, maxH int) float64 {
	s := 1.0
	if maxW > 0 && W > 0 {
		s = min(s, float64(maxW)/float64(W))
	}
	if maxH > 0 && H > 0 {
		s = min(s, float64(maxH)/float64(H))
	}
	return s
}

// miniFit — размер миниатюры в пикселях при масштабе s, не меньше 1×1.
func miniFit(s float64, W, H int) (int, int) {
	return max(1, round(float64(W)*s)), max(1, round(float64(H)*s))
}

// drawMiniature рисует миниатюру платы в натуральную величину и
// возвращает PNG.
func drawMiniature(c MiniConfig, pal theme.Palette) []byte {
	return drawMiniatureScaled(c, pal, 1)
}

// drawMiniatureScaled — та же миниатюра в масштабе s: вся картинка
// сжимается под окно (решение автора 2026-12-10), линии остаются 1px —
// как уменьшение макета, а не размытие.
func drawMiniatureScaled(c MiniConfig, pal theme.Palette, s float64) []byte {
	var b bytes.Buffer
	png.Encode(&b, miniImage(c, pal, s))
	return b.Bytes()
}

// miniImage — миниатюра в масштабе s картинкой: её кладут в холст
// заполнителей (miniPNG) и кодируют в PNG (drawMiniatureScaled).
func miniImage(c MiniConfig, pal theme.Palette, s float64) *image.RGBA {
	L := miniLayoutOf(c)
	w, h := miniFit(s, L.W, L.H)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	cv := miniCanvas{img: img, s: s}
	quiet, detail, lit, bright := pal.Gray[0], pal.Gray[1], pal.Gray[2], pal.Gray[3]

	boardW := L.inner + 2*miniP
	// Полоса M.2 — между верхней зоной и столбиком видеокарт: свой разрыв
	// с каждой из соседних зон.
	gapTop, gapBot := L.gaps()
	yM2 := float64(miniP+L.topH) + gapTop
	yB := yM2 + L.m2H + gapBot

	// Плата: фон прозрачный, рамка тусклая. Ряд SATA — за рамкой, холст
	// шире платы, поэтому рамка платы не на всю ширину холста.
	cv.frame(0, 0, float64(boardW), float64(L.H), quiet)

	// Крепёжные отверстия — тем же тусклым, что рамка платы: они часть
	// платы, а не деталь.
	for _, h := range miniHoles(c, L) {
		cv.ring(h.x, h.y, miniHR, quiet)
	}

	// Зоны (сокеты, полоса M.2, столбик видеокарт) рамок не имеют
	// (решение автора 2026-12-10): детали подписаны, зоны видны по ним.

	// Сокёты и планки: сетка как в макете, все планки — вертикальные
	// штрихи справа от сокета.
	order := miniFillOrder(c.Slots) // сначала нечётные гнёзда, потом чётные
	sticks := max(0, min(c.Sticks, len(order)))

	sock := func(x, sy float64, on bool) {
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
		for s := 0; s < c.Slots; s++ {
			xx := bx + float64(s)*miniPITCH
			if set[s] {
				cv.fill(xx, vy, miniBW, miniROW, lit)
			} else {
				cv.frame(xx, vy, miniBW, miniROW, quiet)
			}
		}
	}

	for i := 0; i < miniNodes(c, L); i++ {
		x, y, sy, _, _ := miniNodeAt(c, L, i)
		on := c.Sockets == 1 || i < c.Sockets
		sock(x, sy, on)
		bank(x+miniS+miniSG, y, on)
	}

	// Столбик видеокарт: у левого края, под верхней зоной. Силуэт — из
	// SVG автора (power-tiers.svg): длина и детали по классу, кронштейн
	// — у всех.
	yy := yB
	for _, g := range c.GPUs {
		s := gpuGeomOf(g)
		cv.frame(miniP, yy, s.len, s.h, bright)
		cv.fill(miniP-miniBR, yy-1, miniBR, s.h+2, bright) // кронштейн
		if g == gpuSmall {
			// Язычок разъёма под пластиной.
			cv.frame(miniP+s.plugX, yy+s.h, s.plugW, s.plugH, bright)
		} else {
			// Ступенька кожуха и база рёбер; рёбра — от ступеньки до базы.
			cv.fill(miniP+2, yy+s.stepL, s.stepX-2, 1, detail)
			cv.fill(miniP+s.stepX, yy+s.stepL, 1, s.stepR-s.stepL+1, detail)
			cv.fill(miniP+s.stepX, yy+s.stepR, s.len-s.stepX-2, 1, detail)
			cv.fill(miniP+2, yy+s.base, s.len-4, 1, detail)
			for fx := miniP + s.finX; fx < miniP+s.len-4; fx += s.finStep {
				fy := s.stepL
				if fx >= miniP+s.stepX {
					fy = s.stepR
				}
				cv.vline(fx, yy+fy, yy+s.base, detail)
			}
		}
		yy += gpuCell(g) + miniGG
	}

	// Полоса M.2: nvme бок о бок, у левого края, между верхней зоной и
	// столбиком видеокарт.
	x := float64(miniP)
	for _, kind := range c.Drives {
		if kind != "nvme" {
			continue
		}
		w, h := driveSize(kind)
		if h <= 0 {
			continue // неизвестный тип — пропускаем
		}
		cv.frame(x, yM2, w, h, bright)
		cv.fill(x, yM2+h*.2, max(2, w*.05), h*.6, detail)
		for q := 0; q < 3; q++ {
			cv.fill(x+w*(.22+float64(q)*.24), yM2+h*.25, w*.16, h*.5, detail)
		}
		x += w + miniDG
	}

	// Столбик SATA и прочих: у правого края платы, слегка залезая на
	// плату (OV); один под другим, сверху — на линии столбика видеокарт.
	if L.sataW > 0 {
		sataX := float64(boardW - miniOV)
		yy := yB
		for _, kind := range c.Drives {
			w, h := driveSize(kind)
			if kind == "nvme" || h <= 0 {
				continue
			}
			x := sataX // левый край у всех: ssd вровень с hdd
			cv.frame(x, yy, w, h, bright)
			ch, cy := 0.0, 0.0
			if kind == "ssd" {
				ch = max(2, h*.45)
				cy = yy + (h-ch)/2
			} else {
				ch = miniK * 7.5
				cy = yy + h - ch - miniK*4.5
			}
			cv.fill(x+miniK*12, cy, miniK*31.5, ch, detail)
			cv.fill(x+miniK*49.5, cy, miniK*18.75, ch, detail)
			yy += h + miniDG
		}
	}
	return img
}

// miniPNG — миниатюра ровно под область заполнителей p: холст
// p.cols*cw × p.rows*ch пикселей, плата в масштабе s сдвинута вправо на
// левое поле подписей и вниз на строки подписей над ней (p.ox, p.oy),
// остальное прозрачно, поверх — линии
// подписей. kitty тянет картинку на всю область заполнителей, поэтому при
// точном размере масштаб 1:1 — пиксель в пиксель, без растяжения.
func miniPNG(c MiniConfig, pal theme.Palette, p miniPlaced, cw, ch int, s float64) []byte {
	canvas := image.NewRGBA(image.Rect(0, 0, p.cols*cw, p.rows*ch))
	board := miniImage(c, pal, s)
	draw.Draw(canvas, board.Bounds().Add(image.Pt(p.ox, p.oy)), board, image.Point{}, draw.Over)
	for _, l := range p.labels {
		for i := 1; i < len(l.line); i++ {
			a, b := l.line[i-1], l.line[i]
			miniLine(canvas, a.X, a.Y, b.X, b.Y, pal.Gray[1])
		}
	}
	var out bytes.Buffer
	png.Encode(&out, canvas)
	return out.Bytes()
}

// driveSize — размеры накопителя в пикселях (строки 132–134 макета, ×K);
// ssd и hdd на 50% больше макета — решение автора 2026-12-10.
func driveSize(kind string) (w, h float64) {
	switch kind {
	case "nvme":
		return 80 * miniK, 22 * miniK
	case "ssd":
		return 105 * miniK, 10.5 * miniK
	case "hdd":
		return 153 * miniK, 39 * miniK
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
// Масштаб s умножает все координаты: вся картинка сжимается под окно
// (s=1 — натуральная величина), линии остаются 1px.
type miniCanvas struct {
	img *image.RGBA
	s   float64
}

func round(f float64) int { return int(math.Round(f)) }

// px — координата в пикселях холста: натуральная величина на масштаб.
func (cv miniCanvas) px(x float64) int { return round(x * cv.s) }

// fill — fr: залитый прямоугольник, не меньше 1×1 пикселя.
func (cv miniCanvas) fill(x, y, w, h float64, col color.Color) {
	x0, y0 := cv.px(x), cv.px(y)
	x1, y1 := cv.px(x+w), cv.px(y+h)
	for py := y0; py < max(y1, y0+1); py++ {
		for px := x0; px < max(x1, x0+1); px++ {
			cv.img.Set(px, py, col)
		}
	}
}

// frame — рамка 1px (sr со штрихом): край прямоугольника. Тонкий
// прямоугольник всё равно получает рамку: при малом масштабе он может
// стать уже пикселя.
func (cv miniCanvas) frame(x, y, w, h float64, col color.Color) {
	x0, y0 := cv.px(x), cv.px(y)
	x1, y1 := max(cv.px(x+w), x0+1), max(cv.px(y+h), y0+1)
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
// по часовой стрелке от левого верхнего угла, фаза непрерывна; штрих
// считается в пикселях холста, поэтому при любом масштабе одинаков.
func (cv miniCanvas) dashed(x, y, w, h float64, col color.Color) {
	x0, y0 := cv.px(x), cv.px(y)
	x1, y1 := cv.px(x+w), cv.px(y+h)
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

// ring — кольцо 1px с центром (x, y) и радиусом r; при малом масштабе —
// точка.
func (cv miniCanvas) ring(x, y, r float64, col color.Color) {
	cx, cy, R := x*cv.s, y*cv.s, r*cv.s
	if R < 1 {
		cv.img.Set(round(cx), round(cy), col)
		return
	}
	for py := int(math.Floor(cy - R - 1)); py <= int(math.Ceil(cy+R+1)); py++ {
		for px := int(math.Floor(cx - R - 1)); px <= int(math.Ceil(cx+R+1)); px++ {
			d := math.Hypot(float64(px)+.5-cx, float64(py)+.5-cy)
			if math.Abs(d-R) < .5 {
				cv.img.Set(px, py, col)
			}
		}
	}
}

// vline — vl: вертикальная линия, колонка x, строки y1..y2-1.
func (cv miniCanvas) vline(x float64, y1, y2 float64, col color.Color) {
	x0 := cv.px(x)
	a, b := cv.px(y1), cv.px(y2)
	for py := a; py < b; py++ {
		cv.img.Set(x0, py, col)
	}
}
