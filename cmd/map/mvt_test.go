package main

import (
	"encoding/binary"
	"math"
	"testing"
)

// Сборка protobuf для тестов.
func pbKey(num, wire int) []byte { return binary.AppendUvarint(nil, uint64(num<<3|wire)) }
func pbVar(num int, v uint64) []byte {
	return append(pbKey(num, 0), binary.AppendUvarint(nil, v)...)
}
func pbBytes(num int, b []byte) []byte {
	return append(append(pbKey(num, 2), binary.AppendUvarint(nil, uint64(len(b)))...), b...)
}
func pbPacked(num int, vs ...uint64) []byte {
	var b []byte
	for _, v := range vs {
		b = binary.AppendUvarint(b, v)
	}
	return pbBytes(num, b)
}
func zig(v int64) uint64       { return uint64((v << 1) ^ (v >> 63)) }
func cmd(id, count int) uint64 { return uint64(id&7 | count<<3) }

// Тайл: слой roads с линией (major_road, ширина 2.5) и слой water с
// квадратом; слой places — пропускается фильтром.
func testMVT() []byte {
	line := append(append(pbPacked(2, 0, 0, 1, 1), pbVar(3, 2)...),
		pbPacked(4, cmd(1, 1), zig(10), zig(20), cmd(2, 2), zig(5), zig(0), zig(0), zig(-3))...)
	roads := append(pbBytes(1, []byte("roads")), pbBytes(2, line)...)
	roads = append(roads, pbBytes(3, []byte("kind"))...)
	roads = append(roads, pbBytes(3, []byte("width"))...)
	roads = append(roads, pbBytes(4, pbBytes(1, []byte("major_road")))...)
	w := make([]byte, 8)
	binary.LittleEndian.PutUint64(w, math.Float64bits(2.5))
	roads = append(roads, pbBytes(4, append(pbKey(3, 1), w...))...)
	roads = append(roads, pbVar(5, 4096)...)
	roads = append(roads, pbVar(15, 2)...)

	square := append(pbVar(3, 3), pbPacked(4, cmd(1, 1), zig(0), zig(0), cmd(2, 3),
		zig(100), zig(0), zig(0), zig(100), zig(-100), zig(0), cmd(7, 1))...)
	water := append(pbBytes(1, []byte("water")), pbBytes(2, square)...)

	places := append(pbBytes(1, []byte("places")), pbBytes(2, pbVar(3, 1))...)
	return append(append(pbBytes(3, roads), pbBytes(3, water)...), pbBytes(3, places)...)
}

func TestDecodeMVT(t *testing.T) {
	ls, err := decodeMVT(testMVT(), map[string]bool{"roads": true, "water": true})
	if err != nil {
		t.Fatal(err)
	}
	if len(ls) != 2 || ls[0].name != "roads" || ls[1].name != "water" {
		t.Fatalf("layers %+v", ls)
	}
	road := ls[0].features[0]
	if road.typ != geomLine || road.str("kind") != "major_road" || ls[0].extent != 4096 {
		t.Errorf("road %+v", road)
	}
	if w, ok := road.num("width"); !ok || w != 2.5 {
		t.Errorf("width %v %v", w, ok)
	}
	want := []pt{{10, 20}, {15, 20}, {15, 17}}
	if len(road.parts) != 1 || len(road.parts[0]) != 3 || road.parts[0][2] != want[2] || road.parts[0][1] != want[1] {
		t.Errorf("line %v", road.parts)
	}
	sq := ls[1].features[0]
	if sq.typ != geomPolygon || len(sq.parts[0]) != 5 || sq.parts[0][4] != sq.parts[0][0] || sq.parts[0][2] != (pt{100, 100}) {
		t.Errorf("polygon %v", sq.parts)
	}
	// Без фильтра — все три слоя; испорченный тайл — ошибка, не паника.
	if all, _ := decodeMVT(testMVT(), nil); len(all) != 3 {
		t.Errorf("no filter: %d layers", len(all))
	}
	b := testMVT()
	if _, err := decodeMVT(b[:len(b)/2], nil); err == nil {
		t.Errorf("broken tile decoded")
	}
}
