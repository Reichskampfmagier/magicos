package main

import (
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/godbus/dbus/v5"

	"magicos/internal/polkit"
	"magicos/internal/theme"
)

// arkancrypt — строчное окно архива: состояние, место, кто держит файлы.
// Enter — открыть (поле пароля), C — закрыть (вопрос «close?», Enter
// подтверждает). Пароль системы, если его просит polkit (подключить файл
// как диск), — полем у строки.

// RefreshEvery — как часто перечитывать состояние: его могут поменять
// снаружи (другой экземпляр, служба автозакрытия, udisksctl).
const RefreshEvery = time.Second

// runWindow — окно архива; window — в своём окне kitty (служба
// magicos-arkancrypt, win+shift+a), а не в строках терминала.
func runWindow(p paths, window bool) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		fail(err)
	}
	defer conn.Close()
	// Пароль системы: подключить файл как диск (открытие и создание) и права
	// на новую файловую систему (создание).
	agent, err := polkit.New(conn, "/org/magicos/arkancrypt/polkit", actLoopSetup, actTakeOwnership)
	if err != nil {
		fail(err)
	}
	m := newModel(p, udisks{conn}, agent)
	m.window = window
	prog := tea.NewProgram(m)
	if l := listenPanic(p); l != nil { // нажатия тревожной кнопки — этому окну
		defer l.Close()
		go servePanic(l, prog)
	}
	if _, err := prog.Run(); err != nil {
		fail(err)
	}
}

// snapshot — всё, что окно показывает о системе.
type snapshot struct {
	s        archState
	err      error
	exists   bool
	used     uint64 // архив на диске
	hasUsed  bool
	free     uint64 // свободно в home
	holders  []holder
	swaps    []string
	ro       bool
	doing    string // что делает другой экземпляр: opening, closing, creating (peekLock)
	idleWait bool   // простой наступил, но файлы заняты (служба watch)
	health   health // счётчики ошибок btrfs внутри архива
}

type (
	snapMsg    snapshot
	refreshMsg struct{}
	layoutMsg  string
	doneMsg    struct {
		closing bool
		s       archState
		err     error
		holders []holder // кто держал, если закрыть не дали
	}
)

type model struct {
	pics     *theme.Pics // картинки значка у терминала
	graphics bool        // терминал умеет картинки (kitty)

	p     paths
	u     udisks
	agent *polkit.Agent

	st       theme.Styles
	window   bool // своё окно kitty: рамка, постоянный размер
	width    int
	height   int
	now      time.Time
	ticking  bool
	help     bool
	releases bool // терминал присылает отпускание клавиш

	snap   snapshot
	loaded bool

	asking   bool // поле пароля архива
	creating bool // поля нового архива: пароль и ещё раз
	pass     secretField
	repeat   secretField
	field    int // при создании: 0 — пароль, 1 — ещё раз
	picked   time.Time
	layout   string
	caps     bool

	settings bool       // меню настроек (S)
	setSel   int        // строка меню
	conf     conf       // настройки, пока открыто меню
	edit     *idleField // правится время простоя
	form     int        // поля паролей в настройках (formPass, formAddKey, formDelKey)
	old      secretField
	slots    int    // занятых слотов ключей: 1 — только пароль, 2 — и ключ восстановления
	shownKey []byte // новый ключ восстановления на экране

	choosing bool     // список бэкапов (R)
	backups  []string // бэкапы, новые сверху
	pick     int

	confirm string    // вопрос у строки: «close?» или «backup?»
	panicAt time.Time // вопрос «kill?»: когда нажали тревожную кнопку
	// panicView — экран тревожной кнопки: только состояние и кто держит
	// файлы. panicPopped — окно открыла тревожная кнопка: отмена его
	// закрывает, и после закрытия архива оно закрывается само.
	panicView   bool
	panicPopped bool
	pinned      bool      // окно помечено для sway как окно тревожной кнопки (pinPanic)
	alarm       bool      // тревожная кнопка проверяет архив (panicFirst)
	delAt       time.Time // когда спросили «delete?»: от него отсчёт (delete.go)
	working     string    // "opening", "closing" или ""
	auth        *authField
	status      string
	statusS     theme.State
	quit        bool

	// Анимация значка (anim.go): штыри по кругу; после открытия — ждём
	// нового состояния и поворачиваем ядро; после закрытия — доигрываем.
	anim   iconAnim
	ending iconAnim
	finish iconAnim
	endAt  time.Time
	turn   iconTurn
}

func newModel(p paths, u udisks, agent *polkit.Agent) model {
	return model{p: p, u: u, agent: agent, st: theme.New(), now: time.Now(), pass: newSecret(), repeat: newSecret(), old: newSecret(),
		pics: theme.NewPics(iconID), graphics: theme.GraphicsOK()}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.refresh(), m.waitAuth())
}

// look — снимок состояния в фоне.
func (m model) refresh() tea.Cmd {
	u, p := m.u, m.p
	return func() tea.Msg { return snapMsg(look(u, p)) }
}

func look(u udisks, p paths) snapshot {
	var sn snapshot
	sn.s, sn.err = u.find(p.Archive())
	sn.exists = p.exists()
	sn.used, sn.hasUsed = used(p.Archive())
	dir := p.Data
	if !sn.exists {
		dir = p.Home
	}
	sn.free, _ = freeSpace(dir)
	if sn.s.Stage == stMounted {
		sn.holders = holders(sn.s.Mount)
		sn.ro = readOnly(sn.s.Mount)
		sn.health = readHealth(sn.s.UUID)
	}
	sn.swaps = plainSwap()
	sn.doing = peekLock(p)
	sn.idleWait = sn.s.Stage == stMounted && fileExists(p.IdleWait())
	return sn
}

func (m model) waitAuth() tea.Cmd {
	a := m.agent
	if a == nil {
		return nil
	}
	return func() tea.Msg { return authRequestMsg{a.Next()} }
}

func pollLayout() tea.Cmd {
	return tea.Tick(500*time.Millisecond, func(time.Time) tea.Msg { return layoutMsg(swayLayout()) })
}

// animate — нужна ли перерисовка по таймеру: мигает процесс или каретка.
func (m model) animate() bool {
	return m.working != "" || m.snap.doing != "" || m.asking || m.creating || m.auth != nil || m.edit != nil || m.form != formNone ||
		m.animDir() != "" || m.turning() || m.finish.dir != "" || !m.panicAt.IsZero()
}

// tick запускает мигание, если оно нужно и ещё не идёт.
func (m *model) tick() tea.Cmd {
	if m.ticking || !m.animate() {
		return nil
	}
	m.ticking, m.now = true, time.Now()
	return pulse()
}

// view — что показать: состояние архива словом и цветом.
func (m model) view() (theme.State, string) {
	sn := m.snap
	switch {
	case m.working != "":
		return theme.Progress, m.working
	case !m.loaded:
		return theme.Inactive, "…"
	case sn.doing != "":
		return theme.Progress, sn.doing // другой экземпляр открывает или закрывает
	case sn.err != nil:
		return theme.Error, "error"
	case sn.s.Other:
		return theme.Error, "error"
	case sn.s.Stage == stClosed && !sn.exists:
		return theme.Inactive, "no archive" // Enter или F в окне — создать
	case sn.s.half():
		return theme.Paused, "half open"
	case sn.s.Stage == stClosed:
		// Запечатан — зелёный: данные в безопасности. Мало места — оранжевой
		// строкой предупреждения, слово то же.
		return theme.Active, "sealed"
	case sn.ro:
		return theme.Error, "read-only"
	case len(sn.holders) > 0:
		return theme.Busy, "busy"
	}
	return theme.Paused, "open" // открыт — оранжевый ровно: данные доступны
}

// Update — обработка сообщения, затем анимация значка (trackAnim) и
// передача терминалу картинок значка, которых у него ещё нет (сменилось
// состояние, кадр, размер окна или знака).
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	mm, cmd := m.update(msg)
	if m, ok := mm.(model); ok && !m.quit {
		m.trackAnim()
		if m.window && m.panicView != m.pinned {
			m.pinned = m.panicView
			cmd = tea.Batch(cmd, pinPanic(m.pinned))
		}
		return m, tea.Batch(cmd, m.syncIcon(), m.tick())
	}
	return mm, cmd
}

func (m model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if mm, cmd, ok := m.secretsUpdate(msg); ok {
		return mm, cmd
	}
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.Color)
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.RawMsg:
		m.pics.Delivered(msg) // картинки значка ушли в терминал
	case closeMsg:
		if m.finish.dir != "" {
			return m, closeLater() // окно тревожной кнопки: сначала доиграть закрытие
		}
		return m.exit()

	case pulseMsg:
		m.now = time.Time(msg)
		if !m.animate() {
			m.ticking = false
			return m, nil
		}
		return m, pulse()

	case snapMsg:
		m.snap, m.loaded = snapshot(msg), true
		if m.snap.s.Stage == stClosed && m.working == "" {
			m.panicAt = time.Time{} // закрыли снаружи
			if m.panicView {
				m.panicView = false
				if m.panicPopped {
					return m, closeLater()
				}
			}
		}
		if (m.confirm == "close" && m.snap.s.Stage == stClosed) || (m.confirm == "backup" && !m.canBackup()) {
			m.confirm = ""
		}
		if m.choosing && !m.canRestore() {
			m.choosing = false // архив появился снаружи
		}
		if m.settings && !m.canSettings() && m.working == "" {
			m.settings, m.edit = false, nil // настройки — только на открытом
			m.dropForm()
		}
		if m.asking && m.snap.s.Stage >= stUnlocked {
			m.dropPass() // открыли снаружи
		}
		if m.creating && m.snap.exists {
			m.dropPass() // создали снаружи
		}
		return m, tea.Batch(m.tick(), tea.Tick(RefreshEvery, func(time.Time) tea.Msg { return refreshMsg{} }))
	case refreshMsg:
		return m, m.refresh()

	case layoutMsg:
		m.layout = string(msg)
		if m.asking || m.creating || m.form != formNone {
			return m, pollLayout()
		}

	case authRequestMsg:
		if m.working != "" && m.auth == nil {
			m.auth = &authField{req: msg.req, text: newSecret(), picked: time.Now()}
		} else {
			go func() { msg.req.Reply <- nil }()
		}
		return m, tea.Batch(m.waitAuth(), m.tick())

	case authResultMsg:
		if a := m.auth; a != nil {
			a.checking = false
			switch {
			case msg.err == nil:
				m.auth = nil
			case errors.Is(msg.err, polkit.ErrWrongPassword):
				a.err, a.picked = "wrong password", time.Now()
			default:
				a.err = firstLine(msg.err.Error())
			}
		}

	case doneMsg:
		m.working, m.alarm = "", false
		if m.auth != nil {
			m.dropAuth()
		}
		m.snap.s = msg.s
		m.status, m.statusS = "", theme.Inactive
		if msg.err != nil {
			m.statusS, m.status = theme.Error, explain(msg.err)
			if errors.Is(msg.err, errBusy) {
				m.snap.holders = msg.holders
				if len(msg.holders) > 0 {
					m.statusS, m.status = theme.Busy, "files in use"
				} else {
					m.status = errHeldOthers.Error() // держит чужой процесс: его не видно
				}
			}
			if !msg.closing && errors.Is(msg.err, errWrongPass) && m.snap.s.Stage == stClosed {
				m.ask() // пароль не подошёл — поле снова ждёт
			}
		}
		if msg.closing && msg.err == nil && (m.panicView || m.panicPopped) {
			// Тревожная кнопка закрыла архив: окно, которое она открыла, —
			// секунду показывает sealed и закрывается.
			m.snap.holders, m.panicView = nil, false
			if m.panicPopped {
				return m, tea.Batch(m.refresh(), closeLater())
			}
		}
		return m, tea.Batch(m.refresh(), m.tick())

	case createdMsg:
		m.working = ""
		if m.auth != nil {
			m.dropAuth()
		}
		m.status, m.statusS = "created", theme.Inactive
		switch {
		case errors.Is(msg.err, errExists):
			m.statusS, m.status = theme.Error, "archive already exists"
		case msg.err != nil:
			m.statusS, m.status = theme.Error, describe(msg.err)
		case msg.depot != nil:
			m.statusS, m.status = theme.Paused, msg.depot.Error()
		}
		return m, tea.Batch(m.refresh(), m.tick())

	case panicMsg:
		m.panicPopped = m.panicPopped || msg.popped
		return m.panic()
	case panicAskMsg:
		m.working, m.alarm = "", false
		m.snap, m.loaded = msg.s, true
		m.panicAt, m.panicView = time.Now(), true
		return m, m.tick()

	case tea.KeyReleaseMsg:
		m.releases = true
		if k := theme.Key(tea.KeyPressMsg(msg)); m.help && k == "h" {
			m.help = false
		}

	case tea.KeyPressMsg:
		m.caps = msg.Mod&tea.ModCapsLock != 0 // kitty присылает Caps Lock с каждой клавишей
		return m.key(msg)
	}
	return m, nil
}

// explain — ошибка словом для нижней рамки.
func explain(err error) string {
	switch {
	case errors.Is(err, errWrongPass), errors.Is(err, errNoArchive), errors.Is(err, errOtherUser):
		return err.Error()
	case errors.Is(err, errLowSpace):
		return "low space in home · need " + strings.TrimSpace(humanSize(MinFree)) + " free"
	}
	return describe(err)
}

func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if m.auth != nil {
		mm, cmd := m.authKey(msg, k)
		return mm, cmd
	}
	if m.working != "" {
		return m, nil // udisks2 работает: прерывать нельзя
	}
	if m.shownKey != nil {
		if k == "enter" || k == "esc" {
			m.hideKey() // записал — экран закрыть, ключ затереть
		}
		return m, nil
	}
	if m.choosing {
		return m.chooseKey(k)
	}
	if m.asking {
		return m.passKey(msg, k)
	}
	if m.creating {
		return m.createKey(msg, k)
	}
	if m.settings {
		return m.settingsKey(msg, k)
	}
	if m.panicView {
		return m.panicKey(msg, k)
	}
	if m.confirm != "" {
		what := m.confirm
		m.confirm = "" // любая клавиша, кроме Enter, только снимает вопрос
		if k == "enter" {
			if what == "backup" {
				return m.startBackup()
			}
			return m.start(true)
		}
		return m, nil
	}
	if k == "backspace" {
		k = "esc"
	}
	switch k {
	case "q", "esc", "ctrl+c":
		return m.exit()
	case "h":
		m.help = true
	case "s":
		if m.canSettings() {
			return m.openSettings()
		}
	case "b":
		if m.canBackup() {
			m.confirm, m.status = "backup", ""
		}
	case "r":
		if m.canRestore() {
			return m.openRestore()
		}
	case "f":
		// F — открыть или закрыть: закрыт — как Enter; открыт или открыт
		// наполовину — вопрос «close?» (довести открытие — Enter).
		if m.snap.s.Stage != stClosed {
			if !m.snap.s.Other {
				m.confirm, m.status = "close", ""
			}
			return m, nil
		}
		return m.openKey()
	case "enter":
		return m.openKey()
	}
	return m, nil
}

// openKey — Enter (и F на закрытом): архива нет — поля нового, закрыт —
// поле пароля, расшифрован — довести открытие без пароля.
func (m model) openKey() (tea.Model, tea.Cmd) {
	switch m.snap.s.Stage {
	case stClosed, stLoop:
		if m.loaded && m.snap.s.Stage == stClosed && !m.snap.exists && m.snap.err == nil {
			m.status = ""
			m.creating, m.field, m.picked = true, 0, time.Now()
			return m, tea.Batch(m.tick(), func() tea.Msg { return layoutMsg(swayLayout()) })
		}
		if m.loaded && m.snap.exists && !m.snap.s.Other {
			m.status = ""
			m.ask()
			return m, tea.Batch(m.tick(), func() tea.Msg { return layoutMsg(swayLayout()) })
		}
	case stUnlocked:
		return m.start(false) // расшифрован — пароль не нужен
	}
	return m, nil
}

// panic — нажали тревожную кнопку. Первое нажатие: никто не держит —
// закрыть, держат — вопрос «kill?». Второе — не раньше PanicGap: SIGTERM,
// потом SIGKILL, закрыть.
func (m model) panic() (tea.Model, tea.Cmd) {
	if m.working != "" {
		return m, nil // уже открывается или закрывается
	}
	if !m.panicAt.IsZero() {
		if time.Since(m.panicAt) < PanicGap {
			return m, nil // двойное нажатие
		}
		return m.kill(true)
	}
	if m.auth != nil {
		m.dropAuth()
	}
	m.dropPass()
	m.confirm, m.settings, m.edit, m.status = "", false, nil, ""
	m.choosing = false
	m.dropForm()
	m.hideKey()
	m.working, m.alarm = "closing", true
	u, p := m.u, m.p
	return m, tea.Batch(func() tea.Msg { return panicFirst(u, p) }, m.tick())
}

// kill — убить держателей и закрыть; soft — сначала SIGTERM.
func (m model) kill(soft bool) (tea.Model, tea.Cmd) {
	m.panicAt, m.alarm = time.Time{}, false
	m.status = ""
	m.working = "closing"
	u, p := m.u, m.p
	return m, tea.Batch(func() tea.Msg { return killAndClose(u, p, soft) }, m.tick())
}

func (m *model) ask() {
	m.asking, m.picked = true, time.Now()
	m.pass.wipe()
}

func (m *model) dropPass() {
	m.asking, m.creating = false, false
	m.pass.wipe()
	m.repeat.wipe()
}

// createKey — клавиша в полях нового архива: буквы — в поле, Enter на
// первом — ко второму, на втором — создать, если пароли совпали.
func (m model) createKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	f := &m.pass
	if m.field == 1 {
		f = &m.repeat
	}
	pick := func(i int) {
		if m.field != i {
			m.field, m.picked = i, time.Now()
		}
	}
	switch k {
	case "esc", "ctrl+c":
		m.dropPass()
		return m, nil
	case "up", "shift+tab":
		pick(0)
		return m, nil
	case "down", "tab":
		pick(1)
		return m, nil
	case "enter":
		if len(f.text) == 0 {
			return m, nil
		}
		if m.field == 0 {
			pick(1)
			return m, nil
		}
		if !equalRunes(m.pass.text, m.repeat.text) {
			m.pass.wipe()
			m.repeat.wipe()
			pick(0)
			m.statusS, m.status = theme.Error, "passwords differ"
			return m, nil
		}
		return m.startCreate()
	}
	if text, ok := theme.EditText(msg, f.text, PassLimit); ok {
		f.text = text
		if m.statusS == theme.Error {
			m.status = ""
		}
	}
	return m, nil
}

// startCreate — создать архив в фоне, под блокировкой. Пароль затирается
// сразу после вызова.
func (m model) startCreate() (tea.Model, tea.Cmd) {
	pass := m.pass.bytes()
	m.dropPass()
	m.status = ""
	m.working = "creating"
	u, p, agent := m.u, m.p, m.agent
	run := func() tea.Msg {
		defer clear(pass)
		lock, err := lockState(p, "creating")
		if err != nil {
			return createdMsg{err: err}
		}
		defer lock.Close()
		do := func() error { return createArchive(u, p, pass) }
		if agent != nil {
			err = agent.With(do)
		} else {
			err = do()
		}
		msg := createdMsg{err: err}
		if err == nil {
			msg.depot = linkDepot(p)
		}
		return msg
	}
	return m, tea.Batch(run, m.tick())
}

// passKey — клавиша в поле пароля архива: буквы — в поле, Enter —
// открыть, Esc — убрать поле.
func (m model) passKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	switch k {
	case "esc", "ctrl+c":
		m.dropPass()
		return m, nil
	case "enter":
		if len(m.pass.text) == 0 {
			return m, nil
		}
		return m.start(false)
	}
	if text, ok := theme.EditText(msg, m.pass.text, PassLimit); ok {
		m.pass.text = text
		if m.statusS == theme.Error {
			m.status = ""
		}
	}
	return m, nil
}

// start — открыть или закрыть в фоне, под блокировкой: два экземпляра
// не делают одно и то же одновременно.
func (m model) start(closing bool) (tea.Model, tea.Cmd) {
	var pass []byte
	if !closing && m.asking {
		pass = m.pass.bytes()
	}
	m.dropPass()
	m.status = ""
	m.working = "opening"
	if closing {
		m.working = "closing"
	}
	u, p, agent, what := m.u, m.p, m.agent, m.working
	run := func() tea.Msg {
		defer clear(pass)
		lock, err := lockState(p, what)
		if err != nil {
			return doneMsg{closing: closing, err: err}
		}
		defer lock.Close()
		var msg doneMsg
		msg.closing = closing
		do := func() error {
			if closing {
				msg.s, msg.err = u.close(p)
				if errors.Is(msg.err, errBusy) {
					msg.holders = holders(msg.s.Mount)
				}
			} else {
				msg.s, msg.err = u.open(p, pass)
				if msg.err == nil {
					startWatch() // автозакрытие
				}
			}
			return nil
		}
		if agent != nil {
			agent.With(do)
		} else {
			do()
		}
		return msg
	}
	return m, tea.Batch(run, m.tick())
}

func (m model) authKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	a := m.auth
	if a.checking {
		return m, nil
	}
	switch k {
	case "esc":
		m.dropAuth()
		return m, nil
	case "enter":
		if len(a.text.text) == 0 {
			return m, nil
		}
		pass := a.text.bytes()
		a.text.wipe()
		a.checking, a.err = true, ""
		req := a.req
		return m, func() tea.Msg {
			req.Reply <- pass
			return authResultMsg{<-req.Result}
		}
	}
	if text, ok := theme.EditText(msg, a.text.text, PassLimit); ok {
		a.text.text = text
	}
	return m, nil
}

func (m *model) dropAuth() {
	a := m.auth
	a.text.wipe()
	m.auth = nil
	go func() { a.req.Reply <- nil }()
}

func (m model) exit() (tea.Model, tea.Cmd) {
	m.dropPass()
	m.quit = true
	return m, tea.Sequence(tea.Raw(m.pics.Forget()), tea.Quit) // картинки значка — из памяти терминала
}
