package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"testing"
)

// Номера тайлов — по описанию PMTiles v3: зум 0 — 0, зум 1 — по кривой
// Гильберта 1…4, зум 2 начинается с 5.
func TestZxyToID(t *testing.T) {
	for _, c := range []struct {
		z, x, y int
		id      uint64
	}{
		{0, 0, 0, 0}, {1, 0, 0, 1}, {1, 0, 1, 2}, {1, 1, 1, 3}, {1, 1, 0, 4}, {2, 0, 0, 5}, {3, 0, 0, 21},
	} {
		if id := zxyToID(c.z, c.x, c.y); id != c.id {
			t.Errorf("%d/%d/%d: %d, want %d", c.z, c.x, c.y, id, c.id)
		}
	}
	// На зуме z номера — ровно отрезок [(4^z−1)/3, (4^z−1)/3 + 4^z), без повторов.
	for z := 0; z <= 4; z++ {
		n := 1 << z
		lo := uint64(n*n-1) / 3
		seen := map[uint64]bool{}
		for x := range n {
			for y := range n {
				id := zxyToID(z, x, y)
				if id < lo || id >= lo+uint64(n*n) || seen[id] {
					t.Fatalf("z%d: id %d out of [%d, %d) or repeated", z, id, lo, lo+uint64(n*n))
				}
				seen[id] = true
			}
		}
	}
}

// gz — сжать gzip.
func gz(b []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

// encodeDir — каталог PMTiles (для тестов): тот же, что пишет скачивание.
func encodeDir(es []pmEntry) []byte { return dirBytes(es) }

// buildArchive — архив PMTiles в памяти: тайлы (номер → содержимое) и
// корневой каталог; leaf — вынести записи в листовой каталог.
func buildArchive(tiles map[uint64][]byte, ids []uint64, leaf bool) []byte {
	var data []byte
	var es []pmEntry
	for _, id := range ids {
		t := gz(tiles[id])
		es = append(es, pmEntry{tileID: id, offset: uint64(len(data)), length: uint64(len(t)), runLength: 1})
		data = append(data, t...)
	}
	root := gz(encodeDir(es))
	var leafDir []byte
	if leaf {
		leafDir = root
		root = gz(encodeDir([]pmEntry{{tileID: ids[0], offset: 0, length: uint64(len(leafDir)), runLength: 0}}))
	}
	h := make([]byte, pmHeaderLen)
	copy(h, "PMTiles")
	h[7] = 3
	put := func(at int, v uint64) { binary.LittleEndian.PutUint64(h[at:], v) }
	rootOff := uint64(pmHeaderLen)
	leafOff := rootOff + uint64(len(root))
	dataOff := leafOff + uint64(len(leafDir))
	put(8, rootOff)
	put(16, uint64(len(root)))
	put(40, leafOff)
	put(48, uint64(len(leafDir)))
	put(56, dataOff)
	h[97], h[98], h[99], h[100], h[101] = pmCompGzip, pmCompGzip, 1, 0, 15
	out := append(h, root...)
	out = append(out, leafDir...)
	return append(out, data...)
}

func TestPMTiles(t *testing.T) {
	tiles := map[uint64][]byte{
		zxyToID(0, 0, 0):        []byte("world"),
		zxyToID(14, 9580, 5524): []byte("kyiv"),
		zxyToID(14, 9581, 5524): []byte("east"),
	}
	ids := []uint64{zxyToID(0, 0, 0), zxyToID(14, 9580, 5524), zxyToID(14, 9581, 5524)}
	if ids[2] < ids[1] {
		ids[1], ids[2] = ids[2], ids[1]
	}
	for _, leaf := range []bool{false, true} {
		p, err := openPMTiles(bytes.NewReader(buildArchive(tiles, ids, leaf)))
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			z, x, y int
			want    string
		}{{0, 0, 0, "world"}, {14, 9580, 5524, "kyiv"}, {14, 9581, 5524, "east"}, {14, 9582, 5524, ""}, {16, 0, 0, ""}} {
			b, err := p.tile(c.z, c.x, c.y)
			if err != nil || string(b) != c.want {
				t.Errorf("leaf %v %d/%d/%d: %q %v, want %q", leaf, c.z, c.x, c.y, b, err, c.want)
			}
		}
	}
	if _, err := openPMTiles(bytes.NewReader(make([]byte, 200))); err == nil {
		t.Error("not a PMTiles file accepted")
	}
}

// Повторы (runLength): одна запись на несколько одинаковых тайлов подряд.
func TestFindEntryRun(t *testing.T) {
	es := []pmEntry{{tileID: 10, runLength: 3, length: 5}, {tileID: 20, runLength: 1}}
	for id, ok := range map[uint64]bool{9: false, 10: true, 12: true, 13: false, 20: true, 21: false} {
		if _, got := findEntry(es, id); got != ok {
			t.Errorf("id %d: %v, want %v", id, got, ok)
		}
	}
}

// Каталог больше 16 КБ — в листовые; читается обратно.
func TestBuildDirsLeaves(t *testing.T) {
	var es []pmEntry
	for i := range 200000 {
		es = append(es, pmEntry{tileID: uint64(i * 3), offset: uint64(i * 1000), length: uint64(500 + i%400), runLength: 1})
	}
	root, leaves := buildDirs(es)
	if len(root) > RootMax || len(leaves) == 0 {
		t.Fatalf("root %d, leaves %d", len(root), len(leaves))
	}
	refs, _ := parseDir(mustGunzip(t, root))
	total := 0
	for _, r := range refs {
		if r.runLength != 0 {
			t.Fatal("root entry is not a leaf link")
		}
		part, err := parseDir(mustGunzip(t, leaves[r.offset:r.offset+r.length]))
		if err != nil {
			t.Fatal(err)
		}
		total += len(part)
	}
	if total != len(es) {
		t.Errorf("%d entries in leaves, want %d", total, len(es))
	}
}

func mustGunzip(t *testing.T, b []byte) []byte {
	out, err := unpack(b, pmCompGzip)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
