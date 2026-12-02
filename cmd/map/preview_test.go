package main

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"magicos/internal/theme"
)

// Предпросмотр карты для разработки: файл OSM → тайлы → картинки PNG
// нескольких мест, во всех акцентах. Обычный go test его пропускает.
//
//	MAP_PBF=путь/к/области.osm.pbf MAP_OUT=папка \
//	MAP_VIEWS="44.95,34.10,14;44.6,33.5,12" go test -run TestPreview ./cmd/map
//
// Тайлы строятся заново, только если их ещё нет в MAP_OUT или задан
// MAP_REBUILD=1. Контур области — прямоугольник MAP_BOX («запад,юг,восток,
// север»), по умолчанию — Крым; MAP_AREA — номер области каталога: её
// настоящий контур из каталога в кеше.
func TestPreview(t *testing.T) {
	pbf, out := os.Getenv("MAP_PBF"), os.Getenv("MAP_OUT")
	if pbf == "" || out == "" {
		t.Skip("MAP_PBF and MAP_OUT not set")
	}
	box := [4]float64{32.4, 44.3, 36.7, 46.3}
	if s := os.Getenv("MAP_BOX"); s != "" {
		for i, v := range strings.Split(s, ",") {
			box[i], _ = strconv.ParseFloat(v, 64)
		}
	}
	tiles := filepath.Join(out, "preview.pmtiles")
	if _, err := os.Stat(tiles); err != nil || os.Getenv("MAP_REBUILD") != "" {
		poly := polygon{rings: [][][2]float64{{{box[0], box[1]}, {box[2], box[1]}, {box[2], box[3]}, {box[0], box[3]}, {box[0], box[1]}}}}
		if id := os.Getenv("MAP_AREA"); id != "" { // настоящий контур — из каталога в кеше
			b, err := os.ReadFile(catalogPath())
			if err != nil {
				t.Fatal(err)
			}
			c, err := parseCatalog(b)
			if err != nil || c.byID[id] == nil {
				t.Fatalf("area %s: %v", id, err)
			}
			poly = c.byID[id].Poly
		}
		if err := buildRegion(context.Background(), pbf, poly, tiles, func(float64) {}); err != nil {
			t.Fatal(err)
		}
	}
	src, err := openRegion(tiles)
	if err != nil || src == nil {
		t.Fatal(err)
	}
	defer src.f.Close()
	st := theme.New(true)
	for i, vs := range strings.Split(os.Getenv("MAP_VIEWS"), ";") {
		var v view
		var z float64
		if _, err := fmt.Sscanf(vs, "%f,%f,%f", &v.Lat, &v.Lon, &z); err != nil {
			t.Fatalf("view %q: %v", vs, err)
		}
		v.Zoom = int(z)
		for e, name := range emphNames {
			if os.Getenv("MAP_EMPH") != "" && os.Getenv("MAP_EMPH") != name {
				continue
			}
			cache := map[tileKey][]placeLabel{}
			get := func(k tileKey) *image.NRGBA {
				img, ls, err := src.render(k, st.Map, look{emph: e})
				if err != nil {
					t.Fatal(err)
				}
				cache[k] = ls
				return img
			}
			ms := mapSrc{get: get, labels: func(k tileKey) []placeLabel { return cache[k] }, show: settings{}.namesShown()}
			img := mapImage(st, v, 120, 40, 10, 20, ms)
			f, err := os.Create(filepath.Join(out, fmt.Sprintf("v%d-%s.png", i, name)))
			if err != nil {
				t.Fatal(err)
			}
			png.Encode(f, img)
			f.Close()
		}
	}
}

// Предпросмотр планеты: MAP_WORLD=110m|50m|10m MAP_OUT=папка MAP_VIEWS=…
// — скачать масштаб (если файла ещё нет), перевести и нарисовать виды.
func TestPreviewWorld(t *testing.T) {
	code, out := os.Getenv("MAP_WORLD"), os.Getenv("MAP_OUT")
	if code == "" || out == "" {
		t.Skip("MAP_WORLD and MAP_OUT not set")
	}
	tiles := filepath.Join(out, "world~"+code+".pmtiles")
	if _, err := os.Stat(tiles); err != nil || os.Getenv("MAP_REBUILD") != "" {
		d := &download{}
		start := time.Now()
		if err := getWorld(context.Background(), mapClient, out, code, d); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %d bytes, %v", code, d.done.Load(), time.Since(start))
	}
	src, err := openRegion(tiles)
	if err != nil || src == nil {
		t.Fatal(err)
	}
	defer src.f.Close()
	st := theme.New(true)
	for i, vs := range strings.Split(os.Getenv("MAP_VIEWS"), ";") {
		var v view
		var z float64
		if _, err := fmt.Sscanf(vs, "%f,%f,%f", &v.Lat, &v.Lon, &z); err != nil {
			t.Fatalf("view %q: %v", vs, err)
		}
		v.Zoom = int(z)
		cache := map[tileKey][]placeLabel{}
		get := func(k tileKey) *image.NRGBA {
			img, ls, err := src.render(k, st.Map, look{})
			if err != nil {
				t.Fatal(err)
			}
			cache[k] = ls
			return img
		}
		ms := mapSrc{get: get, labels: func(k tileKey) []placeLabel { return cache[k] }, show: settings{}.namesShown()}
		f, err := os.Create(filepath.Join(out, fmt.Sprintf("w%s-%d.png", code, i)))
		if err != nil {
			t.Fatal(err)
		}
		png.Encode(f, mapImage(st, v, 120, 40, 10, 20, ms))
		f.Close()
	}
}

// Предпросмотр всей папки MAP_OUT сразу — планета и области, как в
// карте: MAP_SET=1 MAP_OUT=папка MAP_VIEWS=…
func TestPreviewSet(t *testing.T) {
	out := os.Getenv("MAP_OUT")
	if os.Getenv("MAP_SET") == "" || out == "" {
		t.Skip("MAP_SET and MAP_OUT not set")
	}
	set := openRegions(out)
	st := theme.New(true)
	// MAP_IMAGERY — адрес снимков {z}/{y}/{x}: гибрид, снимок под линиями.
	var im *imagery
	if u := os.Getenv("MAP_IMAGERY"); u != "" {
		im = newImagery(settings{ImageryURL: u}, keys{}, nil)
	}
	for i, vs := range strings.Split(os.Getenv("MAP_VIEWS"), ";") {
		var v view
		var z float64
		if _, err := fmt.Sscanf(vs, "%f,%f,%f", &v.Lat, &v.Lon, &z); err != nil {
			t.Fatalf("view %q: %v", vs, err)
		}
		v.Zoom = int(z)
		cache := map[tileKey][]placeLabel{}
		store := newTileStore("", "")
		get := func(k tileKey) *image.NRGBA {
			if im != nil {
				msg := loadHybrid(store, set, im, k, st.Map, look{overlay: true}).(tileMsg)
				cache[k] = store.labels(k)
				if !msg.ok {
					return nil
				}
				return store.get(k)
			}
			img, ls, err := set.render(k, st.Map, look{})
			if err != nil {
				t.Fatal(err)
			}
			cache[k] = ls
			return img
		}
		ms := mapSrc{get: get, labels: func(k tileKey) []placeLabel { return cache[k] }, show: settings{}.namesShown()}
		f, err := os.Create(filepath.Join(out, fmt.Sprintf("s%d.png", i)))
		if err != nil {
			t.Fatal(err)
		}
		png.Encode(f, mapImage(st, v, 120, 40, 10, 20, ms))
		f.Close()
	}
}
