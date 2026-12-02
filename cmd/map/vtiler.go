package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
)

// Нарезка объектов карты (osmconv.go) на векторные тайлы MVT и запись их
// в файл PMTiles — того же вида, что читает vecsource.go.
//
// Для каждого зума от 0 до MaxDataZoom: объекты, видные на этом зуме,
// упрощаются (Дуглас — Пейкер, до SimplifyPx пикселя), режутся по
// тайлам с полем TileBuffer и складываются в слои тайла. Тайлы пишутся
// для всей области (cover): пустой тайл внутри области — это «здесь
// ничего нет», а не «рисуй растровый».

const (
	TileExtent = 4096 // координаты внутри тайла MVT
	TileBuffer = 64   // поле вокруг тайла, в его координатах: линии не обрываются на краю
	SimplifyPx = 0.4  // допуск упрощения, в пикселях тайла 256
	StripTiles = 64   // ширина полосы нарезки, в тайлах
)

// coverFunc — тайл z/x/y внутри области.
type coverFunc func(z, x, y int) bool

// tileFeat — объект в тайле: части в координатах тайла.
type tileFeat struct {
	f     *vfeat
	parts [][][2]int32
}

// tileWriter — запись тайлов прямо в файл PMTiles (временный рядом с
// итоговым): место под заголовок и корневой каталог — в начале, данные —
// по мере готовности, в конце — метаданные и листовые каталоги, потом
// заголовок и корневой каталог на своё место. В памяти — только записи
// каталога.
type tileWriter struct {
	f    *os.File
	path string
	at   uint64 // данных записано
	es   []pmEntry
	same map[string]pmEntry // маленькие одинаковые тайлы (пустые) — один раз
	n    int                // разных тайлов
	err  error
	// maxZoom — самый крупный зум в файле (по умолчанию MaxDataZoom).
	maxZoom int
}

// SameMax — тайлы не больше стольких байт ищутся среди уже записанных.
const SameMax = 128

func newTileWriter(path string) (*tileWriter, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return nil, err
	}
	return &tileWriter{f: f, path: path, same: map[string]pmEntry{}}, nil
}

// put — тайл id (сжатый MVT).
func (w *tileWriter) put(t tileData) {
	if w.err != nil {
		return
	}
	if len(t.data) <= SameMax {
		if e, ok := w.same[string(t.data)]; ok {
			w.es = append(w.es, pmEntry{tileID: t.id, offset: e.offset, length: e.length, runLength: 1})
			return
		}
	}
	e := pmEntry{tileID: t.id, offset: w.at, length: uint64(len(t.data)), runLength: 1}
	if _, err := w.f.WriteAt(t.data, int64(pmDataOff+w.at)); err != nil {
		w.err = err
		return
	}
	w.at += e.length
	w.n++
	if len(t.data) <= SameMax {
		w.same[string(t.data)] = e
	}
	w.es = append(w.es, e)
}

// pmDataOff — где в файле начинаются данные: после заголовка и корневого
// каталога (они — в первых 16 КБ, так велит формат).
const pmDataOff = pmHeaderLen + RootMax

// finishFailed — бросить файл (перевод не удался).
func (w *tileWriter) finishFailed() {
	w.f.Close()
	os.Remove(w.f.Name())
}

// finish — каталоги и заголовок, файл — на место (box — охват: запад, юг,
// восток, север; poly — контур области, он кладётся в метаданные; ver —
// версия тайлов, TilesVersion или WorldVersion).
func (w *tileWriter) finish(box [4]float64, poly polygon, ver int) error {
	defer os.Remove(w.f.Name())
	defer w.f.Close()
	if w.err != nil {
		return w.err
	}
	sort.Slice(w.es, func(i, j int) bool { return w.es[i].tileID < w.es[j].tileID })
	var es []pmEntry
	for _, e := range w.es {
		if n := len(es); n > 0 && es[n-1].offset == e.offset && es[n-1].tileID+uint64(es[n-1].runLength) == e.tileID {
			es[n-1].runLength++
			continue
		}
		es = append(es, e)
	}
	root, leaves := buildDirs(es)
	meta := gzipBytes(tilesMeta(poly, ver))
	l := pmLayout{
		rootOff: pmHeaderLen, rootLen: uint64(len(root)),
		dataOff: pmDataOff, dataLen: w.at,
	}
	l.metaOff, l.metaLen = l.dataOff+l.dataLen, uint64(len(meta))
	l.leafOff, l.leafLen = l.metaOff+l.metaLen, uint64(len(leaves))
	maxZ := w.maxZoom
	if maxZ == 0 {
		maxZ = MaxDataZoom
	}
	head := pmHeaderLayout(l, es, w.n, false, pmCompGzip, 1, maxZ, box)
	for _, part := range []struct {
		off uint64
		b   []byte
	}{{0, head}, {l.rootOff, root}, {l.metaOff, meta}, {l.leafOff, leaves}} {
		if _, err := w.f.WriteAt(part.b, int64(part.off)); err != nil {
			return err
		}
	}
	if err := w.f.Chmod(0o644); err != nil {
		return err
	}
	if err := w.f.Close(); err != nil {
		return err
	}
	return os.Rename(w.f.Name(), w.path)
}

// writeZooms — тайлы зумов z0…z1 из объектов feats в столбцах полосы st
// (доли мира), внутри области cover с охватом box.
func writeZooms(ctx context.Context, w *tileWriter, feats []vfeat, z0, z1 int, st strip, cover coverFunc, box [4]float64) error {
	for z := z0; z <= z1; z++ {
		n := float64(int(1) << z)
		x0, y0, x1, y1 := lonLatTiles(box, z)
		x0 = max(x0, int(math.Floor(st.x0*n)))
		x1 = min(x1, int(math.Ceil(st.x1*n))-1)
		// Крупные зумы — полосками по StripTiles столбцов: в памяти —
		// объекты одной полоски.
		for sx := x0; sx <= x1; sx += StripTiles {
			if err := ctx.Err(); err != nil {
				return err
			}
			sx1 := min(sx+StripTiles-1, x1)
			byTile := cutZoom(feats, z, sx, sx1)
			// Тайлы области: с объектами и пустые.
			keys := map[[2]int]bool{}
			for k := range byTile {
				if k[1] >= y0 && k[1] <= y1 && cover(z, k[0], k[1]) {
					keys[k] = true
				}
			}
			for x := sx; x <= sx1; x++ {
				for y := y0; y <= y1; y++ {
					if cover(z, x, y) {
						keys[[2]int{x, y}] = true
					}
				}
			}
			for _, t := range encodeTiles(z, keys, byTile) {
				w.put(t)
			}
		}
	}
	return w.err
}

// tileData — готовый тайл: номер и сжатый MVT.
type tileData struct {
	id   uint64
	data []byte
}

// encodeTiles — тайлы keys зума z из объектов byTile; кодирование и
// сжатие — параллельно.
func encodeTiles(z int, keys map[[2]int]bool, byTile map[[2]int][]tileFeat) []tileData {
	ks := make([][2]int, 0, len(keys))
	for k := range keys {
		ks = append(ks, k)
	}
	out := make([]tileData, len(ks))
	var wg sync.WaitGroup
	next := make(chan int)
	for range runtime.NumCPU() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				k := ks[i]
				out[i] = tileData{zxyToID(z, k[0], k[1]), gzipFast(encodeMVT(byTile[k]))}
			}
		}()
	}
	for i := range ks {
		next <- i
	}
	close(next)
	wg.Wait()
	return out
}

// gzipFast — сжатие тайла (быстрое: тайлов много).
func gzipFast(b []byte) []byte {
	var buf bytes.Buffer
	w, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

// lonLatTiles — тайлы зума z, которые накрывает box (долготы и широты:
// запад, юг, восток, север).
func lonLatTiles(box [4]float64, z int) (x0, y0, x1, y1 int) {
	ax, ay := project(box[3], box[0], z)
	bx, by := project(box[1], box[2], z)
	n := 1<<z - 1
	c := func(v float64) int { return min(max(int(v/TileSize), 0), n) }
	return c(ax), c(ay), c(bx), c(by)
}

// cutZoom — объекты зума z по тайлам столбцов x0…x1.
func cutZoom(feats []vfeat, z, x0, x1 int) map[[2]int][]tileFeat {
	n := float64(int(1) << z)
	tol := 0.0
	if z < MaxDataZoom {
		tol = SimplifyPx / (TileSize * n)
	}
	buf := float64(TileBuffer) / TileExtent / n // поле в долях мира
	out := map[[2]int][]tileFeat{}
	for i := range feats {
		f := &feats[i]
		if f.minZoom > z || int(math.Floor((f.box[2]+buf)*n)) < x0 || int(math.Floor((f.box[0]-buf)*n)) > x1 {
			continue
		}
		parts := f.parts
		if tol > 0 && f.typ != geomPoint {
			parts = simplifyParts(f, tol)
			if len(parts) == 0 {
				continue
			}
		}
		tx0, ty0 := int(math.Floor((f.box[0]-buf)*n)), int(math.Floor((f.box[1]-buf)*n))
		tx1, ty1 := int(math.Floor((f.box[2]+buf)*n)), int(math.Floor((f.box[3]+buf)*n))
		if f.typ != geomPoint && (tx1-tx0+1)*(ty1-ty0+1) > QuadTiles && pointCount(parts) > QuadPoints {
			// Большой объект на многие тайлы — делением на четвертинки.
			size := 1
			for size < max(tx1-tx0+1, ty1-ty0+1) {
				size *= 2
			}
			quadClip(f, parts, z, tx0, ty0, size, x0, x1, out)
			continue
		}
		for tx := max(tx0, x0, 0); tx <= min(tx1, x1, int(n)-1); tx++ {
			for ty := max(ty0, 0); ty <= min(ty1, int(n)-1); ty++ {
				if tp := clipToTile(f.typ, parts, z, tx, ty); len(tp) > 0 {
					k := [2]int{tx, ty}
					out[k] = append(out[k], tileFeat{f, tp})
				}
			}
		}
	}
	return out
}

// Деление на четвертинки — для объектов больше QuadTiles тайлов и
// QuadPoints точек: иначе каждый тайл обрезал бы объект целиком.
const (
	QuadTiles  = 16
	QuadPoints = 256
)

// pointCount — точек во всех частях.
func pointCount(parts [][]wpt) int {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	return n
}

// quadClip — части объекта f в тайлах квадрата size×size тайлов зума z
// с углом bx, by (только столбцы x0…x1): квадрат обрезает части, потом
// делится на четыре, пока не останется тайл.
func quadClip(f *vfeat, parts [][]wpt, z, bx, by, size, x0, x1 int, out map[[2]int][]tileFeat) {
	n := int(1) << z
	if bx > x1 || bx+size-1 < x0 || bx >= n || by >= n || bx+size <= 0 || by+size <= 0 {
		return
	}
	parts = clipBlock(f.typ, parts, z, bx, by, size)
	if len(parts) == 0 {
		return
	}
	if size == 1 {
		if bx >= 0 && by >= 0 {
			if tp := clipToTile(f.typ, parts, z, bx, by); len(tp) > 0 {
				k := [2]int{bx, by}
				out[k] = append(out[k], tileFeat{f, tp})
			}
		}
		return
	}
	h := size / 2
	for _, d := range [][2]int{{0, 0}, {h, 0}, {0, h}, {h, h}} {
		quadClip(f, parts, z, bx+d[0], by+d[1], h, x0, x1, out)
	}
}

// clipBlock — части, обрезанные квадратом size×size тайлов зума z с углом
// bx, by (с полем тайла), в долях мира. Обход колец сохраняется; дыры без
// своего внешнего кольца выпадают.
func clipBlock(typ geomType, parts [][]wpt, z, bx, by, size int) [][]wpt {
	n := float64(int(1) << z)
	scale := TileExtent * n // доли мира → координаты тайла
	ox, oy := float64(bx)*TileExtent, float64(by)*TileExtent
	lo, hi := -float64(TileBuffer), float64(size*TileExtent+TileBuffer)
	back := func(ps [][2]float64) []wpt {
		out := make([]wpt, len(ps))
		for i, q := range ps {
			out[i] = wpt{(q[0] + ox) / scale, (q[1] + oy) / scale}
		}
		return out
	}
	var out [][]wpt
	outerKept := false
	for _, p := range parts {
		ps := make([][2]float64, len(p))
		for i, q := range p {
			ps[i] = [2]float64{q.X*scale - ox, q.Y*scale - oy}
		}
		if typ == geomLine {
			for _, l := range clipLine(ps, lo, hi) {
				out = append(out, back(l))
			}
			continue
		}
		outer := ringArea(p) > 0
		r := clipRing(ps, lo, hi)
		if len(r) < 3 {
			if outer {
				outerKept = false
			}
			continue
		}
		if outer {
			outerKept = true
		} else if !outerKept {
			continue
		}
		ring := back(r)
		out = append(out, append(ring, ring[0]))
	}
	return out
}

// simplifyParts — части объекта, упрощённые с допуском tol; кольца, от
// которых ничего не осталось, пропадают (вместе с дырами внешнего).
func simplifyParts(f *vfeat, tol float64) [][]wpt {
	var out [][]wpt
	dropHoles := false
	for _, p := range f.parts {
		s := simplify(p, tol)
		if f.typ == geomPolygon {
			outer := ringArea(p) > 0
			if !outer && dropHoles {
				continue
			}
			if len(s) < 4 || math.Abs(ringArea(s)) < tol*tol {
				dropHoles = dropHoles || outer
				continue
			}
			if outer {
				dropHoles = false
			}
			// Упрощённое кольцо может вывернуться (маленькая дыра — в
			// «внешнее»): роль у него — прежняя.
			s = orient(s, outer)
		} else if len(s) < 2 {
			continue
		}
		out = append(out, s)
	}
	return out
}

// simplify — линия Дугласа — Пейкера: точки, отходящие от прямой меньше
// чем на tol, выбрасываются. Концы остаются.
func simplify(p []wpt, tol float64) []wpt {
	if len(p) < 3 {
		return p
	}
	keep := make([]bool, len(p))
	keep[0], keep[len(p)-1] = true, true
	stack := [][2]int{{0, len(p) - 1}}
	for len(stack) > 0 {
		s := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		a, b := p[s[0]], p[s[1]]
		far, at := -1.0, -1
		for i := s[0] + 1; i < s[1]; i++ {
			if d := segDist(p[i], a, b); d > far {
				far, at = d, i
			}
		}
		if far > tol {
			keep[at] = true
			stack = append(stack, [2]int{s[0], at}, [2]int{at, s[1]})
		}
	}
	out := make([]wpt, 0, len(p))
	for i, k := range keep {
		if k {
			out = append(out, p[i])
		}
	}
	return out
}

// segDist — расстояние от точки p до отрезка a–b.
func segDist(p, a, b wpt) float64 {
	dx, dy := b.X-a.X, b.Y-a.Y
	l := dx*dx + dy*dy
	if l == 0 {
		return math.Hypot(p.X-a.X, p.Y-a.Y)
	}
	t := min(max(((p.X-a.X)*dx+(p.Y-a.Y)*dy)/l, 0), 1)
	return math.Hypot(p.X-a.X-t*dx, p.Y-a.Y-t*dy)
}

// clipToTile — части объекта внутри тайла z/x/y (с полем), в координатах
// тайла.
func clipToTile(typ geomType, parts [][]wpt, z, tx, ty int) [][][2]int32 {
	n := float64(int(1) << z)
	scale := TileExtent * n
	ox, oy := float64(tx)*TileExtent, float64(ty)*TileExtent
	lo, hi := -float64(TileBuffer), float64(TileExtent+TileBuffer)
	loc := func(p wpt) [2]float64 { return [2]float64{p.X*scale - ox, p.Y*scale - oy} }
	round := func(ps [][2]float64) [][2]int32 {
		out := make([][2]int32, 0, len(ps))
		for _, q := range ps {
			v := [2]int32{int32(math.Round(q[0])), int32(math.Round(q[1]))}
			if len(out) == 0 || out[len(out)-1] != v {
				out = append(out, v)
			}
		}
		return out
	}
	var out [][][2]int32
	switch typ {
	case geomPoint:
		for _, p := range parts {
			for _, q := range p {
				v := loc(q)
				if v[0] >= 0 && v[1] >= 0 && v[0] < TileExtent && v[1] < TileExtent { // точка — только у своего тайла
					out = append(out, round([][2]float64{v}))
				}
			}
		}
	case geomLine:
		for _, p := range parts {
			ps := make([][2]float64, len(p))
			for i, q := range p {
				ps[i] = loc(q)
			}
			for _, l := range clipLine(ps, lo, hi) {
				if r := round(l); len(r) >= 2 {
					out = append(out, r)
				}
			}
		}
	case geomPolygon:
		outerKept := false
		for _, p := range parts {
			ps := make([][2]float64, len(p))
			for i, q := range p {
				ps[i] = loc(q)
			}
			outer := ringArea(p) > 0
			r := round(clipRing(ps, lo, hi))
			if len(r) > 0 && r[0] != r[len(r)-1] {
				r = append(r, r[0])
			}
			if len(r) < 4 {
				if outer {
					outerKept = false
				}
				continue
			}
			if outer {
				outerKept = true
			} else if !outerKept {
				continue // дыра без своего внешнего кольца
			}
			out = append(out, r)
		}
	}
	return out
}

// clipLine — линия, обрезанная квадратом lo…hi (может распасться на куски).
func clipLine(ps [][2]float64, lo, hi float64) [][][2]float64 {
	var out [][][2]float64
	var cur [][2]float64
	for i := 0; i+1 < len(ps); i++ {
		a, b, ok := clipSeg(ps[i], ps[i+1], lo, hi)
		if !ok {
			if len(cur) > 1 {
				out = append(out, cur)
			}
			cur = nil
			continue
		}
		if len(cur) == 0 || cur[len(cur)-1] != a {
			if len(cur) > 1 {
				out = append(out, cur)
			}
			cur = [][2]float64{a}
		}
		cur = append(cur, b)
	}
	if len(cur) > 1 {
		out = append(out, cur)
	}
	return out
}

// clipSeg — отрезок a–b внутри квадрата lo…hi (Лян — Барски).
func clipSeg(a, b [2]float64, lo, hi float64) ([2]float64, [2]float64, bool) {
	t0, t1 := 0.0, 1.0
	d := [2]float64{b[0] - a[0], b[1] - a[1]}
	for k := range 2 {
		for _, e := range [2]struct{ p, q float64 }{{-d[k], a[k] - lo}, {d[k], hi - a[k]}} {
			if e.p == 0 {
				if e.q < 0 {
					return a, b, false
				}
				continue
			}
			r := e.q / e.p
			if e.p < 0 {
				t0 = max(t0, r)
			} else {
				t1 = min(t1, r)
			}
		}
	}
	if t0 > t1 {
		return a, b, false
	}
	at := func(t float64) [2]float64 { return [2]float64{a[0] + t*d[0], a[1] + t*d[1]} }
	return at(t0), at(t1), true
}

// clipRing — кольцо, обрезанное квадратом lo…hi (Сазерленд — Ходжмен):
// сторона обхода сохраняется.
func clipRing(ps [][2]float64, lo, hi float64) [][2]float64 {
	type edge struct {
		in  func(p [2]float64) bool
		cut func(a, b [2]float64) [2]float64
	}
	cutAt := func(k int, v float64) func(a, b [2]float64) [2]float64 {
		return func(a, b [2]float64) [2]float64 {
			t := (v - a[k]) / (b[k] - a[k])
			return [2]float64{a[0] + t*(b[0]-a[0]), a[1] + t*(b[1]-a[1])}
		}
	}
	edges := []edge{
		{func(p [2]float64) bool { return p[0] >= lo }, cutAt(0, lo)},
		{func(p [2]float64) bool { return p[0] <= hi }, cutAt(0, hi)},
		{func(p [2]float64) bool { return p[1] >= lo }, cutAt(1, lo)},
		{func(p [2]float64) bool { return p[1] <= hi }, cutAt(1, hi)},
	}
	out := ps
	if len(out) > 1 && out[0] == out[len(out)-1] {
		out = out[:len(out)-1]
	}
	for _, e := range edges {
		in := out
		out = nil
		for i, cur := range in {
			prev := in[(i+len(in)-1)%len(in)]
			switch {
			case e.in(cur) && e.in(prev):
				out = append(out, cur)
			case e.in(cur):
				out = append(out, e.cut(prev, cur), cur)
			case e.in(prev):
				out = append(out, e.cut(prev, cur))
			}
		}
		if len(out) == 0 {
			return nil
		}
	}
	return out
}

// encodeMVT — тайл из объектов: слои по именам, у каждого свои таблицы
// ключей и значений.
func encodeMVT(fs []tileFeat) []byte {
	byLayer := map[string][]tileFeat{}
	var names []string
	for _, f := range fs {
		if byLayer[f.f.layer] == nil {
			names = append(names, f.f.layer)
		}
		byLayer[f.f.layer] = append(byLayer[f.f.layer], f)
	}
	sort.Strings(names)
	var out []byte
	for _, name := range names {
		out = pbAppendBytes(out, 3, encodeLayer(name, byLayer[name]))
	}
	return out
}

// encodeLayer — слой MVT.
func encodeLayer(name string, fs []tileFeat) []byte {
	var keys []string
	keyIdx := map[string]uint64{}
	var vals [][]byte
	valIdx := map[string]uint64{}
	var b []byte
	b = pbAppendVarint(b, 15, 2)
	b = pbAppendBytes(b, 1, []byte(name))
	for _, f := range fs {
		var tags []uint64
		ks := make([]string, 0, len(f.f.tags))
		for k := range f.f.tags {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		for _, k := range ks {
			ki, ok := keyIdx[k]
			if !ok {
				ki = uint64(len(keys))
				keyIdx[k] = ki
				keys = append(keys, k)
			}
			v := encodeValue(f.f.tags[k])
			vi, ok := valIdx[string(v)]
			if !ok {
				vi = uint64(len(vals))
				valIdx[string(v)] = vi
				vals = append(vals, v)
			}
			tags = append(tags, ki, vi)
		}
		var fb []byte
		fb = pbAppendPacked(fb, 2, tags)
		fb = pbAppendVarint(fb, 3, uint64(f.f.typ))
		fb = pbAppendPacked(fb, 4, encodeGeom(f.f.typ, f.parts))
		b = pbAppendBytes(b, 2, fb)
	}
	for _, k := range keys {
		b = pbAppendBytes(b, 3, []byte(k))
	}
	for _, v := range vals {
		b = pbAppendBytes(b, 4, v)
	}
	return pbAppendVarint(b, 5, TileExtent)
}

// encodeValue — значение тега MVT.
func encodeValue(v any) []byte {
	switch v := v.(type) {
	case string:
		return pbAppendBytes(nil, 1, []byte(v))
	case int64:
		return pbAppendVarint(nil, 6, uint64((v<<1)^(v>>63)))
	case float64:
		b := binary.AppendUvarint(nil, 3<<3|1)
		return binary.LittleEndian.AppendUint64(b, math.Float64bits(v))
	case bool:
		u := uint64(0)
		if v {
			u = 1
		}
		return pbAppendVarint(nil, 7, u)
	}
	return nil
}

// encodeGeom — команды геометрии MVT (обратное decodeGeom).
func encodeGeom(typ geomType, parts [][][2]int32) []uint64 {
	var g []uint64
	var x, y int32
	zz := func(v int32) uint64 { return uint64(uint32((v << 1) ^ (v >> 31))) }
	move := func(p [2]int32) []uint64 {
		d := []uint64{zz(p[0] - x), zz(p[1] - y)}
		x, y = p[0], p[1]
		return d
	}
	if typ == geomPoint {
		g = append(g, uint64(1|len(parts)<<3))
		for _, p := range parts {
			g = append(g, move(p[0])...)
		}
		return g
	}
	for _, p := range parts {
		pts := p
		if typ == geomPolygon {
			pts = p[:len(p)-1] // замыкает ClosePath
		}
		g = append(g, 1|1<<3)
		g = append(g, move(pts[0])...)
		g = append(g, uint64(2|(len(pts)-1)<<3))
		for _, q := range pts[1:] {
			g = append(g, move(q)...)
		}
		if typ == geomPolygon {
			g = append(g, 7|1<<3)
		}
	}
	return g
}

// Запись protobuf.
func pbAppendVarint(b []byte, num int, v uint64) []byte {
	b = binary.AppendUvarint(b, uint64(num<<3))
	return binary.AppendUvarint(b, v)
}

func pbAppendBytes(b []byte, num int, v []byte) []byte {
	b = binary.AppendUvarint(b, uint64(num<<3|2))
	b = binary.AppendUvarint(b, uint64(len(v)))
	return append(b, v...)
}

func pbAppendPacked(b []byte, num int, vs []uint64) []byte {
	var p []byte
	for _, v := range vs {
		p = binary.AppendUvarint(p, v)
	}
	return pbAppendBytes(b, num, p)
}

// TilesVersion — версия наших тайлов: растёт, когда перевод файла OSM
// начинает давать другие объекты. Области со старой версией карта
// переводит заново из сохранённого файла OSM (regions.go).
const TilesVersion = 4

// WorldVersion — то же для планеты (world.go): растёт, когда меняется
// перевод Natural Earth. Планета скачивается заново, поэтому версии
// отдельные: правка областей не заставляет качать планету.
const WorldVersion = 2

// regionMeta — наши метаданные в файле PMTiles: версия тайлов и контур
// области (для перевода заново без каталога).
type regionMeta struct {
	Tiles int            `json:"magicos_tiles"`
	Rings [][][2]float64 `json:"magicos_rings,omitempty"`
	Holes [][][2]float64 `json:"magicos_holes,omitempty"`
}

// tilesMeta — метаданные PMTiles (JSON) для области с контуром poly,
// версия тайлов ver.
func tilesMeta(poly polygon, ver int) []byte {
	b, _ := json.Marshal(struct {
		Layers []any `json:"vector_layers"`
		regionMeta
	}{[]any{}, regionMeta{ver, poly.rings, poly.holes}})
	return b
}
