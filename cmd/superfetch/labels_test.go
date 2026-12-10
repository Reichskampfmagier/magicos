package main

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// TestMiniLabelNames — подписи деталей: процессоры только у стоящих
// сокетов, видеокарты по порядку, накопители с номером внутри типа;
// сторона — ближний край.
func TestMiniLabelNames(t *testing.T) {
	c := MiniConfig{Sockets: 3, Slots: 4, Sticks: 2,
		GPUs:   []gpuSize{gpuBig, gpuSmall},
		Drives: []string{"nvme", "hdd", "nvme", "ssd", "hdd"}}
	side := map[string]bool{}
	for _, l := range miniLabels(c) {
		if _, dup := side[l.text]; dup {
			t.Errorf("подпись %q дважды", l.text)
		}
		side[l.text] = l.right
	}
	want := map[string]bool{
		"cpu1": false, "cpu2": true, "cpu3": false, // четвёртый сокет пуст — без подписи
		"gpu1": false, "gpu2": false,
		"nvme1": false, "nvme2": false, // полоса M.2 у левого края, обе в левой половине
		"hdd1": true, "ssd1": true, "hdd2": true,
		"ram1": false, "ram2": true, "ram3": false, // банк — к ближнему краю
	}
	if !reflect.DeepEqual(side, want) {
		t.Errorf("подписи и стороны:\n got %v\nwant %v", side, want)
	}
}

// TestMiniPlace — подписи на местах: сбоку — не ближе двух строк на
// стороне (строка под подписью — её полка), текст в своём поле; над и под
// платой — в одной строке без наложений, под платой — в пределах платы;
// всё в пределах области, линии — внутри холста.
func TestMiniPlace(t *testing.T) {
	c := MiniConfig{Sockets: 4, Slots: 8, Sticks: 6, IGPUs: []int{1},
		GPUs:   []gpuSize{gpuBig, gpuMedium, gpuSmall},
		Drives: []string{"nvme", "nvme", "nvme", "nvme", "hdd", "ssd"}}
	labels := miniLabels(c)
	for _, s := range []float64{1, 0.5, 0.2} {
		cw, ch := 9, 18
		p := miniPlace(c, labels, s, cw, ch)
		if len(p.labels) != len(labels) {
			t.Fatalf("масштаб %v: %d подписей из %d", s, len(p.labels), len(labels))
		}
		lc := p.ox / cw
		rows := map[bool][]int{}
		bandCols := map[int][][2]int{}
		for _, l := range p.labels {
			if l.col < 0 || l.col+len(l.text) > p.cols || l.row < 0 || l.row+1 >= p.rows {
				t.Errorf("масштаб %v: %q (строка %d, колонка %d) за областью %dx%d", s, l.text, l.row, l.col, p.cols, p.rows)
			}
			for _, pt := range l.line {
				if pt.X < 0 || pt.Y < 0 || pt.X >= p.cols*cw || pt.Y >= p.rows*ch {
					t.Errorf("масштаб %v: линия %q выходит за холст: %v", s, l.text, pt)
				}
			}
			if l.band != bandSide {
				if l.band == bandBottom && (l.col <= lc || l.col+len(l.text) >= lc+p.boardCols) {
					t.Errorf("масштаб %v: %q под платой не в её пределах (колонка %d)", s, l.text, l.col)
				}
				for _, o := range bandCols[l.band] {
					if l.col < o[1]+1 && o[0] < l.col+len(l.text)+1 {
						t.Errorf("масштаб %v: %q налезает на соседа в ряду", s, l.text)
					}
				}
				bandCols[l.band] = append(bandCols[l.band], [2]int{l.col, l.col + len(l.text)})
				continue
			}
			if l.right && l.col < lc+p.boardCols+miniGUT || !l.right && l.col+len(l.text) > lc-miniGUT {
				t.Errorf("масштаб %v: %q в зазоре у платы (колонка %d)", s, l.text, l.col)
			}
			for _, r := range rows[l.right] {
				if d := l.row - r; d < 2 && d > -2 {
					t.Errorf("масштаб %v: %q в строке %d — вплотную к строке %d", s, l.text, l.row, r)
				}
			}
			rows[l.right] = append(rows[l.right], l.row)
		}
	}
}

// TestMiniBands — над и под платой подписи встают, только когда сбоку
// тесно: маленькая сборка в натуральную величину — всё сбоку; большая, сжатая как на снимке
// автора, — верхний ряд сокетов над платой, нижние видеокарта и диск
// SATA — под ней.
func TestMiniBands(t *testing.T) {
	bands := func(c MiniConfig, s float64) map[string]int {
		out := map[string]int{}
		for _, l := range miniPlace(c, miniLabels(c), s, 9, 18).labels {
			out[l.text] = l.band
		}
		return out
	}
	small := bands(MiniConfig{Sockets: 1, Slots: 4, Sticks: 2, IGPUs: []int{0}, GPUs: []gpuSize{gpuBig}, Drives: []string{"nvme"}}, 1)
	for text, b := range small {
		if b != bandSide {
			t.Errorf("маленькая сборка: %q не сбоку", text)
		}
	}
	big := bands(MiniConfig{Sockets: 4, Slots: 8, Sticks: 4, IGPUs: []int{1},
		RAM:    []int{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 0, 0, 0, 0},
		GPUs:   []gpuSize{gpuBig, gpuMedium, gpuMedium},
		Drives: []string{"hdd", "ssd", "hdd", "ssd"}}, 0.6)
	for text, want := range map[string]int{
		"cpu1": bandTop, "ram1": bandTop, "cpu2 & igpu1": bandTop, "ram2": bandTop,
		"cpu3": bandSide, "cpu4": bandSide, "gpu1": bandSide,
		"gpu3": bandBottom, "ssd2": bandBottom, "hdd1": bandSide,
	} {
		if got, ok := big[text]; !ok || got != want {
			t.Errorf("большая сборка: %q — место %d (есть=%v), надо %d", text, got, ok, want)
		}
	}
}

// TestMiniBandsBothSides — тесно только слева, но раз ряд над платой
// появился, процессор и память правой колонки верхнего ряда тоже в нём
// (снимок автора: 4 сокета, одна видеокарта, nvme и ssd).
func TestMiniBandsBothSides(t *testing.T) {
	c := MiniConfig{Sockets: 4, Slots: 8, Sticks: 4, GPUs: []gpuSize{gpuMedium}, Drives: []string{"nvme", "ssd"}}
	got := map[string]int{}
	for _, l := range miniPlace(c, miniLabels(c), 0.6, 9, 18).labels {
		got[l.text] = l.band
	}
	for text, want := range map[string]int{
		"cpu1": bandTop, "ram1": bandTop, "cpu2": bandTop, "ram2": bandTop,
		"cpu3": bandSide, "cpu4": bandSide, "ram4": bandSide,
	} {
		if got[text] != want {
			t.Errorf("%q — место %d, надо %d", text, got[text], want)
		}
	}
}

// TestMiniSpreadW — ряд подписей: без тесноты — на желаемых местах,
// тесные — раздвинуты с промежутком, лишнее справа — сдвинуто влево.
func TestMiniSpreadW(t *testing.T) {
	for _, tc := range []struct {
		want, lens  []int
		gap, lo, hi int
		got         []int
	}{
		{[]int{0, 10}, []int{4, 4}, 1, 0, 30, []int{0, 10}},
		{[]int{5, 5}, []int{4, 4}, 1, 0, 30, []int{3, 8}},
		{[]int{25, 26}, []int{4, 4}, 1, 0, 30, []int{21, 26}},
		{[]int{0, 0}, []int{4, 4}, 2, 3, 30, []int{3, 9}},
	} {
		if got := miniSpreadW(tc.want, tc.lens, tc.gap, tc.lo, tc.hi); !reflect.DeepEqual(got, tc.got) {
			t.Errorf("miniSpreadW(%v, %v, %d, %d, %d) = %v, надо %v", tc.want, tc.lens, tc.gap, tc.lo, tc.hi, got, tc.got)
		}
	}
}

// TestMiniSpread — строки подписей: свободные — на желаемых местах,
// тесная группа — по центру желаемых, не выше нулевой строки.
func TestMiniSpread(t *testing.T) {
	for _, tc := range []struct{ want, got []int }{
		{[]int{1, 10}, []int{1, 10}},
		{[]int{5, 5}, []int{4, 6}},
		{[]int{0, 0, 0}, []int{0, 2, 4}},
		{[]int{3, 4, 5, 20}, []int{2, 4, 6, 20}},
		{[]int{-3}, []int{0}},
	} {
		if got := miniSpread(tc.want, 2); !reflect.DeepEqual(got, tc.got) {
			t.Errorf("miniSpread(%v) = %v, надо %v", tc.want, got, tc.got)
		}
	}
}

// TestMiniRow — строка области: заполнители и текст подписей вместе
// ровно на ширину области, подпись — на своей колонке.
func TestMiniRow(t *testing.T) {
	c := MiniConfig{Sockets: 2, Slots: 4, Sticks: 2, GPUs: []gpuSize{gpuBig}, Drives: []string{"nvme", "hdd"}}
	p := miniPlace(c, miniLabels(c), 1, 9, 18)
	ph := string(rune('\U0010EEEE'))
	seen := 0
	for r := 0; r < p.rows; r++ {
		row := ansi.Strip(miniRow(1, r, p, lipgloss.NewStyle()))
		cells := strings.Count(row, ph)
		for _, l := range p.labels {
			if l.row != r {
				continue
			}
			seen++
			cells += len(l.text)
			// До подписи — ровно l.col клеток: заполнители и подписи левее.
			i := strings.Index(row, l.text)
			before := 0
			if i >= 0 {
				before = strings.Count(row[:i], ph)
				for _, o := range p.labels {
					if o.row == r && o.col < l.col {
						before += len(o.text)
					}
				}
			}
			if i < 0 || before != l.col {
				t.Errorf("строка %d: %q не на колонке %d: %q", r, l.text, l.col, row)
			}
		}
		if cells != p.cols {
			t.Errorf("строка %d: %d клеток, ждали %d", r, cells, p.cols)
		}
	}
	if seen != len(p.labels) {
		t.Errorf("в строках %d подписей из %d", seen, len(p.labels))
	}
}

// labelSides — подписи конфигурации: текст → сторона (true — справа).
func labelSides(c MiniConfig) map[string]bool {
	out := map[string]bool{}
	for _, l := range miniLabels(c) {
		out[l.text] = l.right
	}
	return out
}

// TestMiniRAMLabels — подписи памяти: одинаковые планки банка — одна
// подпись, разных типов — по подписи на тип; банк — своя подпись;
// типы не сходятся с числом планок — все одинаковые.
func TestMiniRAMLabels(t *testing.T) {
	ram := func(m map[string]bool) []string {
		var out []string
		for k := range m {
			if strings.HasPrefix(k, "ram") {
				out = append(out, k)
			}
		}
		slices.Sort(out)
		return out
	}
	for _, tc := range []struct {
		name string
		c    MiniConfig
		want []string
	}{
		{"одинаковые", MiniConfig{Sockets: 1, Slots: 4, Sticks: 4, RAM: []int{0, 0, 0, 0}}, []string{"ram1"}},
		{"два типа", MiniConfig{Sockets: 1, Slots: 4, Sticks: 4, RAM: []int{0, 1, 0, 1}}, []string{"ram1", "ram2"}},
		{"без типов", MiniConfig{Sockets: 1, Slots: 4, Sticks: 2}, []string{"ram1"}},
		{"два банка", MiniConfig{Sockets: 2, Slots: 4, Sticks: 2, RAM: []int{0, 0, 0, 0}}, []string{"ram1", "ram2"}},
		{"два банка, два типа в одном", MiniConfig{Sockets: 2, Slots: 4, Sticks: 2, RAM: []int{0, 1, 0, 0}}, []string{"ram1", "ram2", "ram3"}},
		{"типы не сходятся", MiniConfig{Sockets: 2, Slots: 4, Sticks: 2, RAM: []int{0, 1, 2}}, []string{"ram1", "ram2"}},
		{"без планок", MiniConfig{Sockets: 2, Slots: 4, Sticks: 0}, nil},
	} {
		if got := ram(labelSides(tc.c)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %v, надо %v", tc.name, got, tc.want)
		}
	}
}

// TestMiniIGPULabels — встроенная видеокарта: в подписи своего
// процессора (сторона — его колонка); сокет не узнан или за сеткой —
// первый; процессоров нет — подписи нет.
func TestMiniIGPULabels(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		c          MiniConfig
		has        bool
		wantRight  bool
	}{
		{"один сокет", "cpu1 & igpu1", MiniConfig{Sockets: 1, Slots: 4, IGPUs: []int{0}}, true, false},
		{"второй сокет", "cpu2 & igpu1", MiniConfig{Sockets: 2, Slots: 4, IGPUs: []int{1}}, true, true},
		{"сокет за сеткой", "cpu1 & igpu1", MiniConfig{Sockets: 1, Slots: 4, IGPUs: []int{5}}, true, false},
		{"две в одном", "cpu1 & igpu1 & igpu2", MiniConfig{Sockets: 1, Slots: 4, IGPUs: []int{0, 0}}, true, false},
		{"нет процессоров", "cpu1 & igpu1", MiniConfig{Sockets: 0, Slots: 4, IGPUs: []int{0}}, false, false},
	} {
		sides := labelSides(tc.c)
		right, ok := sides[tc.text]
		if ok != tc.has || ok && right != tc.wantRight {
			t.Errorf("%s: %q есть=%v справа=%v, надо есть=%v справа=%v (подписи %v)", tc.name, tc.text, ok, right, tc.has, tc.wantRight, sides)
		}
	}
}

// TestMiniLanes — подъёмы в зазоры над рядами: у каждого своя дорожка,
// горизонтальные куски одной стороны не лежат на одной высоте.
func TestMiniLanes(t *testing.T) {
	c := MiniConfig{Sockets: 4, Slots: 8, Sticks: 4, IGPUs: []int{1, 3},
		RAM: []int{0, 1, 0, 1, 0, 0, 0, 0, 1, 1, 0, 0, 0, 1, 1, 0}}
	lanes := map[[2]float64]string{}
	for _, l := range miniLabels(c) {
		if len(l.path) != 3 {
			continue // прямые линии — без дорожки
		}
		side := 0.0
		if l.right {
			side = 1
		}
		key := [2]float64{side, l.path[1][1]}
		if other, dup := lanes[key]; dup {
			t.Errorf("%s и %s — на одной дорожке (y=%v)", l.text, other, key[1])
		}
		lanes[key] = l.text
	}
}
