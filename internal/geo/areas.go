package geo

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"sync"
)

// areas.bin — области для скачивания карты: страны и их регионы из
// Natural Earth (общественное достояние), границы с точки зрения Украины;
// собирает tools/geodata (формат — там, areas.go).
//
//go:embed areas.bin
var areasBin []byte

// Area — область: страна или регион страны.
type Area struct {
	Region  bool     // регион (иначе страна)
	Country string   // код страны ISO 3166
	ID      string   // свой код: у страны — ISO, у региона — adm1_code
	Type    string   // тип региона по-английски («Province», «City»); у страны — ""
	Names   []string // английское первым, потом местное, русское, украинское
	Rings   [][]Point
}

// Name — имя для подписи (английское).
func (a Area) Name() string { return a.Names[0] }

// Match — подходит ли область под поиск q: q — часть любого из имён, без
// учёта регистра. Пустой q подходит всем.
func (a Area) Match(q string) bool {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return true
	}
	for _, n := range a.Names {
		if strings.Contains(strings.ToLower(n), q) {
			return true
		}
	}
	return false
}

// Box — рамка области: долготы и широты.
func (a Area) Box() (lon0, lat0, lon1, lat1 float64) {
	lon0, lat0, lon1, lat1 = 180, 90, -180, -90
	for _, r := range a.Rings {
		for _, p := range r {
			lon0, lat0 = min(lon0, float64(p.Lon)), min(lat0, float64(p.Lat))
			lon1, lat1 = max(lon1, float64(p.Lon)), max(lat1, float64(p.Lat))
		}
	}
	return
}

var (
	areasOnce sync.Once
	areas     []Area
)

// Areas — все области: сначала страны (по английскому имени), потом
// регионы (по стране и имени). Распаковываются один раз.
func Areas() []Area {
	areasOnce.Do(func() {
		as, err := decodeAreas(areasBin)
		if err != nil {
			panic("geo: areas.bin: " + err.Error()) // вшит в программу — испорчен только при сборке
		}
		areas = as
	})
	return areas
}

func decodeAreas(b []byte) ([]Area, error) {
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	r := bufio.NewReader(z)
	magic := make([]byte, 6)
	if _, err := io.ReadFull(r, magic); err != nil || string(magic) != "MAREA2" {
		return nil, errors.New("not MAREA2")
	}
	u := func() (int, error) {
		v, err := binary.ReadUvarint(r)
		return int(v), err
	}
	str := func() (string, error) {
		n, err := u()
		if err != nil || n > 1<<16 {
			return "", errors.New("bad string")
		}
		s := make([]byte, n)
		_, err = io.ReadFull(r, s)
		return string(s), err
	}
	n, err := u()
	if err != nil {
		return nil, err
	}
	out := make([]Area, 0, n)
	for range n {
		var a Area
		head := make([]byte, 3)
		if _, err := io.ReadFull(r, head); err != nil {
			return nil, err
		}
		a.Region, a.Country = head[0] == 1, string(head[1:])
		if a.ID, err = str(); err != nil {
			return nil, err
		}
		if a.Type, err = str(); err != nil {
			return nil, err
		}
		nn, err := u()
		if err != nil {
			return nil, err
		}
		for range nn {
			s, err := str()
			if err != nil {
				return nil, err
			}
			a.Names = append(a.Names, s)
		}
		nr, err := u()
		if err != nil {
			return nil, err
		}
		for range nr {
			np, err := u()
			if err != nil {
				return nil, err
			}
			ring := make([]Point, np)
			x, y := int64(0), int64(0)
			for i := range ring {
				dx, err1 := binary.ReadVarint(r)
				dy, err2 := binary.ReadVarint(r)
				if err1 != nil || err2 != nil {
					return nil, errors.New("bad ring")
				}
				x, y = x+dx, y+dy
				ring[i] = Point{float32(x) / 100, float32(y) / 100}
			}
			a.Rings = append(a.Rings, ring)
		}
		if len(a.Names) == 0 {
			return nil, errors.New("area without a name")
		}
		out = append(out, a)
	}
	return out, nil
}
