package main

import (
	"image"
	"image/draw"
	"sort"
	"strings"

	"golang.org/x/image/vector"

	"magicos/internal/theme"
)

// Тайл из нескольких файлов: снизу — планета (самая подробная из
// скачанных), поверх — области, каждая только внутри своего контура
// (контур — в метаданных её тайлов). Так на стыке области и планеты нет
// пустых краёв тайла области. Подписи планеты внутри областей убираются:
// там свои, подробнее.

// isWorld — файл планеты (world.go), а не области.
func (v *vecSource) isWorld() bool { return strings.HasPrefix(v.id, "world~") }

// render — тайл k: планета и области поверх; nil — нигде нет.
func (s *vecSet) render(k tileKey, c theme.MapColors, lk look) (*image.NRGBA, []placeLabel, error) {
	if s == nil {
		return nil, nil, nil
	}
	lon0, lat0, lon1, lat1 := tileBox(k.z, k.x, k.y)
	var worlds, regions []*vecSource
	for _, v := range s.sources {
		h := v.pm.h
		if lon1 < h.minLon || lon0 > h.maxLon || lat1 < h.minLat || lat0 > h.maxLat {
			continue
		}
		if v.isWorld() {
			worlds = append(worlds, v)
		} else {
			regions = append(regions, v)
		}
	}
	sort.SliceStable(worlds, func(i, j int) bool { return worlds[i].pm.h.maxZoom > worlds[j].pm.h.maxZoom })

	// Области: картинка и маска контура.
	type part struct {
		img    *image.NRGBA
		labels []placeLabel
		mask   *image.Alpha // nil — весь тайл
	}
	var parts []part
	var firstErr error
	full := false // тайл целиком внутри какой-то области — планета не нужна
	for _, v := range regions {
		img, labels, err := v.render(k, c, lk)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		if img == nil {
			continue
		}
		m := regionMask(v.poly, k)
		parts = append(parts, part{img, labels, m})
		if m == nil || opaque(m) {
			full = true
			break
		}
	}
	var base *image.NRGBA
	var labels []placeLabel
	if !full {
		for _, w := range worlds {
			img, ls, err := w.render(k, c, lk)
			if err != nil && firstErr == nil {
				firstErr = err
			}
			if img != nil {
				base, labels = img, ls
				break
			}
		}
	}
	switch {
	case len(parts) == 0:
		return base, labels, firstErr
	case base == nil:
		if len(parts) == 1 || full {
			p := parts[len(parts)-1]
			if full || p.mask == nil {
				return p.img, p.labels, nil
			}
		}
		base = image.NewNRGBA(image.Rect(0, 0, TileSize, TileSize))
		if !lk.overlay { // у гибрида под линиями — прозрачно
			draw.Draw(base, base.Rect, image.NewUniform(c.Land), image.Point{}, draw.Src)
		}
	}
	// Подписи планеты — только вне областей.
	kept := labels[:0:0]
	for _, l := range labels {
		inside := false
		for _, p := range parts {
			if p.mask == nil || p.mask.AlphaAt(int(l.x), int(l.y)).A > 127 {
				inside = true
				break
			}
		}
		if !inside {
			kept = append(kept, l)
		}
	}
	out := image.NewNRGBA(base.Rect)
	draw.Draw(out, out.Rect, base, image.Point{}, draw.Src)
	for _, p := range parts {
		if p.mask == nil {
			draw.Draw(out, out.Rect, p.img, image.Point{}, draw.Src)
		} else {
			if lk.overlay { // линии планеты внутри области — стереть: там свои
				draw.DrawMask(out, out.Rect, image.Transparent, image.Point{}, p.mask, image.Point{}, draw.Src)
			}
			draw.DrawMask(out, out.Rect, p.img, image.Point{}, p.mask, image.Point{}, draw.Over)
		}
		kept = append(kept, p.labels...)
	}
	return out, kept, nil
}

// regionMask — где в тайле k область с контуром poly (непрозрачно —
// внутри); nil — контура нет, область — весь тайл.
func regionMask(poly *polygon, k tileKey) *image.Alpha {
	if poly == nil {
		return nil
	}
	n := float64(int(1) << k.z)
	z := vector.NewRasterizer(TileSize, TileSize)
	add := func(rings [][][2]float64, outer bool) {
		for _, r := range rings {
			ring := make([]wpt, 0, len(r)+1)
			for _, q := range r {
				ring = append(ring, lonLatWorld(q))
			}
			if len(ring) < 3 {
				continue
			}
			if ring[0] != ring[len(ring)-1] {
				ring = append(ring, ring[0])
			}
			ring = orient(ring, outer)
			at := func(p wpt) (float32, float32) {
				return float32((p.X*n - float64(k.x)) * TileSize), float32((p.Y*n - float64(k.y)) * TileSize)
			}
			z.MoveTo(at(ring[0]))
			for _, p := range ring[1:] {
				z.LineTo(at(p))
			}
			z.ClosePath()
		}
	}
	add(poly.rings, true)
	add(poly.holes, false)
	m := image.NewAlpha(image.Rect(0, 0, TileSize, TileSize))
	z.Draw(m, m.Rect, image.Opaque, image.Point{})
	return m
}

// opaque — маска непрозрачна целиком.
func opaque(m *image.Alpha) bool {
	for _, a := range m.Pix {
		if a != 255 {
			return false
		}
	}
	return true
}
