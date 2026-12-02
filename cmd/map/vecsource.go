package main

import (
	"encoding/json"
	"errors"
	"image"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"magicos/internal/theme"
)

// Векторные тайлы скачанных областей (PMTiles, переведённые из файлов
// OSM, region.go): внутри них карта рисуется своим рендером (vrender.go),
// снаружи — растровые тайлы OSM. Зумы крупнее, чем есть в файле, — из
// тайла-предка.

// RegionsDir — папка скачанных областей по умолчанию, от $XDG_DATA_HOME:
// в ней <имя>.pmtiles и <имя>.osm.pbf (имя — catArea.fileID).
const RegionsDir = "magicos/map/regions"

// vecSource — открытый файл области.
type vecSource struct {
	pm   *pmtiles
	path string
	id   string // код области (имя файла без .pmtiles)
	size int64
	f    *os.File
	ver  int      // версия тайлов (TilesVersion, у планеты WorldVersion); 0 — старше, чем её стали писать
	poly *polygon // контур области из метаданных; nil — нет
}

// regionsDir — где лежат скачанные области: из настроек или по умолчанию.
func regionsDir(set settings) string {
	if set.RegionsDir != "" {
		return set.RegionsDir
	}
	base := dataDir()
	if base == "" {
		return ""
	}
	return filepath.Join(base, RegionsDir)
}

// openRegion — открыть файл области. nil, nil — файла нет.
func openRegion(path string) (*vecSource, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	pm, err := openPMTiles(f)
	if err != nil {
		f.Close()
		return nil, err
	}
	if pm.h.tileType != 1 {
		f.Close()
		return nil, errors.New("region file has no vector tiles")
	}
	fi, _ := f.Stat()
	var size int64
	if fi != nil {
		size = fi.Size()
	}
	id := strings.TrimSuffix(filepath.Base(path), ".pmtiles")
	v := &vecSource{pm: pm, path: path, id: id, size: size, f: f}
	if b, err := pm.meta(); err == nil {
		var m regionMeta
		if json.Unmarshal(b, &m) == nil {
			v.ver = m.Tiles
			if len(m.Rings) > 0 {
				v.poly = &polygon{rings: m.Rings, holes: m.Holes}
			}
		}
	}
	return v, nil
}

// vecSet — все скачанные области. Тайл рисуется из первой, где он есть.
type vecSet struct {
	dir     string
	sources []*vecSource
	err     string // какой-то файл не читается
}

// openRegions — открыть все области в папке dir. Нет папки — пустой набор.
func openRegions(dir string) *vecSet {
	s := &vecSet{dir: dir}
	if dir == "" {
		return s
	}
	// Недокачанное и недопереведённое (карту закрыли посреди загрузки) —
	// удалить.
	for _, pat := range []string{".*.pmtiles.*", ".*.osm.pbf.*"} {
		tmp, _ := filepath.Glob(filepath.Join(dir, pat))
		for _, p := range tmp {
			os.Remove(p)
		}
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "*.pmtiles"))
	for _, p := range paths {
		v, err := openRegion(p)
		switch {
		case err != nil:
			s.err = filepath.Base(p) + ": " + err.Error()
		case v != nil:
			s.sources = append(s.sources, v)
		}
	}
	return s
}

// close — закрыть файлы (не сразу: тайлы, которые рисуются из них сейчас,
// должны дорисоваться).
func (s *vecSet) close() {
	if s == nil {
		return
	}
	srcs := s.sources
	time.AfterFunc(30*time.Second, func() {
		for _, v := range srcs {
			v.f.Close()
		}
	})
}

// has — скачана ли область id; размер файла.
func (s *vecSet) has(id string) (int64, bool) {
	if s == nil {
		return 0, false
	}
	for _, v := range s.sources {
		if v.id == id {
			return v.size, true
		}
	}
	return 0, false
}

// stale — первая область со старыми тайлами, у которой сохранён файл
// OSM: её можно перевести заново; nil — таких нет.
// skip — какие не трогать (не вышло или отменили).
func (s *vecSet) stale(skip map[string]bool) *vecSource {
	if s == nil {
		return nil
	}
	for _, v := range s.sources {
		if skip[v.id] {
			continue
		}
		if v.isWorld() { // планета — скачивается заново: исходных файлов нет
			if v.ver < WorldVersion {
				return v
			}
			continue
		}
		if v.ver >= TilesVersion {
			continue
		}
		if _, err := os.Stat(pbfPath(s.dir, v.id)); err == nil {
			return v
		}
	}
	return nil
}

// path — файл области id в папке набора.
func (s *vecSet) path(id string) string { return filepath.Join(s.dir, id+".pmtiles") }

// vecLayers — слои, которые рисуем (остальные не разбираем).
var vecLayers = map[string]bool{
	"earth": true, "water": true, "landuse": true, "landcover": true, "buildings": true,
	"roads": true, "boundaries": true, "places": true, "misc": true,
}

// render — тайл k своим рендером; nil — в файле его нет (вне региона).
func (v *vecSource) render(k tileKey, c theme.MapColors, lk look) (*image.NRGBA, []placeLabel, error) {
	z, x, y := k.z, k.x, k.y
	sub := subTile{1, 0, 0}
	if top := int(v.pm.h.maxZoom); z > top { // крупнее, чем в файле, — кусок предка
		d := z - top
		sub = subTile{1 << d, x & (1<<d - 1), y & (1<<d - 1)}
		z, x, y = top, x>>d, y>>d
	}
	b, err := v.pm.tile(z, x, y)
	if err != nil || b == nil {
		return nil, nil, err
	}
	ls, err := decodeMVT(b, vecLayers)
	if err != nil {
		return nil, nil, err
	}
	st := vecStyle{c: c, emph: lk.emph, zoom: k.z, noPaths: lk.noPaths, noPeaks: lk.noPeaks, overlay: lk.overlay}
	return renderVector(ls, st, sub), placeLabels(ls, sub, k.z, lk), nil
}
