package main

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"path/filepath"
	"runtime"
	"sort"
	"sync"

	"magicos/internal/theme"
)

// Слой объектов холста — тайлами, как сама карта: тысячи объектов не
// тормозят ни сдвиг, ни зум.
//
//   - Геометрия каждого объекта переводится в доли мира (Web Mercator,
//     0…1) один раз — при изменении объекта, а не в каждом кадре.
//   - Индекс — «рыхлое дерево»: объект лежит в клетках того уровня, где
//     его рамка занимает не больше двух клеток по каждой стороне. Тайлу
//     достаются только объекты, которые его касаются.
//   - Тайлы 256×256 рисуются по запросу кадра и держатся в памяти
//     (ObjTiles); пустой тайл памяти не занимает. Сдвиг карты дорисовывает
//     только новые тайлы по краю.
//   - Изменение объекта сбрасывает только тайлы, которых касается его
//     прежняя или новая рамка; остальные остаются.
//   - В тайле всё рисуется пачками: заливки — по проходу на цвет, обводки
//     всех фигур — одним проходом, цвета линий и точек — по проходу на цвет.
//   - Вершины ближе ObjSimplify пикселя к предыдущей пропускаются: на
//     мелком зуме длинная линия — горстка отрезков.
//   - Пунктир считается от начала линии, одинаково в любом тайле: штрихи
//     на стыках тайлов не рвутся; отрезки далеко за тайлом только двигают
//     узор, не рисуясь.
//
// Выбранный объект в тайлах не рисуется: он — поверх, отдельно и толще
// (drawObjects), как и рисуемая фигура.

const (
	ObjTiles    = 160  // тайлов слоя в памяти: хватит на экран большого монитора
	ObjGridMax  = 16   // самый мелкий уровень индекса (клетка — 1/65536 мира)
	ObjSimplify = 0.75 // вершины ближе — пропускаются, пиксели
)

// objGeom — объект, готовый к рисованию: геометрия в долях мира.
type objGeom struct {
	id, rev, ord int
	kind         string
	style        objStyle
	lines        [][]wpt    // линия — одна; у зоны — кольца (внешние и дыры обходом в разные стороны); у точки — одна точка
	box          [4]float64 // x0, y0, x1, y1 в долях мира
	level        int        // уровень индекса
	name         string     // подпись среди подписей карты; "" — нет
	text         string     // текст точки (и фиксированный — рисуется в тайле)
	lat          float64    // широта точки: метры → пиксели
	image        string     // у точки — файл картинки (миниатюра вместо значка); "" — нет
	pad          float64    // у точки размера ×N — насколько она выходит за свой пиксель (pointPad); 0 — как все
	anchor       wpt        // где подпись: у точки — она, у линии — середина, у зоны — внутри
}

// worldOf — точка в долях мира.
func worldOf(p lonLat) wpt {
	x, y := project(p[1], p[0], 0)
	return wpt{x / TileSize, y / TileSize}
}

// newGeom — геометрия объекта o (порядок ord — для рисования по порядку).
func newGeom(o object, ord int) *objGeom {
	g := &objGeom{id: o.ID, rev: o.Rev, ord: ord, kind: o.Kind, style: o.Style}
	conv := func(pts []lonLat) []wpt {
		out := make([]wpt, len(pts))
		for i, p := range pts {
			out[i] = worldOf(p)
		}
		return out
	}
	switch o.Kind {
	case kindPoint, kindText, kindLine:
		g.lines = [][]wpt{conv(o.Pts)}
	case kindZone:
		for _, part := range o.Parts {
			for i, r := range part {
				ring := conv(r)
				if len(ring) < 3 {
					continue
				}
				// Обход: внешние — в одну сторону, дыры — в другую, тогда
				// заливка вычитает дыры (растеризатор считает обходы).
				ring = append(ring, ring[0])
				ring = orient(ring, i == 0)
				g.lines = append(g.lines, ring)
			}
		}
	}
	if o.Kind == kindPoint && len(o.Pts) > 0 {
		g.lat = o.Pts[0][1]
		if o.Label != "" && len(g.lines) > 0 {
			g.text, g.anchor = o.Label, g.lines[0][0]
			if o.Style.TextSize == 0 { // как подписи карты — среди подписей
				g.name = o.Label
			}
		}
	}
	g.box = [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, l := range g.lines {
		for _, p := range l {
			g.box = [4]float64{min(g.box[0], p.X), min(g.box[1], p.Y), max(g.box[2], p.X), max(g.box[3], p.Y)}
		}
	}
	// Фиксированные текст и картинка — на местности: рамка — с ними (в
	// метрах — в доли мира на этой широте).
	if o.Kind == kindPoint {
		m := float64(max(o.Style.ImgSize, 0)) * 2.2
		if g.text != "" {
			m = max(m, float64(max(o.Style.TextSize, 0))*(0.7*float64(len([]rune(g.text)))+3))
		}
		g.pad = pointPad(o.Style, g.text)
		if m > 0 {
			d := m / (40075016.686 * math.Cos(g.lat*math.Pi/180))
			g.box = [4]float64{g.box[0] - d, g.box[1] - d, g.box[2] + d, g.box[3] + d}
		}
	}
	// Уровень индекса: рамка — не больше двух клеток по стороне.
	size := max(g.box[2]-g.box[0], g.box[3]-g.box[1])
	g.level = ObjGridMax
	for g.level > 0 && size*math.Exp2(float64(g.level)) > 1 {
		g.level--
	}
	return g
}

// lineMiddle — точка на середине длины линии.
func lineMiddle(l []wpt) wpt {
	total := 0.0
	for i := 0; i+1 < len(l); i++ {
		total += math.Hypot(l[i+1].X-l[i].X, l[i+1].Y-l[i].Y)
	}
	half := total / 2
	for i := 0; i+1 < len(l); i++ {
		d := math.Hypot(l[i+1].X-l[i].X, l[i+1].Y-l[i].Y)
		if d >= half && d > 0 {
			t := half / d
			return wpt{l[i].X + (l[i+1].X-l[i].X)*t, l[i].Y + (l[i+1].Y-l[i].Y)*t}
		}
		half -= d
	}
	return l[0]
}

// labels — имена объектов, чья точка подписи — в тайле k (клетка ch), для
// раскладки подписей вместе с подписями карты: важнее их, цветом объекта.
func (l *objLayer) labels(st theme.Styles, k tileKey, ch int) []placeLabel {
	scale := float64(ch) / 18
	l.mu.Lock()
	geoms := l.query(k, scale)
	l.mu.Unlock()
	n := math.Exp2(float64(k.z)) * TileSize
	var out []placeLabel
	for _, g := range geoms {
		if g.name == "" {
			continue
		}
		x, y := g.anchor.X*n-float64(k.x)*TileSize, g.anchor.Y*n-float64(k.y)*TileSize
		if x < 0 || y < 0 || x >= TileSize || y >= TileSize {
			continue // подпишет свой тайл
		}
		v := newPointView(st, [2]float32{}, g.style, g.text, g.image, g.lat, scale, k.z)
		out = append(out, placeLabel{name: g.name, x: x, y: y, rank: ObjLabelRank, level: levelObject,
			fg: v.textFg, mark: v.labelMark(scale)})
	}
	return out
}

// ObjLabelRank — важность имени объекта: выше любой подписи карты.
const ObjLabelRank = 1000

// cell — клетка индекса на своём уровне.
type cell struct{ x, y int32 }

// objLayer — слой: объекты, индекс, тайлы. Общий для копий модели и
// фоновых кадров — под замком.
type objLayer struct {
	mu     sync.Mutex
	geoms  map[int]*objGeom
	grid   map[int]map[cell][]*objGeom // уровень → клетка → объекты
	sel    map[int]bool                // выделенные — поверх, в тайлах их нет
	style  string                      // цвета и размер клетки: сменились — тайлы заново
	gen    int                         // растёт с каждым изменением: тайл, нарисованный до него, не кладётся
	pad    float64                     // запас тайла на точки размера ×N, пиксели на клетку 18 (не меньше objMargin)
	tiles  map[layerKey]*image.RGBA    // Rect — только где что-то нарисовано
	glued  map[tileKey]glue            // тайлы карты, склеенные с тайлами слоя
	gorder []tileKey
	order  []layerKey
}

func newObjLayer() *objLayer {
	return &objLayer{geoms: map[int]*objGeom{}, grid: map[int]map[cell][]*objGeom{}, tiles: map[layerKey]*image.RGBA{},
		glued: map[tileKey]glue{}, pad: objMargin}
}

// sync — слой по объектам холста objs и выделенным sel; style — ключ
// цветов и размера. Изменившиеся объекты сбрасывают свои тайлы.
func (l *objLayer) sync(objs []object, selIDs []int, style, imgDir string) {
	sel := make(map[int]bool, len(selIDs))
	for _, id := range selIDs {
		sel[id] = true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if style+"|"+imgDir != l.style { // другие цвета, клетка или холст — всё заново
		l.style = style + "|" + imgDir
		l.geoms = map[int]*objGeom{} // номера в разных холстах совпадают
		l.dropAll()
	}
	var dirty [][4]float64
	next := make(map[int]*objGeom, len(objs))
	changed := false
	for i, o := range objs {
		if g, ok := l.geoms[o.ID]; ok && g.rev == o.Rev {
			if g.ord != i { // порядок сдвинулся (удалили выше) — тот же объект
				ng := *g
				ng.ord = i
				g = &ng
				changed = true
			}
			next[o.ID] = g
			continue
		}
		g := newGeom(o, i)
		if o.Kind == kindPoint && o.Image != "" && imgDir != "" {
			g.image = filepath.Join(imgDir, o.Image)
		}
		next[o.ID] = g
		dirty = append(dirty, g.box)
		if old, ok := l.geoms[o.ID]; ok {
			dirty = append(dirty, old.box)
		}
		changed = true
	}
	for id, g := range l.geoms {
		if next[id] == nil {
			dirty = append(dirty, g.box)
			changed = true
		}
	}
	selChanged := len(sel) != len(l.sel)
	for id := range sel { // выделенные — поверх, в тайлах их нет
		if !l.sel[id] {
			selChanged = true
			if g := next[id]; g != nil {
				dirty = append(dirty, g.box)
			}
		}
	}
	for id := range l.sel {
		if !sel[id] {
			selChanged = true
			if g := next[id]; g != nil {
				dirty = append(dirty, g.box)
			}
		}
	}
	if selChanged {
		l.sel = sel
		changed = true
	}
	if !changed {
		return
	}
	l.geoms = next
	l.grid = map[int]map[cell][]*objGeom{}
	pad := objMargin
	for _, g := range next {
		pad = max(pad, g.pad)
		if len(g.lines) == 0 {
			continue
		}
		lv := l.grid[g.level]
		if lv == nil {
			lv = map[cell][]*objGeom{}
			l.grid[g.level] = lv
		}
		n := math.Exp2(float64(g.level))
		for cy := int32(g.box[1] * n); cy <= int32(g.box[3]*n); cy++ {
			for cx := int32(g.box[0] * n); cx <= int32(g.box[2]*n); cx++ {
				lv[cell{cx, cy}] = append(lv[cell{cx, cy}], g)
			}
		}
	}
	l.gen++
	l.drop(dirty, max(l.pad, pad)) // и с прежним запасом: точка могла уменьшиться
	l.pad = pad
}

// dropAll — все тайлы заново.
func (l *objLayer) dropAll() {
	l.tiles, l.order = map[layerKey]*image.RGBA{}, nil
	l.glued, l.gorder = map[tileKey]glue{}, nil
	l.gen++
}

// drop — тайлы, которых касаются рамки boxes (с запасом pad, пиксели на
// клетку 18).
func (l *objLayer) drop(boxes [][4]float64, pad float64) {
	if len(boxes) == 0 {
		return
	}
	keep := l.order[:0]
	for _, k := range l.order {
		n := math.Exp2(float64(k.z))
		m := pad / TileSize / n * 4 // запас в долях мира (с размером клетки — до 4 крат)
		tb := [4]float64{float64(k.x)/n - m, float64(k.y)/n - m, float64(k.x+1)/n + m, float64(k.y+1)/n + m}
		hit := false
		for _, b := range boxes {
			if b[0] <= tb[2] && b[2] >= tb[0] && b[1] <= tb[3] && b[3] >= tb[1] {
				hit = true
				break
			}
		}
		if hit {
			delete(l.tiles, k)
			delete(l.glued, k.tileKey) // склейка с ним — тоже, память сразу
		} else {
			keep = append(keep, k)
		}
	}
	l.order = keep
}

// layerKey — тайл слоя: линии и зоны (склеиваются с картой под подписями)
// или точки (поверх подписей: самое мелкое, его нельзя прятать).
type layerKey struct {
	tileKey
	pts bool
}

// objMargin — насколько фигура выходит за свои вершины, пиксели (на
// клетку 18 пикселей): обводка точки, картинка над значком, а между ними —
// подпись.
const objMargin = objPointR + pointGap + ThumbSize + 2*objEdgeW + objSelW + 2 + ObjLabelLine

// ObjLabelLine — высота строки подписи объекта с полями, пиксели на клетку 18.
const ObjLabelLine = 22

// tile — тайл k слоя (nil — пусто) при клетке ch, точки (pts) или линии с
// зонами: из памяти или нарисованный.
func (l *objLayer) tile(st theme.Styles, tk tileKey, ch int, pts bool) *image.RGBA {
	k := layerKey{tk, pts}
	l.mu.Lock()
	if img, ok := l.tiles[k]; ok {
		l.mu.Unlock()
		return img
	}
	gen, sel := l.gen, l.sel
	geoms := l.query(tk, float64(ch)/18)
	l.mu.Unlock()

	img := renderObjTile(st, tk, float64(ch)/18, geoms, sel, pts)

	l.mu.Lock()
	defer l.mu.Unlock()
	if gen == l.gen { // пока рисовали, слой не менялся
		if _, ok := l.tiles[k]; !ok {
			l.order = append(l.order, k)
		}
		l.tiles[k] = img
		for len(l.order) > ObjTiles {
			delete(l.tiles, l.order[0])
			l.order = l.order[1:]
		}
	}
	return img
}

// query — объекты, чья рамка (с запасом) касается тайла k; по порядку.
// Замок должен быть взят.
func (l *objLayer) query(k tileKey, scale float64) []*objGeom {
	n := math.Exp2(float64(k.z))
	m := l.pad * scale / TileSize / n
	tb := [4]float64{float64(k.x)/n - m, float64(k.y)/n - m, float64(k.x+1)/n + m, float64(k.y+1)/n + m}
	var out []*objGeom
	seen := map[int]bool{}
	take := func(gs []*objGeom) {
		for _, g := range gs {
			b := g.box
			if seen[g.id] || b[0] > tb[2] || b[2] < tb[0] || b[1] > tb[3] || b[3] < tb[1] {
				continue
			}
			seen[g.id] = true
			out = append(out, g)
		}
	}
	for lvl, cells := range l.grid {
		cn := math.Exp2(float64(lvl))
		x0, y0 := int32(math.Floor(tb[0]*cn)), int32(math.Floor(tb[1]*cn))
		x1, y1 := int32(math.Floor(tb[2]*cn)), int32(math.Floor(tb[3]*cn))
		// Объект лежит во всех клетках своей рамки: хватит клеток тайла. На
		// мелком зуме тайл накрывает тьму мелких клеток — тогда перебрать
		// занятые клетки уровня быстрее.
		if span := (float64(x1-x0) + 1) * (float64(y1-y0) + 1); span > float64(len(cells)) {
			for c, gs := range cells {
				if c.x >= x0 && c.x <= x1 && c.y >= y0 && c.y <= y1 {
					take(gs)
				}
			}
			continue
		}
		for cy := y0; cy <= y1; cy++ {
			for cx := x0; cx <= x1; cx++ {
				take(cells[cell{cx, cy}])
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ord < out[j].ord })
	return out
}

// tilePixels — линия в пикселях тайла k: без вершин ближе ObjSimplify к
// предыдущей (последняя остаётся).
func tilePixels(line []wpt, k tileKey) [][2]float32 {
	n := math.Exp2(float64(k.z)) * TileSize
	ox, oy := float64(k.x)*TileSize, float64(k.y)*TileSize
	out := make([][2]float32, 0, len(line))
	var lx, ly float64
	for i, p := range line {
		x, y := p.X*n-ox, p.Y*n-oy
		if i > 0 && i < len(line)-1 && math.Abs(x-lx) < ObjSimplify && math.Abs(y-ly) < ObjSimplify {
			continue
		}
		out = append(out, [2]float32{float32(x), float32(y)})
		lx, ly = x, y
	}
	return out
}

// dashedIn — пунктир линии pts (штрих on, промежуток off) от её начала;
// куски дальше margin от квадрата size×size не выводятся, только двигают
// узор. Считается в float64: на больших координатах шаг float32 бывает
// меньше точности, и цикл стоял бы на месте.
func dashedIn(pts [][2]float32, on, off, size, margin float32) [][][2]float32 {
	if on <= 0 || off < 0 {
		return [][][2]float32{pts}
	}
	var out [][][2]float32
	ON, period := float64(on), float64(on+off)
	pos := 0.0 // где мы в узоре: [0, on) — штрих
	for i := 0; i+1 < len(pts); i++ {
		a, b := pts[i], pts[i+1]
		ax, ay := float64(a[0]), float64(a[1])
		dx, dy := float64(b[0])-ax, float64(b[1])-ay
		l := math.Hypot(dx, dy)
		if l == 0 {
			continue
		}
		if max(a[0], b[0]) < -margin || min(a[0], b[0]) > size+margin || max(a[1], b[1]) < -margin || min(a[1], b[1]) > size+margin {
			pos = math.Mod(pos+l, period)
			continue
		}
		for t := 0.0; t < l; {
			var end float64
			if pos < ON {
				end = min(l, t+ON-pos)
				out = append(out, [][2]float32{
					{float32(ax + dx*t/l), float32(ay + dy*t/l)},
					{float32(ax + dx*end/l), float32(ay + dy*end/l)},
				})
			} else {
				end = min(l, t+period-pos)
			}
			pos = math.Mod(pos+end-t, period)
			if period-pos < 1e-9 { // остаток деления — почти целый период
				pos = 0
			}
			if end <= t { // защита: шаг всегда вперёд
				break
			}
			t = end
		}
	}
	return out
}

// batch — растеризатор на цвет: всё одного цвета — одним проходом.
type batch struct {
	order []color.Color
	by    map[color.Color]*raster
}

func (b *batch) get(c color.Color) *raster {
	if b.by == nil {
		b.by = map[color.Color]*raster{}
	}
	z := b.by[c]
	if z == nil {
		z = newRaster()
		b.by[c] = z
		b.order = append(b.order, c)
	}
	return z
}

// box — где пачка рисует (рамка всех фигур, с запасом в пиксель).
func (b *batch) box() image.Rectangle {
	var r image.Rectangle
	for _, z := range b.by {
		if len(z.cmds) == 0 {
			continue
		}
		zr := image.Rect(int(math.Floor(float64(z.x0)))-1, int(math.Floor(float64(z.y0)))-1,
			int(math.Ceil(float64(z.x1)))+1, int(math.Ceil(float64(z.y1)))+1)
		r = r.Union(zr)
	}
	return r
}

func (b *batch) draw(img *image.RGBA) bool {
	for _, c := range b.order {
		b.by[c].draw(img, image.NewUniform(c))
	}
	return len(b.order) > 0
}

// renderObjTile — тайл k с объектами geoms (кроме выделенных sel); k —
// масштаб размеров (клетка/18). nil — в тайле ничего.
func renderObjTile(st theme.Styles, k tileKey, scale float64, geoms []*objGeom, sel map[int]bool, pts bool) *image.RGBA {
	if len(geoms) == 0 {
		return nil
	}
	const size = TileSize
	margin := float32(objMargin * scale)
	var fills, edges, colors batch
	type hatchJob struct {
		rings [][][2]float32
		c     color.Color
	}
	var hatches []hatchJob
	var pviews []pointView // точки с картинкой или особым текстом — поверх значков
	edgeC := st.Map.DrawEdge
	lw := float32(objLineW * scale)
	ew := lw + float32(2*objEdgeW*scale)
	pr := objPointR * scale
	any := false
	stroke := func(z *raster, l [][2]float32, w float32) {
		if strokeLineIn(z, l, w, true, size, size) {
			any = true
		}
	}
	for _, g := range geoms {
		if sel[g.id] || g.kind == kindText || (g.kind == kindPoint) != pts {
			continue // текст — только подписью
		}
		c := drawColor(st.Map, g.style.Color)
		switch g.kind {
		case kindPoint:
			p := tilePixels(g.lines[0], k)[0]
			// Картинка, фиксированный текст, текст вместо значка — своим
			// рисовальщиком; простой значок — пачкой.
			if g.image != "" || g.text != "" && (g.style.TextSize != 0 || g.style.TextPos == "center") {
				pviews = append(pviews, newPointView(st, p, g.style, g.text, g.image, g.lat, scale, k.z))
				any = true
				continue
			}
			polyCircle(edges.get(edgeC), p, pr+objEdgeW*scale)
			polyCircle(colors.get(c), p, pr)
			any = true
		case kindLine, kindZone:
			lines := make([][][2]float32, len(g.lines))
			for i, l := range g.lines {
				lines[i] = tilePixels(l, k)
			}
			if g.kind == kindZone && g.style.Fill > 0 {
				z := fills.get(fillColor(c, g.style.Fill))
				for _, l := range lines {
					if len(l) < 3 {
						continue
					}
					z.MoveTo(l[0][0], l[0][1])
					for _, q := range l[1:] {
						z.LineTo(q[0], q[1])
					}
					z.ClosePath()
					any = true
				}
			}
			if g.kind == kindZone && g.style.Hatch {
				hatches = append(hatches, hatchJob{lines, c})
				any = true
			}
			for _, l := range lines {
				stroke(edges.get(edgeC), l, ew)
				switch g.style.Line {
				case "dashed":
					for _, d := range dashedIn(l, float32(10*scale), float32(6*scale), size, margin) {
						stroke(colors.get(c), d, lw)
					}
				case "dotted":
					for _, d := range dashedIn(l, lw, lw*2, size, margin) {
						stroke(colors.get(c), d, lw)
					}
				default:
					stroke(colors.get(c), l, lw)
				}
			}
		}
	}
	if !any {
		return nil
	}
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	fills.draw(img)
	hbox := image.Rectangle{}
	for _, j := range hatches {
		hatch(img, j.rings, j.c, scale, float64(k.x)*size, float64(k.y)*size)
		hbox = img.Rect // штриховка — где угодно внутри зоны
	}
	edges.draw(img)
	colors.draw(img)
	for _, v := range pviews {
		hbox = hbox.Union(v.draw(img, scale, edgeC, false))
	}
	// Рамка нарисованного: кадр накладывает только её.
	box := fills.box().Union(edges.box()).Union(colors.box()).Union(hbox).Intersect(img.Rect)
	if box.Empty() {
		return nil
	}
	return img.SubImage(box).(*image.RGBA)
}

// fillColor — заливка зоны: цвет c с непрозрачностью pct %.
func fillColor(c color.Color, pct int) color.Color {
	r, g, b, _ := c.RGBA()
	return color.NRGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(min(max(pct, 0), 100) * 255 / 100)}
}

// polyCircle — круг радиуса r многоугольником: мелкому — меньше углов.
func polyCircle(z *raster, p [2]float32, r float64) {
	n := 8
	if r > 4 {
		n = 16
	}
	for i := range n {
		a := 2 * math.Pi * float64(i) / float64(n)
		x, y := p[0]+float32(r*math.Cos(a)), p[1]+float32(r*math.Sin(a))
		if i == 0 {
			z.MoveTo(x, y)
		} else {
			z.LineTo(x, y)
		}
	}
	z.ClosePath()
}

// layerStyle — ключ того, чем нарисован слой: цвета и размер клетки.
func layerStyle(st theme.Styles, ch int) string {
	return fmt.Sprint(ch, st.Map.Draw, st.Map.DrawEdge)
}

// merged — тайл карты base (nil — пусто) с тайлом слоя top поверх:
// склеивается один раз и держится, пока ни тот, ни другой не сменились.
// Кадр потом просто копирует готовые тайлы — так же быстро, как без
// объектов.
func (l *objLayer) merged(k tileKey, base *image.NRGBA, top *image.RGBA) *image.NRGBA {
	l.mu.Lock()
	if m, ok := l.glued[k]; ok && m.base == base && m.top == top {
		l.mu.Unlock()
		return m.out
	}
	l.mu.Unlock()
	out := image.NewNRGBA(image.Rect(0, 0, TileSize, TileSize))
	if base != nil {
		copy(out.Pix, base.Pix)
	}
	overAt(out, top, image.Point{})
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.glued[k]; !ok {
		l.gorder = append(l.gorder, k)
	}
	l.glued[k] = glue{base, top, out}
	for len(l.gorder) > ObjTiles {
		delete(l.glued, l.gorder[0])
		l.gorder = l.gorder[1:]
	}
	return out
}

// prepare — нарисовать недостающие тайлы keys сразу на всех ядрах: первый
// показ плотного района не ждёт тайлы по одному.
func (l *objLayer) prepare(st theme.Styles, keys []tileKey, ch int) {
	l.mu.Lock()
	var need []layerKey
	for _, k := range keys {
		for _, pts := range []bool{false, true} {
			if _, ok := l.tiles[layerKey{k, pts}]; !ok {
				need = append(need, layerKey{k, pts})
			}
		}
	}
	l.mu.Unlock()
	if len(need) < 2 {
		return
	}
	work := make(chan layerKey)
	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), len(need)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for k := range work {
				l.tile(st, k.tileKey, ch, k.pts)
			}
		}()
	}
	for _, k := range need {
		work <- k
	}
	close(work)
	wg.Wait()
}

// glue — склеенный тайл и из чего он склеен.
type glue struct {
	base *image.NRGBA
	top  *image.RGBA
	out  *image.NRGBA
}

// withLayer — тайлы карты get с объектами слоя l (клетка ch): где в тайле
// есть объекты — склейка, иначе — тайл карты как есть.
func withLayer(get func(tileKey) *image.NRGBA, st theme.Styles, ch int, l *objLayer) func(tileKey) *image.NRGBA {
	if l == nil {
		return get
	}
	l.mu.Lock()
	empty := len(l.geoms) == len(l.sel)
	l.mu.Unlock()
	if empty {
		return get
	}
	return func(k tileKey) *image.NRGBA {
		base := get(k)
		top := l.tile(st, k, ch, false)
		if top == nil {
			return base
		}
		return l.merged(k, base, top)
	}
}

// drawPoints — точки слоя l на кадр img вида v (клетка ch): поверх карты и
// подписей, тайлами из памяти.
func drawPoints(img *image.NRGBA, st theme.Styles, v view, ch int, l *objLayer) {
	if l == nil {
		return
	}
	w, h := float64(img.Rect.Dx()), float64(img.Rect.Dy())
	n := 1 << v.Zoom
	cx, cy := project(v.Lat, v.Lon, v.Zoom)
	x0, y0 := math.Round(cx-w/2), math.Round(cy-h/2)
	for ty := int(math.Floor(y0 / TileSize)); float64(ty*TileSize) < y0+h; ty++ {
		if ty < 0 || ty >= n {
			continue
		}
		for tx := int(math.Floor(x0 / TileSize)); float64(tx*TileSize) < x0+w; tx++ {
			if t := l.tile(st, tileKey{v.Zoom, ((tx % n) + n) % n, ty}, ch, true); t != nil {
				overAt(img, t, image.Pt(tx*TileSize-int(x0), ty*TileSize-int(y0)))
			}
		}
	}
}
