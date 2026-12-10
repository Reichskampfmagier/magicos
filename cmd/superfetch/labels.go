package main

// labels.go — подписи миниатюры: от каждой детали линия к ближнему
// боковому краю, за краем — полка, над полкой подпись («cpu1», «gpu1»,
// «nvme1»). Линии рисуются в картинке (miniPNG), подпись — текстом
// терминала в клетках над полкой: шрифт и серый темы, при сжатии
// миниатюры буквы не мельчают (решение автора 2026-12-10).
//
// По бокам платы — поля подписей: текст и зазор miniGUT между ним и
// платой. В зазоре линия наискосок спускается или поднимается от выхода с
// платы до своей полки: полка стоит на границе клеток, под строкой
// подписи (верхний пиксель следующей строки).
//
// Сбоку тесно — подписи стороны не помещаются в высоту платы, плата
// осталась бы наверху, а подписи уехали бы вниз (решение автора
// 2026-12-10): детали этой стороны, от которых есть свободный путь вверх
// или вниз, подписываются над платой или под ней. Вверх — верхний ряд
// сокетов (процессор и банки памяти), вниз — нижняя видеокарта столбика
// и нижний диск SATA.

import (
	"fmt"
	"image"
	"image/color"
	"slices"
	"sort"
)

const (
	miniGUT     = 2  // зазор между платой и подписью, в клетках: место для наклона линии
	miniMinCols = 10 // плате нужно хотя бы столько клеток, иначе подписи прячутся
)

// miniLabel — подпись детали в натуральных координатах платы: текст,
// сторона и ломаная от детали до края холста (последняя точка — на x=0
// слева или на x=W справа). alt — запасной путь прямо вверх (до y=0) или
// вниз (до y=H, altDown), если сбоку тесно; band — куда подпись встала:
// сбоку, над платой или под ней.
type miniLabel struct {
	text    string
	right   bool
	path    [][2]float64
	alt     [][2]float64
	altDown bool
	band    int
}

// Где подпись: сбоку (по right), над платой, под платой.
const (
	bandSide = iota
	bandTop
	bandBottom
)

// miniNodes — сколько узлов (сокет с банком) в сетке: одиночный сокет —
// один, иначе вся сетка cols×rows, пустые — пунктиром.
func miniNodes(c MiniConfig, L miniLayout) int {
	if c.Sockets == 1 {
		return 1
	}
	return L.cols * L.rows
}

// miniNodeAt — i-й узел сетки: левый верхний угол узла (x, y), верх
// сокета sy, колонка и ряд. Одиночный сокет — чуть ниже центра гнёзд
// планок (miniSOFF).
func miniNodeAt(c MiniConfig, L miniLayout, i int) (x, y, sy float64, col, row int) {
	if c.Sockets == 1 {
		return miniP, miniP, miniP + miniSOFF + float64(L.rowH-miniS)/2, 0, 0
	}
	col, row = i%L.cols, i/L.cols
	x = miniP
	if col == 1 {
		x = float64(miniP + L.inner - L.nodeW)
	}
	y = float64(miniP + row*(L.rowH+miniRG))
	return x, y, y + float64(L.rowH-miniS)/2, col, row
}

// miniLabels — подписи деталей конфигурации. Сторона — ближний край:
// левая колонка сокетов, видеокарты и левая половина M.2 — влево; правая
// колонка сокетов, правая половина M.2 и SATA — вправо; банк памяти — по
// своей середине. Линия не идёт сквозь соседние детали: от правых сокетов
// и банков — вверх в зазор над рядом и по нему к краю (miniNodeLabels),
// от M.2, которым край закрыт соседом, — в зазор над полосой или под ней.
func miniLabels(c MiniConfig) []miniLabel {
	L := miniLayoutOf(c)
	boardW := float64(L.inner + 2*miniP)
	W := float64(L.W)
	gapTop, gapBot := L.gaps()
	yM2 := float64(miniP+L.topH) + gapTop
	yB := yM2 + L.m2H + gapBot
	edge := func(right bool) float64 {
		if right {
			return W
		}
		return 0
	}
	var out []miniLabel

	out = append(out, miniNodeLabels(c, L)...)

	// Видеокарты: от кронштейна влево, на середине карты. Нижняя может
	// уйти и вниз: под ней пусто — с середины карты (у маленькой — с
	// язычка разъёма).
	yy := yB
	H := float64(L.H)
	for i, g := range c.GPUs {
		gg := gpuGeomOf(g)
		ym := yy + gg.h/2
		l := miniLabel{text: fmt.Sprintf("gpu%d", i+1), path: [][2]float64{{miniP - miniBR, ym}, {0, ym}}}
		if i == len(c.GPUs)-1 {
			dx := miniP + gg.len/2
			if g == gpuSmall {
				dx = miniP + gg.plugX + gg.plugW/2
			}
			l.alt, l.altDown = [][2]float64{{dx, yy + gpuCell(g)}, {dx, H}}, true
		}
		out = append(out, l)
		yy += gpuCell(g) + miniGG
	}

	// Накопители: номер — внутри своего типа (nvme1, ssd1, hdd1).
	num := map[string]int{}
	name := func(kind string) string {
		num[kind]++
		return fmt.Sprintf("%s%d", kind, num[kind])
	}

	// M.2: левая половина — влево, правая — вправо. Крайний у края
	// платы — прямо; остальные — через зазоры над полосой и под ней.
	type m2 struct {
		text    string
		x, w, h float64
		right   bool
	}
	var strip []m2
	x := float64(miniP)
	for _, kind := range c.Drives {
		if kind != "nvme" {
			continue
		}
		w, h := driveSize(kind)
		strip = append(strip, m2{text: name(kind), x: x, w: w, h: h, right: x+w/2 > boardW/2})
		x += w + miniDG
	}
	corridors := []float64{yM2 - gapTop/2, yM2 + L.m2H + gapBot/2} // над полосой, под ней
	for i, d := range strip {
		if !d.right && i == 0 {
			ym := yM2 + d.h/2
			out = append(out, miniLabel{text: d.text, path: [][2]float64{{d.x, ym}, {0, ym}}})
			continue
		}
		// Номер зазора: слева — по порядку после крайнего, справа — от
		// правого края (ближний к нему — в первый зазор). Зазоров два:
		// больше двух M.2 на сторону — линии идут по одному зазору.
		k := i - 1
		if d.right {
			k = len(strip) - 1 - i
		}
		cy := corridors[k%len(corridors)]
		cx := d.x + d.w/2
		from := yM2 // наверх — от верхнего края
		if cy > yM2 {
			from = yM2 + d.h // вниз — от нижнего
		}
		out = append(out, miniLabel{text: d.text, right: d.right, path: [][2]float64{{cx, from}, {cx, cy}, {edge(d.right), cy}}})
	}

	// SATA и прочие: столбик за правым краем — вправо, на середине диска.
	// Нижний может уйти и вниз — с середины нижнего края.
	if L.sataW > 0 {
		sataX := boardW - miniOV
		yy := yB
		last := -1
		for _, kind := range c.Drives {
			w, h := driveSize(kind)
			if kind == "nvme" || h <= 0 {
				continue
			}
			ym := yy + h/2
			out = append(out, miniLabel{text: name(kind), right: true, path: [][2]float64{{sataX + w, ym}, {W, ym}}})
			last = len(out) - 1
			out[last].alt, out[last].altDown = [][2]float64{{sataX + w/2, yy + h}, {sataX + w/2, H}}, true
			yy += h + miniDG
		}
		for i := range out {
			if i != last && out[i].right && out[i].altDown && out[i].alt[0][0] >= sataX {
				out[i].alt = nil // вниз — только нижний
			}
		}
	}
	return out
}

// miniNodeLabels — подписи узлов сетки: процессоры (только стоящие —
// пустые сокеты без подписи), встроенные видеокарты (линия — к своему
// процессору) и банки памяти.
//
// Процессор и его встроенные видеокарты — одна подпись «cpu1 & igpu1»
// (решение автора). Процессор левой колонки — линией прямо влево. Справа
// от сокета банк, поэтому процессор правой колонки и банки памяти
// поднимаются в зазор над рядом (у верхнего ряда — отступ платы) и идут по
// нему к краю. У каждого подъёма в зазоре своя дорожка: ближняя к ряду — у
// того, чей подъём ближе к краю, — линии не накладываются и не
// пересекаются. У верхнего ряда есть и запасной путь — прямо вверх.
//
// Память — ram1, ram2… по порядку подписей: одинаковые планки банка —
// одна подпись, разных типов — по подписи на тип, на планках, взятых
// равномерно по банку. Какая планка в каком гнезде, помощник не знает:
// планки делятся по сокетам по порядку, а подпись типа — не на «его»
// планке, а на равномерной.
func miniNodeLabels(c MiniConfig, L miniLayout) []miniLabel {
	type riser struct {
		text  string
		right bool
		x, y  float64 // откуда: верхний край детали
	}
	up := func(x, y float64) [][2]float64 { return [][2]float64{{x, y}, {x, 0}} }
	risers := make([][]riser, L.rows) // по рядам: подъёмы в зазор над рядом
	var out []miniLabel
	boardW := float64(L.inner + 2*miniP)
	on := min(c.Sockets, miniNodes(c, L)) // стоящие сокеты

	// Подписи процессоров: встроенные видеокарты — в подписи своего
	// процессора; сокет за сеткой (флаг -md меньше системы) — первый.
	cpu := make([]string, max(on, 0))
	for i := range cpu {
		cpu[i] = fmt.Sprintf("cpu%d", i+1)
	}
	for j, sock := range c.IGPUs {
		if on <= 0 {
			break
		}
		if sock < 0 || sock >= on {
			sock = 0
		}
		cpu[sock] += fmt.Sprintf(" & igpu%d", j+1)
	}

	order := miniFillOrder(c.Slots)
	sticks := max(0, min(c.Sticks, len(order)))
	types := c.RAM
	if len(types) != c.Sockets*c.Sticks || c.Sticks != sticks {
		types = nil // не сходится с числом планок — все одинаковые
	}
	ram := 0

	for i := 0; i < on; i++ {
		x, y, sy, col, row := miniNodeAt(c, L, i)
		if col == 0 {
			ym := sy + miniS/2
			l := miniLabel{text: cpu[i], path: [][2]float64{{x, ym}, {0, ym}}}
			if row == 0 {
				l.alt = up(x+miniS/2, sy)
			}
			out = append(out, l)
		} else {
			risers[row] = append(risers[row], riser{cpu[i], true, x + miniS/2, sy})
		}

		// Банк: занятые гнёзда слева направо, число типов в банке.
		if sticks == 0 {
			continue
		}
		filled := slices.Clone(order[:sticks])
		slices.Sort(filled)
		kinds := 1
		if types != nil {
			seen := map[int]bool{}
			for _, t := range types[i*sticks : (i+1)*sticks] {
				seen[t] = true
			}
			kinds = len(seen)
		}
		bx := x + miniS + miniSG
		right := bx+float64(L.vertW)/2 > boardW/2
		for k := 0; k < kinds; k++ {
			slot := filled[(2*k+1)*len(filled)/(2*kinds)] // равномерно по банку
			ram++
			risers[row] = append(risers[row], riser{fmt.Sprintf("ram%d", ram), right, bx + float64(slot*miniPITCH) + miniBW/2, y})
		}
	}

	// Дорожки в зазоре над рядом: вправо — ближняя к ряду у самого
	// правого подъёма, влево — у самого левого.
	for row, rs := range risers {
		top := float64(miniP + row*(L.rowH+miniRG)) // верх ряда — низ зазора
		bot := 0.0                                  // верх зазора: у верхнего ряда — край платы
		if row > 0 {
			bot = top - miniRG
		}
		for _, right := range []bool{false, true} {
			var side []riser
			for _, r := range rs {
				if r.right == right {
					side = append(side, r)
				}
			}
			sort.SliceStable(side, func(a, b int) bool {
				if right {
					return side[a].x > side[b].x
				}
				return side[a].x < side[b].x
			})
			edge := 0.0
			if right {
				edge = float64(L.W)
			}
			for k, r := range side {
				ly := top - float64(k+1)*(top-bot)/float64(len(side)+1)
				l := miniLabel{text: r.text, right: right, path: [][2]float64{{r.x, r.y}, {r.x, ly}, {edge, ly}}}
				if row == 0 {
					l.alt = up(r.x, r.y)
				}
				out = append(out, l)
			}
		}
	}
	return out
}

// miniMargins — ширина полей подписей слева и справа, в клетках: самая
// длинная подпись стороны плюс зазор miniGUT. Нет подписей — нет поля.
func miniMargins(labels []miniLabel) (left, right int) {
	for _, l := range labels {
		if l.band != bandSide {
			continue
		}
		w := len(l.text) + miniGUT
		if l.right {
			right = max(right, w)
		} else {
			left = max(left, w)
		}
	}
	return left, right
}

// placedLabel — подпись на месте: текст в клетках (строка row, колонки
// col..col+len), где она (band, right) и ломаная линии в пикселях холста.
type placedLabel struct {
	text     string
	row, col int
	band     int
	right    bool
	line     []image.Point
}

// miniPlaced — область заполнителей миниатюры с подписями: размер в
// клетках, сдвиг платы вправо на левое поле и вниз на строки подписей над
// ней (ox, oy, пиксели), ширина платы в клетках и подписи на местах.
type miniPlaced struct {
	cols, rows, boardCols, ox, oy int
	labels                        []placedLabel
}

// miniPlace раскладывает подписи при масштабе s и клетке cw×ch: сначала
// все сбоку. Сторона не помещается в высоту платы — её подписи с
// запасным путём уходят над платой или под неё; раз ряд над платой (под
// ней) всё равно появился, туда уходят и такие подписи другой стороны
// (решение автора 2026-12-10): прямая линия вверх лучше обхода к краю.
// Ряд всех не вмещает — в нём только подписи тесной стороны; не вмещает
// и их (очень мелкий масштаб) — они остаются сбоку.
func miniPlace(c MiniConfig, labels []miniLabel, s float64, cw, ch int) miniPlaced {
	p, over, _ := miniLay(c, labels, s, cw, ch)
	altBand := func(l miniLabel) int {
		if l.altDown {
			return bandBottom
		}
		return bandTop
	}
	// Какие ряды нужны тесным сторонам.
	var used [3]bool
	for _, l := range labels {
		if l.alt != nil && over[b2i(l.right)] {
			used[altBand(l)] = true
		}
	}
	if !used[bandTop] && !used[bandBottom] {
		return p
	}
	// Попытки по рядам: сначала все кандидаты ряда, потом только тесной
	// стороны, потом никого.
	var level [3]int // 0 — все, 1 — тесная сторона, 2 — никто
	for {
		moved := slices.Clone(labels)
		for i, l := range moved {
			b := altBand(l)
			if l.alt == nil || !used[b] || level[b] == 2 || level[b] == 1 && !over[b2i(l.right)] {
				continue
			}
			moved[i].path, moved[i].band = l.alt, b
		}
		q, _, fits := miniLay(c, moved, s, cw, ch)
		if fits[bandTop] && fits[bandBottom] {
			return q
		}
		for _, b := range []int{bandTop, bandBottom} {
			if !fits[b] && level[b] < 2 {
				level[b]++
			}
		}
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// miniLay — раскладка подписей по их местам (band). Сбоку: строка — ближняя
// к выходу линии с платы, подписи стороны — не ближе двух строк друг к
// другу (строка под подписью занята её полкой); не хватает строк платы —
// область растёт вниз, а over отмечает тесную сторону (0 — левая, 1 —
// правая). Над платой: строка подписей, под ней строка для наклона линий,
// плата — ниже них; подписи — в ряд над своими деталями, не ближе клетки
// друг к другу. Под платой: строка для наклона, строка подписей и строка
// их полок; подписи — в ряд в пределах платы, между ними две клетки:
// линия спускается в промежутке рядом с подписью и не прячется за текстом.
//
// fits — влез ли ряд над платой (fits[bandTop]) и под ней (fits[bandBottom])
// в свои пределы.
func miniLay(c MiniConfig, labels []miniLabel, s float64, cw, ch int) (miniPlaced, [2]bool, [3]bool) {
	L := miniLayoutOf(c)
	var bands [3][]miniLabel
	for _, l := range labels {
		if len(l.path) > 0 {
			bands[l.band] = append(bands[l.band], l)
		}
	}
	lc, rc := miniMargins(bands[bandSide])
	sw, sh := miniFit(s, L.W, L.H)
	p := miniPlaced{boardCols: (sw + cw - 1) / cw, ox: lc * cw}
	minRow := 0
	if len(bands[bandTop]) > 0 {
		p.oy, minRow = 2*ch, 2 // сбоку — ниже строк над платой: туда заходят их подписи и наклоны
	}
	p.cols = lc + p.boardCols + rc
	boardRows := (p.oy + sh + ch - 1) / ch
	p.rows = boardRows
	pt := func(q [2]float64) image.Point { return image.Pt(p.ox+round(q[0]*s), p.oy+round(q[1]*s)) }
	fits := [3]bool{true, true, true}
	last := func(l miniLabel) image.Point { return pt(l.path[len(l.path)-1]) }
	var over [2]bool

	for _, right := range []bool{false, true} {
		var side []miniLabel
		for _, l := range bands[bandSide] {
			if l.right == right {
				side = append(side, l)
			}
		}
		sort.SliceStable(side, func(i, j int) bool { return last(side[i]).Y < last(side[j]).Y })
		want := make([]int, len(side))
		for i, l := range side {
			want[i] = round(float64(last(l).Y)/float64(ch)) - 1 - minRow
		}
		rows := miniSpread(want, 2)
		for i, l := range side {
			r := rows[i] + minRow
			ys := (r + 1) * ch // полка — верхний пиксель строки под подписью
			pl := placedLabel{text: l.text, row: r, right: right}
			for _, q := range l.path {
				pl.line = append(pl.line, pt(q))
			}
			// Выход справа — на пиксель за платой: последний столбец холста
			// платы sw-1, точка W*s — уже за ним.
			n := len(l.text)
			if right {
				pl.col = lc + p.boardCols + miniGUT
				pl.line = append(pl.line, image.Pt(pl.col*cw, ys), image.Pt((pl.col+n)*cw-1, ys))
			} else {
				pl.col = lc - miniGUT - n
				pl.line = append(pl.line, image.Pt((lc-miniGUT)*cw-1, ys), image.Pt(pl.col*cw, ys))
			}
			p.labels = append(p.labels, pl)
			p.rows = max(p.rows, r+2)
			over[b2i(right)] = over[b2i(right)] || r+2 > boardRows
		}
	}

	// Над платой и под ней: подписи в ряд по выходам линий слева направо.
	row := func(band, gap, lo, hi int) ([]miniLabel, []int) {
		ls := slices.Clone(bands[band])
		sort.SliceStable(ls, func(i, j int) bool { return last(ls[i]).X < last(ls[j]).X })
		want, lens := make([]int, len(ls)), make([]int, len(ls))
		for i, l := range ls {
			lens[i] = len(l.text)
			want[i] = round(float64(last(l).X)/float64(cw) - float64(lens[i])/2)
		}
		starts := miniSpreadW(want, lens, gap, lo, hi)
		if n := len(ls); n > 0 && (starts[0] < lo || starts[n-1]+lens[n-1] > hi) {
			fits[band] = false
		}
		return ls, starts
	}

	// Над платой: полка — верхний пиксель второй строки, линия от выхода
	// наискосок к ближней точке полки.
	ls, starts := row(bandTop, 1, 0, p.cols)
	for i, l := range ls {
		pl := placedLabel{text: l.text, row: 0, col: starts[i], band: bandTop}
		for _, q := range l.path {
			pl.line = append(pl.line, pt(q))
		}
		x0, x1 := pl.col*cw, (pl.col+len(l.text))*cw-1
		join := min(max(last(l).X, x0), x1)
		pl.line = append(pl.line, image.Pt(join, ch), image.Pt(x0, ch), image.Pt(x1, ch))
		p.labels = append(p.labels, pl)
	}

	// Под платой: строка R — подписи, полки — в строке R+1. Линия наискосок
	// доходит до промежутка рядом с подписью (со стороны выхода) и в нём
	// спускается на полку.
	R := (p.oy+sh+ch-1)/ch + 1
	ls, starts = row(bandBottom, 2, lc+1, lc+p.boardCols-1)
	for i, l := range ls {
		pl := placedLabel{text: l.text, row: R, col: starts[i], band: bandBottom}
		for _, q := range l.path {
			pl.line = append(pl.line, pt(q))
		}
		x0, x1 := pl.col*cw, (pl.col+len(l.text))*cw
		join, far := x0-cw/2, x1-1
		if last(l).X > (x0+x1)/2 {
			join, far = x1+cw/2, x0
		}
		ys := (R + 1) * ch
		pl.line = append(pl.line, image.Pt(join, R*ch), image.Pt(join, ys), image.Pt(far, ys))
		p.labels = append(p.labels, pl)
		p.rows = max(p.rows, R+2)
	}
	return p, over, fits
}

// miniSpreadW — колонки подписей в ряд: каждая как можно ближе к желаемой
// (want — начало, по возрастанию выходов), между соседними — не меньше gap
// клеток, все — в [lo, hi), если влезают; тесная группа встаёт по центру
// своих желаемых мест, как в miniSpread.
func miniSpreadW(want, lens []int, gap, lo, hi int) []int {
	pre := make([]int, len(want)) // сколько занимают подписи левее, с промежутками
	adj := make([]int, len(want))
	for i := range want {
		if i > 0 {
			pre[i] = pre[i-1] + lens[i-1] + gap
		}
		adj[i] = want[i] - pre[i] - lo
	}
	out := miniSpread(adj, 0)
	for i := range out {
		out[i] += lo + pre[i]
	}
	if n := len(out); n > 0 {
		if end := out[n-1] + lens[n-1]; end > hi {
			shift := min(end-hi, out[0]-lo)
			for i := range out {
				out[i] -= shift
			}
		}
	}
	return out
}

// miniSpread — строки подписей одной стороны: каждая как можно ближе к
// желаемой (want, по возрастанию), соседние — не ближе gap строк, не
// выше нулевой. Тесная группа встаёт по центру своих желаемых строк —
// раздвигается и вверх, и вниз, а не только вниз: линии короче.
func miniSpread(want []int, gap int) []int {
	type group struct {
		first, n int
		sum      int // сумма want[j] - gap*(номер в группе): среднее — начало группы
	}
	start := func(g group) int { return max(0, round(float64(g.sum)/float64(g.n))) }
	var gs []group
	for i, w := range want {
		gs = append(gs, group{first: i, n: 1, sum: w})
		// Последняя группа налезает на предыдущую — сливаются.
		for len(gs) > 1 {
			a, b := gs[len(gs)-2], gs[len(gs)-1]
			if start(a)+gap*a.n <= start(b) {
				break
			}
			gs = gs[:len(gs)-2]
			gs = append(gs, group{first: a.first, n: a.n + b.n, sum: a.sum + b.sum - gap*a.n*b.n})
		}
	}
	out := make([]int, len(want))
	for _, g := range gs {
		for k := 0; k < g.n; k++ {
			out[g.first+k] = start(g) + gap*k
		}
	}
	return out
}

// miniLine — отрезок 1px между пикселями (Брезенхем): прямые и наклонные
// куски линий подписей. Точки за холстом пропускает сам image.RGBA.
func miniLine(img *image.RGBA, x0, y0, x1, y1 int, col color.Color) {
	dx, dy := x1-x0, y1-y0
	sx, sy := 1, 1
	if dx < 0 {
		dx, sx = -dx, -1
	}
	if dy < 0 {
		dy, sy = -dy, -1
	}
	err := dx - dy
	for {
		img.Set(x0, y0, col)
		if x0 == x1 && y0 == y1 {
			return
		}
		e2 := 2 * err
		if e2 > -dy {
			err -= dy
			x0 += sx
		}
		if e2 < dx {
			err += dx
			y0 += sy
		}
	}
}
