package main

import (
	"encoding/binary"
	"errors"
	"math"
)

// Векторный тайл Mapbox (MVT 2.1, https://github.com/mapbox/vector-tile-spec):
// protobuf со слоями, в слое — объекты с тегами и геометрией в координатах
// тайла (0…extent). Нужных полей немного — разбираем сами.

// geomType — вид геометрии объекта.
type geomType int

const (
	geomPoint   geomType = 1
	geomLine    geomType = 2
	geomPolygon geomType = 3
)

// pt — точка в координатах тайла.
type pt struct{ X, Y float64 }

// feature — объект: вид, теги и части (кольца, линии или точки).
type feature struct {
	typ   geomType
	tags  map[string]any // string, float64, int64, uint64, bool
	parts [][]pt
}

// layer — слой тайла.
type layer struct {
	name     string
	extent   float64
	features []feature
}

// str — тег-строка ("" — нет такого или не строка).
func (f feature) str(k string) string {
	s, _ := f.tags[k].(string)
	return s
}

// num — тег-число (ok false — нет такого или не число).
func (f feature) num(k string) (float64, bool) {
	switch v := f.tags[k].(type) {
	case float64:
		return v, true
	case int64:
		return float64(v), true
	case uint64:
		return float64(v), true
	}
	return 0, false
}

var errMVT = errors.New("bad vector tile")

// pbuf — чтение protobuf: поле за полем.
type pbuf struct {
	b []byte
	i int
}

func (p *pbuf) done() bool { return p.i >= len(p.b) }

func (p *pbuf) varint() (uint64, error) {
	v, n := binary.Uvarint(p.b[p.i:])
	if n <= 0 {
		return 0, errMVT
	}
	p.i += n
	return v, nil
}

// field — номер и вид следующего поля.
func (p *pbuf) field() (num int, wire int, err error) {
	k, err := p.varint()
	return int(k >> 3), int(k & 7), err
}

// bytes — поле с длиной (вид 2).
func (p *pbuf) bytes() ([]byte, error) {
	n, err := p.varint()
	if err != nil || uint64(len(p.b)-p.i) < n {
		return nil, errMVT
	}
	b := p.b[p.i : p.i+int(n)]
	p.i += int(n)
	return b, nil
}

// skip — пропустить значение вида wire.
func (p *pbuf) skip(wire int) error {
	switch wire {
	case 0:
		_, err := p.varint()
		return err
	case 1:
		p.i += 8
	case 2:
		_, err := p.bytes()
		return err
	case 5:
		p.i += 4
	default:
		return errMVT
	}
	if p.i > len(p.b) {
		return errMVT
	}
	return nil
}

// packed — упакованные varint (вид 2).
func (p *pbuf) packed() ([]uint64, error) {
	b, err := p.bytes()
	if err != nil {
		return nil, err
	}
	q := pbuf{b: b}
	var out []uint64
	for !q.done() {
		v, err := q.varint()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// decodeMVT — слои тайла. only — какие слои нужны (nil — все).
func decodeMVT(b []byte, only map[string]bool) ([]layer, error) {
	p := pbuf{b: b}
	var out []layer
	for !p.done() {
		num, wire, err := p.field()
		if err != nil {
			return nil, err
		}
		if num != 3 || wire != 2 { // 3 — слой
			if err := p.skip(wire); err != nil {
				return nil, err
			}
			continue
		}
		lb, err := p.bytes()
		if err != nil {
			return nil, err
		}
		l, err := decodeLayer(lb, only)
		if err != nil {
			return nil, err
		}
		if l != nil {
			out = append(out, *l)
		}
	}
	return out, nil
}

// rawFeature — объект до разбора тегов и геометрии.
type rawFeature struct {
	typ  geomType
	tags []uint64
	geom []uint64
}

func decodeLayer(b []byte, only map[string]bool) (*layer, error) {
	p := pbuf{b: b}
	l := &layer{extent: 4096}
	var keys []string
	var vals []any
	var raws []rawFeature
	for !p.done() {
		num, wire, err := p.field()
		if err != nil {
			return nil, err
		}
		switch {
		case num == 1 && wire == 2: // имя
			nb, err := p.bytes()
			if err != nil {
				return nil, err
			}
			l.name = string(nb)
			if only != nil && !only[l.name] {
				return nil, nil
			}
		case num == 2 && wire == 2: // объект
			fb, err := p.bytes()
			if err != nil {
				return nil, err
			}
			f, err := decodeRawFeature(fb)
			if err != nil {
				return nil, err
			}
			raws = append(raws, f)
		case num == 3 && wire == 2: // ключ
			kb, err := p.bytes()
			if err != nil {
				return nil, err
			}
			keys = append(keys, string(kb))
		case num == 4 && wire == 2: // значение
			vb, err := p.bytes()
			if err != nil {
				return nil, err
			}
			v, err := decodeValue(vb)
			if err != nil {
				return nil, err
			}
			vals = append(vals, v)
		case num == 5 && wire == 0: // extent
			e, err := p.varint()
			if err != nil {
				return nil, err
			}
			l.extent = float64(e)
		default:
			if err := p.skip(wire); err != nil {
				return nil, err
			}
		}
	}
	for _, r := range raws {
		f := feature{typ: r.typ, tags: map[string]any{}}
		for i := 0; i+1 < len(r.tags); i += 2 {
			k, v := r.tags[i], r.tags[i+1]
			if k < uint64(len(keys)) && v < uint64(len(vals)) {
				f.tags[keys[k]] = vals[v]
			}
		}
		f.parts = decodeGeom(r.geom)
		l.features = append(l.features, f)
	}
	return l, nil
}

func decodeRawFeature(b []byte) (rawFeature, error) {
	p := pbuf{b: b}
	var f rawFeature
	for !p.done() {
		num, wire, err := p.field()
		if err != nil {
			return f, err
		}
		switch {
		case num == 2 && wire == 2:
			if f.tags, err = p.packed(); err != nil {
				return f, err
			}
		case num == 3 && wire == 0:
			t, err := p.varint()
			if err != nil {
				return f, err
			}
			f.typ = geomType(t)
		case num == 4 && wire == 2:
			if f.geom, err = p.packed(); err != nil {
				return f, err
			}
		default:
			if err := p.skip(wire); err != nil {
				return f, err
			}
		}
	}
	return f, nil
}

func decodeValue(b []byte) (any, error) {
	p := pbuf{b: b}
	var v any
	for !p.done() {
		num, wire, err := p.field()
		if err != nil {
			return nil, err
		}
		switch {
		case num == 1 && wire == 2:
			s, err := p.bytes()
			if err != nil {
				return nil, err
			}
			v = string(s)
		case num == 2 && wire == 5:
			if p.i+4 > len(p.b) {
				return nil, errMVT
			}
			v = float64(math.Float32frombits(binary.LittleEndian.Uint32(p.b[p.i:])))
			p.i += 4
		case num == 3 && wire == 1:
			if p.i+8 > len(p.b) {
				return nil, errMVT
			}
			v = math.Float64frombits(binary.LittleEndian.Uint64(p.b[p.i:]))
			p.i += 8
		case (num == 4 || num == 5 || num == 6 || num == 7) && wire == 0:
			u, err := p.varint()
			if err != nil {
				return nil, err
			}
			switch num {
			case 4:
				v = int64(u)
			case 5:
				v = u
			case 6:
				v = int64(u>>1) ^ -int64(u&1)
			case 7:
				v = u != 0
			}
		default:
			if err := p.skip(wire); err != nil {
				return nil, err
			}
		}
	}
	return v, nil
}

// decodeGeom — команды геометрии: MoveTo (1) начинает часть, LineTo (2)
// продолжает, ClosePath (7) замыкает кольцо. Числа — разности, zigzag.
func decodeGeom(g []uint64) [][]pt {
	var parts [][]pt
	var cur []pt
	var x, y int64
	zz := func(u uint64) int64 { return int64(u>>1) ^ -int64(u&1) }
	for i := 0; i < len(g); {
		cmd, count := g[i]&7, int(g[i]>>3)
		i++
		switch cmd {
		case 1, 2:
			for c := 0; c < count && i+1 < len(g); c++ {
				x += zz(g[i])
				y += zz(g[i+1])
				i += 2
				if cmd == 1 {
					if len(cur) > 0 {
						parts = append(parts, cur)
					}
					cur = nil
				}
				cur = append(cur, pt{float64(x), float64(y)})
			}
		case 7:
			if len(cur) > 0 {
				cur = append(cur, cur[0])
			}
		default:
			return append(parts, cur)
		}
	}
	if len(cur) > 0 {
		parts = append(parts, cur)
	}
	return parts
}
