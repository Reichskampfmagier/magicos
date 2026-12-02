package main

import (
	"context"
	"io"
	"math"
	"sort"
)

// Море. В OSM у моря нет площади — есть береговые линии (natural=
// coastline), суша у них слева по ходу. Из них собирается суша:
//   - замкнутые кольца — острова (и лагуны, если обход обратный);
//   - оборванные краем выгрузки куски замыкаются по контуру области: от
//     конца куска — вдоль контура, по его обходу, до начала ближайшего
//     следующего куска.
//
// В тайлы идут два объекта: море — вся область (слой water, вид ocean) и
// суша поверх него (слой earth). Рисовалка красит область морем, потом
// сушу — цветом суши. Где береговых линий нет вовсе, нет и моря.

// coastWay — береговая линия из обзора файла: номера узлов.
type coastWay struct{ refs []int64 }

// coastFeats — море и суша области poly из береговых линий обзора s;
// nil — береговых линий нет.
func coastFeats(ctx context.Context, r io.ReaderAt, s *pbfScan, poly polygon) ([]vfeat, error) {
	if len(s.coast) == 0 || len(poly.rings) == 0 {
		return nil, nil
	}
	// Координаты узлов береговых линий.
	var ids []int64
	for _, w := range s.coast {
		ids = append(ids, w.refs...)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	ids = uniqIDs(ids)
	pts := make([]wpt, len(ids))
	got := make([]bool, len(ids))
	var blobs []blobRef
	for _, b := range s.blobs {
		if b.info.nodes && b.info.nodeMax >= ids[0] && b.info.nodeMin <= ids[len(ids)-1] {
			blobs = append(blobs, b)
		}
	}
	err := readBlobs(ctx, r, blobs, pbfHandler{
		node: func(id int64, lat, lon int32, _ osmTags) {
			if i := sort.Search(len(ids), func(i int) bool { return ids[i] >= id }); i < len(ids) && ids[i] == id {
				pts[i], got[i] = toWorld(lat, lon), true
			}
		},
		way:      func(int64, []int64, osmTags) {},
		relation: func(int64, []osmMember, osmTags) {},
	}, nil)
	if err != nil {
		return nil, err
	}
	at := func(id int64) (wpt, bool) {
		i := sort.Search(len(ids), func(i int) bool { return ids[i] >= id })
		return pts[i], got[i]
	}
	var ms []*member
	for _, w := range s.coast {
		var line []wpt
		for _, id := range w.refs {
			if p, ok := at(id); ok {
				line = append(line, p)
			}
		}
		if len(line) >= 2 {
			ms = append(ms, &member{w.refs[0], w.refs[len(w.refs)-1], line})
		}
	}
	region := polyWorld(poly)
	land := landRings(ms, region)
	if len(land) == 0 {
		return nil, nil
	}
	return []vfeat{
		{layer: "water", typ: geomPolygon, src: -1, parts: region, tags: map[string]any{"kind": "ocean"}, box: bound(region)},
		{layer: "earth", typ: geomPolygon, src: -2, parts: land, tags: map[string]any{"kind": "land"}, box: bound(land)},
	}, nil
}

// uniqIDs — отсортированные номера без повторов.
func uniqIDs(ids []int64) []int64 {
	out := ids[:0]
	for i, id := range ids {
		if i == 0 || id != ids[i-1] {
			out = append(out, id)
		}
	}
	return out
}

// polyWorld — внешние кольца контура области в долях мира, обход — как у
// внешних колец (orient).
func polyWorld(p polygon) [][]wpt {
	var out [][]wpt
	for _, r := range p.rings {
		ring := make([]wpt, 0, len(r)+1)
		for _, q := range r {
			x, y := project(q[1], q[0], 0)
			ring = append(ring, wpt{x / TileSize, y / TileSize})
		}
		if len(ring) > 0 && ring[0] != ring[len(ring)-1] {
			ring = append(ring, ring[0])
		}
		if len(ring) >= 4 {
			out = append(out, orient(ring, true))
		}
	}
	return out
}

// landRings — суша из береговых линий ms внутри области region (внешние
// кольца, обход внешний): кольца суши, после каждого — его лагуны.
func landRings(ms []*member, region [][]wpt) [][]wpt {
	// Суша слева по ходу линии; у внешнего кольца (по часовой на экране)
	// внутренность справа — линии разворачиваются.
	rev := make([]*member, len(ms))
	for i, m := range ms {
		pts := make([]wpt, len(m.pts))
		for j, p := range m.pts {
			pts[len(pts)-1-j] = p
		}
		rev[i] = &member{m.last, m.first, pts}
	}
	rings, open := joinExact(rev)
	closed, open := mergeOpen(open)
	rings = append(rings, closed...)
	var outer, holes [][]wpt
	for _, r := range rings {
		if ringArea(r) > 0 {
			outer = append(outer, r)
		} else {
			holes = append(holes, r)
		}
	}
	if len(open) > 0 && len(region) > 0 {
		outer = append(outer, closeAlong(open, region[0])...)
	}
	holesOf := make([][][]wpt, len(outer))
	for _, h := range holes {
		for i, o := range outer {
			if inRing(h[0], o) {
				holesOf[i] = append(holesOf[i], h)
				break
			}
		}
	}
	var out [][]wpt
	for i, o := range outer {
		out = append(out, o)
		out = append(out, holesOf[i]...)
	}
	return out
}

// ringPos — место точки на кольце: номер отрезка и доля вдоль него.
type ringPos float64

// project — ближайшее к p место на кольце ring и сама точка там.
func projectOnRing(p wpt, ring []wpt) (ringPos, wpt) {
	best, bestD, bestP := 0.0, math.Inf(1), p
	for i := 0; i+1 < len(ring); i++ {
		a, b := ring[i], ring[i+1]
		dx, dy := b.X-a.X, b.Y-a.Y
		l := dx*dx + dy*dy
		t := 0.0
		if l > 0 {
			t = min(max(((p.X-a.X)*dx+(p.Y-a.Y)*dy)/l, 0), 1)
		}
		q := wpt{a.X + t*dx, a.Y + t*dy}
		if d := math.Hypot(p.X-q.X, p.Y-q.Y); d < bestD {
			best, bestD, bestP = float64(i)+t, d, q
		}
	}
	return ringPos(best), bestP
}

// closeAlong — оборванные куски берега в кольца суши: от конца куска —
// по контуру ring вперёд до начала ближайшего куска впереди, потом этот
// кусок, и так до возврата к первому.
func closeAlong(open [][]wpt, ring []wpt) [][]wpt {
	n := float64(len(ring) - 1) // отрезков в кольце
	type end struct {
		pos ringPos
		at  wpt
	}
	starts, ends := make([]end, len(open)), make([]end, len(open))
	for i, o := range open {
		starts[i].pos, starts[i].at = projectOnRing(o[0], ring)
		ends[i].pos, ends[i].at = projectOnRing(o[len(o)-1], ring)
	}
	ahead := func(from, to ringPos) float64 {
		d := float64(to - from)
		if d < 0 {
			d += n
		}
		return d
	}
	used := make([]bool, len(open))
	var out [][]wpt
	for i := range open {
		if used[i] {
			continue
		}
		var r []wpt
		cur := i
		for !used[cur] {
			used[cur] = true
			r = append(r, open[cur]...)
			// Ближайшее начало впереди по контуру (в том числе своё).
			next, best := cur, math.Inf(1)
			for j := range open {
				if used[j] && j != i {
					continue
				}
				if d := ahead(ends[cur].pos, starts[j].pos); d < best {
					next, best = j, d
				}
			}
			// Вдоль контура: от конца куска до начала следующего.
			r = append(r, ends[cur].at)
			k := int(math.Floor(float64(ends[cur].pos)))
			for steps := 0; float64(steps) < best; steps++ {
				k = (k + 1) % int(n)
				if ahead(ends[cur].pos, ringPos(k)) >= best || steps > int(n) {
					break
				}
				r = append(r, ring[k])
			}
			r = append(r, starts[next].at)
			cur = next
		}
		r = append(r, r[0])
		if len(r) >= 4 && ringArea(r) > 0 {
			out = append(out, r)
		}
	}
	return out
}

// mergeOpen — оборванные цепочки, склеенные по общим концам: joinExact
// наращивает цепочку только вперёд, и начатая с середины берега
// оставляет предыдущие куски отдельно. Здесь цепочки начинаются с «голов»
// — кусков, к началу которых ничего не примыкает; что осталось — кольца.
// Сомкнувшиеся — в closed.
func mergeOpen(open [][]wpt) (closed, rest [][]wpt) {
	startAt := map[wpt]int{}
	ends := map[wpt]bool{}
	for i, o := range open {
		startAt[o[0]] = i
		ends[o[len(o)-1]] = true
	}
	used := make([]bool, len(open))
	grow := func(i int) []wpt {
		used[i] = true
		c := append([]wpt(nil), open[i]...)
		for {
			end := c[len(c)-1]
			if end == c[0] {
				return c
			}
			j, ok := startAt[end]
			if !ok || used[j] {
				return c
			}
			used[j] = true
			c = append(c, open[j][1:]...)
		}
	}
	put := func(c []wpt) {
		if c[0] == c[len(c)-1] && len(c) >= 4 {
			closed = append(closed, c)
		} else {
			rest = append(rest, c)
		}
	}
	for i, o := range open { // головы
		if !used[i] && !ends[o[0]] {
			put(grow(i))
		}
	}
	for i := range open { // остальное — кольца из кусков
		if !used[i] {
			put(grow(i))
		}
	}
	return closed, rest
}
