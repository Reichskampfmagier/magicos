package main

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// focus — где сейчас клавиши: Tab переводит по кругу карта → objects,
// пропуская спрятанную панель.
type focus int

const (
	focusMap focus = iota
	focusObjects
	nFocus
)

// Режимы карты и акценты — вкладки в верхней линии рамки и кнопки
// верхнего блока; переключаются там же: R и E (picker.go).
var (
	modeNames = []string{"satellite", "hybrid", "map"}
	emphNames = []string{"normal", "rail", "roads"}
)

const (
	modeSatellite = 0
	modeHybrid    = 1
	modeMap       = 2
)

// panel — часть окна, которую прячет и возвращает меню V.
type panel int

const (
	panelTop     panel = iota // верхний блок: api, image, mode, emphasis
	panelObjects              // справа: дерево объектов
	nPanels
)

// panelItem — пункт меню V: буква, которая его переключает, и панель.
type panelItem struct {
	key  string
	name string
	p    panel
}

var panelItems = []panelItem{{"t", "top", panelTop}, {"o", "objects", panelObjects}}

type model struct {
	st            theme.Styles
	width, height int
	set           settings
	mode, emph    int    // текущие вкладки режима и акцента
	imagery       int    // источник снимков (imageryNames)
	pick          picker // выбор в верхнем блоке: R, E (picker.go)

	focus    focus
	menu     menuKind // открытое меню (menu.go)
	menuSel  int      // выбранный пункт меню
	help     bool     // подсказки сеткой (h зажата, а строкой они не влезли)
	releases bool     // терминал сообщает об отпускании клавиш
	err      string

	rg     regionsUI       // панель regions (regions.go)
	gfx    gfx             // графика kitty (gfx.go)
	mouse  mouse           // мышь (mouse.go)
	view   view            // что видно на карте (mercator.go)
	back   []view          // виды до прыжков: Backspace возвращает (nav.go)
	marks  marks           // быстрые метки (marks.go)
	mk     markUI          // меню B: поле имени, вопрос
	ky     keysUI          // меню P: поле ключа, вопрос (keysmenu.go)
	cv     *canvas         // открытый холст; nil — нет (canvas.go)
	cvu    canvasUI        // меню C (canvasmenu.go)
	pr     propsUI         // меню F (props.go)
	ve     *vertexEdit     // правка вершин: перетаскивание или режим (vertex.go); nil — нет
	sub    *subPick        // вычитание: ждём зону B (subtract.go); nil — нет
	vdrag  bool            // мышь держит вершину
	pcur   string          // курсор панели objects: «g:путь» или «o:номер» (groups.go)
	folded map[string]bool // свёрнутые группы
	pg     groupUI         // поле имени группы в панели
	msel   map[string]bool // выделенные строки панели (Ctrl, Shift); пусто — курсор (selection.go)
	anchor string          // последняя выбранная строка: от неё — Shift
	pdrag  *panelDrag      // тащат строку панели; nil — нет

	pics     *picState   // картинки точек: готовые, в терминале (images.go)
	picView  string      // картинка на месте карты (файл); "" — нет
	drw      *drawing    // рисуемая линия или зона; nil — не рисуем (draw.go)
	sel      int         // выбранный объект холста (номер); 0 — нет
	cvGen    int         // растёт с каждым изменением холста или рисунка: кадр — заново
	press    *[2]float64 // где нажата левая кнопка (пиксели карты): клик или перетаскивание
	pressMod tea.KeyMod  // модификаторы при нажатии левой: клик по объекту — как в панели

	hist        history   // отмена и возврат (history.go)
	layer       *objLayer // объекты тайлами (objlayer.go); общий для копий модели
	layerAt     string    // с чем слой сверен: правка холста, выбор, стиль
	cvDirty     bool      // холст изменён, но не записан
	savePending bool      // запись назначена (SaveDelay)
	drag        *drag     // карту тащат мышью (nav.go); nil — нет

	zoomFrom *float64   // зажата правая кнопка: где по высоте (nav.go); nil — нет
	zoomMod  tea.KeyMod // модификаторы при нажатии: Ctrl — шаг, Alt — 4 (nav.go)
	rows     *rowCache
	ver      int        // номер видимого состояния: растёт, когда кадр может измениться
	vc       *viewCache // последний кадр (View)

	tiles   *tileStore    // тайлы (tiles.go)
	vec     *vecSet       // скачанные области (vecsource.go)
	vecErr  string        // файл области не читается
	tileGen int           // растёт с каждым показанным тайлом: кадр карты — заново
	rev     *revealer     // показ тайлов волной (tileview.go)
	src     source        // состояние источника тайлов
	im      *imagery      // источник снимков (imagery.go)
	isrc    source        // его состояние
	meta    imageMeta     // о снимке под прицелом (imagemeta.go)
	keys    keys          // ключи доступа (imagery.go, меню P)
	s2      sentinelUI    // Sentinel-2: даты над точкой, выбранная (sentinel.go)
	bar     *cloudBarSent // картинка шкалы облачности в терминале (cloudbar.go)
	mbar    *cloudBarSent // картинка быстрых меток в терминале (marksbar.go)
	btns    *btnSent      // картинки рядов кнопок в терминале (btnrow.go)
	sat     *satSent      // картинка спутника в блоке image (satind.go)
	sock    *socketSent   // картинка разъёма в блоке socket (socket.go)
	socket  sockState     // что показывает секция socket (пока заглушка)
	metaAt  metaFor       // для какой точки
	now     time.Time     // для мигания «грузится»
	pulsing bool          // идёт перерисовка мигания
}

type savedMsg struct{ err error }

func newModel(set settings, err error) model {
	m := model{st: theme.New(true), set: set, mode: nameIndex(modeNames, set.Mode, modeHybrid), imagery: nameIndex(imageryNames, set.Imagery, 0), view: startView(set), emph: min(max(set.Emph, 0), len(emphNames)-1), rows: &rowCache{}, vc: &viewCache{}, bar: &cloudBarSent{}, mbar: &cloudBarSent{}, btns: &btnSent{}, sat: &satSent{}, sock: &socketSent{}, socket: sockFromEnv(), layer: newObjLayer(), pics: newPicState(), rg: newRegionsUI(),
		tiles: newStore(set), now: time.Now(), rev: &revealer{shown: map[tileKey]bool{}}}
	if err != nil {
		m.err = "settings: " + err.Error()
	}
	m.im = newImagery(set, keys{}, nil) // ключи читает main
	m.vec = newRegions(set)
	m.vecErr = m.vec.err
	m.pulsing = m.socket.blinks() // кадры мигания с первого кадра (Init)
	return m
}

func (m model) Init() tea.Cmd {
	var blink tea.Cmd
	if m.pulsing {
		blink = pulse()
	}
	return tea.Batch(tea.RequestBackgroundColor, probe, gfxTimeout(), m.trimTiles,
		func() tea.Msg { return rebuildMsg{} }, blink)
}

// layout — раскладка под текущий размер окна и выбор в меню V.
func (m model) layout() layout {
	want := [nPanels]bool{
		panelTop:     m.on(panelTop),
		panelObjects: m.on(panelObjects) || m.rg.on, // regions — на месте objects
	}
	minW := sectionMinW
	if m.sentinelOn() {
		minW[secImage] = ImageMinS2 // шкала облачности
	}
	return newLayoutMin(m.width, m.height, want, minW)
}

// on — выбрана ли панель p в меню V.
func (m model) on(p panel) bool {
	switch p {
	case panelTop:
		return !m.set.HideTop
	}
	return !m.set.HideObjects
}

// visible — видна ли панель p сейчас.
func (l layout) visible(p panel) bool {
	switch p {
	case panelTop:
		return l.top
	}
	return l.objects
}

// shown — видна ли сейчас панель f (карта видна всегда).
func (m model) shown(l layout, f focus) bool {
	switch f {
	case focusObjects:
		return l.objects
	}
	return true
}

// Update — после любого сообщения кадр карты подгоняется под то, что
// сейчас нужно (размер, панели, цвета).
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	prev := m.view
	mm, cmd := m.update(msg)
	m = mm.(model)
	if m.view.Zoom != prev.Zoom {
		m.rev.zoomed = true // волна после зума — быстрее
	} else if m.view != prev {
		m.rev.zoomed = false
	}
	if _, motion := msg.(tea.MouseMotionMsg); !motion {
		m.ver++ // движение мыши только запоминается (nav.go) — кадр тот же
	}
	m = m.syncLayer()
	m, load := m.syncTiles()
	m, meta := m.syncMeta()
	m, s2 := m.syncS2()
	m, rev := m.syncReveal()
	m, sync := m.syncFrame()
	return m, tea.Batch(cmd, sync, load, rev, meta, s2, m.syncCloudBar(), m.syncMarksBar(), m.syncButtons(), m.syncSat(), m.syncSocket(), m.syncPics())
}

func (m model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m, cmd, ok := m.gfxUpdate(msg); ok {
		if _, late := msg.(gfxTimeoutMsg); late {
			// Терминал не ответил о клавиатуре — первый кадр давно был.
			var ask tea.Cmd
			m, ask = m.askPixels()
			cmd = tea.Batch(cmd, ask)
		}
		return m, cmd
	}
	if m, cmd, ok := m.mouseUpdate(msg); ok {
		return m, cmd
	}
	if m, cmd, ok := m.s2Update(msg); ok {
		return m, cmd
	}
	if m, cmd, ok := m.metaUpdate(msg); ok {
		return m, cmd
	}
	if m, cmd, ok := m.tileUpdate(msg); ok {
		return m, cmd
	}
	if m, cmd, ok := m.regionsUpdate(msg); ok {
		return m, cmd
	}
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.IsDark(), msg.Color)
		m.tiles.restyle() // тайлы нарисованы под прежний фон

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.fixFocus()
		return m.measureCell()

	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()
		return m.askPixels() // первый кадр уже был: мышь в клетках включена

	case tea.KeyReleaseMsg:
		if m.help && m.releases && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
		}

	case savedMsg:
		if msg.err != nil {
			m.err = "settings: " + msg.err.Error()
		}

	case keysSavedMsg:
		return m.keysSaved(msg), nil

	case tea.PasteMsg:
		return m.keysPaste(msg.Content), nil

	case picMsg: // картинка готова — её отдаст syncPics
		return m, nil

	case saveTickMsg:
		return m, m.saveCanvasNow()

	case canvasSavedMsg:
		if msg.err != nil {
			m.err = "canvas: " + msg.err.Error()
		}

	case marksSavedMsg:
		if msg.err != nil {
			m.err = "marks: " + msg.err.Error()
		}

	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

// key — нажатая клавиша.
func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if k == "ctrl+c" {
		return m, tea.Quit
	}
	m.err = ""
	if m.picView != "" { // картинка на месте карты: только закрыть
		switch k {
		case "esc", "enter", "backspace":
			m.picView = ""
		case "q":
			return m, tea.Quit
		}
		return m, nil
	}
	if m.ve != nil && m.ve.mode {
		if mm, cmd, ok := m.vertexKey(k); ok {
			return mm, cmd
		}
	}
	if m.menu == menuMarks {
		if mm, cmd, ok := m.marksKey(msg, k); ok {
			return mm, cmd
		}
	}
	if m.menu == menuKeys {
		if mm, cmd, ok := m.keysKey(msg, k); ok {
			return mm, cmd
		}
	}
	if m.menu == menuCanvas {
		if mm, cmd, ok := m.canvasKey(msg, k); ok {
			return mm, cmd
		}
	}
	if m.menu == menuProps {
		if mm, cmd, ok := m.propsKey(msg, k); ok {
			return mm, cmd
		}
	}
	if m.menu == menuGroup {
		if mm, cmd, ok := m.groupMenuKey(msg, k); ok {
			return mm, cmd
		}
	}
	if m.menu != menuNone {
		return m.menuKey(k)
	}
	if m.drw != nil {
		if mm, cmd, ok := m.drawKey(k); ok {
			return mm, cmd
		}
	}
	if m.sub != nil {
		if mm, cmd, ok := m.subtractKey(k); ok {
			return mm, cmd
		}
	}
	if m.focus == focusObjects && !m.rg.on {
		if mm, cmd, ok := m.objectsKey(msg, k); ok {
			return mm, cmd
		}
	}
	if m.pick.on {
		mm, cmd, ok := m.pickKey(k)
		if ok {
			return mm, cmd
		}
		m = mm // выбор закрыт, клавиша — дальше
	}
	if m.rg.on && m.focus == focusObjects {
		if mm, cmd, ok := m.regionsKey(msg, k); ok {
			return mm.keepTop(), cmd // в поле поиска h, q и другие буквы — просто буквы
		}
	}
	if k == "h" && !m.hintsFit() {
		// Подсказки видны, пока h зажата. Если терминал не сообщает
		// об отпускании, h включает и выключает их.
		if !msg.IsRepeat {
			m.help = !m.help || m.releases
		}
		return m, nil
	}
	if mm, cmd, ok := m.markDigit(k); ok {
		return mm, cmd
	}
	if m.focus == focusMap {
		if mm, ok := m.navKey(k); ok {
			return mm, nil
		}
	}
	switch k {
	case "q":
		return m, tea.Quit
	case "backspace":
		if !m.help && m.focus == focusMap {
			m = m.goBack()
		}
		m.help = false
	case "esc":
		m.help = false
	case "tab":
		m.cycleFocus(1)
	case "shift+tab":
		m.cycleFocus(-1)
	case "v":
		m = m.openMenu(menuPanels)
	case "r":
		m = m.openPick(secMode)
	case "e":
		m = m.openPick(secEmph)
	case "s":
		m = m.openPick(secImage)
	case "n":
		m = m.openMenu(menuNames)
	case "b":
		m = m.openMenu(menuMarks)
	case "p":
		m = m.openKeys()
	case "c":
		m = m.openCanvasMenu()
	case "a":
		if m.drw == nil {
			m = m.openMenu(menuAdd)
		}
	case "u":
		if m.drw == nil {
			return m.undo(true)
		}
	case "shift+u":
		if m.drw == nil {
			return m.undo(false)
		}
	case "x":
		if m.drw == nil && m.shownSel() > 0 { // удаляется только то, что видно выделенным
			return m.deleteSelected()
		}
	case "f":
		if m.drw == nil {
			m = m.openProps()
		}
	case "m":
		m, cmd := m.toggleRegions()
		return m.keepTop(), cmd
	}
	return m, nil
}

// cycleFocus — фокус на следующую (d = 1) или предыдущую (d = -1)
// видимую часть окна.
func (m *model) cycleFocus(d int) {
	l := m.layout()
	f := m.focus
	for range nFocus {
		f = (f + focus(d) + nFocus) % nFocus
		if m.shown(l, f) {
			m.focus = f
			return
		}
	}
}

// fixFocus — панель с фокусом спряталась: фокус на карту.
func (m *model) fixFocus() {
	if !m.shown(m.layout(), m.focus) {
		m.focus = focusMap
	}
}

// togglePanel прячет или возвращает панель p, закрывает меню и
// запоминает выбор.
func (m model) togglePanel(p panel) (tea.Model, tea.Cmd) {
	switch p {
	case panelTop:
		m.set.HideTop = !m.set.HideTop
	case panelObjects:
		m.set.HideObjects = !m.set.HideObjects
	}
	m.fixFocus()
	set := m.set
	return m, func() tea.Msg { return savedMsg{set.save()} }
}

// hints — подсказки клавиш для того, что сейчас на экране.
func (m model) hints() []theme.KeyHint {
	if m.menu != menuNone {
		return m.menuHints()
	}
	if m.pick.on {
		return m.pickHints()
	}
	if m.sub != nil {
		return m.subtractHints()
	}
	if m.drw != nil {
		return m.drawHints()
	}
	if m.ve != nil && m.ve.mode {
		return m.vertexHints()
	}
	var h []theme.KeyHint
	if m.rg.on && m.focus == focusObjects {
		if m.rg.editing {
			return []theme.KeyHint{{Key: "enter", Do: "done"}, {Key: "ctrl+⌫", Do: "clear"}}
		}
		if m.rg.ask != "" {
			return []theme.KeyHint{{Key: "enter", Do: strings.TrimSuffix(m.rg.ask, "?")}, {Key: "esc", Do: "keep"}}
		}
		h = append(h, theme.KeyHint{Key: "↑↓", Do: "move"}, theme.KeyHint{Key: "←→", Do: "open"},
			theme.KeyHint{Key: "/", Do: "search"}, theme.KeyHint{Key: "f", Do: "download"},
			theme.KeyHint{Key: "x", Do: "delete"}, theme.KeyHint{Key: "enter", Do: "show"})
	}
	panel := m.focus == focusObjects && !m.rg.on && m.cv != nil
	switch {
	case panel: // панель objects — её клавиши (a — новая группа)
		h = append(h, m.objectsHints()...)
	case m.focus == focusMap: // карта — движение и рисование
		h = append(h, theme.KeyHint{Key: "←↑↓→", Do: "move"}, theme.KeyHint{Key: "+−", Do: "zoom"},
			theme.KeyHint{Key: "a", Do: "add"})
		if len(m.back) > 0 {
			h = append(h, theme.KeyHint{Key: "⌫", Do: "back"})
		}
	}
	if len(m.hist.undo) > 0 && (panel || m.focus == focusMap) {
		h = append(h, theme.KeyHint{Key: "u", Do: "undo"})
	}
	if len(m.hist.redo) > 0 && (panel || m.focus == focusMap) {
		h = append(h, theme.KeyHint{Key: "shift+u", Do: "redo"})
	}
	return append(h, theme.KeyHint{Key: "tab", Do: "focus"}, theme.KeyHint{Key: "m", Do: "regions"},
		theme.KeyHint{Key: "c", Do: "canvas"}, theme.KeyHint{Key: "b", Do: "marks"}, theme.KeyHint{Key: "r", Do: "mode"},
		theme.KeyHint{Key: "e", Do: "emphasis"}, theme.KeyHint{Key: "n", Do: "names"},
		theme.KeyHint{Key: "v", Do: "panels"}, theme.KeyHint{Key: "p", Do: "keys"},
		theme.KeyHint{Key: "q", Do: "quit"})
}

// hintW — сколько места под подсказки в строке под рамкой.
func (m model) hintW() int { return max(m.width-2, 0) }

// hintsFit — влезают ли все подсказки строкой.
func (m model) hintsFit() bool {
	_, fits := theme.HintBar(m.hints(), m.hintW())
	return fits
}

// gridShown — подсказки сеткой на месте карты: h зажата, а строкой они
// не влезли.
func (m model) gridShown() bool { return m.help && !m.hintsFit() }
