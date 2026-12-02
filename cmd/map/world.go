package main

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
)

// Карта всей планеты — из данных Natural Earth (naturalearthdata.com,
// общественное достояние) в одном из трёх масштабов: чем мельче, тем
// меньше файл и тем раньше по зуму кончаются подробности. В каталоге
// областей — ветка World с тремя масштабами; качается и удаляется как
// область. Файлы Natural Earth (shapefile в zip) переводятся в свои
// тайлы теми же слоями, что и области OSM, и удаляются.
//
// Планета — подложка: тайл рисуется из неё, а скачанные области
// ложатся поверх, каждая внутри своего контура (vecset.go).

// NEURL — откуда файлы Natural Earth: {масштаб}/{раздел}/ne_{масштаб}_{имя}.zip.
const NEURL = "https://naciscdn.org/naturalearth/"

// worldScale — масштаб планеты: код Natural Earth, подпись, самый
// крупный зум тайлов.
type worldScale struct {
	code, name string
	maxZoom    int
}

// worldScales — масштабы от мелкого к крупному.
var worldScales = []worldScale{
	{"110m", "World 1:110M", 3},
	{"50m", "World 1:50M", 5},
	{"10m", "World 1:10M", 8},
}

// neLayer — файл Natural Earth: раздел, имя и в каких масштабах есть.
type neLayer struct {
	section, name string
	scales        string // коды через пробел
}

// neLayers — какие файлы берём.
var neLayers = []neLayer{
	{"physical", "ocean", "110m 50m 10m"},
	{"physical", "coastline", "110m 50m 10m"},
	{"physical", "lakes", "110m 50m 10m"},
	{"physical", "rivers_lake_centerlines", "110m 50m 10m"},
	{"physical", "glaciated_areas", "110m 50m 10m"},
	{"cultural", "admin_0_boundary_lines_land", "110m 50m 10m"},
	{"cultural", "admin_1_states_provinces_lines", "50m 10m"},
	{"cultural", "populated_places_simple", "110m 50m 10m"},
	{"cultural", "urban_areas", "50m 10m"},
	{"cultural", "roads", "10m"},
	{"cultural", "railroads", "10m"},
}

// neFiles — адреса файлов масштаба code.
func neFiles(code string) (urls, names []string) {
	for _, l := range neLayers {
		if strings.Contains(" "+l.scales+" ", " "+code+" ") {
			urls = append(urls, NEURL+code+"/"+l.section+"/ne_"+code+"_"+l.name+".zip")
			names = append(names, l.name)
		}
	}
	return urls, names
}

// worldAreas — ветка World каталога: корень и масштабы.
func worldAreas() *catArea {
	box := [4]float64{-180, -WorldLat, 180, WorldLat}
	root := &catArea{ID: "world", Name: "World", Box: box, search: "world planet"}
	for _, s := range worldScales {
		root.Kids = append(root.Kids, &catArea{ID: "world/" + s.code, Name: s.name, Parent: "world",
			World: s.code, Box: box, Depth: 1, search: strings.ToLower(s.name + " world planet " + s.code)})
	}
	return root
}

// WorldLat — край карты по широте (Web Mercator).
const WorldLat = 85.0511

// worldPoly — контур всей карты.
func worldPoly() polygon {
	return polygon{rings: [][][2]float64{{{-180, -WorldLat}, {180, -WorldLat}, {180, WorldLat}, {-180, WorldLat}, {-180, -WorldLat}}}}
}

// worldBytes — сколько скачивать для масштаба code (сумма размеров файлов).
func worldBytes(ctx context.Context, client *http.Client, code string) (uint64, error) {
	urls, _ := neFiles(code)
	var sum uint64
	for _, u := range urls {
		n, err := remoteSize(ctx, client, u)
		if err != nil {
			return 0, err
		}
		sum += n
	}
	return sum, nil
}

// getWorld — скачать файлы масштаба code и перевести их в тайлы
// <dir>/world~<code>.pmtiles. d.done — скачано байт.
func getWorld(ctx context.Context, client *http.Client, dir, code string, d *download) error {
	urls, names := neFiles(code)
	files := map[string][]byte{}
	for i, u := range urls {
		b, err := fetchCounted(ctx, client, u, &d.done)
		if err != nil {
			return fmt.Errorf("%s: %w", names[i], err)
		}
		files[names[i]] = b
	}
	d.stage.Store(dlBuilding)
	sc := worldScales[0]
	for _, s := range worldScales {
		if s.code == code {
			sc = s
		}
	}
	feats, err := worldFeats(files, sc.maxZoom)
	if err != nil {
		return err
	}
	d.built.Store(300)
	out := filepath.Join(dir, strings.ReplaceAll("world/"+code, "/", "~")+".pmtiles")
	return writeTiles(ctx, feats, worldPoly(), out, sc.maxZoom)
}

// fetchCounted — тело ответа на GET url; done растёт по мере прихода.
func fetchCounted(ctx context.Context, client *http.Client, url string, done *atomic.Uint64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("map server: %s", resp.Status)
	}
	var buf bytes.Buffer
	b := make([]byte, 1<<16)
	for {
		n, rerr := resp.Body.Read(b)
		buf.Write(b[:n])
		done.Add(uint64(n))
		if rerr == io.EOF {
			return buf.Bytes(), nil
		}
		if rerr != nil {
			return nil, rerr
		}
	}
}

// writeTiles — тайлы зумов 0…maxZoom из объектов feats области poly в
// файл out (одной полосой: объектов немного).
func writeTiles(ctx context.Context, feats []vfeat, poly polygon, out string, maxZoom int) error {
	w, err := newTileWriter(out)
	if err != nil {
		return err
	}
	w.maxZoom = maxZoom
	if err := writeZooms(ctx, w, feats, 0, maxZoom, strip{0, 1}, poly.cover(), poly.box()); err != nil {
		w.finishFailed()
		return err
	}
	return w.finish(poly.box(), poly, WorldVersion)
}

// shapes — фигуры и свойства файла name из архивов files.
func shapes(files map[string][]byte, name string, fields ...string) ([]shpShape, []dbfRecord, error) {
	b, ok := files[name]
	if !ok {
		return nil, nil, nil // в этом масштабе файла нет
	}
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", name, err)
	}
	read := func(ext string) ([]byte, error) {
		for _, f := range zr.File {
			if strings.HasSuffix(strings.ToLower(f.Name), ext) {
				r, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer r.Close()
				return io.ReadAll(io.LimitReader(r, 512<<20))
			}
		}
		return nil, fmt.Errorf("%s: no %s", name, ext)
	}
	shp, err := read(".shp")
	if err != nil {
		return nil, nil, err
	}
	dbf, err := read(".dbf")
	if err != nil {
		return nil, nil, err
	}
	ss, err := readShp(shp)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", name, err)
	}
	rs, err := readDbf(dbf, fields...)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", name, err)
	}
	if len(rs) != len(ss) {
		return nil, nil, fmt.Errorf("%s: %d shapes, %d records", name, len(ss), len(rs))
	}
	return ss, rs, nil
}

// lonLatWorld — точка (долгота, широта) в доли мира.
func lonLatWorld(q [2]float64) wpt {
	x, y := project(min(max(q[1], -WorldLat), WorldLat), q[0], 0)
	return wpt{x / TileSize, y / TileSize}
}

// shapeParts — части фигуры в долях мира. Многоугольник: внешние кольца
// (по часовой на экране), после каждого — его дыры.
func shapeParts(s shpShape) [][]wpt {
	var parts [][]wpt
	for _, p := range s.parts {
		q := make([]wpt, len(p))
		for i, v := range p {
			q[i] = lonLatWorld(v)
		}
		parts = append(parts, q)
	}
	if s.kind != 5 {
		return parts
	}
	var outer, holes [][]wpt
	for _, r := range parts {
		if len(r) < 4 {
			continue
		}
		// В shapefile внешние кольца — по часовой; на экране (север
		// сверху) — тоже по часовой: площадь больше нуля.
		if ringArea(r) > 0 {
			outer = append(outer, orient(r, true))
		} else {
			holes = append(holes, orient(r, false))
		}
	}
	holesOf := make([][][]wpt, len(outer))
	for _, h := range holes {
		for i, o := range outer {
			if inRing(h[0], o) {
				holesOf[i] = append(holesOf[i], h)
				break
			}
		}
	}
	var out [][]wpt
	for i, o := range outer {
		out = append(out, o)
		out = append(out, holesOf[i]...)
	}
	return out
}

// neZoom — с какого зума виден объект Natural Earth: поле min_zoom (или
// from, если его нет), не крупнее maxZoom.
func neZoom(r dbfRecord, from, maxZoom int) int {
	z := from
	if v, ok := r.num("min_zoom"); ok && v > 0 {
		z = int(math.Ceil(v))
	}
	return min(max(z, 0), maxZoom)
}

// worldFeats — объекты карты из файлов Natural Earth.
func worldFeats(files map[string][]byte, maxZoom int) ([]vfeat, error) {
	var out []vfeat
	add := func(layer string, typ geomType, z int, parts [][]wpt, tags map[string]any) {
		if len(parts) == 0 {
			return
		}
		out = append(out, vfeat{layer: layer, typ: typ, minZoom: z, src: int64(len(out) + 1), parts: parts, tags: tags, box: bound(parts)})
	}
	type layerDef struct {
		file   string
		fields []string
		each   func(s shpShape, r dbfRecord, parts [][]wpt)
	}
	defs := []layerDef{
		{"ocean", nil, func(_ shpShape, _ dbfRecord, p [][]wpt) {
			add("water", geomPolygon, 0, p, map[string]any{"kind": "ocean"})
		}},
		{"coastline", nil, func(_ shpShape, _ dbfRecord, p [][]wpt) {
			add("water", geomLine, 0, p, map[string]any{"kind": "coastline"})
		}},
		{"lakes", []string{"min_zoom", "name"}, func(_ shpShape, r dbfRecord, p [][]wpt) {
			add("water", geomPolygon, neZoom(r, 2, maxZoom), p, map[string]any{"kind": "water"})
		}},
		{"rivers_lake_centerlines", []string{"min_zoom", "name", "featurecla"}, func(_ shpShape, r dbfRecord, p [][]wpt) {
			tags := map[string]any{"kind": "river"}
			if n := r.str("name"); n != "" {
				tags["name"] = n
			}
			add("water", geomLine, neZoom(r, 3, maxZoom), p, tags)
		}},
		{"glaciated_areas", []string{"min_zoom"}, func(_ shpShape, r dbfRecord, p [][]wpt) {
			add("landuse", geomPolygon, neZoom(r, 2, maxZoom), p, map[string]any{"kind": "glacier"})
		}},
		{"urban_areas", []string{"min_zoom"}, func(_ shpShape, r dbfRecord, p [][]wpt) {
			add("landuse", geomPolygon, neZoom(r, 4, maxZoom), p, map[string]any{"kind": "residential"})
		}},
		{"admin_0_boundary_lines_land", nil, func(_ shpShape, _ dbfRecord, p [][]wpt) {
			add("boundaries", geomLine, 0, p, map[string]any{"kind": "region", "admin_level": "2"})
		}},
		{"admin_1_states_provinces_lines", []string{"min_zoom"}, func(_ shpShape, r dbfRecord, p [][]wpt) {
			add("boundaries", geomLine, neZoom(r, 4, maxZoom), p, map[string]any{"kind": "region", "admin_level": "4"})
		}},
		{"roads", []string{"min_zoom", "type", "expressway", "name"}, func(_ shpShape, r dbfRecord, p [][]wpt) {
			kind, detail := "major_road", "secondary"
			switch {
			case r.str("type") == "Ferry Route" || r.str("type") == "Ferry, seasonal":
				add("misc", geomLine, neZoom(r, 5, maxZoom), p, map[string]any{"kind": "ferry"})
				return
			case r.str("expressway") == "1":
				kind, detail = "highway", "motorway"
			case r.str("type") == "Major Highway":
				kind, detail = "highway", "trunk"
			case r.str("type") == "Secondary Highway":
				kind, detail = "major_road", "primary"
			}
			tags := map[string]any{"kind": kind, "kind_detail": detail}
			if n := r.str("name"); n != "" && len([]rune(n)) <= 8 { // короткое имя — номер трассы
				tags["ref"] = n
			}
			add("roads", geomLine, neZoom(r, 5, maxZoom), p, tags)
		}},
		{"railroads", []string{"scalerank"}, func(_ shpShape, r dbfRecord, p [][]wpt) {
			z := 6
			if v, ok := r.num("scalerank"); ok {
				z = min(max(int(v)-2, 4), maxZoom)
			}
			add("roads", geomLine, z, p, map[string]any{"kind": "rail", "kind_detail": "rail"})
		}},
		{"populated_places_simple", []string{"min_zoom", "name", "pop_max", "featurecla"}, func(_ shpShape, r dbfRecord, p [][]wpt) {
			name := r.str("name")
			if name == "" {
				return
			}
			pop, _ := r.num("pop_max")
			detail := "town"
			if pop >= 100_000 || strings.Contains(r.str("featurecla"), "capital") {
				detail = "city"
			}
			z := neZoom(r, 4, maxZoom)
			rank := int64(0)
			if pop >= 1 {
				rank = int64(min(math.Log2(pop)*0.75, 15))
			}
			add("places", geomPoint, z, p, map[string]any{"kind": "locality", "kind_detail": detail, "name": name,
				"min_zoom": int64(z), "population_rank": rank})
		}},
	}
	for _, d := range defs {
		ss, rs, err := shapes(files, d.file, d.fields...)
		if err != nil {
			return nil, err
		}
		for i, s := range ss {
			if s.kind == 0 || len(s.parts) == 0 {
				continue
			}
			d.each(s, rs[i], shapeParts(s))
		}
	}
	return out, nil
}
