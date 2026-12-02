package geo

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"errors"
	"io"
	"sync"
)

// countries.bin — контуры стран из Natural Earth (общественное достояние),
// границы с точки зрения Украины; собирает tools/geodata.
//
//go:embed countries.bin
var countriesBin []byte

// Point — точка контура: долгота и широта в градусах.
type Point struct{ Lon, Lat float32 }

// Country — страна: код ISO 3166 («UA»; "" — без кода) и кольца контура.
// Кольца замкнуты без повтора первой точки; дыры (Лесото в ЮАР) — кольца
// обратного обхода, заливать по ненулевому правилу.
type Country struct {
	Code  string
	Rings [][]Point
}

var (
	countriesOnce sync.Once
	countries     []Country
)

// Countries — все страны. Распаковываются один раз, при первом вызове.
func Countries() []Country {
	countriesOnce.Do(func() {
		cs, err := decode(countriesBin)
		if err != nil {
			panic("geo: countries.bin: " + err.Error()) // вшит в программу — испорчен только при сборке
		}
		countries = cs
	})
	return countries
}

// decode — формат описан в tools/geodata.
func decode(b []byte) ([]Country, error) {
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	r := bufio.NewReader(z)
	magic := make([]byte, 5)
	if _, err := io.ReadFull(r, magic); err != nil || string(magic) != "MGEO1" {
		return nil, errors.New("not MGEO1")
	}
	n, err := binary.ReadUvarint(r)
	if err != nil {
		return nil, err
	}
	cs := make([]Country, 0, n)
	for range n {
		var code [2]byte
		if _, err := io.ReadFull(r, code[:]); err != nil {
			return nil, err
		}
		c := Country{}
		if code[0] != 0 {
			c.Code = string(code[:])
		}
		nr, err := binary.ReadUvarint(r)
		if err != nil {
			return nil, err
		}
		for range nr {
			np, err := binary.ReadUvarint(r)
			if err != nil {
				return nil, err
			}
			ring := make([]Point, np)
			x, y := int64(0), int64(0)
			for i := range ring {
				dx, err := binary.ReadVarint(r)
				if err != nil {
					return nil, err
				}
				dy, err := binary.ReadVarint(r)
				if err != nil {
					return nil, err
				}
				x, y = x+dx, y+dy
				ring[i] = Point{float32(x) / 100, float32(y) / 100}
			}
			c.Rings = append(c.Rings, ring)
		}
		cs = append(cs, c)
	}
	return cs, nil
}
