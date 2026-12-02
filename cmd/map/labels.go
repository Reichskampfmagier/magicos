package main

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/math/f64"
	"golang.org/x/image/math/fixed"

	"magicos/internal/theme"
)

// Подписи на карте рисуются в самой картинке кадра, без фона: буквы с
// тонкой обводкой цветом суши, шрифтом терминала (theme.TermFace). Текст
// терминала поверх картинки так не может: знак заменяет картинку в своей
// клетке, и под ним виден фон терминала.
//
// Что подписывается (группы — пункты меню N, выключенные запоминаются):
//   - города, посёлки, сёла — слой places, с зума min_zoom из данных;
//   - районы — тоже places;
//   - улицы — имена дорог из слоя roads, вдоль самого длинного прямого
//     куска, наклонно; главные с зума 13, остальные с 15;
//   - номера домов — точки address слоя buildings, с зума 17;
//   - номера трасс — табличками на дорогах (ref), крупные — раньше;
//   - вода — реки вдоль русла, озёра, заливы, моря;
//   - природа — леса, парки, заповедники, острова, вершины с высотой;
//   - транспорт — станции и остановки (под значком), аэропорты.
//
// Важные ставятся первыми; подпись, которая налезла бы на уже
// поставленную, на прицел или на подпись OSM в углу, не ставится. Над
// растровыми тайлами подписей нет: у них свои.

// Группы подписей (меню N).
const (
	namesCities = iota
	namesDistricts
	namesStreets
	namesHouses
	namesRoutes
	namesWater
	namesNature
	namesTransit
	namesPaths   // не подписи: тропы на карте (и их имена)
	namesPeaks   // вершины: значки и подписи
	namesObjects // имена объектов холста (F → show)
	nNames
)

// nameGroups — пункты меню N: буква, имя (оно же — в настройках).
var nameGroups = [nNames]struct{ key, name string }{
	{"c", "cities"}, {"d", "districts"}, {"s", "streets"}, {"a", "addresses"},
	{"r", "routes"}, {"w", "water"}, {"n", "nature"}, {"t", "transit"},
	{"p", "paths"}, {"e", "peaks"}, {"o", "objects"},
}

// hidesTiles — группа меняет сами тайлы (значки, линии), а не только
// подписи: после переключения тайлы перерисовываются.
func hidesTiles(g int) bool { return g == namesPaths || g == namesPeaks }

// Уровни подписей: цвет theme.MapColors.Label, размер labelScale.
const (
	levelCity = iota
	levelTown
	levelDistrict
	levelStreet
	levelHouse
	levelWater
	levelNature
	levelTransit
	levelRoute
	levelPeak
	levelObject // имя объекта холста — цветом объекта (placeLabel.fg)
	nLevels
)

// levelGroup — группа меню N уровня.
var levelGroup = [nLevels]int{namesCities, namesCities, namesDistricts, namesStreets, namesHouses,
	namesWater, namesNature, namesTransit, namesRoutes, namesPeaks, namesObjects}

// labelScale — высота букв уровня от высоты клетки; labelBold — жирные.
var (
	labelScale = [nLevels]float64{1, 1, 0.9, 0.85, 0.75, 0.85, 0.8, 0.8, 0.7, 0.8, 0.9}
	labelBold  = [nLevels]bool{true, false, false, false, false, false, false, false, true, false, true}
)

// Зумы, с которых подписываются улицы и дома.
const (
	StreetMajorZoom = 13
	StreetZoom      = 15
	StreetPathZoom  = 16
	HouseZoom       = 17
	RiverZoom       = 11 // реки
	StreamZoom      = 14 // каналы, ручьи
	PeakNameZoom    = 12 // вершины
	PeakHeightZoom  = 14 // вершины без имени — одной высотой
	HaltNameZoom    = 14 // остановочные платформы
	TramStopZoom    = 16 // трамвайные остановки
)

// MaxBend — насколько может повернуть дорога внутри куска, на котором
// стоит её имя.
const MaxBend = 20 * math.Pi / 180

// placeLabel — подпись в тайле: текст, точка-центр (пиксели тайла
// 0…TileSize), наклон (улицы; 0 — ровно), длина прямого куска дороги
// (улицы: длиннее подпись не ставится), значимость и уровень.
type placeLabel struct {
	name  string
	x, y  float64
	angle float64
	room  float64
	rank  int // больше — важнее
	level int
	mark  float64     // у точки значок такого радиуса: подпись — под ним
	fg    color.Color // свой цвет (имя объекта); nil — цвет уровня
}

// placeLabels — подписи тайла из слоёв places, roads и buildings (с
// куском предка sub при зуме крупнее данных) для показа на зуме z. Точки
// вне тайла пропускаются — их подпишет сосед.
func placeLabels(ls []layer, sub subTile, z int, lk look) []placeLabel {
	var out []placeLabel
	inside := func(x, y float64) bool { return x >= 0 && y >= 0 && x < TileSize && y < TileSize }
	for _, l := range ls {
		k := float64(TileSize) * float64(sub.s) / l.extent
		at := func(p pt) (float64, float64) {
			return p.X*k - float64(sub.ox*TileSize), p.Y*k - float64(sub.oy*TileSize)
		}
		for _, f := range l.features {
			if len(f.parts) == 0 || len(f.parts[0]) == 0 {
				continue
			}
			switch l.name {
			case "places":
				if lb, ok := placeLabelOf(f, z); ok {
					lb.x, lb.y = at(f.parts[0][0])
					if inside(lb.x, lb.y) {
						out = append(out, lb)
					}
				}
			case "roads":
				if f.typ != geomLine {
					continue
				}
				pathHidden := lk.noPaths && f.str("kind") == "path"
				if minZ, rank := streetClass(f); f.str("name") != "" && minZ > 0 && z >= minZ && !pathHidden {
					if lb, ok := alongLine(f, at, inside, placeLabel{name: f.str("name"), rank: rank, level: levelStreet}); ok {
						out = append(out, lb)
					}
				}
				if ref, rank, ok := routeRef(f, z); ok {
					if lb, ok := alongLine(f, at, inside, placeLabel{name: ref, rank: rank, level: levelRoute}); ok {
						lb.angle, lb.room = 0, 0 // табличка — ровно
						out = append(out, lb)
					}
				}
			case "water":
				minZ := StreamZoom
				if f.str("kind") == "river" {
					minZ = RiverZoom
				}
				if f.typ != geomLine || f.str("name") == "" || z < minZ {
					continue
				}
				if lb, ok := alongLine(f, at, inside, placeLabel{name: f.str("name"), rank: 50, level: levelWater}); ok {
					out = append(out, lb)
				}
			case "misc":
				if f.typ != geomPoint {
					continue
				}
				if lb, ok := miscLabel(f, z); ok {
					lb.x, lb.y = at(f.parts[0][0])
					if inside(lb.x, lb.y) {
						out = append(out, lb)
					}
				}
			case "buildings":
				num := f.str("addr_housenumber")
				if num == "" || z < HouseZoom {
					continue
				}
				x, y := at(f.parts[0][0])
				if f.typ == geomPolygon { // середина контура
					x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
					for _, p := range f.parts[0] {
						px, py := at(p)
						x0, y0, x1, y1 = min(x0, px), min(y0, py), max(x1, px), max(y1, py)
					}
					x, y = (x0+x1)/2, (y0+y1)/2
				}
				if inside(x, y) {
					out = append(out, placeLabel{name: num, x: x, y: y, rank: 10, level: levelHouse})
				}
			}
		}
	}
	return out
}

// alongLine — подпись lb вдоль самого длинного прямого куска линии f
// (наклонно; длиннее куска не ставится); false — куска в тайле нет.
func alongLine(f feature, at func(pt) (float64, float64), inside func(x, y float64) bool, lb placeLabel) (placeLabel, bool) {
	for _, part := range f.parts {
		pts := make([][2]float64, len(part))
		for i, p := range part {
			pts[i][0], pts[i][1] = at(p)
		}
		if x, y, a, n := straightRun(pts); n > lb.room && inside(x, y) {
			lb.x, lb.y, lb.angle, lb.room = x, y, a, n
		}
	}
	return lb, lb.room > 0
}

// routeRef — номер трассы на дороге f для зума z (первый, если их
// несколько через «;»), значимость; false — не подписывать.
func routeRef(f feature, z int) (string, int, bool) {
	ref, _, _ := strings.Cut(f.str("ref"), ";")
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", 0, false
	}
	base, _ := strings.CutSuffix(f.str("kind_detail"), "_link")
	if base != f.str("kind_detail") {
		return "", 0, false // у съездов номера не пишем
	}
	minZ, rank := 0, 0
	switch base {
	case "motorway", "trunk":
		minZ, rank = 8, 95
	case "primary":
		minZ, rank = 11, 90
	case "secondary":
		minZ, rank = 12, 75
	case "tertiary":
		minZ, rank = 13, 65
	default:
		return "", 0, false
	}
	return ref, rank, z >= minZ
}

// miscLabel — подпись точки слоя misc на зуме z: имя площади, вершина с
// высотой, станция, залив, море, остров; false — не подписывать.
func miscLabel(f feature, z int) (placeLabel, bool) {
	name := f.str("name")
	lb := placeLabel{name: name}
	switch f.str("kind") {
	case "name":
		switch f.str("of") {
		case "water":
			lb.level, lb.rank = levelWater, 90
		case "island":
			lb.level, lb.rank = levelNature, 95
		case "airport":
			lb.level, lb.rank = levelTransit, 120
		default:
			lb.level, lb.rank = levelNature, 40
		}
	case "sea":
		lb.level, lb.rank = levelWater, 900
	case "bay", "strait", "cape":
		lb.level, lb.rank = levelWater, 70
	case "island":
		lb.level, lb.rank = levelNature, 95
	case "peak", "saddle":
		if z < PeakNameZoom || name == "" && z < PeakHeightZoom {
			return lb, false
		}
		if e, ok := f.num("ele"); ok {
			lb.name = strings.TrimSpace(name + " " + strconv.Itoa(int(e)))
		}
		lb.level, lb.rank, lb.mark = levelPeak, 85, PeakPx/2
	case "station", "metro":
		lb.level, lb.rank, lb.mark = levelTransit, 150, StationPx/2
	case "halt":
		lb.level, lb.rank, lb.mark = levelTransit, 60, HaltPx/2
		if z < HaltNameZoom {
			return lb, false
		}
	case "tram_stop":
		lb.level, lb.rank, lb.mark = levelTransit, 20, StopPx/2
		if z < TramStopZoom {
			return lb, false
		}
	default:
		return lb, false
	}
	return lb, lb.name != ""
}

// Города, посёлки, сёла до зума PlaceDotZoom — точкой радиуса PlaceDot
// (пиксели), подпись — под ней; крупнее — подпись на самом месте.
const (
	PlaceDotZoom = 10
	PlaceDot     = 2.5
)

// placeLabelOf — подпись места из слоя places; false — без имени или
// ещё не видна на зуме z.
func placeLabelOf(f feature, z int) (placeLabel, bool) {
	name := f.str("name")
	if f.typ != geomPoint || name == "" {
		return placeLabel{}, false
	}
	if mz, ok := f.num("min_zoom"); ok && float64(z) < mz {
		return placeLabel{}, false
	}
	lb := placeLabel{name: name, level: levelDistrict, rank: 100}
	switch f.str("kind") {
	case "country", "region":
		lb.level, lb.rank = levelCity, 1000
	case "locality":
		switch f.str("kind_detail") {
		case "city":
			lb.level, lb.rank = levelCity, 500
		case "town":
			lb.level, lb.rank = levelTown, 300
		default:
			lb.level, lb.rank = levelTown, 200
		}
	case "macrohood":
		lb.rank = 110
	}
	if pr, ok := f.num("population_rank"); ok {
		lb.rank += int(pr)
	}
	if z <= PlaceDotZoom && f.str("kind") == "locality" { // точка — где именно место
		lb.mark = PlaceDot
	}
	return lb, true
}

// streetClass — с какого зума подписывать дорогу и её значимость; 0 —
// не подписывать (железные дороги).
func streetClass(f feature) (minZoom, rank int) {
	switch f.str("kind") {
	case "highway":
		return StreetMajorZoom, 80
	case "major_road":
		return StreetMajorZoom, 70
	case "minor_road":
		if f.str("kind_detail") == "service" {
			return StreetPathZoom, 40
		}
		return StreetZoom, 60
	case "other", "path":
		return StreetPathZoom, 30
	}
	return 0, 0
}

// straightRun — самый длинный почти прямой кусок линии (поворот внутри не
// больше MaxBend): его середина, наклон (буквы не вверх ногами) и длина.
func straightRun(pts [][2]float64) (x, y, angle, length float64) {
	dir := func(a, b [2]float64) float64 { return math.Atan2(b[1]-a[1], b[0]-a[0]) }
	for i := 0; i+1 < len(pts); i++ {
		a0 := dir(pts[i], pts[i+1])
		j := i + 1
		for j+1 < len(pts) && angleDiff(dir(pts[j], pts[j+1]), a0) <= MaxBend {
			j++
		}
		a, b := pts[i], pts[j]
		if n := math.Hypot(b[0]-a[0], b[1]-a[1]); n > length {
			x, y, angle, length = (a[0]+b[0])/2, (a[1]+b[1])/2, upright(dir(a, b)), n
		}
	}
	return
}

// angleDiff — разница направлений a и b, 0…π.
func angleDiff(a, b float64) float64 {
	d := math.Mod(math.Abs(a-b), 2*math.Pi)
	return min(d, 2*math.Pi-d)
}

// upright — наклон текста вдоль направления a так, чтобы буквы не
// стояли вверх ногами: −π/2 < a ≤ π/2.
func upright(a float64) float64 {
	for a > math.Pi/2 {
		a -= math.Pi
	}
	for a <= -math.Pi/2 {
		a += math.Pi
	}
	return a
}

// box — повёрнутый прямоугольник: центр, половины ширины и высоты, наклон.
type box struct{ cx, cy, hw, hh, a float64 }

// overlaps — пересекаются ли прямоугольники (теорема о разделяющей оси).
func (p box) overlaps(q box) bool {
	if math.Hypot(p.cx-q.cx, p.cy-q.cy) > math.Hypot(p.hw, p.hh)+math.Hypot(q.hw, q.hh) {
		return false
	}
	for _, a := range []float64{p.a, p.a + math.Pi/2, q.a, q.a + math.Pi/2} {
		ux, uy := math.Cos(a), math.Sin(a)
		reach := func(b box) float64 {
			return b.hw*math.Abs(math.Cos(b.a)*ux+math.Sin(b.a)*uy) + b.hh*math.Abs(-math.Sin(b.a)*ux+math.Cos(b.a)*uy)
		}
		if math.Abs((q.cx-p.cx)*ux+(q.cy-p.cy)*uy) > reach(p)+reach(q) {
			return false
		}
	}
	return true
}

// drawnLabel — подпись на месте: текст, уровень и где (центр в пикселях
// кадра, наклон).
type drawnLabel struct {
	text  string
	fg    color.Color // свой цвет; nil — цвет уровня
	level int
	at    box
	dot   float64 // радиус точки-места над подписью (города на мелком зуме); 0 — без
	dx    float64 // где точка: центр
	dy    float64
}

// layoutLabels — где встанут подписи вида v на картинке w×h с клеткой
// высотой ch: важные первыми, без наложений на поставленные и на busy
// (прицел, подпись OSM). show — какие группы включены, labels — подписи
// показанного тайла (nil — нет).
func layoutLabels(v view, w, h, ch int, show [nNames]bool, busy []box, labels func(tileKey) []placeLabel) []drawnLabel {
	cx, cy := project(v.Lat, v.Lon, v.Zoom)
	x0, y0 := cx-float64(w)/2, cy-float64(h)/2
	world := worldSize(v.Zoom)
	type cand struct {
		placeLabel
		px, py float64
	}
	var cs []cand
	for _, k := range visibleTiles(v, float64(w), float64(h)) {
		for _, lb := range labels(k) {
			if !show[levelGroup[lb.level]] {
				continue
			}
			px := math.Mod(float64(k.x*TileSize)+lb.x-x0, world) // через линию перемены дат
			if px < 0 {
				px += world
			}
			if px > float64(w)+TileSize {
				px -= world
			}
			cs = append(cs, cand{lb, px, float64(k.y*TileSize) + lb.y - y0})
		}
	}
	sort.SliceStable(cs, func(i, j int) bool {
		if cs[i].rank != cs[j].rank {
			return cs[i].rank > cs[j].rank
		}
		return cs[i].name < cs[j].name // один порядок при любом порядке тайлов
	})
	labelMu.Lock()
	defer labelMu.Unlock()
	placed := append([]box(nil), busy...)
	var out []drawnLabel
	repeats := map[repeatKey][]box{} // одна улица, река, трасса — не слишком часто
	for _, c := range cs {
		face := labelFace(c.level, ch)
		if face == nil {
			break
		}
		tw := float64(font.MeasureString(face, c.name)) / 64
		m := face.Metrics()
		th := float64(m.Ascent+m.Descent) / 64
		if c.room > 0 && tw+th > c.room {
			continue // не влезает вдоль дороги или реки
		}
		b := box{c.px, c.py, tw/2 + 2, th/2 + 1, c.angle}
		if c.level == levelRoute { // табличка — с полями
			b.hw, b.hh = tw/2+RoutePad+1, th/2+2
		}
		switch { // от значка: > 0 — под ним, < 0 — над ним
		case c.mark > 0:
			b.cy += c.mark + b.hh + 1
		case c.mark < 0:
			b.cy += c.mark - b.hh - 1
		}
		// Целиком на картинке (по описанному прямоугольнику).
		ex := b.hw*math.Abs(math.Cos(b.a)) + b.hh*math.Abs(math.Sin(b.a))
		ey := b.hw*math.Abs(math.Sin(b.a)) + b.hh*math.Abs(math.Cos(b.a))
		if b.cx-ex < 0 || b.cy-ey < 0 || b.cx+ex > float64(w) || b.cy+ey > float64(h) {
			continue
		}
		free := true
		for _, p := range placed {
			if p.overlaps(b) {
				free = false
				break
			}
		}
		key := repeatKey{c.level, c.name}
		if gap := repeatGap[c.level]; gap > 0 {
			for _, p := range repeats[key] {
				if math.Hypot(p.cx-b.cx, p.cy-b.cy) < gap*max(b.hw, 20) {
					free = false
				}
			}
		}
		if !free {
			continue
		}
		placed = append(placed, b)
		if repeatGap[c.level] > 0 {
			repeats[key] = append(repeats[key], b)
		}
		d := drawnLabel{text: c.name, level: c.level, at: b, fg: c.fg}
		if c.mark > 0 && (c.level == levelCity || c.level == levelTown) {
			d.dot, d.dx, d.dy = c.mark, c.px, c.py
		}
		out = append(out, d)
	}
	return out
}

// repeatKey — подпись, которая повторяется вдоль линии: уровень и текст.
type repeatKey struct {
	level int
	text  string
}

// repeatGap — подписи уровня с одним текстом — не ближе стольких своих
// полуширин (не меньше 20 пикселей); 0 — без ограничения.
var repeatGap = map[int]float64{levelStreet: 6, levelWater: 10, levelRoute: 14}

// RoutePad — поле таблички номера трассы слева и справа от букв.
const RoutePad = 3

// labelMu — лица шрифта и кеш картинок подписей нельзя трогать из двух
// горутин сразу.
var labelMu sync.Mutex

// labelFace — шрифт уровня level при клетке высотой ch.
func labelFace(level, ch int) font.Face {
	return theme.TermFace(labelBold[level], math.Round(float64(ch)*labelScale[level]))
}

// spriteKey — картинка подписи: текст, шрифт и цвета.
type spriteKey struct {
	text     string
	bold     bool
	px       float64
	fg, halo color.RGBA
}

// MaxSprites — сколько картинок подписей держать (потом кеш с нуля).
const MaxSprites = 4000

var sprites = map[spriteKey]*image.NRGBA{}

// sprite — картинка подписи: буквы цвета fg с обводкой halo, ровно,
// посередине картинки. labelMu должен быть взят.
func sprite(text string, level, ch int, fg, halo color.Color) *image.NRGBA {
	rgba := func(c color.Color) color.RGBA { return color.RGBAModel.Convert(c).(color.RGBA) }
	k := spriteKey{text, labelBold[level], math.Round(float64(ch) * labelScale[level]), rgba(fg), rgba(halo)}
	if s, ok := sprites[k]; ok {
		return s
	}
	face := labelFace(level, ch)
	if face == nil {
		return nil
	}
	return buildSprite(k, face, text)
}

// FixedTextMax — крупный текст (×N или на местности) не крупнее, пиксели:
// дальше он перестаёт расти (картинка и обводка — память и время).
const FixedTextMax = 512

// fixedSprite — подпись text высотой px (фиксированный размер на
// местности), жирная, цвета fg с обводкой halo. Сама берёт замок.
func fixedSprite(text string, px float64, fg, halo color.Color) *image.NRGBA {
	labelMu.Lock()
	defer labelMu.Unlock()
	rgba := func(c color.Color) color.RGBA { return color.RGBAModel.Convert(c).(color.RGBA) }
	k := spriteKey{text, true, math.Round(min(px, FixedTextMax)), rgba(fg), rgba(halo)}
	if s, ok := sprites[k]; ok {
		return s
	}
	face := theme.TermFace(true, k.px)
	if face == nil {
		return nil
	}
	return buildSprite(k, face, text)
}

// buildSprite — картинка подписи по ключу k шрифтом face; кладётся в
// кеш. labelMu должен быть взят.
func buildSprite(k spriteKey, face font.Face, text string) *image.NRGBA {
	r := min(max(1, int(math.Round(k.px/10))), 3) // толщина обводки (крупным хватит трёх)
	pad := r + 1
	m := face.Metrics()
	tw := font.MeasureString(face, text).Ceil()
	w, h := tw+2*pad, (m.Ascent+m.Descent).Ceil()+2*pad
	mask := image.NewAlpha(image.Rect(0, 0, w, h))
	d := font.Drawer{Dst: mask, Src: image.Opaque, Face: face, Dot: fixed.P(pad, pad+m.Ascent.Ceil())}
	d.DrawString(text)
	// Обводка — буквы, раздутые на r во все стороны.
	ring := image.NewAlpha(mask.Rect)
	for y := range h {
		for x := range w {
			var a uint8
			for dy := -r; dy <= r && a < 255; dy++ {
				for dx := -r; dx <= r; dx++ {
					if dx*dx+dy*dy > r*r+r || x+dx < 0 || y+dy < 0 || x+dx >= w || y+dy >= h {
						continue
					}
					a = max(a, mask.Pix[(y+dy)*mask.Stride+x+dx])
				}
			}
			ring.Pix[y*ring.Stride+x] = a
		}
	}
	img := image.NewNRGBA(mask.Rect)
	f, o := k.fg, k.halo
	for i := range w * h {
		at, ah := float64(mask.Pix[i])/255, float64(ring.Pix[i])/255
		a := at + ah*(1-at)
		if a == 0 {
			continue
		}
		mix := func(c1, c2 uint8) uint8 { return uint8(math.Round((float64(c1)*at + float64(c2)*ah*(1-at)) / a)) }
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2], img.Pix[i*4+3] =
			mix(f.R, o.R), mix(f.G, o.G), mix(f.B, o.B), uint8(math.Round(a*255))
	}
	if len(sprites) >= MaxSprites {
		clear(sprites)
	}
	sprites[k] = img
	return img
}

// drawLabels — подписи ls на картинку img.
func drawLabels(img *image.NRGBA, st theme.Styles, ch int, ls []drawnLabel) {
	labelMu.Lock()
	defer labelMu.Unlock()
	for _, l := range ls {
		if l.dot > 0 {
			placeDot(img, l, st.Map.Label[l.level], st.Map.LabelHalo)
		}
		if l.level == levelRoute {
			drawShield(img, st, ch, l)
			continue
		}
		fg := l.fg
		if fg == nil {
			fg = st.Map.Label[l.level]
		}
		drawSprite(img, sprite(l.text, l.level, ch, fg, st.Map.LabelHalo), l.at)
	}
}

// placeDot — точка места: кружок цвета подписи с тонкой обводкой.
func placeDot(img *image.NRGBA, l drawnLabel, c, halo color.Color) {
	for _, d := range []struct {
		r float64
		c color.Color
	}{{l.dot + 1, halo}, {l.dot, c}} {
		r := int(math.Ceil(d.r))
		for y := -r; y <= r; y++ {
			for x := -r; x <= r; x++ {
				if a := d.r + 0.5 - math.Hypot(float64(x), float64(y)); a > 0 {
					px, py := int(math.Round(l.dx))+x, int(math.Round(l.dy))+y
					if image.Pt(px, py).In(img.Rect) {
						blend(img, px, py, d.c, min(a, 1))
					}
				}
			}
		}
	}
}

// blend — пиксель img цветом c с долей a.
func blend(img *image.NRGBA, x, y int, c color.Color, a float64) {
	o := img.NRGBAAt(x, y)
	n := color.NRGBAModel.Convert(c).(color.NRGBA)
	mix := func(p, q uint8) uint8 { return uint8(math.Round(float64(p)*(1-a) + float64(q)*a)) }
	img.SetNRGBA(x, y, color.NRGBA{mix(o.R, n.R), mix(o.G, n.G), mix(o.B, n.B), max(o.A, uint8(a*255))})
}

// drawShield — табличка номера трассы: рамка, заливка, буквы без обводки.
func drawShield(img *image.NRGBA, st theme.Styles, ch int, l drawnLabel) {
	b := l.at
	x0, y0 := int(math.Round(b.cx-b.hw)), int(math.Round(b.cy-b.hh))
	x1, y1 := int(math.Round(b.cx+b.hw)), int(math.Round(b.cy+b.hh))
	fill(img, x0, y0, x1, y1, st.Map.RouteEdge)
	fill(img, x0+1, y0+1, x1-1, y1-1, st.Map.RouteFill)
	drawSprite(img, sprite(l.text, l.level, ch, st.Map.Label[l.level], st.Map.RouteFill), b)
}

// drawSprite — картинку подписи s центром в b.cx, b.cy, с наклоном b.a.
func drawSprite(img *image.NRGBA, s *image.NRGBA, b box) {
	if s == nil {
		return
	}
	sw, sh := float64(s.Rect.Dx()), float64(s.Rect.Dy())
	if b.a == 0 { // ровно — пиксель в пиксель, без размытия
		at := image.Pt(int(math.Round(b.cx-sw/2)), int(math.Round(b.cy-sh/2)))
		draw.Draw(img, s.Rect.Add(at), s, image.Point{}, draw.Over)
		return
	}
	cos, sin := math.Cos(b.a), math.Sin(b.a)
	// Точка картинки (u, v) → кадр: поворот вокруг её середины и сдвиг в b.
	tx := b.cx - cos*sw/2 + sin*sh/2
	ty := b.cy - sin*sw/2 - cos*sh/2
	xdraw.BiLinear.Transform(img, f64.Aff3{cos, -sin, tx, sin, cos, ty}, s, s.Rect, xdraw.Over, nil)
}

// attributionBox — где подпись OSM (внизу справа картинки w×h).
func attributionBox(w, h, ch int, text string) (box, bool) {
	labelMu.Lock()
	defer labelMu.Unlock()
	face := labelFace(levelHouse, ch)
	if face == nil {
		return box{}, false
	}
	tw := float64(font.MeasureString(face, text)) / 64
	m := face.Metrics()
	th := float64(m.Ascent+m.Descent) / 64
	b := box{float64(w) - tw/2 - 6, float64(h) - th/2 - 3, tw/2 + 2, th/2 + 1, 0}
	return b, tw+12 <= float64(w)
}

// drawAttribution — подпись источника в углу (правила OSM и Esri: видна,
// не спрятана).
func drawAttribution(img *image.NRGBA, st theme.Styles, ch int, b box, text string) {
	labelMu.Lock()
	defer labelMu.Unlock()
	drawSprite(img, sprite(text, levelHouse, ch, st.Gray[2], st.Map.LabelHalo), b)
}
