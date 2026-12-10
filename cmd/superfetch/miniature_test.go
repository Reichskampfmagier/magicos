package main

import (
	"bytes"
	"image/color"
	"image/png"
	"reflect"
	"testing"

	"magicos/internal/theme"
)

// gpuSizes — n карт среднего класса: геометрия столбика зависит от
// класса (gpuCell), хелпер фиксирует средний.
func gpuSizes(n int) []gpuSize {
	out := make([]gpuSize, n)
	for i := range out {
		out[i] = gpuMedium
	}
	return out
}

// TestGpuSizeOf — класс по дефолтному потреблению: ≥200 W — большая,
// 100–199 — средняя, <100 — маленькая; ровные 200 и 100 — верхний класс;
// нет данных — средняя.
func TestGpuSizeOf(t *testing.T) {
	for _, tc := range []struct {
		watts float64
		ok    bool
		want  gpuSize
	}{
		{0, false, gpuMedium},
		{50, true, gpuSmall},
		{99.9, true, gpuSmall},
		{100, true, gpuMedium},
		{199.9, true, gpuMedium},
		{200, true, gpuBig},
		{450, true, gpuBig},
	} {
		if got := gpuSizeOf(tc.watts, tc.ok); got != tc.want {
			t.Errorf("gpuSizeOf(%v, %v) = %d, нужно %d", tc.watts, tc.ok, got, tc.want)
		}
	}
}

// TestMiniGPUClasses — силуэты из SVG автора (power-tiers.svg): большая
// 522×117 со ступенькой, рёбрами и базой; средняя 344×88 то же;
// маленькая — пластина 344×13 с язычком снизу. Столбик: yB=89, ячейки
// 30+6, 23+6, 12.
func TestMiniGPUClasses(t *testing.T) {
	pal := theme.New(true).Palette
	img, err := png.Decode(bytes.NewReader(drawMiniature(MiniConfig{
		Sockets: 1, Slots: 4, Sticks: 2,
		GPUs: []gpuSize{gpuBig, gpuMedium, gpuSmall},
	}, pal)))
	if err != nil {
		t.Fatalf("PNG не читается: %v", err)
	}
	detail, bright := rgba(pal.Gray[1]), rgba(pal.Gray[3])
	clear := color.RGBA{}
	at := func(x, y int) color.RGBA { return rgba(img.At(x, y)) }

	for _, tc := range []struct {
		x, y int
		want color.RGBA
	}{
		// Большая (89..119): рёбра от ступеньки до базы; ступенька
		// и база — detail.
		{14, 100, detail}, {30, 96, detail}, {60, 113, detail},
		// Средняя (125..147): рёбра слева; справа до правой ступеньки
		// пусто, под ней — ступенька.
		{14, 136, detail}, {80, 132, clear}, {80, 135, detail},
		// Маленькая (пластина 154..156, язычок 157..165): рамки
		// bright, внутри пусто.
		{60, 154, bright}, {40, 157, bright}, {40, 161, clear},
	} {
		if got := at(tc.x, tc.y); got != tc.want {
			t.Errorf("пиксель (%d,%d) = %v, надо %v", tc.x, tc.y, got, tc.want)
		}
	}
}

// TestMiniatureSize — размеры холста: ширина платы задаётся верхней зоной,
// столбиком видеокарт, полосой M.2 или квадратом по высоте (1:1, когда
// содержимого мало); ряд SATA за платой расширяет холст; высота — верхняя
// зона, полоса M.2 и низ (HMIN или столбик видеокарт).
func TestMiniatureSize(t *testing.T) {
	pal := theme.New(true).Palette
	for _, tc := range []struct {
		name         string
		c            MiniConfig
		wantW, wantH int
	}{
		{"1-4-2", MiniConfig{Sockets: 1, Slots: 4, Sticks: 2}, 171, 171},
		{"1-2-0", MiniConfig{Sockets: 1, Slots: 2, Sticks: 0}, 171, 171},
		{"2-8-4", MiniConfig{Sockets: 2, Slots: 8, Sticks: 4}, 232, 171},
		{"3-8-4", MiniConfig{Sockets: 3, Slots: 8, Sticks: 4}, 262, 262},
		{"4-12-8", MiniConfig{Sockets: 4, Slots: 12, Sticks: 8}, 272, 262},
		{"4 видеокарты", MiniConfig{Sockets: 1, Slots: 4, Sticks: 2, GPUs: gpuSizes(4)}, 207, 207},
		{"6 HDD", MiniConfig{Sockets: 1, Slots: 4, Sticks: 2, Drives: []string{"hdd", "hdd", "hdd", "hdd", "hdd", "hdd"}}, 310, 237},
		{"видеокарта + M.2 + HDD", MiniConfig{Sockets: 1, Slots: 4, Sticks: 2, GPUs: gpuSizes(1), Drives: []string{"nvme", "hdd"}}, 255, 182},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img, err := png.Decode(bytes.NewReader(drawMiniature(tc.c, pal)))
			if err != nil {
				t.Fatalf("PNG не читается: %v", err)
			}
			b := img.Bounds()
			if b.Dx() != tc.wantW || b.Dy() != tc.wantH {
				t.Errorf("размер %dx%d, надо %dx%d", b.Dx(), b.Dy(), tc.wantW, tc.wantH)
			}
		})
	}
}

// TestMiniPNGSize — миниатюра под область заполнителя: PNG ровно
// cols*cw × rows*ch пикселей (kitty тянет картинку на всю область, точный
// размер — масштаб 1:1).
func TestMiniPNGSize(t *testing.T) {
	pal := theme.New(true).Palette
	cw, ch := theme.CellSize()
	if cw <= 0 || ch <= 0 {
		cw, ch = 1, 2 // клетка примерно вдвое выше ширины, как в модели
	}
	for _, c := range []MiniConfig{
		{Sockets: 1, Slots: 4, Sticks: 2},
		{Sockets: 4, Slots: 12, Sticks: 8},
		{Sockets: 2, Slots: 8, Sticks: 4, GPUs: gpuSizes(2), Drives: []string{"nvme", "hdd"}},
	} {
		p := miniPlace(c, miniLabels(c), 1, cw, ch)
		cols, rows := p.cols, p.rows
		img, err := png.Decode(bytes.NewReader(miniPNG(c, pal, p, cw, ch, 1)))
		if err != nil {
			t.Fatalf("%+v: PNG не читается: %v", c, err)
		}
		b := img.Bounds()
		if b.Dx() != cols*cw || b.Dy() != rows*ch {
			t.Errorf("%+v: PNG %dx%d, надо %dx%d", c, b.Dx(), b.Dy(), cols*cw, rows*ch)
		}
	}
}

// TestMiniScale — масштаб миниатюры под окно: помещается — 1 (не
// увеличиваем), не помещается — отношение, сжимающее под сторону; нулевая
// сторона ограничением не считается (окно ещё не сообщило размер).
func TestMiniScale(t *testing.T) {
	for _, tc := range []struct {
		W, H, maxW, maxH int
		want             float64
	}{
		{300, 200, 600, 400, 1},   // помещается — не увеличиваем
		{300, 200, 150, 400, 0.5}, // ширину сжимает
		{300, 200, 600, 100, 0.5}, // высоту сжимает
		{300, 200, 0, 0, 1},       // размер окна неизвестен
		{300, 200, 0, 50, 0.25},   // известна только высота
	} {
		if got := miniScale(tc.W, tc.H, tc.maxW, tc.maxH); got != tc.want {
			t.Errorf("miniScale(%d,%d,%d,%d) = %v, надо %v", tc.W, tc.H, tc.maxW, tc.maxH, got, tc.want)
		}
	}
	if w, h := miniFit(0.5, 300, 200); w != 150 || h != 100 {
		t.Errorf("miniFit(0.5, 300, 200) = %d×%d, надо 150×100", w, h)
	}
	if w, h := miniFit(0, 300, 200); w != 1 || h != 1 {
		t.Errorf("miniFit(0, 300, 200) = %d×%d, надо 1×1", w, h)
	}
}

// TestMiniScaledDraw — миниатюра в масштабе s: холст — натуральный размер
// на s, картинка рисуется (PNG читается), при s=1 совпадает с натуральной.
func TestMiniScaledDraw(t *testing.T) {
	pal := theme.New(true).Palette
	c := MiniConfig{Sockets: 4, Slots: 12, Sticks: 8}
	W, H := miniSize(c)
	nat, err := png.Decode(bytes.NewReader(drawMiniature(c, pal)))
	if err != nil {
		t.Fatalf("PNG не читается: %v", err)
	}
	if b := nat.Bounds(); b.Dx() != W || b.Dy() != H {
		t.Fatalf("натуральный размер %dx%d, надо %dx%d", b.Dx(), b.Dy(), W, H)
	}
	for _, s := range []float64{0.25, 0.5, 1} {
		sw, sh := miniFit(s, W, H)
		img, err := png.Decode(bytes.NewReader(drawMiniatureScaled(c, pal, s)))
		if err != nil {
			t.Fatalf("масштаб %v: PNG не читается: %v", s, err)
		}
		if b := img.Bounds(); b.Dx() != sw || b.Dy() != sh {
			t.Errorf("масштаб %v: размер %dx%d, надо %dx%d", s, b.Dx(), b.Dy(), sw, sh)
		}
	}
}

func TestMiniFillOrder(t *testing.T) {
	for _, tc := range []struct {
		n    int
		want []int
	}{
		{0, []int{}},
		{2, []int{1, 0}},
		{4, []int{1, 3, 0, 2}},
		{8, []int{1, 3, 5, 7, 0, 2, 4, 6}},
		{12, []int{1, 3, 5, 7, 9, 11, 0, 2, 4, 6, 8, 10}},
		{5, []int{1, 3, 5, 0, 2, 4}}, // нечётных на один больше — как в макете
	} {
		got := miniFillOrder(tc.n)
		if len(got) != len(tc.want) {
			t.Fatalf("fillOrder(%d) = %v, надо %v", tc.n, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("fillOrder(%d) = %v, надо %v", tc.n, got, tc.want)
			}
		}
	}
}

// TestMiniaturePixels — пиксели на месте: рамка платы, сокет с кристаллом,
// планки (пустые и занятые), зоны без рамок, прозрачный фон.
func TestMiniaturePixels(t *testing.T) {
	pal := theme.New(true).Palette
	img, err := png.Decode(bytes.NewReader(drawMiniature(MiniConfig{Sockets: 1, Slots: 4, Sticks: 2}, pal)))
	if err != nil {
		t.Fatalf("PNG не читается: %v", err)
	}
	quiet, lit, bright := rgba(pal.Gray[0]), rgba(pal.Gray[2]), rgba(pal.Gray[3])
	clear := color.RGBA{}

	at := func(x, y int) color.RGBA { return rgba(img.At(x, y)) }
	for _, tc := range []struct {
		x, y int
		want color.RGBA
	}{
		// Рамка платы: квадрат 1:1, 171×171.
		{0, 0, quiet}, {170, 0, quiet}, {0, 170, quiet}, {170, 170, quiet},
		// Сокет: рамка яркая, кристалл залит, внутри рамки — пусто.
		// Одиночный сокет опущен на miniSOFF ниже центра планок.
		{10, 40, bright}, {45, 40, bright}, {20, 31, bright},
		{20, 45, lit}, {18, 40, lit}, {35, 55, lit},
		{12, 40, clear},
		// Планки: все вертикальные. s=0 пустая (рамка), s=1 занята
		// (заливка), s=2 пустая, s=3 занята; между ними — пусто.
		{60, 40, quiet}, {62, 40, quiet}, {61, 40, clear},
		{65, 40, lit}, {63, 40, clear},
		{70, 40, quiet}, {75, 40, lit}, {73, 40, clear},
		// Зона сокетов без рамки: на её углу и краю пусто.
		{10, 10, clear}, {16, 10, clear}, {100, 77, clear},
		// Низ платы пуст: видеокарт и накопителей нет.
		{50, 120, clear}, {100, 168, clear},
	} {
		if got := at(tc.x, tc.y); got != tc.want {
			t.Errorf("пиксель (%d,%d) = %v, надо %v", tc.x, tc.y, got, tc.want)
		}
	}
}

// TestMiniatureEmptySocket — при трёх сокетах на двух колонках четвёртый
// (i=3) пустой: пунктирная рамка вместо рамки сокета.
func TestMiniatureEmptySocket(t *testing.T) {
	pal := theme.New(true).Palette
	img, err := png.Decode(bytes.NewReader(drawMiniature(MiniConfig{Sockets: 3, Slots: 8, Sticks: 4}, pal)))
	if err != nil {
		t.Fatalf("PNG не читается: %v", err)
	}
	quiet, lit, bright := rgba(pal.Gray[0]), rgba(pal.Gray[2]), rgba(pal.Gray[3])
	clear := color.RGBA{}
	at := func(x, y int) color.RGBA { return rgba(img.At(x, y)) }

	// Пустой сокет i=3 — правая колонка, нижний ряд (x=164, строки 117..152).
	if got := at(164, 117); got != quiet {
		t.Errorf("угол пустого сокета = %v, надо %v", got, quiet)
	}
	if got := at(167, 117); got != clear {
		t.Errorf("пропуск пунктира пустого сокета = %v, надо %v", got, clear)
	}
	// Занятый сокет i=0 — слева вверху: рамка яркая.
	if got := at(10, 26); got != bright {
		t.Errorf("угол занятого сокета = %v, надо %v", got, bright)
	}
	// Гнёзда планок пустого сокета (i=3) справа внизу: все рамки тусклые.
	if got := at(214, 130); got != quiet {
		t.Errorf("пустое гнездо планок = %v, надо %v", got, quiet)
	}
	if got := at(249, 130); got != quiet {
		t.Errorf("пустое гнездо планок = %v, надо %v", got, quiet)
	}
	// Гнёзда занятого сокета (i=0) слева вверху: s=1 занята (заливка).
	if got := at(65, 26); got != lit {
		t.Errorf("занятая планка = %v, надо %v", got, lit)
	}
}

// TestMiniatureOddConfigs — странные конфигурации не роняют рисование.
func TestMiniatureOddConfigs(t *testing.T) {
	pal := theme.New(true).Palette
	for _, c := range []MiniConfig{
		{},
		{Sockets: 1},
		{Sockets: 2, Sticks: -1},
		{Sockets: 4, Slots: 20, Sticks: 30},
		{Sockets: 2, Slots: 2, Sticks: 5, GPUs: gpuSizes(3), Drives: []string{"nvme", "ssd", "hdd", "unknown"}},
	} {
		if _, err := png.Decode(bytes.NewReader(drawMiniature(c, pal))); err != nil {
			t.Errorf("%+v: %v", c, err)
		}
	}
}

func rgba(c color.Color) color.RGBA {
	r, g, b, a := c.RGBA()
	return color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: uint8(a >> 8)}
}

// TestParseMD — флаг -md: цифр ровно столько, сколько параметров, каждая —
// одна. Неправильное значение — ошибка со строкой использования.
func TestParseMD(t *testing.T) {
	for _, tc := range []struct {
		name    string
		s       string
		want    [3]int // сокёты, слоты, планки
		wantErr bool
	}{
		{"флага нет", "", [3]int{}, false},
		{"1-4-2", "1-4-2", [3]int{1, 4, 2}, false},
		{"0-0-0", "0-0-0", [3]int{}, false},
		{"9-9-9", "9-9-9", [3]int{9, 9, 9}, false},
		{"цифр мало", "1-4", [3]int{}, true},
		{"цифр много", "1-4-2-3", [3]int{}, true},
		{"не цифра", "1-4-x", [3]int{}, true},
		{"две цифры в месте одной", "1-4-12", [3]int{}, true},
		{"пустая часть", "1--2", [3]int{}, true},
		{"пробел", "1- 4-2", [3]int{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got MiniConfig
			err := parseMD(tc.s, &got)
			if (err != nil) != tc.wantErr {
				t.Fatalf("parseMD(%q): err = %v, wantErr = %v", tc.s, err, tc.wantErr)
			}
			if !tc.wantErr {
				if vals := [3]int{got.Sockets, got.Slots, got.Sticks}; vals != tc.want {
					t.Errorf("parseMD(%q) = %v, надо %v", tc.s, vals, tc.want)
				}
			}
		})
	}
}

// TestStripBareMD — одиночный -md среди аргументов — случайный режим:
// токен вырезается, остальные аргументы остаются как есть.
func TestStripBareMD(t *testing.T) {
	for _, tc := range []struct {
		args   []string
		want   []string
		random bool
	}{
		{nil, []string{}, false},
		{[]string{"-md"}, []string{}, true},
		{[]string{"--md"}, []string{}, true},
		{[]string{"-md="}, []string{}, true},
		{[]string{"-md=2-8-4"}, []string{"-md=2-8-4"}, false},
		{[]string{"-tab", "-md", "x"}, []string{"-tab", "x"}, true},
	} {
		got, random := stripBareMD(tc.args)
		if random != tc.random || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("stripBareMD(%v) = %v, %v; надо %v, %v", tc.args, got, random, tc.want, tc.random)
		}
	}
}

// TestRandomMini — случайная сборка в правдоподобных границах и рисуется.
func TestRandomMini(t *testing.T) {
	pal := theme.New(true).Palette
	for i := 0; i < 200; i++ {
		c := randomMini()
		if c.Sockets < 1 || c.Sockets > 4 {
			t.Fatalf("сокетов %d вне 1..4", c.Sockets)
		}
		switch c.Slots {
		case 2, 4, 6, 8, 12:
		default:
			t.Fatalf("слоты %d не из набора", c.Slots)
		}
		if c.Sticks < 0 || c.Sticks > c.Slots {
			t.Fatalf("планок %d больше слотов %d", c.Sticks, c.Slots)
		}
		if len(c.GPUs) > 3 {
			t.Fatalf("карт %d больше 3", len(c.GPUs))
		}
		for _, g := range c.GPUs {
			if g < gpuSmall || g > gpuBig {
				t.Fatalf("класс %d вне маленькая..большая", g)
			}
		}
		if len(c.Drives) > 4 {
			t.Fatalf("накопителей %d больше 4", len(c.Drives))
		}
		for _, k := range c.Drives {
			switch k {
			case "nvme", "ssd", "hdd":
			default:
				t.Fatalf("неизвестный накопитель %q", k)
			}
		}
		if _, err := png.Decode(bytes.NewReader(drawMiniature(c, pal))); err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
	}
}

// TestMiniHoles — крепёжные отверстия по форм-фактору: ATX на один сокет
// — 3×3, E-ATX на два — 4×3, MEB на три-четыре — 4×4; все внутри платы,
// не задевая её рамку.
func TestMiniHoles(t *testing.T) {
	for sockets, want := range map[int]int{1: 9, 2: 12, 3: 16, 4: 16} {
		c := MiniConfig{Sockets: sockets, Slots: 8, Sticks: 4, GPUs: gpuSizes(1), Drives: []string{"nvme", "hdd"}}
		L := miniLayoutOf(c)
		holes := miniHoles(c, L)
		if len(holes) != want {
			t.Errorf("%d сокет(а): %d отверстий, надо %d", sockets, len(holes), want)
		}
		boardW := float64(L.inner + 2*miniP)
		for _, h := range holes {
			if h.x-miniHR <= 1 || h.x+miniHR >= boardW-1 || h.y-miniHR <= 1 || h.y+miniHR >= float64(L.H)-1 {
				t.Errorf("%d сокет(а): отверстие (%.1f, %.1f) задевает край платы", sockets, h.x, h.y)
			}
		}
	}
}
