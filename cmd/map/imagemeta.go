package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"net/http"
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Блок image для Esri: дата снимка под прицелом, поставщик и разрешение.
//
// Дата — из слоёв метаданных World Imagery (по слою на разрешение, у
// записи — зумы, на которых её снимок виден). Сервер с ключом их не
// отдаёт, поэтому запрос идёт на публичный адрес (EsriMetaURL): один на
// точку, когда карта остановилась (MetaDelay), а не на каждый сдвиг.

const (
	EsriMetaURL = "https://services.arcgisonline.com/arcgis/rest/services/World_Imagery/MapServer/identify"
	// MetaLayers — слои метаданных: разрешения от 1,9 см до 150 м.
	MetaLayers = "all:5,6,7,8,9,10,11,12,13,14,15,16,17,18"
	MetaDelay  = 600 * time.Millisecond
)

// imageMeta — о снимке под прицелом.
type imageMeta struct {
	date string // 2025-06-16; "" — неизвестно
	src  string // Vantor 0.34 m
	err  string
}

// metaFor — вид, для которого спрашивают: точка и зум (у снимка дата
// зависит от зума).
type metaFor struct {
	lat, lon float64
	zoom     int
}

func (m model) metaPoint() metaFor {
	r := func(v float64) float64 { return float64(int(v*1e4)) / 1e4 } // ~10 м: дрожь не спрашивает заново
	return metaFor{r(m.view.Lat), r(m.view.Lon), m.view.Zoom}
}

type metaTickMsg struct{ at metaFor }

type metaMsg struct {
	at   metaFor
	meta imageMeta
}

// wantsMeta — снимок на экране и он от Esri (свой адрес снимков — чужие
// метаданные не подходят).
func (m model) wantsMeta() bool {
	return m.mode != modeMap && imageryNames[m.imagery] == "esri" && m.set.ImageryURL == "" && m.im.err == nil
}

// syncMeta — вид сменился: спросить дату, когда карта постоит MetaDelay.
func (m model) syncMeta() (model, tea.Cmd) {
	at := m.metaPoint()
	if !m.wantsMeta() || at == m.metaAt {
		return m, nil
	}
	m.metaAt = at
	return m, tea.Tick(MetaDelay, func(time.Time) tea.Msg { return metaTickMsg{at} })
}

// metaUpdate — сообщения метаданных; ok — их.
func (m model) metaUpdate(msg tea.Msg) (model, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case metaTickMsg:
		if msg.at != m.metaAt || !m.wantsMeta() {
			return m, nil, true // карта ушла дальше
		}
		client := m.im.client
		return m, func() tea.Msg { return metaMsg{msg.at, fetchMeta(client, msg.at)} }, true
	case metaMsg:
		if msg.at == m.metaAt {
			m.meta = msg.meta
		}
		return m, nil, true
	}
	return m, nil, false
}

// fetchMeta — дата и поставщик снимка в точке at на её зуме.
func fetchMeta(client *http.Client, at metaFor) imageMeta {
	d := 0.01
	u := fmt.Sprintf("%s?geometry=%f,%f&geometryType=esriGeometryPoint&sr=4326&layers=%s&tolerance=0"+
		"&mapExtent=%f,%f,%f,%f&imageDisplay=256,256,96&returnGeometry=false&f=json",
		EsriMetaURL, at.lon, at.lat, MetaLayers, at.lon-d, at.lat-d, at.lon+d, at.lat+d)
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return imageMeta{err: "bad request"}
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return imageMeta{err: hideURL(err).Error()}
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return imageMeta{err: "no answer"}
	}
	meta, err := parseMeta(b, at.zoom)
	if err != nil {
		return imageMeta{err: err.Error()}
	}
	return meta
}

// parseMeta — ответ identify: запись, чей снимок виден на зуме z.
func parseMeta(b []byte, z int) (imageMeta, error) {
	var r struct {
		Results []struct {
			Attributes map[string]any `json:"attributes"`
		} `json:"results"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return imageMeta{}, errors.New("not JSON")
	}
	if r.Error != nil {
		return imageMeta{}, errors.New(r.Error.Message)
	}
	num := func(a map[string]any, k string) (float64, bool) {
		switch v := a[k].(type) {
		case float64:
			return v, true
		case string:
			f, err := strconv.ParseFloat(v, 64)
			return f, err == nil
		}
		return 0, false
	}
	for _, res := range r.Results {
		a := res.Attributes
		lo, ok1 := num(a, "MinMapLevel")
		hi, ok2 := num(a, "MaxMapLevel")
		if !ok1 || !ok2 || float64(z) < lo || float64(z) > hi {
			continue
		}
		var meta imageMeta
		if d, ok := num(a, "SRC_DATE"); ok && d > 19000000 {
			n := int(d)
			meta.date = fmt.Sprintf("%04d-%02d-%02d", n/10000, n/100%100, n%100)
		}
		name, _ := a["NICE_DESC"].(string)
		if res, ok := num(a, "SRC_RES"); ok {
			name += " " + strconv.FormatFloat(res, 'f', -1, 64) + " m"
		}
		meta.src = name
		return meta, nil
	}
	return imageMeta{}, nil // о снимке на этом зуме ничего
}

// Прозрачность снимка, %: в гибриде он чуть уходит в фон — линии карты
// поверх читаются лучше; в режиме спутника — как есть.
const (
	HybridOpacity    = 80
	SatelliteOpacity = 100
)

// veil — копия снимка с прозрачностью pct % на фоне bg.
func veil(src *image.NRGBA, bg color.Color, pct int) *image.NRGBA {
	img := image.NewNRGBA(src.Rect)
	copy(img.Pix, src.Pix)
	if pct <= 0 || pct >= 100 || bg == nil { // 0 — не задано: плотный
		return img
	}
	r, g, b, _ := bg.RGBA()
	c := [3]int{int(r >> 8), int(g >> 8), int(b >> 8)}
	a := pct * 256 / 100
	p := img.Pix
	for i := 0; i < len(p); i += 4 {
		for j := range 3 {
			p[i+j] = uint8(c[j] + (int(p[i+j])-c[j])*a/256)
		}
		p[i+3] = 255
	}
	return img
}
