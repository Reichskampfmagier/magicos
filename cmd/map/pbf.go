package main

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"
)

// Файл OSM в формате PBF (https://wiki.openstreetmap.org/wiki/PBF_Format):
// последовательность блоков, каждый — заголовок с длиной и сжатое zlib
// тело. Первый блок — OSMHeader, остальные — OSMData: узлы (обычно
// «плотные», DenseNodes), линии и отношения со своей таблицей строк.
// Разбираем сами, как MVT и PMTiles. Блоки распаковываются и разбираются
// параллельно, а отдаются по порядку файла: узлы до линий, линии до
// отношений.

// osmTags — теги: ключ, значение, ключ, значение…
type osmTags []string

// get — значение тега k ("" — нет).
func (t osmTags) get(k string) string {
	for i := 0; i+1 < len(t); i += 2 {
		if t[i] == k {
			return t[i+1]
		}
	}
	return ""
}

// Виды участников отношения.
const (
	memberNode = 0
	memberWay  = 1
	memberRel  = 2
)

// osmMember — участник отношения: вид, номер и роль («outer», «inner»…).
type osmMember struct {
	typ  int
	id   int64
	role string
}

// pbfHandler — что делать с объектами файла; nil — этот вид не нужен (и
// не разбирается). Координаты узлов — в 1e-7 градуса, как в OSM.
type pbfHandler struct {
	node     func(id int64, lat, lon int32, tags osmTags)
	way      func(id int64, refs []int64, tags osmTags)
	relation func(id int64, members []osmMember, tags osmTags)
}

var errPBF = errors.New("bad osm.pbf file")

// MaxPBFBlob — самый большой блок, который читаем (по формату — 32 МиБ).
const MaxPBFBlob = 32 << 20

// pbfBlock — разобранный блок.
type pbfBlock struct {
	nodes []pbfNode
	ways  []pbfWay
	rels  []pbfRel
	err   error
}

type pbfNode struct {
	id       int64
	lat, lon int32
	tags     osmTags
}

type pbfWay struct {
	id   int64
	refs []int64
	tags osmTags
}

type pbfRel struct {
	id      int64
	members []osmMember
	tags    osmTags
}

// readPBF читает файл r и отдаёт объекты в h по порядку файла.
func readPBF(ctx context.Context, r io.Reader, h pbfHandler) error {
	first := true
	next := func() ([]byte, error) {
		for {
			typ, data, err := nextBlob(r)
			if err != nil {
				return nil, err
			}
			if first {
				first = false
				if typ != "OSMHeader" {
					return nil, fmt.Errorf("%w: no header", errPBF)
				}
				if err := checkHeader(data); err != nil {
					return nil, err
				}
				continue
			}
			if typ == "OSMData" { // чужие блоки пропускаются, так велит формат
				return data, nil
			}
		}
	}
	return decodeStream(ctx, next, h, nil)
}

// blobRef — блок данных в файле: где лежит тело и что в нём (blobInfo —
// известно, когда блок хоть раз прочитан со всеми видами).
type blobRef struct {
	off, n int64
	info   blobInfo
}

// blobInfo — что в блоке: есть ли узлы, линии, отношения; первые и
// последние номера; охват узлов (1e-7 градуса: юг, запад, север, восток).
type blobInfo struct {
	nodes, ways, rels bool
	nodeMin, nodeMax  int64
	wayMin, wayMax    int64
	south, west       int32
	north, east       int32
}

// pbfIndex — блоки данных файла r размером size: читаются только
// заголовки блоков (и заголовок файла), без распаковки.
func pbfIndex(r io.ReaderAt, size int64) ([]blobRef, error) {
	var out []blobRef
	var off int64
	first := true
	for off < size {
		sr := io.NewSectionReader(r, off, size-off)
		typ, n, hl, err := blobHeader(sr)
		if err != nil {
			return nil, err
		}
		body := off + 4 + hl
		if first {
			first = false
			if typ != "OSMHeader" {
				return nil, fmt.Errorf("%w: no header", errPBF)
			}
			data := make([]byte, n)
			if _, err := r.ReadAt(data, body); err != nil {
				return nil, errPBF
			}
			if err := checkHeader(data); err != nil {
				return nil, err
			}
		} else if typ == "OSMData" {
			out = append(out, blobRef{off: body, n: n})
		}
		off = body + n
	}
	if off != size {
		return nil, errPBF
	}
	return out, nil
}

// readBlobs читает блоки bs файла r (по порядку bs) и отдаёт объекты в h;
// info — что оказалось в блоке i (nil — не нужно).
func readBlobs(ctx context.Context, r io.ReaderAt, bs []blobRef, h pbfHandler, info func(i int, bi blobInfo)) error {
	i := 0
	next := func() ([]byte, error) {
		if i == len(bs) {
			return nil, io.EOF
		}
		b := bs[i]
		i++
		data := make([]byte, b.n)
		if _, err := r.ReadAt(data, b.off); err != nil {
			return nil, errPBF
		}
		return data, nil
	}
	return decodeStream(ctx, next, h, info)
}

// decodeStream — блоки от next (io.EOF — конец) распаковываются и
// разбираются параллельно, объекты отдаются в h по порядку блоков.
func decodeStream(ctx context.Context, next func() ([]byte, error), h pbfHandler, info func(i int, bi blobInfo)) error {
	type job struct {
		data []byte
		out  chan pbfBlock
	}
	workers := max(runtime.NumCPU()-1, 1)
	jobs := make(chan job)
	order := make(chan chan pbfBlock, 2*workers)
	for range workers {
		go func() {
			for j := range jobs {
				j.out <- decodeBlob(j.data, h)
			}
		}()
	}
	// Чтение — в своей горутине: распаковка идёт, пока читается дальше.
	readErr := make(chan error, 1)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		defer close(order)
		defer close(jobs)
		for {
			if ctx.Err() != nil {
				readErr <- ctx.Err()
				return
			}
			data, err := next()
			if err == io.EOF {
				readErr <- nil
				return
			}
			if err != nil {
				readErr <- err
				return
			}
			out := make(chan pbfBlock, 1)
			select {
			case order <- out:
			case <-stop:
				return
			}
			select {
			case jobs <- job{data, out}:
			case <-stop:
				return
			}
		}
	}()
	i := 0
	for out := range order {
		b := <-out
		if b.err != nil {
			return b.err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if info != nil {
			info(i, b.info())
		}
		i++
		for _, n := range b.nodes {
			h.node(n.id, n.lat, n.lon, n.tags)
		}
		for _, w := range b.ways {
			h.way(w.id, w.refs, w.tags)
		}
		for _, rl := range b.rels {
			h.relation(rl.id, rl.members, rl.tags)
		}
	}
	return <-readErr
}

// info — что в разобранном блоке.
func (b pbfBlock) info() blobInfo {
	bi := blobInfo{nodes: len(b.nodes) > 0, ways: len(b.ways) > 0, rels: len(b.rels) > 0,
		south: math.MaxInt32, west: math.MaxInt32, north: math.MinInt32, east: math.MinInt32}
	if bi.nodes {
		bi.nodeMin, bi.nodeMax = b.nodes[0].id, b.nodes[0].id
	}
	for _, n := range b.nodes {
		bi.nodeMin, bi.nodeMax = min(bi.nodeMin, n.id), max(bi.nodeMax, n.id)
		bi.south, bi.north = min(bi.south, n.lat), max(bi.north, n.lat)
		bi.west, bi.east = min(bi.west, n.lon), max(bi.east, n.lon)
	}
	if bi.ways {
		bi.wayMin, bi.wayMax = b.ways[0].id, b.ways[0].id
	}
	for _, w := range b.ways {
		bi.wayMin, bi.wayMax = min(bi.wayMin, w.id), max(bi.wayMax, w.id)
	}
	return bi
}

// nextBlob — следующий блок файла: его вид и сжатое тело (Blob).
func nextBlob(r io.Reader) (string, []byte, error) {
	typ, n, _, err := blobHeader(r)
	if err != nil {
		return "", nil, err
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return "", nil, errPBF
	}
	return typ, data, nil
}

// blobHeader — заголовок следующего блока: вид, длина тела и длина
// самого заголовка (без 4 байт длины). io.EOF — блоков больше нет.
func blobHeader(r io.Reader) (typ string, size, hl int64, err error) {
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		if err == io.ErrUnexpectedEOF {
			err = errPBF
		}
		return "", 0, 0, err
	}
	hl = int64(binary.BigEndian.Uint32(n[:]))
	if hl > 64<<10 {
		return "", 0, 0, errPBF
	}
	hb := make([]byte, hl)
	if _, err := io.ReadFull(r, hb); err != nil {
		return "", 0, 0, errPBF
	}
	p := pbuf{b: hb}
	for !p.done() {
		num, wire, err := p.field()
		if err != nil {
			return "", 0, 0, errPBF
		}
		switch {
		case num == 1 && wire == 2:
			b, err := p.bytes()
			if err != nil {
				return "", 0, 0, errPBF
			}
			typ = string(b)
		case num == 3 && wire == 0:
			v, err := p.varint()
			if err != nil {
				return "", 0, 0, errPBF
			}
			size = int64(v)
		default:
			if p.skip(wire) != nil {
				return "", 0, 0, errPBF
			}
		}
	}
	if size < 0 || size > MaxPBFBlob {
		return "", 0, 0, errPBF
	}
	return typ, size, hl, nil
}

// unblob — тело блока: несжатое (raw) или zlib.
func unblob(b []byte) ([]byte, error) {
	p := pbuf{b: b}
	var size uint64
	var raw, z []byte
	for !p.done() {
		num, wire, err := p.field()
		if err != nil {
			return nil, errPBF
		}
		switch {
		case num == 1 && wire == 2:
			raw, err = p.bytes()
		case num == 2 && wire == 0:
			size, err = p.varint()
		case num == 3 && wire == 2:
			z, err = p.bytes()
		case num >= 4 && num <= 7: // lzma, bzip2, lz4, zstd
			return nil, fmt.Errorf("%w: unsupported compression", errPBF)
		default:
			err = p.skip(wire)
		}
		if err != nil {
			return nil, errPBF
		}
	}
	if raw != nil {
		return raw, nil
	}
	if size > MaxPBFBlob {
		return nil, errPBF
	}
	zr, err := zlib.NewReader(bytes.NewReader(z))
	if err != nil {
		return nil, errPBF
	}
	out := make([]byte, size)
	if _, err := io.ReadFull(zr, out); err != nil {
		return nil, errPBF
	}
	return out, nil
}

// checkHeader — заголовок файла: все обязательные возможности нам знакомы.
func checkHeader(blob []byte) error {
	b, err := unblob(blob)
	if err != nil {
		return err
	}
	p := pbuf{b: b}
	for !p.done() {
		num, wire, err := p.field()
		if err != nil {
			return errPBF
		}
		if num != 4 || wire != 2 {
			if p.skip(wire) != nil {
				return errPBF
			}
			continue
		}
		f, err := p.bytes()
		if err != nil {
			return errPBF
		}
		switch string(f) {
		case "OsmSchema-V0.6", "DenseNodes":
		default:
			return fmt.Errorf("%w: needs %s", errPBF, f)
		}
	}
	return nil
}

// decodeBlob — блок OSMData: распаковать и разобрать нужное h.
func decodeBlob(blob []byte, h pbfHandler) pbfBlock {
	b, err := unblob(blob)
	if err != nil {
		return pbfBlock{err: err}
	}
	var out pbfBlock
	var strs []string
	var groups [][]byte
	gran, latOff, lonOff := int64(100), int64(0), int64(0)
	p := pbuf{b: b}
	for !p.done() {
		num, wire, err := p.field()
		if err != nil {
			return pbfBlock{err: errPBF}
		}
		switch {
		case num == 1 && wire == 2:
			st, err := p.bytes()
			if err != nil {
				return pbfBlock{err: errPBF}
			}
			if strs, err = stringTable(st); err != nil {
				return pbfBlock{err: err}
			}
		case num == 2 && wire == 2:
			g, err := p.bytes()
			if err != nil {
				return pbfBlock{err: errPBF}
			}
			groups = append(groups, g)
		case num == 17 && wire == 0:
			v, err := p.varint()
			if err != nil {
				return pbfBlock{err: errPBF}
			}
			gran = int64(v)
		case num == 19 && wire == 0:
			v, err := p.varint()
			if err != nil {
				return pbfBlock{err: errPBF}
			}
			latOff = int64(v)
		case num == 20 && wire == 0:
			v, err := p.varint()
			if err != nil {
				return pbfBlock{err: errPBF}
			}
			lonOff = int64(v)
		default:
			if p.skip(wire) != nil {
				return pbfBlock{err: errPBF}
			}
		}
	}
	// Нанградусы → 1e-7 градуса.
	c := blockCoords{
		lat: func(v int64) int32 { return int32((latOff + gran*v) / 100) },
		lon: func(v int64) int32 { return int32((lonOff + gran*v) / 100) },
	}
	str := func(i uint64) (string, error) {
		if i >= uint64(len(strs)) {
			return "", errPBF
		}
		return strs[i], nil
	}
	for _, g := range groups {
		q := pbuf{b: g}
		for !q.done() {
			num, wire, err := q.field()
			if err != nil {
				return pbfBlock{err: errPBF}
			}
			if wire != 2 {
				if q.skip(wire) != nil {
					return pbfBlock{err: errPBF}
				}
				continue
			}
			m, err := q.bytes()
			if err != nil {
				return pbfBlock{err: errPBF}
			}
			switch {
			case num == 1 && h.node != nil:
				err = decodeNode(m, &out, c, str)
			case num == 2 && h.node != nil:
				err = decodeDense(m, &out, c, str)
			case num == 3 && h.way != nil:
				err = decodeWay(m, &out, str)
			case num == 4 && h.relation != nil:
				err = decodeRel(m, &out, str)
			}
			if err != nil {
				return pbfBlock{err: err}
			}
		}
	}
	return out
}

// blockCoords — координата блока (в единицах granularity) → 1e-7 градуса.
type blockCoords struct{ lat, lon func(int64) int32 }

// stringTable — строки блока (номер 0 — пустая, по формату).
func stringTable(b []byte) ([]string, error) {
	var out []string
	p := pbuf{b: b}
	for !p.done() {
		num, wire, err := p.field()
		if err != nil {
			return nil, errPBF
		}
		if num != 1 || wire != 2 {
			if p.skip(wire) != nil {
				return nil, errPBF
			}
			continue
		}
		s, err := p.bytes()
		if err != nil {
			return nil, errPBF
		}
		out = append(out, string(s))
	}
	return out, nil
}

// unzig — знаковое число из zigzag.
func unzig(v uint64) int64 { return int64(v>>1) ^ -int64(v&1) }

// kvTags — теги из параллельных списков номеров строк ключей и значений.
func kvTags(keys, vals []uint64, str func(uint64) (string, error)) (osmTags, error) {
	if len(keys) != len(vals) {
		return nil, errPBF
	}
	if len(keys) == 0 {
		return nil, nil
	}
	t := make(osmTags, 0, 2*len(keys))
	for i := range keys {
		k, err := str(keys[i])
		if err != nil {
			return nil, err
		}
		v, err := str(vals[i])
		if err != nil {
			return nil, err
		}
		t = append(t, k, v)
	}
	return t, nil
}

// decodeNode — обычный (не плотный) узел.
func decodeNode(b []byte, out *pbfBlock, c blockCoords, str func(uint64) (string, error)) error {
	var n pbfNode
	var keys, vals []uint64
	var lat, lon int64
	p := pbuf{b: b}
	for !p.done() {
		num, wire, err := p.field()
		if err != nil {
			return errPBF
		}
		switch {
		case num == 1 && wire == 0:
			v, e := p.varint()
			n.id, err = unzig(v), e
		case num == 2 && wire == 2:
			keys, err = p.packed()
		case num == 3 && wire == 2:
			vals, err = p.packed()
		case num == 8 && wire == 0:
			v, e := p.varint()
			lat, err = unzig(v), e
		case num == 9 && wire == 0:
			v, e := p.varint()
			lon, err = unzig(v), e
		default:
			err = p.skip(wire)
		}
		if err != nil {
			return errPBF
		}
	}
	tags, err := kvTags(keys, vals, str)
	if err != nil {
		return err
	}
	n.tags = tags
	n.lat, n.lon = c.lat(lat), c.lon(lon)
	out.nodes = append(out.nodes, n)
	return nil
}

// decodeDense — плотные узлы: номера и координаты дельтами, теги —
// одним списком «ключ, значение, …, 0» на узел.
func decodeDense(b []byte, out *pbfBlock, c blockCoords, str func(uint64) (string, error)) error {
	var ids, lats, lons, kv []uint64
	p := pbuf{b: b}
	for !p.done() {
		num, wire, err := p.field()
		if err != nil {
			return errPBF
		}
		switch {
		case num == 1 && wire == 2:
			ids, err = p.packed()
		case num == 8 && wire == 2:
			lats, err = p.packed()
		case num == 9 && wire == 2:
			lons, err = p.packed()
		case num == 10 && wire == 2:
			kv, err = p.packed()
		default:
			err = p.skip(wire)
		}
		if err != nil {
			return errPBF
		}
	}
	if len(lats) != len(ids) || len(lons) != len(ids) {
		return errPBF
	}
	var id, lat, lon int64
	j := 0
	for i := range ids {
		id += unzig(ids[i])
		lat += unzig(lats[i])
		lon += unzig(lons[i])
		n := pbfNode{id: id, lat: c.lat(lat), lon: c.lon(lon)}
		for len(kv) > 0 && j < len(kv) && kv[j] != 0 {
			if j+1 >= len(kv) {
				return errPBF
			}
			k, err := str(kv[j])
			if err != nil {
				return err
			}
			v, err := str(kv[j+1])
			if err != nil {
				return err
			}
			n.tags = append(n.tags, k, v)
			j += 2
		}
		j++ // ноль — конец тегов узла
		out.nodes = append(out.nodes, n)
	}
	return nil
}

// decodeWay — линия: теги и номера узлов (дельтами).
func decodeWay(b []byte, out *pbfBlock, str func(uint64) (string, error)) error {
	var w pbfWay
	var keys, vals, refs []uint64
	p := pbuf{b: b}
	for !p.done() {
		num, wire, err := p.field()
		if err != nil {
			return errPBF
		}
		switch {
		case num == 1 && wire == 0:
			v, e := p.varint()
			w.id, err = int64(v), e
		case num == 2 && wire == 2:
			keys, err = p.packed()
		case num == 3 && wire == 2:
			vals, err = p.packed()
		case num == 8 && wire == 2:
			refs, err = p.packed()
		default:
			err = p.skip(wire)
		}
		if err != nil {
			return errPBF
		}
	}
	tags, err := kvTags(keys, vals, str)
	if err != nil {
		return err
	}
	w.tags = tags
	w.refs = make([]int64, len(refs))
	var id int64
	for i, r := range refs {
		id += unzig(r)
		w.refs[i] = id
	}
	out.ways = append(out.ways, w)
	return nil
}

// decodeRel — отношение: теги и участники (номера дельтами, роли —
// строками блока).
func decodeRel(b []byte, out *pbfBlock, str func(uint64) (string, error)) error {
	var rl pbfRel
	var keys, vals, roles, ids, types []uint64
	p := pbuf{b: b}
	for !p.done() {
		num, wire, err := p.field()
		if err != nil {
			return errPBF
		}
		switch {
		case num == 1 && wire == 0:
			v, e := p.varint()
			rl.id, err = int64(v), e
		case num == 2 && wire == 2:
			keys, err = p.packed()
		case num == 3 && wire == 2:
			vals, err = p.packed()
		case num == 8 && wire == 2:
			roles, err = p.packed()
		case num == 9 && wire == 2:
			ids, err = p.packed()
		case num == 10 && wire == 2:
			types, err = p.packed()
		default:
			err = p.skip(wire)
		}
		if err != nil {
			return errPBF
		}
	}
	tags, err := kvTags(keys, vals, str)
	if err != nil {
		return err
	}
	if len(roles) != len(ids) || len(types) != len(ids) {
		return errPBF
	}
	rl.tags = tags
	rl.members = make([]osmMember, len(ids))
	var id int64
	for i := range ids {
		id += unzig(ids[i])
		role, err := str(roles[i])
		if err != nil {
			return err
		}
		rl.members[i] = osmMember{typ: int(types[i]), id: id, role: role}
	}
	out.rels = append(out.rels, rl)
	return nil
}
