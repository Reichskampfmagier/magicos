package main

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// Панель regions: справа вместо objects по M. Области — из каталога
// Geofabrik (catalog.go): континенты, страны, регионы, поиск по имени,
// состояние каждой.
//
//	─ regions ─────────────────────────
//	 / ukr▏
//	 ▾ ○ Europe
//	   ▸ ● Ukraine               1.1 GB
//	       ◌ Crimea                 37%
//
// Клавиши: / — поиск (буквы — в поле, Enter или Esc — закончить); ↑↓ —
// выбор; → — раскрыть, ← — свернуть или к родителю; Enter — показать
// область на карте; F — узнать размер файла и спросить «download? 886 MB»,
// Enter — скачать файл OSM и перевести его в тайлы (region.go); X —
// «delete?» у скачанной или «cancel?» у качающейся, Enter — да. Любая
// другая клавиша снимает вопрос и работает как обычно.
//
// Первая ветка — World: вся планета из Natural Earth в трёх масштабах
// (world.go), качается и удаляется так же; файла OSM у неё нет.
//
// На диске у области — файл OSM (<имя>.osm.pbf) и тайлы (<имя>.pmtiles);
// файл OSM пока хранится: из него можно будет взять ещё что-то без
// повторного скачивания.

// Стадии загрузки.
const (
	dlMeasuring = iota // узнаём размер
	dlAsking           // размер есть, спрашиваем «download?»
	dlLoading          // качаем файл OSM
	dlBuilding         // переводим в тайлы
)

// download — загрузка области (одна за раз).
type download struct {
	id     string // область каталога
	stage  atomic.Int32
	size   uint64        // файла OSM, байт
	done   atomic.Uint64 // скачано байт
	built  atomic.Uint64 // перевод: тысячные доли
	cancel context.CancelFunc
}

// regionsUI — состояние панели. Карты и указатели — общие для копий
// модели; меняются только в Update.
type regionsUI struct {
	on      bool   // панель regions вместо objects
	query   []rune // поиск
	editing bool   // ввод в поле поиска
	picked  time.Time
	open    map[string]bool // раскрытые области
	sel     string          // выбранная область (ID каталога)
	top     int             // первая видимая строка списка
	ask     string          // вопрос у выбранной: «download?», «delete?», «cancel?»
	dl      *download
	errs    map[string]string // не вышло: ID → почему
	cat     *catalog          // nil — ещё нет
	catBusy bool              // каталог качается
	catErr  string
	stay    map[string]bool // области (имя файла), которые не переводить заново: не вышло или отменили
}

func newRegionsUI() regionsUI {
	return regionsUI{open: map[string]bool{}, errs: map[string]string{}, stay: map[string]bool{}}
}

// mapClient — HTTP для каталога и файлов OSM. Общего предела времени нет
// (файл страны качается долго): только на ответ сервера; отмена —
// контекстом.
var mapClient = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	ResponseHeaderTimeout: 30 * time.Second,
}}

// catalogSrc — откуда каталог (в тестах — свой сервер).
var catalogSrc = CatalogURL

type (
	catalogMsg struct {
		c   *catalog
		err error
	}
	sizeMsg struct {
		id   string
		size uint64
		err  error
	}
	dlDoneMsg struct {
		id   string
		err  error
		stop bool // перевод заново отменён: больше не начинать
	}
	rebuildMsg struct{} // проверить, нет ли областей со старыми тайлами
)

// loadCatalogCmd — скачать или прочитать каталог (в фоне).
func loadCatalogCmd() tea.Msg {
	c, err := loadCatalog(context.Background(), mapClient, catalogSrc, catalogPath(), time.Now())
	return catalogMsg{c, err}
}

// regionRow — строка списка: область и раскрыта ли.
type regionRow struct {
	a    *catArea
	open bool
}

// regionRows — строки списка. Без поиска — раскрытые ветви; при поиске —
// подходящие области и их родители (раскрыты сами).
func (m model) regionRows() []regionRow {
	if m.rg.cat == nil {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(string(m.rg.query)))
	var hit func(a *catArea) bool
	hit = func(a *catArea) bool {
		if a.match(q) {
			return true
		}
		for _, k := range a.Kids {
			if hit(k) {
				return true
			}
		}
		return false
	}
	var out []regionRow
	var walk func(as []*catArea)
	walk = func(as []*catArea) {
		for _, a := range as {
			open := m.rg.open[a.ID]
			if q != "" {
				if !hit(a) {
					continue
				}
				kidHit := false
				for _, k := range a.Kids {
					kidHit = kidHit || hit(k)
				}
				open = open || kidHit
			}
			out = append(out, regionRow{a, open && len(a.Kids) > 0})
			if open {
				walk(a.Kids)
			}
		}
	}
	walk(m.rg.cat.roots)
	return out
}

// selIndex — номер выбранной строки (нет такой — первая).
func selIndex(rows []regionRow, id string) int {
	for i, r := range rows {
		if r.a.ID == id {
			return i
		}
	}
	return 0
}

// toggleRegions — M: панель regions вместо objects и обратно; открытая —
// с фокусом. Каталога ещё нет — скачать.
func (m model) toggleRegions() (model, tea.Cmd) {
	m.rg.on = !m.rg.on
	m.rg.ask, m.rg.editing = "", false
	if m.rg.on {
		m.focus = focusObjects
	}
	m.fixFocus()
	if m.rg.on && m.rg.cat == nil && !m.rg.catBusy {
		m.rg.catBusy, m.rg.catErr = true, ""
		return m, tea.Batch(loadCatalogCmd, m.keepPulsing())
	}
	return m, nil
}

// regionsKey — клавиша в панели regions; false — не её.
func (m model) regionsKey(msg tea.KeyPressMsg, k string) (model, tea.Cmd, bool) {
	if m.rg.editing {
		switch k {
		case "enter", "esc", "down", "up", "tab":
			m.rg.editing = false
			if k == "tab" {
				return m, nil, false
			}
			return m, nil, k != "down" && k != "up" || m.moveSel(k)
		}
		if q, ok := theme.EditText(msg, m.rg.query, 40); ok {
			m.rg.query = q
			m.rg.top = 0
			return m, nil, true
		}
		return m, nil, true // в поле — только поле
	}
	// Вопрос у строки: Enter — да, Esc — только снять, F и X снова — ничего,
	// любая другая клавиша снимает и работает как обычно.
	if ask := m.rg.ask; ask != "" {
		switch k {
		case "enter":
			m.rg.ask = ""
			mm, cmd := m.answer(ask)
			return mm, cmd, true
		case "esc", "backspace":
			m = m.dropAsk()
			return m, nil, true
		case "f", "x":
			return m, nil, true
		}
		m = m.dropAsk()
	}
	rows := m.regionRows()
	if len(rows) == 0 && k != "/" {
		return m, nil, false
	}
	switch k {
	case "/":
		m.rg.editing, m.rg.picked = true, time.Now()
	case "up", "k", "down", "j":
		m.moveSel(k)
	case "right", "left":
		r := rows[selIndex(rows, m.rg.sel)]
		switch {
		case k == "right" && len(r.a.Kids) > 0:
			m.rg.open[r.a.ID] = true
		case k == "left" && r.open:
			m.rg.open[r.a.ID] = false
		case k == "left" && m.rg.cat.byID[r.a.Parent] != nil: // к родителю, свернуть
			m.rg.sel = r.a.Parent
			m.rg.open[r.a.Parent] = false
		}
	case "enter":
		m = m.jump(fitBox(rows[selIndex(rows, m.rg.sel)].a.Box, m.mapPx))
	case "f":
		mm, cmd := m.measure(rows[selIndex(rows, m.rg.sel)].a)
		return mm, cmd, true
	case "x":
		a := rows[selIndex(rows, m.rg.sel)].a
		m.rg.sel = a.ID
		if d := m.rg.dl; d != nil && d.id == a.ID {
			m.rg.ask = "cancel?"
		} else if _, ok := m.vec.has(a.fileID()); ok {
			m.rg.ask = "delete?"
		}
	default:
		return m, nil, false
	}
	return m, nil, true
}

// moveSel — ↑↓ по списку; держит выбранную в видимой части.
func (m *model) moveSel(k string) bool {
	rows := m.regionRows()
	if len(rows) == 0 {
		return true
	}
	i := selIndex(rows, m.rg.sel)
	switch k {
	case "up", "k":
		i = max(i-1, 0)
	case "down", "j":
		i = min(i+1, len(rows)-1)
	}
	m.rg.sel = rows[i].a.ID
	return true
}

// dropAsk — снять вопрос; у «download?» — и загрузку, которая его ждала.
func (m model) dropAsk() model {
	if m.rg.ask == "download?" && m.rg.dl != nil && m.rg.dl.stage.Load() == dlAsking {
		m.rg.dl.cancel()
		m.rg.dl = nil
	}
	m.rg.ask = ""
	return m
}

// measure — F: узнать размер файла области a (в фоне), потом спросить.
func (m model) measure(a *catArea) (model, tea.Cmd) {
	m.rg.sel = a.ID
	if _, ok := m.vec.has(a.fileID()); ok {
		return m, nil // уже скачана
	}
	if a.PBF == "" && a.World == "" {
		return m, nil // ветка без своего файла (World)
	}
	if m.rg.dl != nil {
		if m.rg.dl.id != a.ID {
			m.rg.errs[a.ID] = "one download at a time"
		}
		return m, nil
	}
	delete(m.rg.errs, a.ID)
	ctx, cancel := context.WithCancel(context.Background())
	d := &download{id: a.ID, cancel: cancel}
	d.stage.Store(dlMeasuring)
	m.rg.dl = d
	id, url, world := a.ID, a.PBF, a.World
	cmd := func() tea.Msg {
		if world != "" {
			size, err := worldBytes(ctx, mapClient, world)
			return sizeMsg{id, size, err}
		}
		size, err := remoteSize(ctx, mapClient, url)
		return sizeMsg{id, size, err}
	}
	return m, tea.Batch(cmd, m.keepPulsing())
}

// remoteSize — размер файла на сервере (HEAD).
func remoteSize(ctx context.Context, client *http.Client, url string) (uint64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("map server: %s", resp.Status)
	}
	if resp.ContentLength <= 0 {
		return 0, errors.New("map server: no file size")
	}
	return uint64(resp.ContentLength), nil
}

// answer — Enter на вопрос q у выбранной области.
func (m model) answer(q string) (model, tea.Cmd) {
	id := m.rg.sel
	a := m.rg.cat.byID[id]
	switch q {
	case "download?":
		d := m.rg.dl
		if d == nil || d.id != id || d.stage.Load() != dlAsking || a == nil {
			return m, nil
		}
		d.stage.Store(dlLoading)
		ctx, cancel := context.WithCancel(context.Background())
		d.cancel = cancel
		dir := m.vec.dir
		area := *a
		return m, tea.Batch(func() tea.Msg {
			err := getRegion(ctx, dir, &area, d)
			if errors.Is(err, context.Canceled) {
				err = nil // отменили сами
			}
			return dlDoneMsg{id: id, err: err}
		}, m.keepPulsing())
	case "cancel?":
		if d := m.rg.dl; d != nil && d.id == id {
			d.cancel()
		}
	case "delete?":
		if a == nil {
			return m, nil
		}
		for _, p := range []string{m.vec.path(a.fileID()), pbfPath(m.vec.dir, a.fileID())} {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				m.rg.errs[id] = shortErr(err)
			}
		}
		m = m.reopenRegions()
	}
	return m, nil
}

// pbfPath — файл OSM области в папке областей.
func pbfPath(dir, fid string) string { return filepath.Join(dir, fid+".osm.pbf") }

// getRegion — скачать файл OSM области a в dir и перевести его в тайлы.
// Сначала — во временные файлы рядом: оборванное не выглядит готовым.
func getRegion(ctx context.Context, dir string, a *catArea, d *download) error {
	if dir == "" {
		return errors.New("no folder for map regions")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if a.World != "" {
		return getWorld(ctx, mapClient, dir, a.World, d)
	}
	pbf := pbfPath(dir, a.fileID())
	if err := downloadFile(ctx, mapClient, a.PBF, pbf, &d.done); err != nil {
		return err
	}
	d.stage.Store(dlBuilding)
	out := filepath.Join(dir, a.fileID()+".pmtiles")
	return buildRegion(ctx, pbf, a.Poly, out, func(f float64) { d.built.Store(uint64(f * 1000)) })
}

// downloadFile — GET url в файл path (временный рядом, потом
// переименование); done — сколько байт уже пришло.
func downloadFile(ctx context.Context, client *http.Client, url, path string, done *atomic.Uint64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("map server: %s", resp.Status)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	buf := make([]byte, 1<<20)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, err := tmp.Write(buf[:n]); err != nil {
				tmp.Close()
				return err
			}
			done.Add(uint64(n))
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			tmp.Close()
			return rerr
		}
	}
	if resp.ContentLength > 0 && done.Load() != uint64(resp.ContentLength) {
		tmp.Close()
		return errors.New("map server: file cut short")
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// reopenRegions — набор скачанных областей заново (после загрузки или
// удаления); тайлы на экране перерисуются из нового набора.
func (m model) reopenRegions() model {
	old := m.vec
	m.vec = newRegions(m.set)
	m.vecErr = m.vec.err
	old.close()
	m.tiles.restyle()
	return m
}

// rebuildStale — перевести заново область со старыми тайлами (одну за
// раз и когда ничего не качается) из её сохранённого файла OSM; планету
// — скачать заново. Контур —
// из метаданных тайлов, у старых файлов его нет — из каталога. Пока идёт
// перевод, видны старые тайлы; готовые встают на их место.
func (m model) rebuildStale() (model, tea.Cmd) {
	v := m.vec.stale(m.rg.stay)
	if v == nil || m.rg.dl != nil {
		return m, nil
	}
	id := strings.ReplaceAll(v.id, "~", "/")
	ctx, cancel := context.WithCancel(context.Background())
	d := &download{id: id, cancel: cancel}
	d.stage.Store(dlBuilding)
	m.rg.dl = d
	dir, fid, poly := m.vec.dir, v.id, v.poly
	if code, ok := strings.CutPrefix(fid, "world~"); ok {
		d.stage.Store(dlLoading)
		return m, tea.Batch(func() tea.Msg {
			err := getWorld(ctx, mapClient, dir, code, d)
			if errors.Is(err, context.Canceled) {
				return dlDoneMsg{id: id, stop: true}
			}
			return dlDoneMsg{id: id, err: err}
		}, m.keepPulsing())
	}
	return m, tea.Batch(func() tea.Msg {
		if poly == nil {
			c, err := loadCatalog(ctx, mapClient, catalogSrc, catalogPath(), time.Now())
			if err != nil {
				return dlDoneMsg{id: id, err: err}
			}
			a := c.byID[id]
			if a == nil {
				return dlDoneMsg{id: id, err: errors.New("area not in catalog")}
			}
			poly = &a.Poly
		}
		err := buildRegion(ctx, pbfPath(dir, fid), *poly, filepath.Join(dir, fid+".pmtiles"),
			func(f float64) { d.built.Store(uint64(f * 1000)) })
		if errors.Is(err, context.Canceled) {
			return dlDoneMsg{id: id, stop: true}
		}
		return dlDoneMsg{id: id, err: err}
	}, m.keepPulsing())
}

// keepPulsing — кадры мигания, пока что-то идёт (загрузка — мигает).
func (m *model) keepPulsing() tea.Cmd {
	if m.pulsing {
		return nil
	}
	m.pulsing = true
	return pulse()
}

// regionsUpdate — сообщения каталога и загрузки; ok — сообщение их.
func (m model) regionsUpdate(msg tea.Msg) (model, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case catalogMsg:
		m.rg.catBusy = false
		if msg.err != nil {
			m.rg.catErr = shortErr(msg.err)
			return m, nil, true
		}
		m.rg.cat = msg.c
		if m.rg.sel == "" {
			m.rg.sel = msg.c.roots[0].ID
		}
		return m.keepTop(), nil, true
	case sizeMsg:
		d := m.rg.dl
		if d == nil || d.id != msg.id {
			return m, nil, true
		}
		if msg.err != nil {
			if !errors.Is(msg.err, context.Canceled) {
				m.rg.errs[msg.id] = shortErr(msg.err)
			}
			m.rg.dl = nil
			return m, nil, true
		}
		d.size = msg.size
		d.stage.Store(dlAsking)
		if m.rg.sel == msg.id {
			m.rg.ask = "download?"
		} else { // ушли с области, пока узнавали, — не спрашиваем
			d.cancel()
			m.rg.dl = nil
		}
		return m, nil, true
	case dlDoneMsg:
		m.rg.dl = nil
		if m.rg.ask == "cancel?" {
			m.rg.ask = ""
		}
		if msg.err != nil {
			m.rg.errs[msg.id] = shortErr(msg.err)
		}
		if msg.err != nil || msg.stop {
			m.rg.stay[strings.ReplaceAll(msg.id, "/", "~")] = true
		}
		m, cmd := m.reopenRegions().rebuildStale()
		return m, cmd, true
	case rebuildMsg:
		m, cmd := m.rebuildStale()
		return m, cmd, true
	}
	return m, nil, false
}

// shortErr — ошибка коротко: без длинных адресов.
func shortErr(err error) string {
	s := err.Error()
	if i := strings.LastIndex(s, ": "); i >= 0 && len(s) > 40 {
		s = s[i+2:]
	}
	return s
}

// fitBox — вид, в котором охват box (запад, юг, восток, север) виден
// целиком: центр охвата, самый крупный зум, при котором он влезает.
func fitBox(box [4]float64, px func() (float64, float64)) view {
	lon0, lat0, lon1, lat1 := box[0], box[1], box[2], box[3]
	w, h := px()
	z := MaxZoom
	for ; z > MinZoom; z-- {
		x0, y0 := project(lat1, lon0, z)
		x1, y1 := project(lat0, lon1, z)
		if x1-x0 <= w*0.9 && y1-y0 <= h*0.9 {
			break
		}
	}
	x0, y0 := project(lat1, lon0, z)
	x1, y1 := project(lat0, lon1, z)
	lat, lon := unproject((x0+x1)/2, (y0+y1)/2, z)
	return view{Lat: lat, Lon: lon, Zoom: z}
}

// areaState — состояние области для глифа и пояснение справа.
func (m model) areaState(a *catArea) (theme.State, string) {
	if d := m.rg.dl; d != nil && d.id == a.ID {
		switch d.stage.Load() {
		case dlMeasuring:
			return theme.Progress, "…"
		case dlAsking:
			return theme.Paused, mb(d.size)
		case dlLoading:
			pct := 0
			if d.size > 0 {
				pct = int(min(d.done.Load()*100/d.size, 100))
			}
			return theme.Progress, fmt.Sprintf("%d%%", pct)
		default:
			return theme.Progress, fmt.Sprintf("tiles %d%%", d.built.Load()/10)
		}
	}
	if e := m.rg.errs[a.ID]; e != "" {
		return theme.Error, e
	}
	if size, ok := m.vec.has(a.fileID()); ok {
		return theme.Active, mb(uint64(size))
	}
	return theme.Inactive, ""
}

// mb — размер: «112 MB», «2.0 GB».
func mb(n uint64) string {
	switch {
	case n >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	case n >= 1e6:
		return fmt.Sprintf("%d MB", int(math.Round(float64(n)/1e6)))
	}
	return fmt.Sprintf("%d KB", max(1, n/1000))
}

// regionsRows — панель regions высотой h и шириной w: поле поиска, потом
// список.
func (m model) regionsRows(st theme.Styles, w, h int) []string {
	out := make([]string, h)
	// Поле поиска.
	field := " " + st.Header.Render("/ ")
	switch {
	case m.rg.editing:
		field += st.Selected.Render(string(m.rg.query)) +
			lipgloss.NewStyle().Foreground(st.Blink(m.now, m.rg.picked)).Render(theme.GlyphCaret)
	case len(m.rg.query) > 0:
		field += st.Row.Render(string(m.rg.query))
	default:
		field += st.Dim.Render("search")
	}
	out[0] = field
	if h < 2 {
		return out
	}
	switch {
	case m.rg.catBusy:
		out[1] = " " + lipgloss.NewStyle().Foreground(st.Color(theme.Progress)).Render(theme.Glyph(theme.Progress)) +
			st.Dim.Render(" catalog…")
		return out
	case m.rg.catErr != "":
		out[1] = " " + lipgloss.NewStyle().Foreground(st.Color(theme.Error)).
			Render(theme.Glyph(theme.Error)+" "+ansi.Truncate(m.rg.catErr, max(w-4, 0), "…"))
		return out
	}
	rows := m.regionRows()
	list := h - 1
	if len(rows) == 0 {
		out[1] = st.Dim.Render(" nothing found")
		return out
	}
	sel := selIndex(rows, m.rg.sel)
	top := scrollTop(m.rg.top, sel, list, len(rows))
	for i := 0; i < list && top+i < len(rows); i++ {
		out[1+i] = m.regionLine(st, rows[top+i], top+i == sel, w)
	}
	return out
}

// scrollTop — первая видимая строка: прежняя, но так, чтобы выбранная sel
// была видна в окне из list строк при n строках всего.
func scrollTop(top, sel, list, n int) int {
	top = min(max(top, sel-list+1), sel)
	return max(0, min(top, n-list))
}

// regionsList — сколько строк списка видно (панель без поля поиска).
func (m model) regionsList() int {
	h := innerH(m.height) - 1
	if m.layout().top {
		h -= TopH + 1
	}
	return h
}

// keepTop — запомнить прокрутку после смены выбора или поиска.
func (m model) keepTop() model {
	if m.rg.on {
		rows := m.regionRows()
		m.rg.top = scrollTop(m.rg.top, selIndex(rows, m.rg.sel), m.regionsList(), len(rows))
	}
	return m
}

// regionLine — строка области: отступ по глубине, свёрнута ли, глиф
// состояния, имя, справа — размер, проценты, ошибка или вопрос.
func (m model) regionLine(st theme.Styles, r regionRow, sel bool, w int) string {
	state, note := m.areaState(r.a)
	var bg lipgloss.Style
	name := st.Gray[2]
	if sel {
		bg = lipgloss.NewStyle().Background(st.Tint[theme.Inactive])
		name = st.Gray[3]
	}
	fg := func(c color.Color) lipgloss.Style { return bg.Foreground(c) }
	fold := " "
	if len(r.a.Kids) > 0 {
		fold = theme.GlyphFolded
		if r.open {
			fold = theme.GlyphUnfolded
		}
	}
	glyph := fg(st.Color(state)) // идёт процесс — мигает (стили кадра уже Pulse)
	left := bg.Render(" "+strings.Repeat("  ", r.a.Depth)) + fg(st.Gray[1]).Render(fold+" ") + glyph.Render(theme.Glyph(state)+" ")
	right := fg(st.Gray[1]).Render(note + " ")
	if sel && m.rg.ask != "" {
		q := m.rg.ask
		if q == "download?" && m.rg.dl != nil {
			q += " " + mb(m.rg.dl.size)
		}
		right = st.Chip(theme.Inactive, q) + bg.Render(" ")
	}
	room := w - lipgloss.Width(left) - lipgloss.Width(right)
	n := ansi.Truncate(r.a.Name, max(room-1, 0), "…")
	gap := max(room-lipgloss.Width(n), 0)
	return left + fg(name).Render(n) + bg.Render(strings.Repeat(" ", gap)) + right
}
