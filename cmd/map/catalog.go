package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Каталог областей Geofabrik (https://download.geofabrik.de/technical.html):
// один JSON со всеми выгрузками — номер, имя, родитель, ссылки на файл
// OSM и контур. Скачивается, когда впервые открывают панель regions,
// и лежит в кеше; старше CatalogMaxAge — скачивается заново (не вышло —
// берётся старый).
//
// Отступление от каталога одно: Крым (по ISO — UA-43) у Geofabrik внутри
// России, у нас — внутри Украины и под своим именем, как в пакете geo.
// Сам файл Украины у Geofabrik Крым включает.

const (
	CatalogURL    = "https://download.geofabrik.de/index-v1.json"
	CatalogFile   = "geofabrik.json" // в кеше карты
	CatalogMaxAge = 7 * 24 * time.Hour
)

// catalogFixes — свои родители и имена для областей каталога.
var catalogFixes = map[string]struct{ parent, name string }{
	"crimean-fed-district": {"ukraine", "Crimea"},
}

// catArea — область каталога.
type catArea struct {
	ID     string
	Name   string
	Parent string
	PBF    string     // адрес файла OSM
	World  string     // масштаб планеты Natural Earth (world.go); "" — область OSM
	Box    [4]float64 // охват: запад, юг, восток, север
	Poly   polygon    // контур
	Kids   []*catArea // по имени
	Depth  int        // 0 — континент
	search string     // имя и номер маленькими буквами
}

// catalog — все области: корни (континенты) и по номеру.
type catalog struct {
	roots []*catArea
	byID  map[string]*catArea
}

// parseCatalog — каталог из JSON Geofabrik (GeoJSON: у каждой области —
// свойства и контур MultiPolygon).
func parseCatalog(b []byte) (*catalog, error) {
	var doc struct {
		Features []struct {
			Properties struct {
				ID     string `json:"id"`
				Name   string `json:"name"`
				Parent string `json:"parent"`
				URLs   struct {
					PBF string `json:"pbf"`
				} `json:"urls"`
			} `json:"properties"`
			Geometry struct {
				Type        string          `json:"type"`
				Coordinates json.RawMessage `json:"coordinates"`
			} `json:"geometry"`
		} `json:"features"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("map catalog: %w", err)
	}
	c := &catalog{byID: map[string]*catArea{}}
	for _, f := range doc.Features {
		p := f.Properties
		if p.ID == "" || p.URLs.PBF == "" {
			continue
		}
		a := &catArea{ID: p.ID, Name: p.Name, Parent: p.Parent, PBF: p.URLs.PBF}
		if fix, ok := catalogFixes[p.ID]; ok {
			a.Parent, a.Name = fix.parent, fix.name
		}
		var polys [][][][2]float64
		switch f.Geometry.Type {
		case "MultiPolygon":
			if err := json.Unmarshal(f.Geometry.Coordinates, &polys); err != nil {
				return nil, fmt.Errorf("map catalog: %s: %w", p.ID, err)
			}
		case "Polygon":
			var poly [][][2]float64
			if err := json.Unmarshal(f.Geometry.Coordinates, &poly); err != nil {
				return nil, fmt.Errorf("map catalog: %s: %w", p.ID, err)
			}
			polys = [][][][2]float64{poly}
		default:
			continue // без контура не знаем, где область
		}
		for _, poly := range polys {
			for i, r := range poly {
				if len(r) > 0 && r[0] != r[len(r)-1] {
					r = append(r, r[0])
				}
				if i == 0 {
					a.Poly.rings = append(a.Poly.rings, r)
				} else {
					a.Poly.holes = append(a.Poly.holes, r)
				}
			}
		}
		if len(a.Poly.rings) == 0 {
			continue
		}
		a.Box = a.Poly.box()
		a.search = strings.ToLower(a.Name + " " + a.ID)
		c.byID[a.ID] = a
	}
	for _, a := range c.byID {
		if p := c.byID[a.Parent]; p != nil && p != a {
			p.Kids = append(p.Kids, a)
		} else {
			c.roots = append(c.roots, a)
		}
	}
	byName := func(as []*catArea) {
		sort.Slice(as, func(i, j int) bool { return as[i].Name < as[j].Name })
	}
	byName(c.roots)
	var walk func(as []*catArea, d int)
	walk = func(as []*catArea, d int) {
		for _, a := range as {
			a.Depth = d
			byName(a.Kids)
			walk(a.Kids, d+1)
		}
	}
	walk(c.roots, 0)
	if len(c.roots) == 0 {
		return nil, errors.New("map catalog is empty")
	}
	// Планета — первой веткой.
	w := worldAreas()
	c.roots = append([]*catArea{w}, c.roots...)
	c.byID[w.ID] = w
	for _, k := range w.Kids {
		c.byID[k.ID] = k
	}
	return c, nil
}

// match — подходит ли область под поиск q (маленькими буквами).
func (a *catArea) match(q string) bool { return strings.Contains(a.search, q) }

// fileID — имя файлов области на диске: номер без «/» (us/texas → us~texas).
func (a *catArea) fileID() string { return strings.ReplaceAll(a.ID, "/", "~") }

// catalogPath — каталог в кеше карты.
func catalogPath() string {
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "magicos", "map", CatalogFile)
}

// loadCatalog — каталог из кеша path, если он свежий, иначе с сервера url
// (и в кеш); сервер не ответил — старый из кеша.
func loadCatalog(ctx context.Context, client *http.Client, url, path string, now time.Time) (*catalog, error) {
	cached, err := os.ReadFile(path)
	if err == nil {
		if fi, err := os.Stat(path); err == nil && now.Sub(fi.ModTime()) < CatalogMaxAge {
			if c, err := parseCatalog(cached); err == nil {
				return c, nil
			}
		}
	}
	b, ferr := fetch(ctx, client, url)
	if ferr == nil {
		c, err := parseCatalog(b)
		if err == nil {
			if path != "" {
				writeFile(path, b) // кеш не записался — скачаем в следующий раз
			}
			return c, nil
		}
		ferr = err
	}
	if cached != nil {
		if c, err := parseCatalog(cached); err == nil {
			return c, nil
		}
	}
	return nil, ferr
}

// fetch — тело ответа на GET url.
func fetch(ctx context.Context, client *http.Client, url string) ([]byte, error) {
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
	return io.ReadAll(resp.Body)
}
