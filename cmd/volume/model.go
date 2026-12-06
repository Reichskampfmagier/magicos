package main

import (
	"math"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// tab — вкладка окна.
type tab int

const (
	tabOut tab = iota
	tabIn
	tabApps
	tabCard
	nTabs
)

// Списки под линией вкладок: у output и input — только devices, у apps —
// playback и recording, у card — cards и profiles (профили карты, выбранной
// в cards). Переключает Tab.
const (
	subDevices   = 0
	subPlayback  = 0
	subRecording = 1
	subCards     = 0
	subProfiles  = 1
)

// menuKind — что выбирают в меню.
type menuKind int

const (
	menuDevice  menuKind = iota // устройство: по умолчанию (строчная) или куда перевести поток (apps)
	menuPort                    // порт устройства (F)
	menuProfile                 // профиль карты (Enter в списке cards)
	menuRestore                 // что помнить о приложениях (F на apps): не закрывается после выбора
)

// menu — открытое меню. Буква или цифра пункта срабатывает сразу.
type menu struct {
	kind   menuKind
	sel    int
	out    bool   // menuDevice: выходы или входы
	stream int    // menuDevice из apps: номер потока; -1 — выбрать устройство по умолчанию
	dev    string // menuPort: имя устройства
	card   string // menuProfile: имя карты
}

type (
	snapMsg struct {
		s   snapshot
		err error
		gen int // номер действия, после которого снимок запрошен
	}
	changedMsg struct{}
	failMsg    struct{ err error }
	restoreMsg struct {
		r   restoreSetting
		err error
	}
	pulseMsg time.Time
)

type model struct {
	b backend

	snap    snapshot
	loaded  bool
	loadErr string // не читается звук вообще
	actErr  string // последняя команда не прошла
	loading bool   // снимок в пути
	dirty   bool   // пока он шёл, что-то ещё поменялось
	actGen  int    // сколько действий сделано: снимок, запрошенный раньше последнего, устарел

	window bool // своё окно (--window)

	tab tab
	sub [nTabs]int
	// cur и sel — строка под курсором в каждом списке и её ключ (имя
	// устройства, карты, номер потока): курсор держится за вещь, когда
	// порядок меняется.
	cur [nTabs][2]int
	sel [nTabs][2]string
	row int // строчный вид: 0 — out, 1 — in

	menu     *menu
	ask      string    // ключ потока с вопросом «reset?»
	balance  bool      // правим баланс (B)
	balAt    time.Time // когда начали: от этого — мигание отметки
	monitors bool      // показывать мониторы выходов среди входов (V)

	restore    restoreSetting
	restoreOK  bool
	restoreErr string

	help     bool
	releases bool

	width, height int
	st            theme.Styles
	now           time.Time
	ticking       bool
	quit          bool

	meters  bool // индикатор уровня можно запускать (настоящая программа, не тесты)
	mtr     *meter
	mgen    int
	mfailed string // источник, на котором индикатор не запустился
	lvl     level
}

func newModel(b backend) model {
	return model{b: b, st: theme.New(true), lvl: silent()}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.load(), m.waitChange(), m.waitFail())
}

func (m model) load() tea.Cmd {
	b, gen := m.b, m.actGen
	return func() tea.Msg {
		s, err := b.load()
		return snapMsg{s, err, gen}
	}
}

func (m model) waitChange() tea.Cmd {
	b := m.b
	return func() tea.Msg {
		if !b.changed() {
			return nil
		}
		return changedMsg{}
	}
}

func (m model) waitFail() tea.Cmd {
	b := m.b
	return func() tea.Msg { return failMsg{b.failed()} }
}

func (m model) loadRestore() tea.Cmd {
	b := m.b
	return func() tea.Msg {
		r, err := b.restore()
		return restoreMsg{r, err}
	}
}

// reload — перечитать снимок; если он уже в пути — ещё раз после него.
func (m *model) reload() tea.Cmd {
	if m.loading {
		m.dirty = true
		return nil
	}
	m.loading = true
	return m.load()
}

// do — команда системе. Снимок тут же правится так, как будет после неё,
// чтобы клавиши, нажатые подряд, считались от нового значения.
func (m *model) do(a action) {
	m.actGen++
	m.actErr = ""
	m.b.send(a)
}

// ── выбор ─────────────────────────────────────────────────────────────

// devices — устройства в списке вкладки (выходы или входы).
func (m model) devices(out bool) []device {
	if out {
		return m.snap.sinks
	}
	return m.snap.inputs(m.monitors)
}

func (m model) streams() []stream {
	if m.sub[tabApps] == subRecording {
		return m.snap.record
	}
	return m.snap.playback
}

// keys — ключи строк текущего списка окна.
func (m model) keysOf(t tab, sub int) []string {
	var keys []string
	switch {
	case t == tabApps:
		list := m.snap.playback
		if sub == subRecording {
			list = m.snap.record
		}
		for _, s := range list {
			keys = append(keys, strconv.Itoa(s.index))
		}
	case t == tabCard && sub == subCards:
		for _, c := range m.snap.cards {
			keys = append(keys, c.name)
		}
	case t == tabCard:
		if c, ok := m.snap.card(m.sel[tabCard][subCards]); ok {
			for _, p := range c.profiles {
				keys = append(keys, p.name)
			}
		}
	case sub == subDevices:
		for _, d := range m.devices(t == tabOut) {
			keys = append(keys, d.name)
		}
	}
	return keys
}

// follow — курсор каждого списка — на свою вещь (порядок мог смениться);
// если её нет — на ту же позицию.
func (m *model) follow() {
	for t := range nTabs {
		for sub := range 2 {
			keys := m.keysOf(t, sub)
			c := min(m.cur[t][sub], len(keys)-1)
			for i, k := range keys {
				if k == m.sel[t][sub] {
					c = i
				}
			}
			m.cur[t][sub] = max(c, 0)
			m.sel[t][sub] = ""
			if c >= 0 && c < len(keys) {
				m.sel[t][sub] = keys[c]
			}
		}
	}
}

func (m *model) moveCursor(d int) {
	t, sub := m.tab, m.sub[m.tab]
	keys := m.keysOf(t, sub)
	if len(keys) == 0 {
		return
	}
	c := min(max(m.cur[t][sub]+d, 0), len(keys)-1)
	m.cur[t][sub], m.sel[t][sub] = c, keys[c]
	m.ask = ""
	if t == tabCard && sub == subCards {
		m.profileToActive()
	}
}

// profileToActive — курсор списка profiles — на активный профиль карты.
func (m *model) profileToActive() {
	if c, ok := m.snap.card(m.sel[tabCard][subCards]); ok {
		m.sel[tabCard][subProfiles] = c.active
		m.follow()
	}
}

// deviceTab — вкладка про устройство: output или input.
func (m model) deviceTab() bool { return m.tab == tabOut || m.tab == tabIn }

// shownDevice — устройство, о котором вкладка output или input говорит
// сверху и которое меняют клавиши: под курсором в списке devices, иначе —
// по умолчанию. В строчном виде — по умолчанию на выбранной строке.
func (m model) shownDevice() (device, bool) {
	if !m.window {
		return m.snap.defaultDevice(m.row == 0)
	}
	out := m.tab == tabOut
	if !m.deviceTab() {
		return device{}, false
	}
	if m.sub[m.tab] == subDevices {
		if d, ok := m.snap.device(out, m.sel[m.tab][subDevices]); ok {
			return d, true
		}
	}
	return m.snap.defaultDevice(out)
}

// shownStream — поток под курсором на вкладке apps.
func (m model) shownStream() (stream, bool) {
	if !m.window || m.tab != tabApps {
		return stream{}, false
	}
	for _, s := range m.streams() {
		if strconv.Itoa(s.index) == m.sel[tabApps][m.sub[tabApps]] {
			return s, true
		}
	}
	return stream{}, false
}

// shownCard — карта под курсором в списке cards (вкладка card).
func (m model) shownCard() (card, bool) {
	if !m.window || m.tab != tabCard {
		return card{}, false
	}
	return m.snap.card(m.sel[tabCard][subCards])
}

// shownProfile — профиль под курсором в списке profiles.
func (m model) shownProfile() (card, profile, bool) {
	c, ok := m.shownCard()
	if !ok || m.sub[tabCard] != subProfiles {
		return card{}, profile{}, false
	}
	for _, p := range c.profiles {
		if p.name == m.sel[tabCard][subProfiles] {
			return c, p, true
		}
	}
	return card{}, profile{}, false
}

// ── правка снимка после команды ───────────────────────────────────────

func (m *model) patchDevice(d device) {
	list := &m.snap.sources
	if d.out {
		list = &m.snap.sinks
	}
	for i := range *list {
		if (*list)[i].name == d.name {
			(*list)[i] = d
		}
	}
}

func (m *model) patchStream(s stream) {
	list := &m.snap.record
	if s.out {
		list = &m.snap.playback
	}
	for i := range *list {
		if (*list)[i].index == s.index {
			(*list)[i] = s
		}
	}
}

// ── Update ────────────────────────────────────────────────────────────

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	mm, cmd := m.update(msg)
	m = mm.(model)
	if m.quit {
		m.mtr.stop()
		return m, cmd
	}
	// Сначала команды (они меняют m), потом сама m.
	cmds := tea.Batch(cmd, m.syncMeter(), m.tick())
	return m, cmds
}

func (m model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.IsDark(), msg.Color)

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height

	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()

	case snapMsg:
		m.loading = false
		var cmds []tea.Cmd
		switch {
		case msg.err != nil:
			m.loadErr = msg.err.Error()
		case msg.gen < m.actGen:
			m.dirty = true // запрошен до последней команды — в нём старое
		default:
			first := !m.loaded
			m.snap, m.loaded, m.loadErr = msg.s, true, ""
			if first {
				m.sel[tabOut][subDevices] = m.snap.defSink
				m.sel[tabIn][subDevices] = m.snap.defSrc
			}
			m.follow()
			if first {
				m.profileToActive()
			}
			m.dropStale()
		}
		if m.dirty {
			m.dirty = false
			cmds = append(cmds, m.reload())
		}
		return m, tea.Batch(cmds...)

	case changedMsg:
		return m, tea.Batch(m.reload(), m.waitChange())

	case failMsg:
		if msg.err != nil {
			m.actErr = msg.err.Error()
		}
		return m, tea.Batch(m.reload(), m.waitFail())

	case restoreMsg:
		m.restore, m.restoreOK = msg.r, msg.err == nil
		m.restoreErr = ""
		if msg.err != nil {
			m.restoreErr = msg.err.Error()
		}

	case meterMsg:
		if m.mtr != nil && msg.gen == m.mgen {
			m.lvl = m.lvl.add(msg.p, time.Now())
			return m, m.mtr.wait()
		}

	case meterDoneMsg:
		if m.mtr != nil && msg.gen == m.mgen {
			m.mfailed, m.mtr, m.lvl = m.mtr.src, nil, silent()
		}

	case pulseMsg:
		m.now = time.Time(msg)
		if !m.animating() {
			m.ticking = false
			return m, nil
		}
		return m, blinkTick()

	case tea.KeyReleaseMsg:
		if m.help && m.releases && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
		}

	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

// dropStale — меню и вопрос, чья вещь пропала, закрываются.
func (m *model) dropStale() {
	if m.menu != nil && len(m.menuItems()) == 0 {
		m.menu = nil
	}
	if m.ask != "" && m.ask != m.sel[tabApps][m.sub[tabApps]] {
		m.ask = ""
	}
	if m.balance {
		if _, ok := m.balanceTarget(); !ok {
			m.balance = false
		}
	}
}

func blinkTick() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

// animating — нужен ли таймер мигания: мигает только отметка баланса,
// пока его правят.
func (m model) animating() bool { return m.balance }

func (m *model) tick() tea.Cmd {
	if m.ticking || !m.animating() {
		return nil
	}
	m.ticking, m.now = true, time.Now()
	return blinkTick()
}

// ── индикатор уровня ──────────────────────────────────────────────────

// meterSource — откуда сейчас нужен индикатор уровня; «» — ниоткуда.
func (m model) meterSource() string {
	if !m.meters || !m.window || !m.loaded || !m.deviceTab() {
		return ""
	}
	d, ok := m.shownDevice()
	if !ok || d.mute || d.unplugged() {
		return ""
	}
	if d.out {
		if len(m.snap.streamsOn(d)) == 0 {
			return "" // тишина: незачем будить устройство
		}
		return d.monitor
	}
	return d.name
}

// syncMeter — запустить, сменить или остановить parec под нужный источник.
func (m *model) syncMeter() tea.Cmd {
	want := m.meterSource()
	if m.mtr != nil && m.mtr.src == want {
		return nil
	}
	if m.mtr != nil {
		m.mtr.stop()
		m.mtr, m.lvl = nil, silent()
	}
	if want == "" || want == m.mfailed {
		if want != m.mfailed {
			m.mfailed = ""
		}
		return nil
	}
	m.mgen++
	m.mtr = startMeter(want, m.mgen)
	return m.mtr.wait()
}

// ── клавиши ───────────────────────────────────────────────────────────

func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if k == "ctrl+c" {
		return m.exit()
	}
	if k == "backspace" {
		k = "esc" // полей ввода нет: Backspace — то же, что Esc
	}
	if m.ask != "" {
		return m.askKey(k)
	}
	if m.balance {
		return m.balanceKey(k)
	}
	if m.menu != nil {
		return m.menuKey(k)
	}
	if k == "q" || k == "esc" {
		return m.exit()
	}
	if k == "h" {
		m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
		return m, nil
	}
	if !m.loaded {
		return m, nil
	}
	m.actErr = ""
	switch {
	case isUp(k):
		return m.volumeKey(+VolumeStep)
	case isDown(k):
		return m.volumeKey(-VolumeStep)
	case k == "m":
		return m.muteKey()
	}
	if !m.window {
		return m.inlineKey(k)
	}
	return m.windowKey(k)
}

// isUp и isDown — клавиши громкости: + (с Shift и без — это одна клавиша),
// −, и они же на цифровом блоке.
func isUp(k string) bool {
	return k == "+" || k == "=" || k == "shift+=" || k == "shift++" || k == "kp+" || k == "kpplus"
}

func isDown(k string) bool {
	return k == "-" || k == "_" || k == "shift+-" || k == "kp-" || k == "kpminus"
}

func (m model) inlineKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "up", "k":
		m.row = 0
	case "down", "j":
		m.row = 1
	case "enter":
		m.menu = &menu{kind: menuDevice, out: m.row == 0, stream: -1}
		m.menu.sel = m.menuCurrent()
	}
	return m, nil
}

func (m model) windowKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "1", "2", "3", "4":
		m.tab = tab(k[0] - '1')
		m.ask = ""
	case "left":
		m.tab = (m.tab + nTabs - 1) % nTabs
		m.ask = ""
	case "right":
		m.tab = (m.tab + 1) % nTabs
		m.ask = ""
	case "tab":
		if m.tab == tabApps || m.tab == tabCard {
			m.sub[m.tab] = 1 - m.sub[m.tab]
			m.ask = ""
		}
		if m.tab == tabCard && m.sub[tabCard] == subProfiles {
			m.profileToActive()
		}
	case "up", "k":
		m.moveCursor(-1)
	case "down", "j":
		m.moveCursor(+1)
	case "enter":
		return m.enterKey()
	case "b":
		if _, ok := m.balanceTarget(); ok {
			m.balance, m.balAt = true, time.Now()
		}
	case "f":
		return m.settingsKey()
	case "v":
		if m.tab == tabIn {
			m.monitors = !m.monitors
			m.follow()
		}
	case "r":
		if s, ok := m.shownStream(); ok {
			m.ask = strconv.Itoa(s.index)
		}
	}
	return m, nil
}

// enterKey — Enter в окне: устройство — по умолчанию, карта — меню
// профилей, профиль — сразу включить, поток — меню «куда».
func (m model) enterKey() (tea.Model, tea.Cmd) {
	switch {
	case m.tab == tabApps:
		if s, ok := m.shownStream(); ok {
			m.menu = &menu{kind: menuDevice, out: s.out, stream: s.index}
			m.menu.sel = m.menuCurrent()
		}
	case m.tab == tabCard && m.sub[tabCard] == subCards:
		if c, ok := m.shownCard(); ok {
			m.menu = &menu{kind: menuProfile, card: c.name}
			m.menu.sel = m.menuCurrent()
		}
	case m.tab == tabCard:
		if c, p, ok := m.shownProfile(); ok {
			m.switchProfile(c, p.name)
		}
	default:
		if d, ok := m.shownDevice(); ok && !m.snap.isDefault(d) {
			m.do(setDefault(d))
			if d.out {
				m.snap.defSink = d.name
			} else {
				m.snap.defSrc = d.name
			}
		}
	}
	return m, nil
}

// settingsKey — F: у устройства — меню портов (если их больше одного), у
// приложений — что WirePlumber помнит о них.
func (m model) settingsKey() (tea.Model, tea.Cmd) {
	if m.tab == tabApps {
		m.menu = &menu{kind: menuRestore}
		return m, m.loadRestore()
	}
	if !m.deviceTab() {
		return m, nil
	}
	if d, ok := m.shownDevice(); ok && len(d.ports) > 1 {
		m.menu = &menu{kind: menuPort, dev: d.name}
		m.menu.sel = m.menuCurrent()
	}
	return m, nil
}

// volumeKey — громкость того, что показано, на шаг вверх или вниз.
func (m model) volumeKey(d int) (tea.Model, tea.Cmd) {
	if s, ok := m.shownStream(); ok {
		s.vol = withPercent(s.vol, step(percent(s.vol), d))
		m.do(setStreamVolume(s, s.vol))
		m.patchStream(s)
		return m, nil
	}
	if m.window && !m.deviceTab() {
		return m, nil
	}
	if dev, ok := m.shownDevice(); ok {
		dev.vol = withPercent(dev.vol, step(percent(dev.vol), d))
		m.do(setDevVolume(dev, dev.vol))
		m.patchDevice(dev)
	}
	return m, nil
}

func (m model) muteKey() (tea.Model, tea.Cmd) {
	if s, ok := m.shownStream(); ok {
		s.mute = !s.mute
		m.do(setStreamMute(s, s.mute))
		m.patchStream(s)
		return m, nil
	}
	if m.window && !m.deviceTab() {
		return m, nil
	}
	if d, ok := m.shownDevice(); ok {
		d.mute = !d.mute
		m.do(setDevMute(d, d.mute))
		m.patchDevice(d)
	}
	return m, nil
}

// balanceTarget — громкость и каналы того, чей баланс правят.
func (m model) balanceTarget() ([]uint32, bool) {
	if s, ok := m.shownStream(); ok {
		return s.vol, hasBalance(s.channels)
	}
	if !m.window || !m.deviceTab() {
		return nil, false
	}
	d, ok := m.shownDevice()
	return d.vol, ok && d.out && hasBalance(d.channels) // у входов баланса не показываем

}

// balanceKey — правка баланса: ←→ (и +−) двигают, C — в центр, Enter,
// Esc и B — готово. Каждый шаг сразу уходит системе.
func (m model) balanceKey(k string) (tea.Model, tea.Cmd) {
	var to func(b float64) float64
	switch {
	case k == "left" || isDown(k):
		to = func(b float64) float64 { return b - BalanceStep }
	case k == "right" || isUp(k):
		to = func(b float64) float64 { return b + BalanceStep }
	case k == "c":
		to = func(float64) float64 { return 0 }
	case k == "enter" || k == "esc" || k == "b" || k == "q":
		m.balance = false
		return m, nil
	case k == "h":
		m.help = !m.help || m.releases
		return m, nil
	default:
		return m, nil
	}
	round := func(b float64) float64 { return math.Round(b/BalanceStep) * BalanceStep }
	if s, ok := m.shownStream(); ok {
		s.vol = withBalance(s.vol, s.channels, round(to(balance(s.vol, s.channels))))
		m.do(setStreamVolume(s, s.vol))
		m.patchStream(s)
		return m, nil
	}
	if d, ok := m.shownDevice(); ok {
		d.vol = withBalance(d.vol, d.channels, round(to(balance(d.vol, d.channels))))
		m.do(setDevVolume(d, d.vol))
		m.patchDevice(d)
	}
	return m, nil
}

// askKey — вопрос «reset?» у потока: Enter — сбросить громкость, звук и
// привязку к устройству, любая другая клавиша — только снять вопрос.
func (m model) askKey(k string) (tea.Model, tea.Cmd) {
	key := m.ask
	m.ask = ""
	if k != "enter" {
		return m, nil
	}
	s, ok := m.shownStream()
	if !ok || strconv.Itoa(s.index) != key {
		return m, nil
	}
	s.vol, s.mute = withPercent(make([]uint32, len(s.vol)), 100), false
	m.do(setStreamVolume(s, s.vol))
	m.do(setStreamMute(s, false))
	if m.snap.pinnedStream(s) {
		m.do(unpin(s, "target.object"))
		m.do(unpin(s, "target.node"))
		delete(m.snap.pinned, s.node())
	}
	m.patchStream(s)
	return m, nil
}

// exit — выйти: строчный вид стирается, окно закрывается.
func (m model) exit() (tea.Model, tea.Cmd) {
	m.quit = true
	return m, tea.Quit
}

// ── меню ──────────────────────────────────────────────────────────────

// menuItem — пункт меню: клавиша, глиф, подпись, пояснение справа.
type menuItem struct {
	key   string // «1»…«9» или буква; «» — только стрелками
	state theme.State
	dim   bool
	label string
	note  string
	cur   bool // выбранное сейчас
}

// menuItems — пункты открытого меню.
func (m model) menuItems() []menuItem {
	if m.menu == nil {
		return nil
	}
	var items []menuItem
	num := func(i int) string {
		if i < 9 {
			return strconv.Itoa(i + 1)
		}
		return ""
	}
	switch m.menu.kind {
	case menuDevice:
		cur := ""
		if m.menu.stream >= 0 {
			if s, ok := m.findStream(m.menu.stream); ok {
				if d, ok := m.snap.deviceAt(s.out, s.dev); ok {
					cur = d.name
				}
			} else {
				return nil
			}
		} else if d, ok := m.snap.defaultDevice(m.menu.out); ok {
			cur = d.name
		}
		for i, d := range m.menuDevices(m.menu.out) {
			items = append(items, m.deviceItem(num(i), d, cur))
		}
	case menuPort:
		d, ok := m.snap.device(m.tab == tabOut, m.menu.dev)
		if !ok {
			return nil
		}
		for i, p := range d.ports {
			it := menuItem{key: num(i), label: strings.ToLower(p.desc), state: theme.Inactive, cur: p.name == d.port}
			if it.cur {
				it.state = theme.Active
			}
			if p.avail == availNo {
				it.dim, it.note = true, "unplugged"
			}
			items = append(items, it)
		}
	case menuProfile:
		c, ok := m.snap.card(m.menu.card)
		if !ok {
			return nil
		}
		for i, p := range c.profiles {
			it := menuItem{key: num(i), label: p.desc, state: theme.Inactive, cur: p.name == c.active}
			if it.cur {
				it.state = theme.Active
			}
			if !p.avail {
				it.dim, it.note = true, "unavailable"
			}
			items = append(items, it)
		}
	case menuRestore:
		item := func(key, label string, on bool, note string) menuItem {
			it := menuItem{key: key, label: label, note: "off", state: theme.Inactive}
			if on {
				it.note, it.state = "on", theme.Active
			}
			if !m.restoreOK {
				it.note, it.dim = "—", true
			}
			it.note += " · " + note
			return it
		}
		items = append(items,
			item("v", "volume", m.restore.props, "volume and mute kept per app"),
			item("o", "output", m.restore.target, "output device kept per app"))
	}
	return items
}

// menuDevices — устройства в меню выбора: выходы или входы без мониторов.
func (m model) menuDevices(out bool) []device {
	if out {
		return m.snap.sinks
	}
	return m.snap.inputs(false)
}

func (m model) deviceItem(key string, d device, cur string) menuItem {
	return menuItem{key: key, state: m.snap.devState(d), dim: d.unplugged(), label: fullName(d),
		note: m.snap.stateWord(d), cur: d.name == cur}
}

func (m model) findStream(index int) (stream, bool) {
	for _, list := range [][]stream{m.snap.playback, m.snap.record} {
		for _, s := range list {
			if s.index == index {
				return s, true
			}
		}
	}
	return stream{}, false
}

// menuCurrent — пункт, на котором открыть меню: текущее значение.
func (m model) menuCurrent() int {
	for i, it := range m.menuItems() {
		if it.cur {
			return i
		}
	}
	return 0
}

// menuKey — ↑↓ — выбрать, Enter — выполнить выбранный, клавиша пункта —
// выполнить сразу, Esc — закрыть.
func (m model) menuKey(k string) (tea.Model, tea.Cmd) {
	items := m.menuItems()
	switch k {
	case "esc", "q":
		m.menu = nil
		return m, nil
	case "h":
		m.help = !m.help || m.releases
		return m, nil
	case "up", "k":
		if len(items) > 0 {
			m.menu.sel = (m.menu.sel + len(items) - 1) % len(items)
		}
		return m, nil
	case "down", "j":
		if len(items) > 0 {
			m.menu.sel = (m.menu.sel + 1) % len(items)
		}
		return m, nil
	case "enter":
		if m.menu.sel < len(items) {
			return m.pick(m.menu.sel)
		}
		return m, nil
	}
	for i, it := range items {
		if it.key != "" && it.key == k {
			return m.pick(i)
		}
	}
	return m, nil
}

// pick — выполнить пункт i открытого меню.
func (m model) pick(i int) (tea.Model, tea.Cmd) {
	mn := *m.menu
	if mn.kind != menuRestore {
		m.menu = nil // меню действий закрывается, настроек — нет
	}
	switch mn.kind {
	case menuDevice:
		list := m.menuDevices(mn.out)
		if i >= len(list) {
			return m, nil
		}
		d := list[i]
		if mn.stream < 0 {
			if !m.snap.isDefault(d) {
				m.do(setDefault(d))
				if d.out {
					m.snap.defSink = d.name
				} else {
					m.snap.defSrc = d.name
				}
			}
			return m, nil
		}
		if s, ok := m.findStream(mn.stream); ok && s.dev != d.index {
			m.do(moveStream(s, d))
			s.dev = d.index
			if m.snap.pinned == nil {
				m.snap.pinned = map[int]bool{}
			}
			m.snap.pinned[s.node()] = true
			m.patchStream(s)
		}
	case menuPort:
		if d, ok := m.snap.device(m.tab == tabOut, mn.dev); ok && i < len(d.ports) && d.ports[i].name != d.port {
			m.do(setPort(d, d.ports[i].name))
			d.port = d.ports[i].name
			m.patchDevice(d)
		}
	case menuProfile:
		if c, ok := m.snap.card(mn.card); ok && i < len(c.profiles) {
			m.switchProfile(c, c.profiles[i].name)
		}
	case menuRestore:
		m.menu.sel = i
		if !m.restoreOK {
			return m, nil
		}
		if i == 0 {
			m.restore.props = !m.restore.props
			m.do(setRestore("props", m.restore.props))
		} else {
			m.restore.target = !m.restore.target
			m.do(setRestore("target", m.restore.target))
		}
	}
	return m, nil
}

// switchProfile — включить профиль p карты c (если он не включён), курсор
// списка profiles — на него.
func (m *model) switchProfile(c card, p string) {
	if p == c.active {
		return
	}
	m.do(setProfile(c, p))
	for j := range m.snap.cards {
		if m.snap.cards[j].name == c.name {
			m.snap.cards[j].active = p
		}
	}
	if m.sel[tabCard][subCards] == c.name {
		m.profileToActive()
	}
}
