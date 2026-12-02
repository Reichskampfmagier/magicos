package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"strconv"
	"strings"
)

// Чтение shapefile (ESRI): .shp — фигуры, .dbf — их свойства (dBase III).
// Нужно для данных Natural Earth (world.go): точки, линии и многоугольники
// в долготе и широте.

// shpShape — фигура: вид (1 — точка, 3 — линия, 5 — многоугольник; с Z и M
// — так же) и части — точки (долгота, широта).
type shpShape struct {
	kind  int
	parts [][][2]float64
}

var errShp = errors.New("bad shapefile")

// readShp — фигуры файла .shp.
func readShp(b []byte) ([]shpShape, error) {
	if len(b) < 100 || binary.BigEndian.Uint32(b) != 9994 {
		return nil, errShp
	}
	var out []shpShape
	le := binary.LittleEndian
	f64 := func(p []byte) float64 { return math.Float64frombits(le.Uint64(p)) }
	for i := 100; i+8 <= len(b); {
		n := int(binary.BigEndian.Uint32(b[i+4:])) * 2 // длина записи в байтах
		rec := b[i+8:]
		i += 8 + n
		if n < 4 || len(rec) < n {
			return nil, errShp
		}
		rec = rec[:n]
		kind := int(le.Uint32(rec)) % 10 // 11, 13, 15 (с Z) — как 1, 3, 5
		if kind == 8 {
			kind = 1 // многоточие — как точки
		}
		s := shpShape{kind: kind}
		switch kind {
		case 0: // пустая фигура
		case 1:
			if len(rec) < 20 {
				return nil, errShp
			}
			if le.Uint32(rec)%10 == 8 { // несколько точек
				np := int(le.Uint32(rec[36:]))
				for k := range np {
					at := 40 + 16*k
					if at+16 > len(rec) {
						return nil, errShp
					}
					s.parts = append(s.parts, [][2]float64{{f64(rec[at:]), f64(rec[at+8:])}})
				}
			} else {
				s.parts = [][][2]float64{{{f64(rec[4:]), f64(rec[12:])}}}
			}
		case 3, 5:
			if len(rec) < 44 {
				return nil, errShp
			}
			np, nq := int(le.Uint32(rec[36:])), int(le.Uint32(rec[40:]))
			ptsAt := 44 + 4*np
			if ptsAt+16*nq > len(rec) {
				return nil, errShp
			}
			for k := range np {
				from := int(le.Uint32(rec[44+4*k:]))
				to := nq
				if k+1 < np {
					to = int(le.Uint32(rec[44+4*(k+1):]))
				}
				if from < 0 || to > nq || from > to {
					return nil, errShp
				}
				part := make([][2]float64, 0, to-from)
				for j := from; j < to; j++ {
					at := ptsAt + 16*j
					part = append(part, [2]float64{f64(rec[at:]), f64(rec[at+8:])})
				}
				s.parts = append(s.parts, part)
			}
		default:
			continue // другие виды не нужны
		}
		out = append(out, s)
	}
	return out, nil
}

// dbfRecord — свойства фигуры: имя поля маленькими буквами → значение.
type dbfRecord map[string]string

// str — значение поля (без пробелов по краям).
func (r dbfRecord) str(k string) string { return r[k] }

// num — число из поля; false — не число.
func (r dbfRecord) num(k string) (float64, bool) {
	f, err := strconv.ParseFloat(r[k], 64)
	return f, err == nil
}

// readDbf — записи файла .dbf; want — какие поля нужны (остальные не
// читаются).
func readDbf(b []byte, want ...string) ([]dbfRecord, error) {
	if len(b) < 32 {
		return nil, errShp
	}
	n := int(binary.LittleEndian.Uint32(b[4:]))
	head := int(binary.LittleEndian.Uint16(b[8:]))
	size := int(binary.LittleEndian.Uint16(b[10:]))
	type field struct {
		name     string
		off, len int
	}
	var fs []field
	off := 1 // первый байт записи — пометка «удалена»
	for i := 32; i+32 <= head && b[i] != 0x0D; i += 32 {
		name := strings.ToLower(string(bytes.TrimRight(b[i:i+11], "\x00")))
		l := int(b[i+16])
		for _, w := range want {
			if w == name {
				fs = append(fs, field{name, off, l})
			}
		}
		off += l
	}
	if head+n*size > len(b) {
		return nil, errShp
	}
	out := make([]dbfRecord, n)
	for i := range n {
		rec := b[head+i*size : head+(i+1)*size]
		r := dbfRecord{}
		for _, f := range fs {
			if f.off+f.len <= len(rec) {
				r[f.name] = strings.TrimSpace(string(rec[f.off : f.off+f.len]))
			}
		}
		out[i] = r
	}
	return out, nil
}
