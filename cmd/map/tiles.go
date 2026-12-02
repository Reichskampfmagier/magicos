package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"io/fs"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Растровые тайлы OSM — по правилам OSMF
// (https://operations.osmfoundation.org/policies/tiles/):
//   - адрес https://tile.openstreetmap.org/{z}/{x}/{y}.png, его можно
//     сменить в настройках (TileURL);
//   - свой постоянный User-Agent (UserAgent), не тот, что у Go по умолчанию;
//   - кеш на диске по заголовкам сервера (Cache-Control, Expires), без них —
//     TileTTL; устаревший тайл перезапрашивается условно (If-None-Match,
//     If-Modified-Since), «не кешировать» не шлём;
//   - грузятся только тайлы, которые сейчас видны: никакой предзагрузки;
//   - подпись «© OpenStreetMap contributors» видна на карте (Attribution).

const (
	DefaultTileURL = "https://tile.openstreetmap.org/{z}/{x}/{y}.png"
	UserAgent      = "MagicOS-map/0.1"
	Attribution    = "© OpenStreetMap contributors"

	TileTTL      = 7 * 24 * time.Hour    // если сервер не сказал, сколько хранить
	TileTimeout  = 15 * time.Second      // один запрос
	MaxFetch     = 4                     // тайлов в пути одновременно
	MaxTileBytes = 2 << 20               // тайл больше — что-то не так
	MemTiles     = 400                   // тайлов в памяти (готовых к рисованию)
	FailRetry    = 30 * time.Second      // тайл не пришёл — снова не раньше
	TileCacheMax = 300 << 20             // кеш на диске больше — старое удаляется
	TileCacheMin = TileCacheMax * 8 / 10 // …до этого размера
)

// tileKey — тайл: зум и номер (x по долготе, y по широте).
type tileKey struct{ z, x, y int }

func (k tileKey) String() string { return fmt.Sprintf("%d/%d/%d", k.z, k.x, k.y) }

// visibleTiles — тайлы, которые видны на карте w×h пикселей с видом v:
// сначала ближние к центру. x — по кругу (за линией перемены дат), y — в
// пределах мира.
func visibleTiles(v view, w, h float64) []tileKey {
	n := 1 << v.Zoom
	cx, cy := project(v.Lat, v.Lon, v.Zoom)
	x0, y0 := cx-w/2, cy-h/2
	var out []tileKey
	type ranked struct {
		k tileKey
		d float64
	}
	var r []ranked
	seen := map[tileKey]bool{}
	for ty := int(math.Floor(y0 / TileSize)); float64(ty*TileSize) < y0+h; ty++ {
		if ty < 0 || ty >= n {
			continue
		}
		for tx := int(math.Floor(x0 / TileSize)); float64(tx*TileSize) < x0+w; tx++ {
			k := tileKey{v.Zoom, ((tx % n) + n) % n, ty}
			if seen[k] {
				continue
			}
			seen[k] = true
			dx := float64(tx*TileSize+TileSize/2) - cx
			dy := float64(ty*TileSize+TileSize/2) - cy
			r = append(r, ranked{k, dx*dx + dy*dy})
		}
	}
	sort.SliceStable(r, func(i, j int) bool { return r[i].d < r[j].d })
	for _, t := range r {
		out = append(out, t.k)
	}
	return out
}

// tileURL — адрес тайла k по шаблону с {z}, {x}, {y}.
func tileURL(tmpl string, k tileKey) string {
	return strings.NewReplacer("{z}", strconv.Itoa(k.z), "{x}", strconv.Itoa(k.x), "{y}", strconv.Itoa(k.y)).Replace(tmpl)
}

// tileMeta — заголовки, по которым тайл перезапрашивается: лежат рядом
// с тайлом на диске.
type tileMeta struct {
	ETag         string    `json:"etag,omitempty"`
	LastModified string    `json:"lastModified,omitempty"`
	Expires      time.Time `json:"expires"`
}

// expiry — до какого момента тайл свежий: по Cache-Control (max-age),
// потом по Expires, иначе TileTTL.
func expiry(h http.Header, now time.Time) time.Time {
	for _, d := range strings.Split(h.Get("Cache-Control"), ",") {
		d = strings.TrimSpace(d)
		if v, ok := strings.CutPrefix(d, "max-age="); ok {
			if s, err := strconv.Atoi(v); err == nil && s >= 0 {
				return now.Add(time.Duration(s) * time.Second)
			}
		}
	}
	if t, err := http.ParseTime(h.Get("Expires")); err == nil {
		return t
	}
	return now.Add(TileTTL)
}

// tileStore — тайлы источника: в памяти (готовые к рисованию) и на диске.
// Общий для всех копий модели и фоновых загрузок — под замком.
type tileStore struct {
	tmpl   string
	dir    string // кеш на диске; "" — без диска
	client *http.Client

	mu     sync.Mutex
	mem    map[tileKey]memTile
	order  []tileKey             // порядок прихода — старые уходят из памяти первыми
	flight map[tileKey]int       // в пути: стиль, которым тайл запросили
	failed map[tileKey]time.Time // не вышло: не перезапрашивать FailRetry
	style  int                   // растёт при смене стиля: тайлы прежнего — перерисовать (restyle)
}

// memTile — тайл в памяти, его подписи мест и стиль, которым он нарисован.
type memTile struct {
	img    *image.NRGBA
	labels []placeLabel
	style  int
}

func newTileStore(tmpl, dir string) *tileStore {
	return &tileStore{tmpl: tmpl, dir: dir, client: &http.Client{Timeout: TileTimeout},
		mem: map[tileKey]memTile{}, flight: map[tileKey]int{}, failed: map[tileKey]time.Time{}}
}

// tileCacheDir — кеш тайлов источника tmpl: $XDG_CACHE_HOME/magicos/map/tiles/<хост>.
func tileCacheDir(tmpl string) string {
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	host := tmpl
	if _, rest, ok := strings.Cut(tmpl, "://"); ok {
		host, _, _ = strings.Cut(rest, "/")
	}
	return filepath.Join(base, "magicos", "map", "tiles", host)
}

// get — тайл из памяти; nil — его там нет.
func (s *tileStore) get(k tileKey) *image.NRGBA {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mem[k].img
}

// take — отметить тайл как «в пути», если его нет в памяти (или он
// нарисован прежним стилем) и он ещё не в пути, а в пути меньше MaxFetch.
// true — грузить.
func (s *tileStore) take(k tileKey) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, busy := s.flight[k]
	if t, ok := s.mem[k]; ok && t.img != nil && t.style == s.style || busy || len(s.flight) >= MaxFetch {
		return false
	}
	if t, ok := s.failed[k]; ok && time.Since(t) < FailRetry {
		return false
	}
	s.flight[k] = s.style
	return true
}

// busy — сколько тайлов в пути.
func (s *tileStore) busy() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.flight)
}

// labels — подписи мест тайла из памяти.
func (s *tileStore) labels(k tileKey) []placeLabel {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mem[k].labels
}

// put — тайл пришёл (img nil — не вышло) с подписями мест (у растровых —
// нет). Он того стиля, которым его запросили: стиль сменился, пока тайл
// шёл (другая дата, режим), — тайл устаревший, его перезапросят. Не
// вышло — устаревший тайл убирается: пусто, а не чужой снимок. Старые
// уходят из памяти.
func (s *tileStore) put(k tileKey, img *image.NRGBA, labels ...placeLabel) {
	s.mu.Lock()
	defer s.mu.Unlock()
	style, asked := s.flight[k]
	if !asked {
		style = s.style
	}
	delete(s.flight, k)
	if img == nil {
		if t, ok := s.mem[k]; ok && t.style != s.style {
			delete(s.mem, k)
			if i := slices.Index(s.order, k); i >= 0 {
				s.order = slices.Delete(s.order, i, i+1)
			}
		}
		if len(s.failed) >= MemTiles { // давние неудачи забываются
			clear(s.failed)
		}
		s.failed[k] = time.Now()
		return
	}
	delete(s.failed, k)
	if _, ok := s.mem[k]; !ok {
		s.order = append(s.order, k)
	}
	s.mem[k] = memTile{img, labels, style}
	for len(s.order) > MemTiles {
		delete(s.mem, s.order[0])
		s.order = s.order[1:]
	}
}

// restyle — сменился стиль (цвета, акцент): тайлы в памяти перерисуются,
// а пока видны прежние.
func (s *tileStore) restyle() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.style++
	clear(s.failed) // новый источник или ключ — попробовать снова
}

// forgetMem — убрать всё из памяти.
func (s *tileStore) forgetMem() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mem, s.order = map[tileKey]memTile{}, nil
}

// fetchResult — чем кончилась загрузка тайла.
type fetchResult struct {
	png     []byte
	network bool          // ходили в сеть (а не взяли свежий с диска)
	took    time.Duration // сколько шёл ответ сервера
	err     error         // сеть подвела (png может быть — устаревший с диска)
}

// paths — файлы тайла на диске: картинка и заголовки.
func (s *tileStore) paths(k tileKey) (img, meta string) {
	base := filepath.Join(s.dir, strconv.Itoa(k.z), strconv.Itoa(k.x), strconv.Itoa(k.y))
	return base + ".png", base + ".json"
}

// fetch — тайл k: свежий с диска, иначе из сети (условно, если на диске
// есть устаревший). offline — в сеть не ходить, взять что есть на диске.
func (s *tileStore) fetch(k tileKey, offline bool, now time.Time) fetchResult {
	var disk []byte
	var meta tileMeta
	if s.dir != "" {
		ip, mp := s.paths(k)
		if b, err := os.ReadFile(ip); err == nil {
			disk = b
			if mb, err := os.ReadFile(mp); err == nil {
				json.Unmarshal(mb, &meta)
			}
			os.Chtimes(ip, now, now) // недавно смотрели — не удалять первым
		}
	}
	if disk != nil && now.Before(meta.Expires) {
		return fetchResult{png: disk}
	}
	if offline {
		if disk != nil {
			return fetchResult{png: disk}
		}
		return fetchResult{err: errOffline}
	}

	req, err := http.NewRequest(http.MethodGet, tileURL(s.tmpl, k), nil)
	if err != nil {
		return fetchResult{png: disk, err: err}
	}
	req.Header.Set("User-Agent", UserAgent)
	if disk != nil {
		if meta.ETag != "" {
			req.Header.Set("If-None-Match", meta.ETag)
		}
		if meta.LastModified != "" {
			req.Header.Set("If-Modified-Since", meta.LastModified)
		}
	}
	start := time.Now()
	resp, err := s.client.Do(req)
	if err != nil {
		return fetchResult{png: disk, network: true, err: err}
	}
	defer resp.Body.Close()
	took := time.Since(start)
	res := fetchResult{network: true, took: took}
	switch {
	case resp.StatusCode == http.StatusNotModified && disk != nil:
		meta.Expires = expiry(resp.Header, now)
		s.save(k, nil, meta)
		res.png = disk
	case resp.StatusCode == http.StatusOK:
		body, err := io.ReadAll(io.LimitReader(resp.Body, MaxTileBytes+1))
		if err == nil && len(body) > MaxTileBytes {
			err = errors.New("tile too big")
		}
		if err != nil {
			return fetchResult{png: disk, network: true, took: took, err: err}
		}
		meta = tileMeta{ETag: resp.Header.Get("ETag"), LastModified: resp.Header.Get("Last-Modified"),
			Expires: expiry(resp.Header, now)}
		s.save(k, body, meta)
		res.png = body
	default:
		res.png, res.err = disk, fmt.Errorf("tile server: %s", resp.Status)
	}
	return res
}

var errOffline = errors.New("offline")

// save записывает тайл (nil — только заголовки) на диск.
func (s *tileStore) save(k tileKey, png []byte, meta tileMeta) {
	if s.dir == "" {
		return
	}
	ip, mp := s.paths(k)
	if png != nil {
		if writeFile(ip, png) != nil {
			return
		}
	}
	if b, err := json.Marshal(meta); err == nil {
		writeFile(mp, b)
	}
}

// decodeTile — PNG тайла в картинку TileSize×TileSize, приглушённую shade.
func decodeTile(b []byte, shade func(*image.NRGBA)) (*image.NRGBA, error) {
	src, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	img := image.NewNRGBA(image.Rect(0, 0, TileSize, TileSize))
	draw.Draw(img, img.Rect, src, src.Bounds().Min, draw.Src)
	shade(img)
	return img, nil
}

// trimCache удаляет из кеша на диске самые давние тайлы, если он больше
// max: до min. Давность — по времени файла (fetch трогает его при чтении).
func trimCache(dir string, maxSize, minSize int64) error {
	type file struct {
		path string
		size int64
		at   time.Time
	}
	var files []file
	var total int64
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return filepath.SkipAll
			}
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".png") {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		meta := strings.TrimSuffix(p, ".png") + ".json"
		size := fi.Size()
		if mi, err := os.Stat(meta); err == nil {
			size += mi.Size()
		}
		files = append(files, file{p, size, fi.ModTime()})
		total += size
		return nil
	})
	if err != nil || total <= maxSize {
		return err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].at.Before(files[j].at) })
	for _, f := range files {
		if total <= minSize {
			break
		}
		os.Remove(f.path)
		os.Remove(strings.TrimSuffix(f.path, ".png") + ".json")
		total -= f.size
	}
	return nil
}
