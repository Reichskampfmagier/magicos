package main

import (
	"context"
	"io"
	"math"
	"slices"
	"sort"
)

// Перевод файла OSM по частям: в памяти — одна полоса карты (с запада на
// восток), а не весь файл. Так переводятся и страны целиком.
//
//  1. Обзор (scanPBF): все блоки файла один раз — что в каком блоке
//     (номера, охват узлов), сколько узлов в каждом столбце карты и
//     нужные отношения (их немного).
//  2. Полосы (splitStrips): столбцы зума splitZoom, сгруппированные так,
//     чтобы в полосе было не больше StripNodes узлов.
//  3. Полоса (convertStrip), читаются только нужные блоки:
//     a. узлы полосы (с полем) и линии, которые их задевают;
//     b. недостающие линии отношений, задетых полосой;
//     c. недостающие узлы этих линий — по номерам;
//     потом — объекты, как раньше (osmConverter).
//  4. Тайлы зумов splitZoom и крупнее режутся по полосам; мелкие зумы —
//     из объектов, видных раньше splitZoom (их немного), собранных со
//     всех полос без повторов.

// StripNodes — сколько узлов (примерно) в одной полосе: на области вроде
// Днепропетровской (6,8 млн узлов, три полосы) — около 400 МБ в пике.
var StripNodes = 3_000_000

// HistZoom — зум столбцов, по которым считаются узлы при обзоре.
const HistZoom = 12

// relInfo — нужное отношение: номер, участники-линии и теги.
type relInfo struct {
	id      int64
	members []osmMember
	tags    osmTags
}

// wayRel — линия и отношение (номер в pbfScan.rels), куда она входит.
type wayRel struct {
	way int64
	rel int
}

// pbfScan — обзор файла.
type pbfScan struct {
	blobs []blobRef
	rels  []relInfo
	byWay []wayRel    // по номеру линии
	hist  map[int]int // узлов в столбце зума HistZoom
	nodes int         // всего узлов
	coast []coastWay  // береговые линии (coast.go)
}

// scanPBF — обзор файла r размером size.
func scanPBF(ctx context.Context, r io.ReaderAt, size int64) (*pbfScan, error) {
	blobs, err := pbfIndex(r, size)
	if err != nil {
		return nil, err
	}
	s := &pbfScan{blobs: blobs, hist: map[int]int{}}
	cols := float64(int(1) << HistZoom)
	err = readBlobs(ctx, r, blobs, pbfHandler{
		node: func(_ int64, _, lon int32, _ osmTags) {
			s.hist[int((float64(lon)/1e7+180)/360*cols)]++
			s.nodes++
		},
		way: func(_ int64, refs []int64, t osmTags) {
			if t.get("natural") == "coastline" && len(refs) >= 2 {
				s.coast = append(s.coast, coastWay{append([]int64(nil), refs...)})
			}
		},
		relation: func(id int64, ms []osmMember, t osmTags) {
			if area, border := relWanted(t); area || border {
				var ws []osmMember
				for _, m := range ms {
					if m.typ == memberWay {
						ws = append(ws, m)
						s.byWay = append(s.byWay, wayRel{m.id, len(s.rels)})
					}
				}
				s.rels = append(s.rels, relInfo{id, ws, t})
			}
		},
	}, func(i int, bi blobInfo) { s.blobs[i].info = bi })
	if err != nil {
		return nil, err
	}
	sort.Slice(s.byWay, func(i, j int) bool { return s.byWay[i].way < s.byWay[j].way })
	return s, nil
}

// relsOf — отношения, куда входит линия id.
func (s *pbfScan) relsOf(id int64) []int {
	i := sort.Search(len(s.byWay), func(i int) bool { return s.byWay[i].way >= id })
	var out []int
	for ; i < len(s.byWay) && s.byWay[i].way == id; i++ {
		out = append(out, s.byWay[i].rel)
	}
	return out
}

// strip — полоса: доли мира по x, [x0, x1).
type strip struct{ x0, x1 float64 }

// splitStrips — полосы по StripNodes узлов из столбцов зума splitZoom;
// splitZoom — самый мелкий зум от 9 до HistZoom, при котором ни один
// столбец не больше StripNodes. Одна полоса — весь мир.
func (s *pbfScan) splitStrips() (strips []strip, splitZoom int) {
	if s.nodes <= StripNodes {
		return []strip{{0, 1}}, 0
	}
	for splitZoom = 9; splitZoom < HistZoom; splitZoom++ {
		big := 0
		for c, n := range s.colCounts(splitZoom) {
			_ = c
			big = max(big, n)
		}
		if big <= StripNodes {
			break
		}
	}
	counts := s.colCounts(splitZoom)
	var cols []int
	for c := range counts {
		cols = append(cols, c)
	}
	sort.Ints(cols)
	n := float64(int(1) << splitZoom)
	start, sum := cols[0], 0
	for i, c := range cols {
		if sum > 0 && sum+counts[c] > StripNodes {
			strips = append(strips, strip{float64(start) / n, float64(c) / n})
			start, sum = c, 0
		}
		sum += counts[c]
		if i == len(cols)-1 {
			strips = append(strips, strip{float64(start) / n, float64(c+1) / n})
		}
	}
	// Края — до краёв мира: узлы между столбцами без узлов не теряются.
	strips[0].x0, strips[len(strips)-1].x1 = 0, 1
	for i := 1; i < len(strips); i++ {
		strips[i].x0 = strips[i-1].x1
	}
	return strips, splitZoom
}

// colCounts — узлов в столбцах зума z (z ≤ HistZoom).
func (s *pbfScan) colCounts(z int) map[int]int {
	out := map[int]int{}
	for c, n := range s.hist {
		out[c>>(HistZoom-z)] += n
	}
	return out
}

// StripMargin — поле вокруг полосы (доли мира): линии, которые лишь
// задевают полосу краем тайла, тоже попадают в неё.
const StripMargin = 1.0 / (1 << 12)

// convertStrip — объекты полосы st (с полем) из файла r по обзору s.
func convertStrip(ctx context.Context, r io.ReaderAt, s *pbfScan, st strip) ([]vfeat, error) {
	x0, x1 := st.x0-StripMargin, st.x1+StripMargin
	lon0, lon1 := int32((x0*360-180)*1e7), int32(math.Min(x1*360-180, 180)*1e7)
	c := newConverter()
	type keptWay struct {
		id   int64
		refs []int64
		tags osmTags
	}
	var ways []keptWay
	kept := map[int64]bool{}
	touched := map[int]bool{}
	has := func(id int64) bool {
		i := sort.Search(len(c.nodeIDs), func(i int) bool { return c.nodeIDs[i] >= id })
		return i < len(c.nodeIDs) && c.nodeIDs[i] == id
	}
	// a. Узлы полосы и линии, которые их задевают.
	var pass []blobRef
	for _, b := range s.blobs {
		if b.info.ways || (b.info.nodes && b.info.east >= lon0 && b.info.west <= lon1) {
			pass = append(pass, b)
		}
	}
	waysStarted := false
	err := readBlobs(ctx, r, pass, pbfHandler{
		node: func(id int64, lat, lon int32, t osmTags) {
			if lon < lon0 || lon > lon1 {
				return
			}
			if n := len(c.nodeIDs); n > 0 && c.nodeIDs[n-1] >= id {
				c.unsorted = true
			}
			c.nodeIDs, c.nodeLat, c.nodeLon = append(c.nodeIDs, id), append(c.nodeLat, lat), append(c.nodeLon, lon)
			if t != nil {
				c.node(id, toWorld(lat, lon), t)
			}
		},
		way: func(id int64, refs []int64, t osmTags) {
			if !waysStarted {
				waysStarted = true
				c.sortNodes()
			}
			rels := s.relsOf(id)
			if (t == nil || !wayUseful(t)) && len(rels) == 0 {
				return
			}
			if !slices.ContainsFunc(refs, has) {
				return
			}
			ways = append(ways, keptWay{id, refs, t})
			kept[id] = true
			for _, ri := range rels {
				touched[ri] = true
			}
		},
	}, nil)
	if err != nil {
		return nil, err
	}
	c.sortNodes()
	// b. Недостающие линии задетых отношений.
	var needWays []int64
	for ri := range touched {
		for _, m := range s.rels[ri].members {
			c.need[m.id] = true
			if !kept[m.id] {
				needWays = append(needWays, m.id)
			}
		}
	}
	if len(needWays) > 0 {
		slices.Sort(needWays)
		needWays = slices.Compact(needWays)
		var pass []blobRef
		for _, b := range s.blobs {
			if b.info.ways && anyIn(needWays, b.info.wayMin, b.info.wayMax) {
				pass = append(pass, b)
			}
		}
		err := readBlobs(ctx, r, pass, pbfHandler{way: func(id int64, refs []int64, t osmTags) {
			if _, ok := slices.BinarySearch(needWays, id); ok && !kept[id] {
				ways = append(ways, keptWay{id, refs, t})
				kept[id] = true
			}
		}}, nil)
		if err != nil {
			return nil, err
		}
	}
	// c. Недостающие узлы.
	var needNodes []int64
	for _, w := range ways {
		for _, id := range w.refs {
			if !has(id) {
				needNodes = append(needNodes, id)
			}
		}
	}
	if len(needNodes) > 0 {
		slices.Sort(needNodes)
		needNodes = slices.Compact(needNodes)
		var pass []blobRef
		for _, b := range s.blobs {
			if b.info.nodes && anyIn(needNodes, b.info.nodeMin, b.info.nodeMax) {
				pass = append(pass, b)
			}
		}
		err := readBlobs(ctx, r, pass, pbfHandler{node: func(id int64, lat, lon int32, _ osmTags) {
			if _, ok := slices.BinarySearch(needNodes, id); ok {
				c.nodeIDs, c.nodeLat, c.nodeLon = append(c.nodeIDs, id), append(c.nodeLat, lat), append(c.nodeLon, lon)
				c.unsorted = true
			}
		}}, nil)
		if err != nil {
			return nil, err
		}
		c.sortNodes()
	}
	// Объекты: линии по номерам, потом отношения.
	sort.Slice(ways, func(i, j int) bool { return ways[i].id < ways[j].id })
	for _, w := range ways {
		c.way(w.id, w.refs, w.tags)
	}
	ris := make([]int, 0, len(touched))
	for ri := range touched {
		ris = append(ris, ri)
	}
	sort.Ints(ris)
	for _, ri := range ris {
		rl := s.rels[ri]
		c.relation(rl.id, rl.members, rl.tags)
	}
	return c.feats, ctx.Err()
}

// anyIn — есть ли в отсортированном ids номер от lo до hi.
func anyIn(ids []int64, lo, hi int64) bool {
	i := sort.Search(len(ids), func(i int) bool { return ids[i] >= lo })
	return i < len(ids) && ids[i] <= hi
}

// wayUseful — линия с такими тегами сама даёт объект.
func wayUseful(t osmTags) bool {
	if k, _, _ := roadKind(t); k != "" {
		return true
	}
	return isArea(t) || waterLineZoom(t) > 0 || otherLine(t)
}
