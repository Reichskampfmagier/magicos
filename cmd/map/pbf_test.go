package main

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"reflect"
	"testing"
)

// pbfBlob — блок файла: заголовок вида typ и тело data, сжатое zlib или нет.
func pbfBlob(typ string, data []byte, compress bool) []byte {
	var blob []byte
	if compress {
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		w.Write(data)
		w.Close()
		blob = append(pbVar(2, uint64(len(data))), pbBytes(3, z.Bytes())...)
	} else {
		blob = pbBytes(1, data)
	}
	head := append(pbBytes(1, []byte(typ)), pbVar(3, uint64(len(blob)))...)
	out := binary.BigEndian.AppendUint32(nil, uint32(len(head)))
	return append(append(out, head...), blob...)
}

// testPBF — файл: заголовок, блок узлов (плотных, со смещением блока) и
// блок с линией и отношением.
func testPBF(features ...string) []byte {
	if features == nil {
		features = []string{"OsmSchema-V0.6", "DenseNodes"}
	}
	var header []byte
	for _, f := range features {
		header = append(header, pbBytes(4, []byte(f))...)
	}
	strs := func(ss ...string) []byte {
		var b []byte
		for _, s := range ss {
			b = append(b, pbBytes(1, []byte(s))...)
		}
		return pbBytes(1, b)
	}
	// Строки: 1 name, 2 Дніпро, 3 place, 4 city, 5 highway, 6 primary, 7 outer, 8 type, 9 multipolygon.
	st := strs("", "name", "Дніпро", "place", "city", "highway", "primary", "outer", "type", "multipolygon")
	// Узлы 10, 11, 15; у 11 — теги. Смещение широты 1e9 нанградусов (1°),
	// granularity 100: координата 1e-7° — единица.
	dense := append(pbPacked(1, zig(10), zig(1), zig(4)),
		pbPacked(8, zig(484650000), zig(10), zig(-20))...)
	dense = append(dense, pbPacked(9, zig(350400000), zig(5), zig(5))...)
	dense = append(dense, pbPacked(10, 0, 1, 2, 3, 4, 0, 0)...)
	nodes := append(append(st, pbBytes(2, pbBytes(2, dense))...), pbVar(19, 1_000_000_000)...)
	way := append(pbVar(1, 100), pbPacked(2, 5)...)
	way = append(way, pbPacked(3, 6)...)
	way = append(way, pbPacked(8, zig(10), zig(1), zig(4))...)
	rel := append(pbVar(1, 7), pbPacked(2, 8)...)
	rel = append(rel, pbPacked(3, 9)...)
	rel = append(rel, pbPacked(8, 7)...)
	rel = append(rel, pbPacked(9, zig(100))...)
	rel = append(rel, pbPacked(10, memberWay)...)
	data := append(st, pbBytes(2, append(pbBytes(3, way), pbBytes(4, rel)...))...)
	var f []byte
	f = append(f, pbfBlob("OSMHeader", header, true)...)
	f = append(f, pbfBlob("OSMData", nodes, true)...)
	f = append(f, pbfBlob("OSMData", data, false)...)
	return f
}

func TestReadPBF(t *testing.T) {
	type node struct {
		id       int64
		lat, lon int32
		tags     osmTags
	}
	var nodes []node
	var ways []pbfWay
	var rels []pbfRel
	var order []string
	err := readPBF(context.Background(), bytes.NewReader(testPBF()), pbfHandler{
		node: func(id int64, lat, lon int32, tags osmTags) {
			nodes = append(nodes, node{id, lat, lon, tags})
			order = append(order, "n")
		},
		way: func(id int64, refs []int64, tags osmTags) {
			ways = append(ways, pbfWay{id, refs, tags})
			order = append(order, "w")
		},
		relation: func(id int64, ms []osmMember, tags osmTags) {
			rels = append(rels, pbfRel{id, ms, tags})
			order = append(order, "r")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []node{
		{10, 494650000, 350400000, nil}, // 48.465° + смещение 1°
		{11, 494650010, 350400005, osmTags{"name", "Дніпро", "place", "city"}},
		{15, 494649990, 350400010, nil},
	}
	if !reflect.DeepEqual(nodes, want) {
		t.Errorf("nodes %+v", nodes)
	}
	if len(ways) != 1 || ways[0].id != 100 || !reflect.DeepEqual(ways[0].refs, []int64{10, 11, 15}) || ways[0].tags.get("highway") != "primary" {
		t.Errorf("ways %+v", ways)
	}
	if len(rels) != 1 || rels[0].tags.get("type") != "multipolygon" ||
		!reflect.DeepEqual(rels[0].members, []osmMember{{memberWay, 100, "outer"}}) {
		t.Errorf("relations %+v", rels)
	}
	if !reflect.DeepEqual(order, []string{"n", "n", "n", "w", "r"}) {
		t.Errorf("order %v", order)
	}
}

// Ненужные виды не разбираются; незнакомая обязательная возможность и
// битый файл — ошибка.
func TestReadPBFErrors(t *testing.T) {
	n := 0
	if err := readPBF(context.Background(), bytes.NewReader(testPBF()), pbfHandler{
		way: func(int64, []int64, osmTags) { n++ },
	}); err != nil || n != 1 {
		t.Errorf("ways only: %v, %d", err, n)
	}
	err := readPBF(context.Background(), bytes.NewReader(testPBF("OsmSchema-V0.6", "HistoricalInformation")), pbfHandler{})
	if !errors.Is(err, errPBF) {
		t.Errorf("unknown feature: %v", err)
	}
	f := testPBF()
	if err := readPBF(context.Background(), bytes.NewReader(f[:len(f)-5]), pbfHandler{}); !errors.Is(err, errPBF) {
		t.Errorf("cut file: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := readPBF(ctx, bytes.NewReader(f), pbfHandler{}); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

// Обзор блоков: заголовки без распаковки; чтение выбранных блоков —
// с тем, что в них (номера, охват узлов).
func TestPBFIndex(t *testing.T) {
	f := testPBF()
	r := bytes.NewReader(f)
	bs, err := pbfIndex(r, int64(len(f)))
	if err != nil || len(bs) != 2 {
		t.Fatalf("%v, %d blobs", err, len(bs))
	}
	var infos []blobInfo
	ways := 0
	err = readBlobs(context.Background(), r, bs[1:], pbfHandler{way: func(int64, []int64, osmTags) { ways++ }},
		func(_ int, bi blobInfo) { infos = append(infos, bi) })
	if err != nil || ways != 1 || len(infos) != 1 || !infos[0].ways || infos[0].wayMin != 100 || infos[0].nodes {
		t.Errorf("way blob: %v, %d ways, %+v", err, ways, infos)
	}
	infos = nil
	readBlobs(context.Background(), r, bs[:1], pbfHandler{node: func(int64, int32, int32, osmTags) {}},
		func(_ int, bi blobInfo) { infos = append(infos, bi) })
	if b := infos[0]; b.nodeMin != 10 || b.nodeMax != 15 || b.south != 494649990 || b.north != 494650010 || b.east != 350400010 {
		t.Errorf("node blob %+v", b)
	}
	if _, err := pbfIndex(r, int64(len(f))-3); !errors.Is(err, errPBF) {
		t.Errorf("cut: %v", err)
	}
}
