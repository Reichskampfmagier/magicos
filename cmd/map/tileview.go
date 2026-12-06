package main

import (
	"errors"
	"fmt"
	"image"
	"image/draw"
	"math"
	"net"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// Тайлы на карте: какие нужны, загрузка в фоне, состояние источника,
// картинка из тайлов.

// tileMsg — тайл загружен (или не вышло).
type tileMsg struct {
	k      tileKey
	ok     bool // картинка есть (пусть и устаревшая)
	res    fetchResult
	vector bool  // из файла региона
	vecErr error // файл региона не прочитался
	sat    bool  // снимок (imagery.go)
	ires   imageryResult
}

// source — состояние источника данных для api и нижней линии рамки.
type source struct {
	state theme.State   // Inactive — ещё ничего не грузили
	took  time.Duration // последний ответ сервера
	err   string
}

type pulseMsg time.Time

// newRegions — скачанные области по настройкам (в тестах — свои).
var newRegions = func(set settings) *vecSet { return openRegions(regionsDir(set)) }

// newStore — хранилище тайлов по настройкам (в тестах — своё).
var newStore = func(set settings) *tileStore {
	tmpl := set.TileURL
	if tmpl == "" {
		tmpl = DefaultTileURL
	}
	return newTileStore(tmpl, tileCacheDir(tmpl))
}

// trimTiles — почистить кеш на диске (в фоне, при запуске).
func (m model) trimTiles() tea.Msg {
	if m.tiles.dir != "" {
		trimCache(m.tiles.dir, TileCacheMax, TileCacheMin)
	}
	return nil
}

// syncTiles — начать грузить видимые тайлы, которых нет в памяти (не больше
// MaxFetch сразу, ближние к прицелу — первыми). Дойдут — снова сюда.
func (m model) syncTiles() (model, tea.Cmd) {
	if m.gfx.state != gfxOK || m.layout().small {
		return m, nil
	}
	var im *imagery
	if a := m.activeImagery(); m.mode != modeMap && a != nil && a.err == nil {
		im = a
	}
	if m.mode == modeSatellite && im == nil {
		return m, nil // нет ключа — грузить нечего (строка imagery скажет)
	}
	w, h := m.mapPx()
	shade := tileShade(m.st)
	var cmds []tea.Cmd
	for _, k := range visibleTiles(m.view, w, h) {
		if !m.tiles.take(k) {
			continue
		}
		store := m.tiles
		vec, colors, lk, mode := m.vec, m.st.Map, m.look(), m.mode
		cmds = append(cmds, func() tea.Msg {
			if mode == modeHybrid {
				return loadHybrid(store, vec, im, k, colors, lk)
			}
			return loadTile(store, vec, im, k, shade, colors, lk)
		})
	}
	if len(cmds) > 0 && !m.pulsing {
		m.pulsing = true
		cmds = append(cmds, pulse())
	}
	return m, tea.Batch(cmds...)
}

// loadTile — тайл k: снимок, если im не nil (режим satellite); иначе из
// файла региона своим рендером, а если там его нет — растровый OSM (с
// диска или из сети), приглушённый.
func loadTile(store *tileStore, vec *vecSet, im *imagery, k tileKey, shade func(*image.NRGBA), c theme.MapColors, lk look) tea.Msg {
	if im != nil {
		r := im.fetchUp(k)
		var img *image.NRGBA
		if r.img != nil {
			img = veil(r.img, lk.bg, lk.opacity)
		}
		store.put(k, img)
		return tileMsg{k: k, ok: img != nil, sat: true, ires: r}
	}
	if vec != nil && len(vec.sources) > 0 {
		img, labels, err := vec.render(k, c, lk)
		if img != nil {
			store.put(k, img, labels...)
			return tileMsg{k: k, ok: true, vector: true}
		}
		if err != nil {
			store.put(k, nil)
			return tileMsg{k: k, vector: true, vecErr: err}
		}
	}
	res := store.fetch(k, false, time.Now())
	var img *image.NRGBA
	if res.png != nil {
		var err error
		if img, err = decodeTile(res.png, shade); err != nil && res.err == nil {
			res.err = err
		}
	}
	store.put(k, img)
	return tileMsg{k: k, ok: img != nil, res: res}
}

// loadHybrid — тайл гибрида: снимок (im nil — без него), поверх — линии
// карты из скачанных областей и планеты; подписи — их. Нет ни того, ни
// другого — тайла нет.
func loadHybrid(store *tileStore, vec *vecSet, im *imagery, k tileKey, c theme.MapColors, lk look) tea.Msg {
	var r imageryResult
	if im != nil {
		r = im.fetchUp(k)
	}
	var lines *image.NRGBA
	var labels []placeLabel
	if vec != nil && len(vec.sources) > 0 {
		lines, labels, _ = vec.render(k, c, lk)
	}
	var img *image.NRGBA
	if r.img != nil {
		img = veil(r.img, lk.bg, lk.opacity)
	}
	switch {
	case img == nil:
		img = lines
	case lines != nil:
		draw.Draw(img, img.Rect, lines, image.Point{}, draw.Over)
	}
	store.put(k, img, labels...)
	return tileMsg{k: k, ok: img != nil, sat: im != nil, ires: r}
}

// Показ волной. Тайлы, въехавшие в окно, появляются не разом, а волной
// от прицела к краям: каждые RevealStep — следующие RevealBatch ближних,
// первые — сразу. Откуда тайл (сеть, диск, память) — неважно. Тайлы,
// которые уже на экране, при сдвиге не мигают: волной идут только новые.
// После зума новое всё — волна быстрее (RevealZoomStep), до первого сдвига.
const (
	RevealStep     = 100 * time.Millisecond
	RevealZoomStep = 50 * time.Millisecond
	RevealBatch    = 4
)

// revealer — какие тайлы уже показаны. Общий для копий модели — указатель;
// меняется только в Update.
type revealer struct {
	shown   map[tileKey]bool
	ticking bool
	zoomed  bool // зум сменился, сдвига после не было: волна быстрее
}

type revealMsg struct{}

// revealTick — следующий шаг волны: после зума — быстрее.
func (m model) revealTick() tea.Cmd {
	step := RevealStep
	if m.rev.zoomed {
		step = RevealZoomStep
	}
	return tea.Tick(step, func(time.Time) tea.Msg { return revealMsg{} })
}

// pendingTiles — видимые тайлы, которые уже есть, но ещё не показаны:
// ближние к прицелу первыми. Ушедшие из окна забываются — вернутся
// волной.
func (m model) pendingTiles() []tileKey {
	w, h := m.mapPx()
	vis := visibleTiles(m.view, w, h)
	in := make(map[tileKey]bool, len(vis))
	var out []tileKey
	for _, k := range vis {
		in[k] = true
		if !m.rev.shown[k] && m.tiles.get(k) != nil {
			out = append(out, k)
		}
	}
	for k := range m.rev.shown {
		if !in[k] {
			delete(m.rev.shown, k)
		}
	}
	return out
}

// revealNext — показать следующие RevealBatch тайлов; true — показали.
func (m model) revealNext() bool {
	p := m.pendingTiles()
	for _, k := range p[:min(RevealBatch, len(p))] {
		m.rev.shown[k] = true
	}
	return len(p) > 0
}

// syncReveal — появились тайлы для показа, а волна стоит: первые — сразу,
// дальше по таймеру.
func (m model) syncReveal() (model, tea.Cmd) {
	if m.gfx.state != gfxOK {
		return m, nil
	}
	if m.rev.ticking {
		return m, nil
	}
	if !m.revealNext() {
		return m, nil
	}
	m.tileGen++
	m.rev.ticking = true
	return m, m.revealTick()
}

// onReveal — шаг волны: следующие тайлы; кончились — волна стоит.
func (m model) onReveal() (model, tea.Cmd) {
	if !m.revealNext() {
		m.rev.ticking = false
		return m, nil
	}
	m.tileGen++
	return m, m.revealTick()
}

// mapSrc — снимок показанных тайлов для рисования кадра в фоне: тайл и
// его подписи из памяти, если он уже показан, иначе nil.
func (m model) mapSrc() mapSrc {
	shown := make(map[tileKey]bool, len(m.rev.shown))
	for k := range m.rev.shown {
		shown[k] = true
	}
	get, labels := m.tiles.get, m.tiles.labels
	return mapSrc{
		get: func(k tileKey) *image.NRGBA {
			if !shown[k] {
				return nil
			}
			return get(k)
		},
		labels: func(k tileKey) []placeLabel {
			if !shown[k] {
				return nil
			}
			return labels(k)
		},
		show:  m.set.namesShown(),
		attr:  m.attribution(),
		draw:  m.drawSnap(),
		marks: m.marks,
	}
}

// syncLayer — слой объектов по холсту, если что-то сменилось.
func (m model) syncLayer() model {
	_, ch := m.cell()
	// Слой — по самому холсту (каждая правка — новый холст), не по кадрам:
	// перетаскивание вершины рисуется поверх и слой не трогает.
	sels := m.shownSels()
	if len(sels) > MaxHighlight {
		sels = nil // столько не подсвечиваем: остаются в тайлах
	}
	at := fmt.Sprintf("%p %v %d", m.cv, sels, ch)
	if at == m.layerAt || m.layer == nil {
		return m
	}
	var objs []object
	if m.cv != nil {
		objs = m.cv.objs
	}
	dir := ""
	if m.cv != nil {
		dir = imagesDir(m.cv.name)
	}
	m.layer.sync(objs, sels, layerStyle(m.st, ch), dir)
	m.layerAt = at
	return m
}

// drawSnap — что рисуется поверх слоя: выбранный объект и рисуемая фигура
// (копии; остальные объекты — тайлами слоя).
func (m model) drawSnap() drawSnap {
	s := drawSnap{sel: m.shownSel(), layer: m.layer}
	if m.cv != nil {
		s.imgDir = imagesDir(m.cv.name)
	}
	switch sels := m.shownSels(); {
	case m.ve != nil: // правка вершин — её копия, с серединами рёбер
		at := m.ve.at
		s.objs, s.vsel, s.mids = []object{m.ve.cur}, &at, true
	case len(sels) == 1:
		s.objs, s.mids, s.sel = []object{m.cv.objs[m.objIndex(sels[0])]}, true, sels[0]
	case len(sels) > 1 && len(sels) <= MaxHighlight: // несколько — без ручек вершин
		for _, id := range sels {
			s.objs = append(s.objs, m.cv.objs[m.objIndex(id)])
		}
		s.multi = true
	}
	if m.drw != nil {
		d := *m.drw
		s.draft = &d
	}
	return s
}

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

// tileUpdate — сообщения тайлов; ok — сообщение их.
func (m model) tileUpdate(msg tea.Msg) (model, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case revealMsg:
		m, cmd := m.onReveal()
		return m, cmd, true

	case tileMsg:
		if msg.ok && m.rev.shown[msg.k] {
			m.tileGen++ // перерисован под новый стиль — сразу на место прежнего
		}
		if msg.sat {
			if msg.k.z == m.view.Zoom { // ответ про прежний зум — уже не про то, что видно
				m.isrc = resultState(msg.ires.err, msg.ires.took)
			}
			return m, nil, true
		}
		if msg.vector { // источник растра тут ни при чём
			if msg.vecErr != nil {
				m.vecErr = msg.vecErr.Error()
			}
			return m, nil, true
		}
		r := msg.res // показ — волной (syncReveal)
		var timeout net.Error
		switch {
		case r.err == nil && r.network:
			m.src = source{state: theme.Active, took: r.took}
		case r.err == nil: // свежий с диска: о сети ничего нового
			if m.src.state == theme.Inactive {
				m.src.state = theme.Active
			}
		case errors.As(r.err, &timeout) && timeout.Timeout():
			m.src = source{state: theme.Paused, err: "no answer"} // включён, но данных нет
		default:
			m.src = source{state: theme.Error, err: r.err.Error()}
		}
		return m, nil, true

	case pulseMsg:
		m.now = time.Time(msg)
		if m.tiles.busy() == 0 && m.rg.dl == nil && !m.fieldOpen() && !m.socket.blinks() {
			m.pulsing = false
			return m, nil, true
		}
		return m, pulse(), true
	}
	return m, nil, false
}

// fieldOpen — открыто текстовое поле: каретка мигает, кадры нужны.
func (m model) fieldOpen() bool {
	return m.menu == menuMarks && m.mk.editing || m.menu == menuKeys && m.ky.editing ||
		m.menu == menuCanvas && m.cvu.editing || m.menu == menuProps && m.pr.editing || m.pg.editing
}

// resultState — состояние источника по ответу: ошибка, «нет ответа» или
// работает.
func resultState(err error, took time.Duration) source {
	var timeout net.Error
	switch {
	case err == nil:
		return source{state: theme.Active, took: took}
	case errors.As(err, &timeout) && timeout.Timeout():
		return source{state: theme.Paused, err: "no answer"}
	}
	return source{state: theme.Error, err: err.Error()}
}

// activeImagery — источник снимков, выбранный в строке source; nil —
// Sentinel ещё не знает даты.
func (m model) activeImagery() *imagery {
	if imageryNames[m.imagery] == "sentinel" {
		return m.s2.im
	}
	return m.im
}

// imageryState — состояние снимков для строки imagery: не нужны в режиме
// карты, нет ключа или снимков — включены, но данных нет (оранжевый
// ровный).
func (m model) imageryState() (theme.State, string) {
	a := m.activeImagery()
	switch {
	case m.mode == modeMap:
		return theme.Inactive, "—"
	case m.sentinelOn() && m.keys.Sentinel == "":
		return theme.Paused, "no key"
	case m.sentinelOn() && m.s2.err != "":
		return theme.Error, m.s2.err
	case m.sentinelOn() && (m.s2.busy || a == nil):
		return theme.Progress, "searching"
	case a.err == errNoKey:
		return theme.Paused, "no key"
	case a.err == errNoScenes:
		return theme.Paused, "no clear scenes"
	case a.err != nil:
		return theme.Error, a.err.Error()
	case m.tiles.busy() > 0:
		return theme.Progress, "loading"
	case m.isrc.state == theme.Active:
		return theme.Active, fmt.Sprintf("ok · %d ms", m.isrc.took.Milliseconds())
	case m.isrc.state == theme.Inactive:
		return theme.Inactive, "—"
	}
	return m.isrc.state, m.isrc.err
}

// attribution — подпись источника в углу карты.
func (m model) attribution() string {
	img := EsriAttribution
	if imageryNames[m.imagery] == "sentinel" {
		img = m.s2Attribution()
	}
	switch m.mode {
	case modeSatellite:
		return img
	case modeHybrid: // снимок и линии OSM
		return Attribution + " · " + img
	}
	return Attribution
}

// tilesState — состояние источника тайлов сейчас: пока грузятся — мигает.
func (m model) tilesState() theme.State {
	if m.tiles.busy() > 0 {
		return theme.Progress
	}
	return m.src.state
}

// tilesNote — состояние источника словами для секции api: «ok · 210 ms».
func (m model) tilesNote() string {
	switch m.tilesState() {
	case theme.Progress:
		return "loading"
	case theme.Active:
		if m.src.took > 0 {
			return fmt.Sprintf("ok · %d ms", m.src.took.Milliseconds())
		}
		return "ok · cache"
	case theme.Inactive:
		return "—"
	}
	return m.src.err
}

// tileShade — как приглушать тайл под палитру st: тёмное на тайле —
// чернилами карты (MapInk), светлое — фоном терминала. Таблица на 256
// яркостей, считается один раз.
func tileShade(st theme.Styles) func(*image.NRGBA) {
	const black = 0.35 // яркость, которая уже считается «чернилами»
	var lut [256][3]uint8
	for i := range lut {
		t := min(max((1-float64(i)/255)/(1-black), 0), 1)
		r, g, b, _ := theme.Mix(st.Bg, st.MapInk, t).RGBA()
		lut[i] = [3]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)}
	}
	return func(img *image.NRGBA) {
		p := img.Pix
		for i := 0; i < len(p); i += 4 {
			l := (299*int(p[i]) + 587*int(p[i+1]) + 114*int(p[i+2])) / 1000
			c := lut[l]
			p[i], p[i+1], p[i+2], p[i+3] = c[0], c[1], c[2], 255
		}
	}
}

// drawTiles кладёт на картинку карты тайлы вида v, какие есть в памяти
// (get). Тайла нет — пусто: фон терминала, а не мусор.
func drawTiles(img *image.NRGBA, v view, get func(tileKey) *image.NRGBA) {
	w, h := float64(img.Rect.Dx()), float64(img.Rect.Dy())
	n := 1 << v.Zoom
	cx, cy := project(v.Lat, v.Lon, v.Zoom)
	x0, y0 := math.Round(cx-w/2), math.Round(cy-h/2)
	for ty := int(math.Floor(y0 / TileSize)); float64(ty*TileSize) < y0+h; ty++ {
		if ty < 0 || ty >= n {
			continue
		}
		for tx := int(math.Floor(x0 / TileSize)); float64(tx*TileSize) < x0+w; tx++ {
			t := get(tileKey{v.Zoom, ((tx % n) + n) % n, ty})
			if t == nil {
				continue
			}
			at := image.Pt(tx*TileSize-int(x0), ty*TileSize-int(y0))
			draw.Draw(img, image.Rectangle{at, at.Add(image.Pt(TileSize, TileSize))}, t, image.Point{}, draw.Src)
		}
	}
}

// regionState — скачанные области; в секции api видна только ошибка (у tiles).
func (m model) regionState() (theme.State, string) {
	switch {
	case m.vecErr != "":
		return theme.Error, m.vecErr
	case m.vec != nil && len(m.vec.sources) == 1:
		return theme.Active, "1 area"
	case m.vec != nil && len(m.vec.sources) > 1:
		return theme.Active, fmt.Sprintf("%d areas", len(m.vec.sources))
	}
	return theme.Inactive, "—"
}

// look — как показывать карту сейчас: акцент и скрытое в меню N.
func (m model) look() look {
	on := m.set.namesShown()
	return look{emph: m.emph, noPaths: !on[namesPaths], noPeaks: !on[namesPeaks], overlay: m.mode == modeHybrid,
		opacity: m.opacity(), bg: m.st.Bg}
}

// opacity — прозрачность снимка в текущем режиме, %.
func (m model) opacity() int {
	if m.mode == modeHybrid {
		return HybridOpacity
	}
	return SatelliteOpacity
}
