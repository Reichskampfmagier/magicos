package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/jpeg" // снимки Esri — JPEG
	_ "image/png"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	xdraw "golang.org/x/image/draw"
)

// Спутник — Esri World Imagery, только онлайн: тайлы держатся в памяти
// (как и тайлы карты), на диск не пишутся — условия Esri запрещают
// хранить и выгружать тайлы.
//
// По условиям Esri тайлы берутся с ключом ArcGIS Location Platform
// (бесплатно до 2 млн тайлов в месяц): ключ — в KeysFile с правами 600,
// в адрес запроса он идёт параметром token (заголовок этот сервер не
// принимает). Адрес с ключом не попадает ни в ошибки на экране, ни в
// логи. Свой адрес снимков — в настройках (ImageryURL): с ним ключ не
// нужен и не посылается.
//
// Подпись Esri видна в углу карты (EsriAttribution).

const (
	EsriURL         = "https://ibasemaps-api.arcgis.com/arcgis/rest/services/World_Imagery/MapServer/tile/{z}/{y}/{x}"
	EsriAttribution = "Source: Esri, Vantor, Earthstar Geographics, and the GIS User Community"

	// KeysFile — ключи доступа, от домашней папки: JSON {"esri": "…"},
	// права 600.
	KeysFile = ".config/magicos/map-keys"
)

// errNoKey — ключа Esri нет, а свой адрес снимков не задан.
var errNoKey = errors.New("no key")

// errNoTile — снимка этого тайла нет (Esri с ключом отвечает 404 там, где
// на крупном зуме съёмки нет): берётся тайл крупнее (fetchUp).
var errNoTile = errors.New("no image here")

// ImageryUp — на сколько зумов вверх искать снимок, если на этом его нет.
const ImageryUp = 3

// keys — ключи доступа из KeysFile. Sentinel — ID конфигурации Sentinel
// Hub в Copernicus Data Space (им подписываются запросы WMTS).
type keys struct {
	Esri     string `json:"esri,omitempty"`
	Sentinel string `json:"sentinel,omitempty"`
}

// loadKeys читает ключи. Файла нет — ключей нет; файл читают другие
// (права шире 600) — ошибка, ключи не берутся.
func loadKeys() (keys, error) {
	var k keys
	home, err := os.UserHomeDir()
	if err != nil {
		return k, err
	}
	path := filepath.Join(home, KeysFile)
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return k, nil
	}
	if err != nil {
		return k, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return k, fmt.Errorf("map-keys: chmod 600")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return k, err
	}
	if err := json.Unmarshal(data, &k); err != nil {
		return k, errors.New("map-keys: not JSON")
	}
	k.Esri, k.Sentinel = strings.TrimSpace(k.Esri), strings.TrimSpace(k.Sentinel)
	return k, nil
}

// imagery — откуда брать снимки: адрес по шаблону {z}/{y}/{x} и ключ.
type imagery struct {
	tmpl   string
	key    string // посылается только на EsriURL
	err    error  // почему снимков не будет (нет ключа, файл ключей)
	client *http.Client

	mu    sync.Mutex
	cache map[tileKey]*image.NRGBA // последние снимки — только в памяти
	order []tileKey
}

// cached — снимок из памяти; nil — нет. Картинку не менять: она общая.
func (im *imagery) cached(k tileKey) *image.NRGBA {
	im.mu.Lock()
	defer im.mu.Unlock()
	return im.cache[k]
}

// keep — запомнить снимок; старые уходят (MemTiles).
func (im *imagery) keep(k tileKey, img *image.NRGBA) {
	im.mu.Lock()
	defer im.mu.Unlock()
	if im.cache == nil {
		im.cache = map[tileKey]*image.NRGBA{}
	}
	if _, ok := im.cache[k]; !ok {
		im.order = append(im.order, k)
	}
	im.cache[k] = img
	for len(im.order) > MemTiles {
		delete(im.cache, im.order[0])
		im.order = im.order[1:]
	}
}

// newImagery — источник снимков по настройкам и ключам.
func newImagery(set settings, k keys, kerr error) *imagery {
	im := &imagery{tmpl: set.ImageryURL, client: &http.Client{Timeout: TileTimeout}}
	if im.tmpl == "" {
		im.tmpl = EsriURL
		im.key = k.Esri
		switch {
		case kerr != nil:
			im.err = kerr
		case im.key == "":
			im.err = errNoKey
		}
	}
	return im
}

// imageryResult — чем кончилась загрузка снимка.
type imageryResult struct {
	img  *image.NRGBA
	took time.Duration
	err  error
}

// fetch — снимок тайла k из сети.
func (im *imagery) fetch(k tileKey) imageryResult {
	if im.err != nil {
		return imageryResult{err: im.err}
	}
	u := tileURL(im.tmpl, k)
	if im.key != "" {
		u += "?token=" + url.QueryEscape(im.key)
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return imageryResult{err: errors.New("bad imagery URL")}
	}
	req.Header.Set("User-Agent", UserAgent)
	start := time.Now()
	resp, err := im.client.Do(req)
	if err != nil {
		return imageryResult{err: hideURL(err)}
	}
	defer resp.Body.Close()
	took := time.Since(start)
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxTileBytes+1))
	switch {
	case err != nil:
		return imageryResult{took: took, err: hideURL(err)}
	case len(body) > MaxTileBytes:
		return imageryResult{took: took, err: errors.New("tile too big")}
	case resp.StatusCode == http.StatusNotFound:
		return imageryResult{took: took, err: errNoTile}
	case resp.StatusCode != http.StatusOK:
		return imageryResult{took: took, err: fmt.Errorf("imagery: %s", resp.Status)}
	}
	img, err := decodeImagery(body)
	return imageryResult{img: img, took: took, err: err}
}

// fetchUp — снимок тайла k (из памяти, если уже был); нет его — кусок
// тайла зумом крупнее, растянутый (до ImageryUp зумов вверх). Картинку не
// менять: она общая с памятью (veil делает копию).
func (im *imagery) fetchUp(k tileKey) imageryResult {
	if img := im.cached(k); img != nil {
		return imageryResult{img: img}
	}
	r := im.fetch(k)
	for up := 1; r.err == errNoTile && up <= ImageryUp && k.z-up >= 0; up++ {
		p := tileKey{k.z - up, k.x >> up, k.y >> up}
		pr := im.fetch(p)
		pr.took += r.took
		if pr.err == nil {
			pr.img = zoomPart(pr.img, up, k.x&(1<<up-1), k.y&(1<<up-1))
		}
		r = pr
	}
	if r.err == nil {
		im.keep(k, r.img)
	}
	return r
}

// zoomPart — кусок (x, y) из 2^up × 2^up картинки тайла, растянутый на
// весь тайл.
func zoomPart(src *image.NRGBA, up, x, y int) *image.NRGBA {
	s := TileSize >> up
	part := image.Rect(x*s, y*s, (x+1)*s, (y+1)*s)
	img := image.NewNRGBA(image.Rect(0, 0, TileSize, TileSize))
	xdraw.ApproxBiLinear.Scale(img, img.Rect, src, part, xdraw.Src, nil)
	return img
}

// decodeImagery — картинка тайла. Esri на ошибку (нет ключа, ключ
// неверный) отвечает 200 и JSON вместо картинки — это ошибка с его
// текстом.
func decodeImagery(b []byte) (*image.NRGBA, error) {
	if t := bytes.TrimSpace(b); len(t) > 0 && t[0] == '{' {
		var e struct {
			Error struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(t, &e) == nil && e.Error.Message != "" {
			if e.Error.Code == 498 {
				return nil, errors.New("invalid key")
			}
			return nil, errors.New(strings.TrimSuffix(e.Error.Message, "."))
		}
		return nil, errors.New("imagery: not an image")
	}
	if e := serviceError(b); e != "" { // OGC (Sentinel Hub) — ошибка в XML
		return nil, errors.New(e)
	}
	src, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, errors.New("imagery: not an image")
	}
	img := image.NewNRGBA(image.Rect(0, 0, TileSize, TileSize))
	draw.Draw(img, img.Rect, src, src.Bounds().Min, draw.Src)
	return img, nil
}

// hideURL — ошибка сети без адреса запроса (в нём ключ).
func hideURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		if ue.Timeout() {
			return timeoutErr{}
		}
		return ue.Err
	}
	return err
}

// timeoutErr — сервер не ответил вовремя (net.Error с Timeout).
type timeoutErr struct{}

func (timeoutErr) Error() string   { return "no answer" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }
