package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sort"
	"sync"
)

// PMTiles v3 — один файл с пирамидой тайлов (https://github.com/protomaps/PMTiles,
// spec/v3/spec.md). Читаем сами, без библиотеки Protomaps: у неё в
// зависимостях облачные хранилища, а нужно нам немного.
//
//   - заголовок — 127 байт в начале файла;
//   - каталоги: корневой и листовые, сжаты; запись — номер тайла, сколько
//     тайлов подряд одинаковые (0 — это ссылка на листовой каталог), где
//     лежит и сколько весит;
//   - номер тайла z/x/y — по кривой Гильберта (zxyToID).

const pmHeaderLen = 127

// Сжатие (поля заголовка).
const (
	pmCompUnknown = 0
	pmCompNone    = 1
	pmCompGzip    = 2
)

// pmHeader — нужное из заголовка.
type pmHeader struct {
	rootOff, rootLen uint64
	metaOff, metaLen uint64
	leafOff          uint64
	dataOff          uint64
	internalComp     uint8
	tileComp         uint8
	tileType         uint8 // 1 — векторные (MVT)
	minZoom, maxZoom uint8
	minLon, minLat   float64
	maxLon, maxLat   float64
}

func parseHeader(b []byte) (pmHeader, error) {
	if len(b) < pmHeaderLen || string(b[:7]) != "PMTiles" {
		return pmHeader{}, errors.New("not a PMTiles file")
	}
	if b[7] != 3 {
		return pmHeader{}, fmt.Errorf("PMTiles version %d, want 3", b[7])
	}
	u := func(at int) uint64 { return binary.LittleEndian.Uint64(b[at:]) }
	deg := func(at int) float64 { return float64(int32(binary.LittleEndian.Uint32(b[at:]))) / 1e7 }
	return pmHeader{
		rootOff: u(8), rootLen: u(16), metaOff: u(24), metaLen: u(32), leafOff: u(40), dataOff: u(56),
		internalComp: b[97], tileComp: b[98], tileType: b[99],
		minZoom: b[100], maxZoom: b[101],
		minLon: deg(102), minLat: deg(106), maxLon: deg(110), maxLat: deg(114),
	}, nil
}

// pmEntry — запись каталога.
type pmEntry struct {
	tileID, offset, length uint64
	runLength              uint32 // 0 — ссылка на листовой каталог
}

// parseDir — каталог (уже распакованный): число записей, потом номера
// (разностями), повторы, длины, смещения (0 — сразу за предыдущим).
func parseDir(b []byte) ([]pmEntry, error) {
	r := bytes.NewReader(b)
	next := func() (uint64, error) { return binary.ReadUvarint(r) }
	n, err := next()
	if err != nil || n > uint64(len(b)) {
		return nil, errors.New("bad directory")
	}
	es := make([]pmEntry, n)
	var id uint64
	for i := range es {
		d, err := next()
		if err != nil {
			return nil, err
		}
		id += d
		es[i].tileID = id
	}
	for i := range es {
		v, err := next()
		if err != nil {
			return nil, err
		}
		es[i].runLength = uint32(v)
	}
	for i := range es {
		v, err := next()
		if err != nil {
			return nil, err
		}
		es[i].length = v
	}
	for i := range es {
		v, err := next()
		if err != nil {
			return nil, err
		}
		if v == 0 && i > 0 {
			es[i].offset = es[i-1].offset + es[i-1].length
		} else {
			es[i].offset = v - 1
		}
	}
	return es, nil
}

// zxyToID — номер тайла: все тайлы мельче зумов до z, потом место (x, y)
// на кривой Гильберта порядка z.
func zxyToID(z, x, y int) uint64 {
	var acc uint64
	for i := range z {
		acc += 1 << (2 * i)
	}
	n := uint64(1) << z
	tx, ty := uint64(x), uint64(y)
	var d uint64
	for s := n / 2; s > 0; s /= 2 {
		var rx, ry uint64
		if tx&s > 0 {
			rx = 1
		}
		if ty&s > 0 {
			ry = 1
		}
		d += s * s * ((3 * rx) ^ ry)
		// поворот четверти
		if ry == 0 {
			if rx == 1 {
				tx, ty = n-1-tx, n-1-ty
			}
			tx, ty = ty, tx
		}
	}
	return acc + d
}

// findEntry — запись с тайлом id: последняя с номером не больше id.
func findEntry(es []pmEntry, id uint64) (pmEntry, bool) {
	i := sort.Search(len(es), func(i int) bool { return es[i].tileID > id }) - 1
	if i < 0 {
		return pmEntry{}, false
	}
	e := es[i]
	if e.runLength == 0 || id < e.tileID+uint64(e.runLength) {
		return e, true
	}
	return pmEntry{}, false
}

// pmtiles — открытый архив. Каталоги, уже прочитанные, — в памяти.
type pmtiles struct {
	r  io.ReaderAt
	h  pmHeader
	mu sync.Mutex
	// dirs — распакованные каталоги по месту в файле.
	dirs map[[2]uint64][]pmEntry
}

func openPMTiles(r io.ReaderAt) (*pmtiles, error) {
	b := make([]byte, pmHeaderLen)
	if _, err := r.ReadAt(b, 0); err != nil {
		return nil, err
	}
	h, err := parseHeader(b)
	if err != nil {
		return nil, err
	}
	if h.internalComp != pmCompNone && h.internalComp != pmCompGzip ||
		h.tileComp != pmCompNone && h.tileComp != pmCompGzip && h.tileComp != pmCompUnknown {
		return nil, errors.New("PMTiles compression not supported (only gzip)")
	}
	return &pmtiles{r: r, h: h, dirs: map[[2]uint64][]pmEntry{}}, nil
}

// unpack — распаковать (gzip или без сжатия).
func unpack(b []byte, comp uint8) ([]byte, error) {
	if comp != pmCompGzip {
		return b, nil
	}
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	defer z.Close()
	return io.ReadAll(io.LimitReader(z, 64<<20))
}

func (p *pmtiles) dir(off, n uint64) ([]pmEntry, error) {
	key := [2]uint64{off, n}
	p.mu.Lock()
	es, ok := p.dirs[key]
	p.mu.Unlock()
	if ok {
		return es, nil
	}
	b := make([]byte, n)
	if _, err := p.r.ReadAt(b, int64(off)); err != nil {
		return nil, err
	}
	b, err := unpack(b, p.h.internalComp)
	if err != nil {
		return nil, err
	}
	if es, err = parseDir(b); err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.dirs[key] = es
	p.mu.Unlock()
	return es, nil
}

// tile — тайл z/x/y, распакованный; nil — такого в архиве нет.
func (p *pmtiles) tile(z, x, y int) ([]byte, error) {
	if z < int(p.h.minZoom) || z > int(p.h.maxZoom) {
		return nil, nil
	}
	id := zxyToID(z, x, y)
	off, n := p.h.rootOff, p.h.rootLen
	for depth := 0; depth < 4; depth++ {
		es, err := p.dir(off, n)
		if err != nil {
			return nil, err
		}
		e, ok := findEntry(es, id)
		if !ok {
			return nil, nil
		}
		if e.runLength > 0 {
			b := make([]byte, e.length)
			if _, err := p.r.ReadAt(b, int64(p.h.dataOff+e.offset)); err != nil {
				return nil, err
			}
			return unpack(b, p.h.tileComp)
		}
		off, n = p.h.leafOff+e.offset, e.length
	}
	return nil, errors.New("PMTiles directories too deep")
}

// pmLayout — где в файле части PMTiles.
type pmLayout struct {
	rootOff, rootLen uint64
	metaOff, metaLen uint64
	leafOff, leafLen uint64
	dataOff, dataLen uint64
}

// pmHeaderLayout — заголовок файла с частями на местах l: записи каталога
// es, разных тайлов contents, данные по порядку номеров (clustered) или
// нет, сжатие тайлов, их вид, зумы 0…maxZ, охват box (запад, юг, восток,
// север).
func pmHeaderLayout(l pmLayout, es []pmEntry, contents int, clustered bool, tileComp, tileType uint8, maxZ int, box [4]float64) []byte {
	h := make([]byte, pmHeaderLen)
	copy(h, "PMTiles")
	h[7] = 3
	u := func(at int, v uint64) { binary.LittleEndian.PutUint64(h[at:], v) }
	e7 := func(at int, deg float64) { binary.LittleEndian.PutUint32(h[at:], uint32(int32(deg*1e7))) }
	addressed := uint64(0)
	for _, e := range es {
		addressed += uint64(e.runLength)
	}
	u(8, l.rootOff)
	u(16, l.rootLen)
	u(24, l.metaOff)
	u(32, l.metaLen)
	u(40, l.leafOff)
	u(48, l.leafLen)
	u(56, l.dataOff)
	u(64, l.dataLen)
	u(72, addressed)
	u(80, uint64(len(es)))
	u(88, uint64(contents))
	if clustered {
		h[96] = 1
	}
	h[97] = pmCompGzip
	h[98] = tileComp
	h[99] = tileType
	h[100], h[101] = 0, uint8(maxZ)
	e7(102, box[0])
	e7(106, box[1])
	e7(110, box[2])
	e7(114, box[3])
	h[118] = uint8(min(maxZ, 10))
	e7(119, (box[0]+box[2])/2)
	e7(123, (box[1]+box[3])/2)
	return h
}

// Запись PMTiles (vtiler.go).

// RootMax — заголовок и корневой каталог — в первых 16 КБ (так велит формат).
const RootMax = 16384 - pmHeaderLen

// dirBytes — каталог в формате PMTiles, без сжатия.
func dirBytes(es []pmEntry) []byte {
	var b []byte
	b = binary.AppendUvarint(b, uint64(len(es)))
	var last uint64
	for _, e := range es {
		b = binary.AppendUvarint(b, e.tileID-last)
		last = e.tileID
	}
	for _, e := range es {
		b = binary.AppendUvarint(b, uint64(e.runLength))
	}
	for _, e := range es {
		b = binary.AppendUvarint(b, e.length)
	}
	for i, e := range es {
		if i > 0 && e.offset == es[i-1].offset+es[i-1].length {
			b = binary.AppendUvarint(b, 0)
		} else {
			b = binary.AppendUvarint(b, e.offset+1)
		}
	}
	return b
}

func gzipBytes(b []byte) []byte {
	var buf bytes.Buffer
	w, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

// buildDirs — корневой и листовые каталоги (сжатые). Всё влезает в
// корневой — листовых нет; иначе записи — в листовые по leaf штук, а
// корневой — ссылки на них (leaf растёт, пока корневой не влезет).
func buildDirs(es []pmEntry) (root, leaves []byte) {
	if r := gzipBytes(dirBytes(es)); len(r) <= RootMax {
		return r, nil
	}
	for leaf := 4096; ; leaf *= 2 {
		leaves = leaves[:0]
		var refs []pmEntry
		for i := 0; i < len(es); i += leaf {
			b := gzipBytes(dirBytes(es[i:min(i+leaf, len(es))]))
			refs = append(refs, pmEntry{tileID: es[i].tileID, offset: uint64(len(leaves)), length: uint64(len(b))})
			leaves = append(leaves, b...)
		}
		if root = gzipBytes(dirBytes(refs)); len(root) <= RootMax {
			return root, leaves
		}
	}
}

// meta — метаданные архива (JSON), распакованные.
func (p *pmtiles) meta() ([]byte, error) {
	if p.h.metaLen == 0 {
		return nil, nil
	}
	b := make([]byte, p.h.metaLen)
	if _, err := p.r.ReadAt(b, int64(p.h.metaOff)); err != nil {
		return nil, err
	}
	return unpack(b, p.h.internalComp)
}
