package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

// testShp — файл .shp из фигур: вид и части (долгота, широта).
func testShp(shapes []shpShape) []byte {
	var body bytes.Buffer
	le, be := binary.LittleEndian, binary.BigEndian
	for i, s := range shapes {
		var rec bytes.Buffer
		w := func(v any) { binary.Write(&rec, le, v) }
		w(int32(s.kind))
		if s.kind == 1 {
			w(s.parts[0][0][0])
			w(s.parts[0][0][1])
		} else {
			w([4]float64{})
			n := 0
			for _, p := range s.parts {
				n += len(p)
			}
			w(int32(len(s.parts)))
			w(int32(n))
			at := 0
			for _, p := range s.parts {
				w(int32(at))
				at += len(p)
			}
			for _, p := range s.parts {
				for _, q := range p {
					w(q[0])
					w(q[1])
				}
			}
		}
		var h [8]byte
		be.PutUint32(h[:], uint32(i+1))
		be.PutUint32(h[4:], uint32(rec.Len()/2))
		body.Write(h[:])
		body.Write(rec.Bytes())
	}
	head := make([]byte, 100)
	be.PutUint32(head, 9994)
	be.PutUint32(head[24:], uint32((100+body.Len())/2))
	return append(head, body.Bytes()...)
}

// testDbf — файл .dbf: поля (имя, ширина) и записи.
func testDbf(fields [][2]any, recs [][]string) []byte {
	le := binary.LittleEndian
	size := 1
	for _, f := range fields {
		size += f[1].(int)
	}
	head := 32 + 32*len(fields) + 1
	b := make([]byte, head)
	le.PutUint32(b[4:], uint32(len(recs)))
	le.PutUint16(b[8:], uint16(head))
	le.PutUint16(b[10:], uint16(size))
	for i, f := range fields {
		copy(b[32+32*i:], f[0].(string))
		b[32+32*i+11] = 'C'
		b[32+32*i+16] = byte(f[1].(int))
	}
	b[head-1] = 0x0D
	for _, r := range recs {
		b = append(b, ' ')
		for i, f := range fields {
			v := []byte(r[i])
			v = append(v, bytes.Repeat([]byte(" "), f[1].(int)-len(v))...)
			b = append(b, v...)
		}
	}
	return b
}

// testZip — архив с файлами name.shp и name.dbf.
func testZip(name string, shp, dbf []byte) []byte {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for ext, b := range map[string][]byte{".shp": shp, ".dbf": dbf} {
		w, _ := z.Create("ne_" + name + ext)
		w.Write(b)
	}
	z.Close()
	return buf.Bytes()
}

// Океан с дырой-материком, город — точкой: в тайлах дыра остаётся дырой,
// город — с именем и зумом из min_zoom.
func TestWorldFeats(t *testing.T) {
	// Внешнее кольцо — по часовой (в долготе и широте), дыра — против.
	outer := [][2]float64{{-170, -80}, {-170, 80}, {170, 80}, {170, -80}, {-170, -80}}
	hole := [][2]float64{{-10, -10}, {10, -10}, {10, 10}, {-10, 10}, {-10, -10}}
	ocean := testZip("ocean", testShp([]shpShape{{kind: 5, parts: [][][2]float64{outer, hole}}}),
		testDbf([][2]any{{"featurecla", 10}}, [][]string{{"Ocean"}}))
	places := testZip("places", testShp([]shpShape{{kind: 1, parts: [][][2]float64{{{30.5, 50.45}}}}}),
		testDbf([][2]any{{"name", 10}, {"min_zoom", 5}, {"pop_max", 9}}, [][]string{{"Kyiv", "2.7", "2900000"}}))
	ss, rs, err := shapes(map[string][]byte{"x": places}, "x", "name", "min_zoom")
	if err != nil || len(ss) != 1 || rs[0].str("name") != "Kyiv" || ss[0].parts[0][0] != [2]float64{30.5, 50.45} {
		t.Fatalf("places: %v %+v %v", err, ss, rs)
	}
	fs, err := worldFeats(map[string][]byte{"ocean": ocean, "populated_places_simple": places}, 5)
	if err != nil || len(fs) != 2 {
		t.Fatalf("feats: %v %d", err, len(fs))
	}
	o := fs[0]
	if o.tags["kind"] != "ocean" || len(o.parts) != 2 || ringArea(o.parts[0]) <= 0 || ringArea(o.parts[1]) >= 0 {
		t.Errorf("ocean: parts %d, areas %v %v", len(o.parts), ringArea(o.parts[0]), ringArea(o.parts[1]))
	}
	c := lonLatWorld([2]float64{0, 0})
	if inRing(c, o.parts[0]) != true || inRing(c, o.parts[1]) != true {
		t.Error("hole not around 0,0")
	}
	p := fs[1]
	if p.layer != "places" || p.tags["name"] != "Kyiv" || p.minZoom != 3 || p.tags["kind_detail"] != "city" {
		t.Errorf("place %+v", p)
	}
	lat, lon := unproject(p.parts[0][0].X*TileSize, p.parts[0][0].Y*TileSize, 0)
	if math.Abs(lat-50.45) > 1e-6 || math.Abs(lon-30.5) > 1e-6 {
		t.Errorf("place at %v %v", lat, lon)
	}
}

// Маска области в тайле: тайл внутри контура — непрозрачна целиком;
// на краю — внутри непрозрачна, снаружи прозрачна; без контура — nil.
func TestRegionMask(t *testing.T) {
	poly := &polygon{rings: [][][2]float64{{{0, 0}, {10, 0}, {10, 10}, {0, 10}, {0, 0}}}}
	x, y := project(5, 5, 8)
	if m := regionMask(poly, tileKey{8, int(x) / TileSize, int(y) / TileSize}); !opaque(m) {
		t.Error("tile inside: not opaque")
	}
	x, y = project(5, 0, 6) // на западном краю контура
	k := tileKey{6, int(x) / TileSize, int(y) / TileSize}
	m := regionMask(poly, k)
	px := int(x) % TileSize
	if m.AlphaAt(px+20, int(y)%TileSize).A != 255 || m.AlphaAt(px-20, int(y)%TileSize).A != 0 {
		t.Errorf("edge: in %d, out %d", m.AlphaAt(px+20, int(y)%TileSize).A, m.AlphaAt(px-20, int(y)%TileSize).A)
	}
	if regionMask(nil, k) != nil {
		t.Error("no outline — mask")
	}
}

// Старая планета — тоже «старая»: скачивается заново, файла OSM ей не нужно.
func TestWorldStale(t *testing.T) {
	w := &vecSource{id: "world~50m", ver: WorldVersion - 1}
	s := &vecSet{dir: t.TempDir(), sources: []*vecSource{w}}
	if s.stale(nil) != w || s.stale(map[string]bool{"world~50m": true}) != nil {
		t.Error("old world not stale")
	}
	// Новая версия областей планету не трогает.
	w.ver = WorldVersion
	if s.stale(nil) != nil {
		t.Error("fresh world is stale")
	}
}
