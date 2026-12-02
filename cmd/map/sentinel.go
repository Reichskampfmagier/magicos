package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Sentinel-2 — самые новые снимки с облачностью. Даты и облачность — из
// каталога Earth Search (без ключа): сцены над точкой прицела за
// S2Days дней. Снимок на дату — тайлы WMTS Sentinel Hub в Copernicus Data
// Space: запрос подписан ID конфигурации (keys.Sentinel, меню P), он
// лежит в адресе, поэтому ошибки сети — без адреса (hideURL).
//
// Облачность в каталоге — на всю сцену (около 110×110 км), а не на кадр:
// так и подписано («scene»).
//
// Подпись в углу — «Contains modified Copernicus Sentinel data <год>».

const (
	S2SearchURL  = "https://earth-search.aws.element84.com/v1/search"
	S2Collection = "sentinel-2-l2a"
	S2WMTS       = "https://sh.dataspace.copernicus.eu/ogc/wmts/"
	S2Layer      = "TRUE-COLOR-S2L2A"
	S2Days       = 365 // за сколько дней искать сцены
	S2MaxScenes  = 200 // сцен в одном ответе каталога, не больше
	S2Cell       = 0.1 // точка поиска — по сетке в столько градусов (~10 км)
	CloudMaxDef  = 30  // порог облачности по умолчанию, %
	CloudStep    = 10  // шаг порога (S), %; порог — от CloudStep до 100
)

// scene — дата съёмки над точкой и облачность сцены (у нескольких сцен
// одного дня — меньшая).
type scene struct {
	date  string // 2025-11-01
	cloud float64
}

// s2At — точка поиска сцен: центр по сетке S2Cell.
type s2At struct{ lat, lon float64 }

func (m model) s2Point() s2At {
	r := func(v float64) float64 { return math.Round(v/S2Cell) * S2Cell }
	return s2At{r(m.view.Lat), r(m.view.Lon)}
}

type s2TickMsg struct{ at s2At }

type s2ScenesMsg struct {
	at     s2At
	scenes []scene
	err    error
}

// sentinelUI — даты над точкой, выбранная дата и ожидание каталога.
type sentinelUI struct {
	at     s2At    // для какой точки сцены (или ждём их)
	scenes []scene // новые первыми
	busy   bool
	err    string
	date   string   // выбранная дата; "" — нет подходящей
	im     *imagery // тайлы на эту дату
}

// sentinelOn — сейчас нужен Sentinel: снимок на экране и выбран он.
func (m model) sentinelOn() bool {
	return m.mode != modeMap && imageryNames[m.imagery] == "sentinel"
}

// syncS2 — точка прицела сменилась: спросить каталог, когда карта
// постоит MetaDelay.
func (m model) syncS2() (model, tea.Cmd) {
	at := m.s2Point()
	if !m.sentinelOn() || at == m.s2.at {
		return m, nil
	}
	m.s2.at, m.s2.busy, m.s2.err = at, true, ""
	return m, tea.Tick(MetaDelay, func(time.Time) tea.Msg { return s2TickMsg{at} })
}

// s2Update — сообщения Sentinel; ok — их.
func (m model) s2Update(msg tea.Msg) (model, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case s2TickMsg:
		if msg.at != m.s2.at {
			return m, nil, true // карта ушла дальше
		}
		client := m.im.client
		now := time.Now()
		return m, func() tea.Msg {
			sc, err := searchScenes(client, msg.at, now)
			return s2ScenesMsg{msg.at, sc, err}
		}, true
	case s2ScenesMsg:
		if msg.at != m.s2.at {
			return m, nil, true
		}
		m.s2.busy = false
		if msg.err != nil {
			m.s2.err = msg.err.Error()
			return m, nil, true
		}
		m.s2.scenes = msg.scenes
		return m.pickS2Date(), nil, true
	}
	return m, nil, false
}

// pickS2Date — дата снимка: выбранная, если она есть над точкой и не
// облачнее порога; иначе самая новая подходящая.
func (m model) pickS2Date() model {
	date := ""
	for _, s := range m.s2.scenes {
		if s.cloud > float64(m.cloudMax()) {
			continue
		}
		if s.date == m.s2.date {
			date = s.date
			break
		}
		if date == "" {
			date = s.date
		}
	}
	return m.setS2Date(date)
}

// setS2Date — снимок на дату d: свои тайлы, прежние перерисуются.
func (m model) setS2Date(d string) model {
	if d == m.s2.date && m.s2.im != nil {
		return m
	}
	m.s2.date = d
	m.s2.im = newSentinel(m.keys.Sentinel, d, m.im.client)
	if m.sentinelOn() {
		m.isrc = source{}
		m.tiles.restyle()
	}
	return m
}

// newSentinel — тайлы Sentinel Hub на дату d; ключа или даты нет — с
// ошибкой.
func newSentinel(id, d string, client *http.Client) *imagery {
	im := &imagery{client: client}
	switch {
	case id == "":
		im.err = errNoKey
	case d == "":
		im.err = errNoScenes
	default:
		q := url.Values{
			"SERVICE": {"WMTS"}, "REQUEST": {"GetTile"}, "VERSION": {"1.0.0"},
			"LAYER": {S2Layer}, "STYLE": {"default"}, "FORMAT": {"image/jpeg"},
			"TILEMATRIXSET": {"PopularWebMercator256"},
			"TIME":          {d}, "MAXCC": {"100"}, "SHOWLOGO": {"false"},
		}
		// {z}, {x}, {y} — без экранирования: их подставит tileURL.
		im.tmpl = S2WMTS + url.PathEscape(id) + "?" + q.Encode() + "&TILEMATRIX={z}&TILECOL={x}&TILEROW={y}"
	}
	return im
}

// errNoScenes — над точкой нет снимков не облачнее порога.
var errNoScenes = errors.New("no clear scenes")

// cloudMax — порог облачности, %.
func (m model) cloudMax() int {
	if m.set.CloudMax <= 0 {
		return CloudMaxDef
	}
	return min(max(m.set.CloudMax, CloudStep), 100)
}

// setCloudMax — новый порог (S, строка clouds): берётся самый новый
// снимок не облачнее его; выбор запоминается.
func (m model) setCloudMax(v int) (model, tea.Cmd) {
	v = min(max(v, CloudStep), 100)
	if v == m.cloudMax() {
		return m, nil
	}
	m.set.CloudMax = v
	m.s2.date = "" // самый новый подходящий
	m = m.pickS2Date()
	return m, m.saveSet()
}

// stepS2Date — дата на d снимков: −1 — старше, +1 — новее; листаются
// только снимки не облачнее порога, по краям — упор.
func (m model) stepS2Date(d int) model {
	var ok []string // новые первыми
	cur := -1
	for _, s := range m.s2.scenes {
		if s.cloud > float64(m.cloudMax()) {
			continue
		}
		if s.date == m.s2.date {
			cur = len(ok)
		}
		ok = append(ok, s.date)
	}
	if len(ok) == 0 {
		return m
	}
	i := 0
	if cur >= 0 {
		i = min(max(cur-d, 0), len(ok)-1) // → новее — к началу списка
	}
	return m.setS2Date(ok[i])
}

// s2Scene — выбранная сцена; false — нет.
func (m model) s2Scene() (scene, bool) {
	for _, s := range m.s2.scenes {
		if s.date == m.s2.date {
			return s, true
		}
	}
	return scene{}, false
}

// searchScenes — сцены Sentinel-2 над точкой at за S2Days дней до now:
// по дням, новые первыми.
func searchScenes(client *http.Client, at s2At, now time.Time) ([]scene, error) {
	body, _ := json.Marshal(map[string]any{
		"collections": []string{S2Collection},
		"intersects":  map[string]any{"type": "Point", "coordinates": []float64{at.lon, at.lat}},
		"datetime":    now.AddDate(0, 0, -S2Days).UTC().Format(time.RFC3339) + "/" + now.UTC().Format(time.RFC3339),
		"limit":       S2MaxScenes,
		"sortby":      []map[string]string{{"field": "properties.datetime", "direction": "desc"}},
		"fields":      map[string]any{"include": []string{"properties.datetime", "properties.eo:cloud_cover"}, "exclude": []string{"assets", "links", "geometry"}},
	})
	req, err := http.NewRequest(http.MethodPost, S2SearchURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, hideURL(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, errors.New("no answer")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("catalog: %s", resp.Status)
	}
	return parseScenes(b)
}

// parseScenes — ответ каталога: сцены по дням (облачность — меньшая за
// день), новые первыми.
func parseScenes(b []byte) ([]scene, error) {
	var r struct {
		Features []struct {
			Properties struct {
				Datetime string   `json:"datetime"`
				Cloud    *float64 `json:"eo:cloud_cover"`
			} `json:"properties"`
		} `json:"features"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, errors.New("catalog: not JSON")
	}
	byDay := map[string]float64{}
	for _, f := range r.Features {
		p := f.Properties
		if len(p.Datetime) < 10 || p.Cloud == nil {
			continue
		}
		d := p.Datetime[:10]
		if c, ok := byDay[d]; !ok || *p.Cloud < c {
			byDay[d] = *p.Cloud
		}
	}
	out := make([]scene, 0, len(byDay))
	for d, c := range byDay {
		out = append(out, scene{d, c})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].date > out[j].date })
	return out, nil
}

// s2Attribution — подпись Copernicus с годом снимка.
func (m model) s2Attribution() string {
	year := time.Now().Year()
	if len(m.s2.date) >= 4 {
		fmt.Sscan(m.s2.date[:4], &year)
	}
	return fmt.Sprintf("Contains modified Copernicus Sentinel data %d", year)
}

// serviceError — текст ошибки OGC (XML ServiceException), "" — не она.
func serviceError(b []byte) string {
	s := string(b)
	i := strings.Index(s, "<ServiceException ")
	if i < 0 {
		i = strings.Index(s, "<ServiceException>")
	}
	if i < 0 { // не путать с <ServiceExceptionReport>
		return ""
	}
	s = s[i:]
	if j := strings.Index(s, ">"); j >= 0 {
		s = s[j+1:]
	}
	if j := strings.Index(s, "<"); j >= 0 {
		s = s[:j]
	}
	return strings.TrimSpace(s)
}
