package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"runtime/debug"
	"strconv"
	"strings"
)

// Область из файла OSM с зеркала: сам файл (.osm.pbf) и её контур
// (.poly, формат Osmosis) → векторные тайлы (osmconv.go, vtiler.go).
// Тайлы пишутся для всего, что внутри контура: там наша карта, снаружи —
// растровые тайлы OSM.

// polygon — контур: кольца в градусах (долгота, широта); дыры — отдельно.
type polygon struct {
	rings, holes [][][2]float64
}

// parsePoly — контур в формате Osmosis: имя, потом кольца — номер
// (с «!» — дыра), строки «долгота широта», END; в конце ещё END.
func parsePoly(r io.Reader) (polygon, error) {
	var p polygon
	sc := bufio.NewScanner(r)
	if !sc.Scan() {
		return p, errors.New("empty polygon file")
	}
	var cur [][2]float64
	in, hole := false, false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "":
		case line == "END" && in:
			if len(cur) >= 3 {
				if cur[0] != cur[len(cur)-1] {
					cur = append(cur, cur[0])
				}
				if hole {
					p.holes = append(p.holes, cur)
				} else {
					p.rings = append(p.rings, cur)
				}
			}
			cur, in = nil, false
		case line == "END":
			if len(p.rings) == 0 {
				return p, errors.New("polygon has no rings")
			}
			return p, nil
		case !in:
			in, hole = true, strings.HasPrefix(line, "!")
		default:
			f := strings.Fields(line)
			if len(f) != 2 {
				return p, errors.New("bad polygon line: " + line)
			}
			lon, err1 := strconv.ParseFloat(f[0], 64)
			lat, err2 := strconv.ParseFloat(f[1], 64)
			if err1 != nil || err2 != nil {
				return p, errors.New("bad polygon line: " + line)
			}
			cur = append(cur, [2]float64{lon, lat})
		}
	}
	if err := sc.Err(); err != nil {
		return p, err
	}
	return p, errors.New("polygon file is cut short")
}

// box — охват контура: запад, юг, восток, север.
func (p polygon) box() [4]float64 {
	b := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for _, r := range p.rings {
		for _, q := range r {
			b[0], b[1], b[2], b[3] = min(b[0], q[0]), min(b[1], q[1]), max(b[2], q[0]), max(b[3], q[1])
		}
	}
	return b
}

// inside — точка (долгота, широта) внутри контура.
func (p polygon) inside(lon, lat float64) bool {
	in := func(rs [][][2]float64) bool {
		for _, r := range rs {
			c := false
			for i := 0; i+1 < len(r); i++ {
				a, b := r[i], r[i+1]
				if (a[1] > lat) != (b[1] > lat) && lon < a[0]+(lat-a[1])*(b[0]-a[0])/(b[1]-a[1]) {
					c = !c
				}
			}
			if c {
				return true
			}
		}
		return false
	}
	return in(p.rings) && !in(p.holes)
}

// cover — тайлы, которые задевает контур: середина внутри, или внутри
// тайла есть точка контура, или тайл целиком в охвате и угол внутри.
func (p polygon) cover() coverFunc {
	return func(z, x, y int) bool {
		lon0, lat0, lon1, lat1 := tileBox(z, x, y)
		if p.inside((lon0+lon1)/2, (lat0+lat1)/2) {
			return true
		}
		for _, c := range [][2]float64{{lon0, lat0}, {lon1, lat0}, {lon0, lat1}, {lon1, lat1}} {
			if p.inside(c[0], c[1]) {
				return true
			}
		}
		for _, r := range p.rings {
			for _, q := range r {
				if q[0] >= lon0 && q[0] <= lon1 && q[1] >= lat0 && q[1] <= lat1 {
					return true
				}
			}
		}
		return false
	}
}

// BuildGCPercent — GOGC на время перевода области.
const BuildGCPercent = 50

// buildRegion — тайлы области: файл OSM pbfPath, контур poly → файл out
// (osmparts.go). progress — доля сделанного, 0…1.
func buildRegion(ctx context.Context, pbfPath string, poly polygon, out string, progress func(float64)) error {
	// Мусора при переводе много и он быстро копится: собирать чаще —
	// памяти в пике заметно меньше, время почти то же.
	defer debug.SetGCPercent(debug.SetGCPercent(BuildGCPercent))
	f, err := os.Open(pbfPath)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	s, err := scanPBF(ctx, f, fi.Size())
	if err != nil {
		return err
	}
	// Море и суша — из береговых линий всей области сразу: в каждую
	// полосу и в мелкие зумы.
	coast, err := coastFeats(ctx, f, s, poly)
	if err != nil {
		return err
	}
	progress(0.1)
	w, err := newTileWriter(out)
	if err != nil {
		return err
	}
	cover, box := poly.cover(), poly.box()
	strips, split := s.splitStrips()
	lastZ := MaxDataZoom
	if split > 0 {
		lastZ = split - 1
	}
	// Объекты мелких зумов со всех полос, без повторов, упрощённые для
	// самого крупного из них.
	var low []vfeat
	seen := map[lowKey]bool{}
	for i, st := range strips {
		feats, err := convertStrip(ctx, f, s, st)
		feats = append(feats, coast...)
		if err == nil {
			err = writeZooms(ctx, w, feats, split, MaxDataZoom, st, cover, box)
		}
		if err != nil {
			w.finishFailed()
			return err
		}
		if split > 0 {
			tol := SimplifyPx / (TileSize * float64(int(1)<<lastZ))
			for _, ft := range feats {
				k := lowKey{ft.src, ft.layer, ft.typ}
				if ft.minZoom > lastZ || seen[k] {
					continue
				}
				seen[k] = true
				if ft.typ != geomPoint {
					if ft.parts = simplifyParts(&ft, tol); len(ft.parts) == 0 {
						continue
					}
					ft.box = bound(ft.parts)
				}
				low = append(low, ft)
			}
		}
		progress(0.1 + 0.85*float64(i+1)/float64(len(strips)))
	}
	if split > 0 {
		if err := writeZooms(ctx, w, low, 0, lastZ, strip{0, 1}, cover, box); err != nil {
			w.finishFailed()
			return err
		}
	}
	if err := w.finish(box, poly, TilesVersion); err != nil {
		return err
	}
	progress(1)
	return nil
}

// lowKey — объект мелких зумов: откуда он и что это.
type lowKey struct {
	src   int64
	layer string
	typ   geomType
}
