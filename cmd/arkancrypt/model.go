package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/godbus/dbus/v5"

	"magicos/internal/polkit"
	"magicos/internal/theme"
)

// arkancrypt — окно архива: состояние, место, кто держит файлы. F — открыть
// (поле пароля; Enter — то же) или закрыть (вопрос «close?», Enter
// подтверждает). Пароль системы, если его просит polkit (подключить файл как
// диск), — полем у строки.
//
// Всё долгое идёт в фоне (jobs): окно отвечает всегда. Открытие, бэкап и
// восстановление отменяет Esc. Закрыли окно посреди работы — она доделывается
// или отменяется, но не бросается (jobs.finish).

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
	m.window, m.jobs = window, newJobs()
	prog := tea.NewProgram(m, tea.WithoutSignalHandler())
	quitOnSignals(prog)
	if window { // тревожная кнопка и win+shift+a — этому окну, а не строкам терминала
		if l := listenPanic(p); l != nil {
			defer l.Close()
			go servePanic(l, prog.Send)
		}
	}
	last, err := prog.Run()
	agent.Stop() // пароль системы спросить уже негде
	if last, ok := last.(model); ok {
		if last.shownKey != nil {
			notify(keyUnseen) // окно закрыли силой, пока ключ был на экране
		}
		last.wipe()
	}
	tellLate(m.jobs.finish())
	if err != nil {
		fail(err)
	}
}

// tellLate — окно закрыли раньше, чем узнали, чем кончилась работа: плохое
// сказать уведомлением.
func tellLate(late []tea.Msg) {
	for _, msg := range late {
		switch msg := msg.(type) {
		case doneMsg:
			if msg.closing && msg.err != nil {
				notify("not closed · " + explain(msg.err))
			}
		case createdMsg:
			if msg.err != nil && !isCanceled(msg.err) {
				notify("not created · " + explain(msg.err))
			}
		case deletedMsg:
			if msg.err != nil {
				notify("not deleted · " + explain(msg.err))
			}
		case backupMsg:
			if msg.err != nil { // и отменённый: пусть не думает, что бэкап есть
				notify("no backup · " + explain(msg.err))
			}
		case restoreMsg:
			if msg.err != nil {
				notify("not restored · " + explain(msg.err))
			}
		case keyMsg:
			if msg.key != nil {
				clear(msg.key)
				notify(keyUnseen)
			}
		}
	}
}

// snapshot — всё, что окно показывает о системе.
type snapshot struct {
	gen      int // после какой работы снят (model.gen)
	s        archState
	err      error
	exists   bool
	fault    string // файл на месте архива не открыть: почему (paths.fault)
	used     uint64 // архив на диске
	hasUsed  bool
	free     uint64 // свободно там, где архив
	away     bool   // архив — не в домашней папке, а на другом диске
	holders  []holder
	swaps    []string
	ro       bool
	doing    string    // что делает другой экземпляр: opening, closing, creating (peekLock)
	depot    string    // что не так с ~/Depot: файлы из неё в архив не попадают
	noWatch  bool      // архив открыт, а служба автозакрытия не работает
	idleWait bool      // простой наступил, но файлы заняты (служба watch)
	noIdle   bool      // служба не может узнать о простое
	failed   string    // служба не смогла закрыть: когда (sleep, session end)
	alarm    time.Time // последняя тревога (lastAlarm)
	health   health    // счётчики ошибок btrfs внутри архива
}

type (
	snapMsg    snapshot
	refreshMsg struct{}
	pulseMsg   time.Time
	slotsMsg   int
	layoutMsg  struct {
		id   int // какой цепочки опросов (model.layoutID)
		name string
	}
	doneMsg struct {
		closing bool
		s       archState // после работы; на экран — только без ошибки
		err     error
		holders []holder // кто держал, если закрыть не дали
	}
	createdMsg struct {
		err   error
		depot error // ~/Depot не сделана (занята чужим)
	}
)

type model struct {
	pics     *theme.Pics // картинки значка у терминала
	graphics bool        // терминал умеет картинки (kitty)

	p     paths
	u     udisks
	agent *polkit.Agent
	jobs  *jobs // работа в фоне; nil — тесты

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
	// Снимки снимаются по одному: looking — снимается, again — сразу после
	// него ещё один, waiting — ждём RefreshEvery. gen растёт с концом каждой
	// работы: снимок, начатый раньше, устарел.
	gen                     int
	looking, again, waiting bool
	noWatchAt               time.Time // с каких пор не видно службы автозакрытия
	watchAt                 time.Time // когда окно её запускало

	asking   bool // поле пароля архива
	creating bool // поля нового архива: пароль и ещё раз
	pass     secretField
	repeat   secretField
	field    int // при создании: 0 — пароль, 1 — ещё раз
	picked   time.Time
	layout   string
	layoutID int
	caps     bool

	settings bool       // меню настроек (S)
	setSel   int        // строка меню
	conf     conf       // настройки, пока открыто меню
	edit     *idleField // правится время простоя
	form     int        // поля паролей в настройках (formPass, formAddKey, formDelKey)
	old      secretField
	slots    int    // занятых слотов ключей: 1 — только пароль, 2 — и ключ восстановления; 0 — ещё не узнали, -1 — не узнать
	shownKey []byte // новый ключ восстановления на экране
	hush     bool   // тревога посреди работы с ключами: новый ключ на экран не выводить

	choosing bool     // список бэкапов (R)
	backups  []backup // бэкапы, новые сверху
	pick     int

	confirm string    // вопрос у строки: «close?», «open?» или «backup?»
	panicAt time.Time // вопрос «kill?»: когда нажали тревожную кнопку
	// panicView — экран тревожной кнопки: только состояние и кто держит
	// файлы. panicPopped — окно открыла тревожная кнопка: отмена его
	// закрывает, и после закрытия архива оно закрывается само.
	panicView   bool
	panicPopped bool
	held        []holder  // кого убьёт «kill?», когда файлы никто не держит, а закрыть не дали
	pinned      bool      // окно помечено для sway как окно тревожной кнопки (pinPanic)
	alarm       bool      // тревожная кнопка проверяет архив (panicFirst)
	alarmAt     time.Time // …с какого момента
	killNext    bool      // …и её успели нажать второй раз: спрашивать «kill?» незачем
	pressed     bool      // её нажали посреди другой работы: закрыть сразу после неё
	alarmSeen   time.Time // последняя тревога, о которой окно знает

	delAt    time.Time          // когда спросили «delete?»: от него отсчёт (delete.go)
	working  string             // что делается: "opening", "closing"…; "" — ничего
	cancel   context.CancelFunc // отменить её (Esc); nil — нельзя
	stopping bool               // уже отменяем
	auth     *authField
	status   string
	statusS  theme.State
	quit     bool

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
	return tea.Batch(tea.RequestBackgroundColor, func() tea.Msg { return refreshMsg{} }, waitAuth(m.agent))
}

// refresh — снять состояние в фоне. Уже снимается — ещё раз сразу после.
func (m *model) refresh() tea.Cmd {
	if m.looking {
		m.again = true
		return nil
	}
	m.looking = true
	u, p, gen := m.u, m.p, m.gen
	return func() tea.Msg {
		sn := look(u, p)
		sn.gen = gen
		return snapMsg(sn)
	}
}

func look(u udisks, p paths) snapshot {
	var sn snapshot
	sn.alarm, _ = lastAlarm(p)
	sn.doing = peekLock(p)
	sn.s, sn.err = u.find(p.Archive())
	sn.exists = p.exists()
	sn.used, sn.hasUsed = used(p.Archive())
	sn.free, _ = archiveFree(p)
	sn.away = sn.exists && !inside(p.realArchive(), realName(p.Home))
	if sn.exists && depotTaken(p) {
		sn.depot = "~/Depot is not the archive"
	}
	sn.swaps = plainSwap()
	if sn.s.Stage == stClosed {
		if sn.exists {
			sn.fault = p.fault()
		}
		return sn
	}
	if sn.s.Stage == stMounted {
		if fi, err := os.Stat(filepath.Join(sn.s.Mount, "depot")); sn.depot == "" && !sn.s.Other && (err != nil || !fi.IsDir()) {
			sn.depot = "no depot folder in the archive"
		}
		sn.holders = holders(sn.s.Mount)
		sn.ro = readOnly(sn.s.Mount)
		sn.health = readHealth(sn.s.UUID)
	}
	if !sn.s.Other {
		st, running := watchInfo(p)
		sn.noWatch = !running
		sn.idleWait = st.IdleWait && sn.s.Stage == stMounted
		sn.noIdle = st.NoIdle && loadConf(p).idleOn()
		sn.failed = st.Failed
	}
	return sn
}

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

// typing — открыты поля пароля архива.
func (m model) typing() bool { return m.asking || m.creating || m.form != formNone }

// watchLayout — показывать раскладку, пока открыты поля: сразу и дальше раз в
// полсекунды. Прошлый опрос, если он ещё идёт, кончается: номер у него другой.
func (m *model) watchLayout() tea.Cmd {
	m.layoutID++
	id := m.layoutID
	return func() tea.Msg { return layoutMsg{id, swayLayout()} }
}

// animate — нужна ли перерисовка по таймеру: мигает процесс или каретка.
func (m model) animate() bool {
	return m.working != "" || m.snap.doing != "" || m.typing() || m.auth != nil || m.edit != nil ||
		m.animDir() != "" || m.turning() || m.finish.dir != "" || !m.panicAt.IsZero()
}

// tick запускает мигание, если оно нужно и ещё не идёт. Зовёт её только
// Update: таймер один.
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
	case sn.err != nil, sn.s.Other, sn.s.Stage == stClosed && sn.fault != "":
		return theme.Error, "error" // какая — под строками состояния (notes)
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
	next, ok := mm.(model)
	if !ok || next.quit {
		return mm, cmd
	}
	next.trackAnim()
	cmds := []tea.Cmd{cmd}
	if next.window && next.panicView != next.pinned {
		next.pinned = next.panicView
		cmds = append(cmds, pinPanic(next.pinned))
	}
	cmds = append(cmds, next.syncIcon(), next.tick())
	return next, tea.Batch(cmds...)
}

func (m model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.Color)
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()
	case tea.RawMsg:
		m.pics.Delivered(msg) // картинки значка ушли в терминал

	case pulseMsg:
		m.now = time.Time(msg)
		if !m.animate() {
			m.ticking = false
			return m, nil
		}
		return m, pulse()
	case refreshMsg:
		m.waiting = false
		cmd := m.refresh()
		return m, cmd
	case snapMsg:
		return m.seen(snapshot(msg))
	case slotsMsg:
		m.slots = int(msg)
	case layoutMsg:
		if msg.id != m.layoutID || !m.typing() {
			return m, nil
		}
		m.layout = msg.name
		return m, tea.Tick(500*time.Millisecond, func(time.Time) tea.Msg { return layoutMsg{msg.id, swayLayout()} })

	case authRequestMsg:
		next := waitAuth(m.agent)
		if m.working == "" || m.stopping || m.auth != nil {
			go msg.req.Cancel() // пароль сейчас никто не ждёт
			return m, next
		}
		m.auth = newAuth(msg.req)
		return m, tea.Batch(next, m.auth.watch())
	case authResultMsg:
		if m.auth.of(msg.req) {
			m.auth.result(msg.err)
		}
	case authGoneMsg:
		if m.auth.of(msg.req) {
			m.auth.text.wipe()
			m.auth = nil
		}

	case jobMsg:
		return m.update(m.jobs.take(msg))
	case doneMsg:
		return m.done(msg)
	case createdMsg:
		cmd := m.ended("creating")
		if msg.err != nil {
			m.fail(msg.err)
			return m.after(cmd)
		}
		m.snap.exists, m.snap.fault = true, ""
		if m.say(theme.Inactive, "created"); msg.depot != nil {
			m.say(theme.Paused, explain(msg.depot))
		}
		return m.after(cmd)
	case keyMsg:
		return m.keyDone(msg)
	case deletedMsg:
		cmd := m.ended("deleting")
		switch {
		case errors.Is(msg.err, errBusy):
			m.snap.holders = msg.holders
			m.say(theme.Busy, "files in use · not deleted")
		case msg.err != nil:
			m.fail(msg.err)
		default:
			m.settings, m.snap.s, m.snap.holders = false, archState{}, nil
			m.snap.exists, m.snap.hasUsed = false, false
			m.say(theme.Inactive, "archive deleted · backups stay")
		}
		return m.after(cmd)
	case backupMsg:
		cmd := m.ended("backing up")
		if msg.err != nil {
			m.fail(msg.err)
		} else {
			m.say(theme.Inactive, "backup · "+tilde(m.p, msg.path))
		}
		return m.after(cmd)
	case restoreMsg:
		cmd := m.ended("restoring")
		if msg.err != nil {
			m.fail(msg.err)
		} else {
			m.snap.exists, m.snap.fault = true, ""
			m.say(theme.Inactive, "restored")
		}
		return m.after(cmd)

	case panicMsg:
		accept(msg.ack)
		return m.panic(msg.popped)
	case panicAskMsg:
		if m.killNext {
			return m.kill(true) // пока проверяли, кнопку нажали ещё раз
		}
		m.working, m.alarm = "", false
		m.gen++
		msg.s.gen = m.gen
		m.snap, m.loaded = msg.s, true
		m.panicAt, m.panicView, m.held = time.Now(), true, msg.held
	case toggleMsg:
		accept(msg.ack)
		if m.working == "" && m.shownKey == nil { // посреди работы и пока ключ не записан окно остаётся
			return m.exit()
		}
	case closeMsg:
		switch {
		case m.finish.dir != "":
			return m, closeLater() // окно тревожной кнопки: сначала доиграть закрытие
		case m.panicPopped && m.working == "" && !m.panicView:
			return m.exit()
		}

	case tea.PasteMsg:
		m.paste(msg.Content)
	case tea.KeyReleaseMsg:
		if m.help && m.releases && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
		}
	case tea.KeyPressMsg:
		m.caps = msg.Mod&tea.ModCapsLock != 0 // kitty присылает Caps Lock с каждой клавишей
		if modifier(msg) {
			return m, nil // shift, ctrl, win сами по себе — не нажатие
		}
		return m.key(msg)
	}
	return m, nil
}

// modifier — клавиша, которая сама ничего не значит: shift, ctrl, alt, win.
func modifier(msg tea.KeyPressMsg) bool {
	return msg.Code >= tea.KeyLeftShift && msg.Code <= tea.KeyIsoLevel5Shift
}

// say — сообщение в нижней линии (длинное — под строками состояния).
func (m *model) say(state theme.State, text string) { m.statusS, m.status = state, text }

func (m *model) fail(err error) { m.say(errState(err), explain(err)) }

// begin — началась работа what: прежние вопрос и сообщение убраны.
func (m *model) begin(what string) {
	m.working, m.cancel, m.stopping = what, nil, false
	m.confirm, m.status = "", ""
}

// run — начать работу what, которую можно отменить (Esc).
func (m *model) run(what string, f func(ctx context.Context) tea.Msg) tea.Cmd {
	m.begin(what)
	ctx, cancel := context.WithCancel(m.jobs.context())
	m.cancel = cancel
	return m.jobs.do(func() tea.Msg {
		defer cancel()
		return f(ctx)
	})
}

// stop отменяет работу, если её можно отменить, и вопрос о пароле системы.
func (m *model) stop() {
	if m.cancel != nil && !m.stopping {
		m.stopping = true
		m.cancel()
	}
	m.dropAuth()
}

// ended — работа what кончилась: всё снятое раньше устарело.
func (m *model) ended(what string) tea.Cmd {
	if m.working == what {
		m.working, m.cancel, m.stopping = "", nil, false
		m.dropAuth()
	}
	m.gen++
	return m.refresh()
}

// after — работа кончилась; нажимали посреди неё тревожную кнопку — закрыть.
func (m model) after(cmd tea.Cmd) (tea.Model, tea.Cmd) {
	if !m.pressed || m.working != "" {
		return m, cmd
	}
	m.pressed = false
	mm, more := m.panic(false)
	return mm, tea.Batch(cmd, more)
}

// done — архив открылся, закрылся или нет.
func (m model) done(msg doneMsg) (tea.Model, tea.Cmd) {
	what := "opening"
	if msg.closing {
		what, m.alarm, m.killNext = "closing", false, false
	}
	cmd := m.ended(what)
	m.status = ""
	if msg.err != nil {
		m.fail(msg.err)
		if errors.Is(msg.err, errBusy) {
			m.snap.holders = msg.holders
		} else {
			m.held = msg.holders
		}
		if errors.Is(msg.err, errWrongPass) && !msg.closing && !m.pressed {
			cmd = tea.Batch(cmd, m.ask()) // поле снова ждёт
		}
		return m.after(cmd)
	}
	m.snap.s = msg.s
	if !msg.closing {
		return m.after(cmd)
	}
	m.pressed, m.panicAt, m.snap.holders = false, time.Time{}, nil
	m.panicView, m.held = false, nil
	if m.panicPopped { // окно тревожной кнопки: секунду sealed — и закрывается
		return m, tea.Batch(cmd, closeLater())
	}
	return m, cmd
}

// WatchGrace — сколько служба автозакрытия может не отвечать, прежде чем окно
// предупредит; WatchRetry — как часто окно запускает её само.
const (
	WatchGrace = 5 * time.Second
	WatchRetry = 10 * time.Second
)

// seen — новый снимок состояния.
func (m model) seen(sn snapshot) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	m.looking = false
	stale := sn.gen != m.gen // начат раньше, чем кончилась последняя работа
	if m.again || stale {
		m.again = false
		cmds = append(cmds, m.refresh())
	} else if !m.waiting {
		m.waiting = true
		cmds = append(cmds, tea.Tick(RefreshEvery, func(time.Time) tea.Msg { return refreshMsg{} }))
	}
	if stale {
		return m, tea.Batch(cmds...)
	}

	now := time.Now()
	switch {
	case !sn.noWatch:
		m.noWatchAt = time.Time{}
	case m.noWatchAt.IsZero():
		m.noWatchAt = now
	}
	if sn.noWatch && now.Sub(m.watchAt) > WatchRetry {
		m.watchAt = now
		cmds = append(cmds, func() tea.Msg { startWatch(); return nil })
	}
	sn.noWatch = sn.noWatch && now.Sub(m.noWatchAt) > WatchGrace

	first := !m.loaded
	if !first && (m.working == "opening" || m.working == "closing") {
		sn.s, sn.holders = m.snap.s, m.snap.holders // до какого шага дошла работа, никому не интересно
	}
	m.snap, m.loaded = sn, true
	if sn.alarm.After(m.alarmSeen) {
		m.alarmSeen = sn.alarm
		if !first {
			m.hideSecrets() // тревога — в другом окне или у службы автозакрытия
		}
	}
	closed := sn.s.Stage == stClosed
	if closed && m.working == "" {
		m.panicAt = time.Time{} // закрыли снаружи
		if m.panicView {
			m.panicView = false
			if m.panicPopped {
				cmds = append(cmds, closeLater())
			}
		}
	}
	switch m.confirm {
	case "close":
		if closed {
			m.confirm = ""
		}
	case "open":
		if sn.s.Stage != stUnlocked {
			m.confirm = ""
		}
	case "backup":
		if !m.canBackup() {
			m.confirm = ""
		}
	}
	if m.choosing && !m.canRestore() {
		m.choosing = false // архив появился снаружи
	}
	if m.working == "" && sn.err == nil && !m.canSettings() { // настройки и ключ — только на открытом
		if m.settings {
			m.settings, m.edit = false, nil
			m.dropForm()
		}
		m.concealKey()
	}
	if m.asking && (sn.s.Stage >= stUnlocked || !sn.exists) {
		m.dropPass() // открыли или удалили снаружи
	}
	if m.creating && sn.exists {
		m.dropPass() // создали снаружи
	}
	return m, tea.Batch(cmds...)
}

// confirmKey — какой клавишей задан вопрос: повторное нажатие ничего не
// меняет.
var confirmKey = map[string]string{"close": "f", "open": "o", "backup": "b"}

func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if m.help && !m.releases && k != "h" {
		m.help = false // терминал об отпускании h не скажет
	}
	switch {
	case m.auth != nil:
		if k == "esc" || k == "ctrl+c" {
			m.dropAuth()
			return m, nil
		}
		return m, m.auth.key(msg, k)
	case m.working != "":
		if m.cancel != nil && (k == "esc" || k == "backspace" || k == "ctrl+c") {
			m.stop()
		}
		return m, nil
	case m.shownKey != nil:
		if k == "enter" || k == "esc" {
			m.hideKey() // записал — экран закрыть, ключ затереть
		}
		return m, nil
	case m.choosing:
		return m.chooseKey(msg, k)
	case m.asking:
		return m.passKey(msg, k)
	case m.creating:
		return m.createKey(msg, k)
	case m.settings:
		return m.settingsKey(msg, k)
	case m.panicView:
		return m.panicKey(k)
	case m.confirm != "":
		what := m.confirm
		if k == confirmKey[what] {
			return m, nil
		}
		m.confirm = "" // любая другая клавиша, кроме Enter, снимает вопрос
		if k != "enter" {
			return m, nil
		}
		switch what {
		case "backup":
			return m.startBackup()
		case "open":
			return m.startOpen(nil)
		}
		return m.startClose()
	}
	m.panicPopped = false // окном пользуются: само оно больше не закроется
	if k == "backspace" {
		k = "esc"
	}
	switch k {
	case "q", "esc", "ctrl+c":
		return m.exit()
	case "h":
		m.toggleHelp(msg)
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
		// наполовину — вопрос «close?».
		if m.snap.s.Stage == stClosed {
			return m.openKey()
		}
		if !m.snap.s.Other {
			m.confirm, m.status = "close", ""
		}
	case "o":
		// O — довести открытие: расшифрован, но не смонтирован — вопрос
		// «open?», заперт — поле пароля.
		switch {
		case m.snap.s.Stage == stUnlocked && !m.snap.s.Other:
			m.confirm, m.status = "open", ""
		case m.snap.s.Stage == stLoop:
			return m.openKey()
		}
	case "enter":
		return m.openKey()
	}
	return m, nil
}

// toggleHelp — h: подсказки, пока её держат; терминал не сообщает об
// отпускании — переключатель.
func (m *model) toggleHelp(msg tea.KeyPressMsg) {
	if !msg.IsRepeat {
		m.help = !m.help || m.releases
	}
}

// openKey — Enter (и F на закрытом): архива нет — поля нового, заперт — поле
// пароля. Открыть нельзя — почему, сразу, а не после пароля.
func (m model) openKey() (tea.Model, tea.Cmd) {
	sn := m.snap
	if !m.loaded || sn.err != nil || sn.s.Other || sn.s.Stage > stLoop {
		return m, nil
	}
	m.status = ""
	if sn.s.Stage == stClosed {
		switch {
		case !sn.exists:
			m.creating, m.field, m.picked = true, 0, time.Now()
			cmd := m.watchLayout()
			return m, cmd
		case sn.fault != "":
			m.fail(plain(sn.fault))
			return m, nil
		case sn.free < MinFree:
			m.fail(lowSpace(MinFree))
			return m, nil
		}
	}
	cmd := m.ask()
	return m, cmd
}

// panic — нажали тревожную кнопку. Первое нажатие: никто не держит —
// закрыть, держат — вопрос «kill?». Второе — не раньше PanicGap: SIGTERM,
// потом SIGKILL, закрыть. Пароли с экрана убираются сразу, что бы ни шло.
func (m model) panic(popped bool) (tea.Model, tea.Cmd) {
	m.panicPopped = m.panicPopped || popped
	m.alarmSeen, _ = lastAlarm(m.p)
	if !m.panicAt.IsZero() {
		if time.Since(m.panicAt) < PanicGap {
			return m, nil // двойное нажатие
		}
		return m.kill(true)
	}
	m.hideSecrets()
	switch {
	case m.alarm: // первое ещё проверяет архив
		m.killNext = m.killNext || time.Since(m.alarmAt) >= PanicGap
		return m, nil
	case m.working != "" && m.working != "updating": // смена пароля закрыть не мешает
		m.pressed = true
		m.dropAuth() // создание, которое ждёт пароля системы, отменяется
		return m, nil
	}
	m.begin("closing")
	m.alarm, m.alarmAt = true, time.Now()
	u, p := m.u, m.p
	return m, m.jobs.do(func() tea.Msg { return panicFirst(u, p) })
}

// kill — убить держателей и закрыть; soft — сначала SIGTERM.
func (m model) kill(soft bool) (tea.Model, tea.Cmd) {
	m.panicAt, m.alarm, m.killNext = time.Time{}, false, false
	m.begin("closing")
	u, p := m.u, m.p
	return m, m.jobs.do(func() tea.Msg { return forceClose(u, p, soft, OpenWait) })
}

// ask — поле пароля архива.
func (m *model) ask() tea.Cmd {
	m.asking, m.picked = true, time.Now()
	m.pass.wipe()
	return m.watchLayout()
}

func (m *model) dropPass() {
	m.asking, m.creating = false, false
	m.pass.wipe()
	m.repeat.wipe()
}

// hideSecrets — тревога: с экрана — всё секретное и все вопросы; начатое
// открытие отменяется.
func (m *model) hideSecrets() {
	m.hush = m.hush || m.working == "updating"
	if m.working == "opening" {
		m.stop()
	}
	m.confirm, m.settings, m.edit, m.choosing = "", false, nil, false
	m.dropPass()
	m.dropForm()
	m.concealKey()
}

// wipe — окно закрывается: затереть всё секретное.
func (m *model) wipe() {
	m.dropPass()
	m.dropForm()
	m.hideKey()
	m.dropAuth()
}

func (m *model) dropAuth() {
	if m.auth != nil {
		m.auth.refuse()
		m.auth = nil
	}
}

// pickField — выбрать поле i: каретка гаснет в этот момент.
func (m *model) pickField(i int) {
	if m.field != i {
		m.field, m.picked = i, time.Now()
	}
}

// typed — клавиша в поле f: буква или стирание.
func (m *model) typed(f *secretField, msg tea.KeyPressMsg) {
	ok, err := f.edit(msg)
	switch {
	case err != nil:
		m.fail(err)
	case ok && m.statusS == theme.Error:
		m.status = ""
	}
}

// paste — вставка из буфера обмена в поле, где каретка.
func (m *model) paste(s string) {
	var f *secretField
	switch {
	case m.auth != nil:
		m.auth.paste(s)
		return
	case m.working != "":
		return
	case m.asking:
		f = &m.pass
	case m.creating:
		f = m.newField()
	case m.settings && m.form != formNone:
		f = m.formField(m.field)
	default:
		return
	}
	if err := f.paste(s); err != nil {
		m.fail(err)
	} else if m.statusS == theme.Error {
		m.status = ""
	}
}

// newField — поле нового архива, где каретка.
func (m *model) newField() *secretField {
	if m.field == 1 {
		return &m.repeat
	}
	return &m.pass
}

// warnWeak — новый пароль короткий: предупредить, но не запрещать.
func (m *model) warnWeak(f secretField) {
	if n := len(f.text); n > 0 && n < WeakPass {
		m.say(theme.Paused, weakNote)
	}
}

const weakNote = "short · 12+ is much safer"

// createKey — клавиша в полях нового архива: буквы — в поле, Enter на
// первом — ко второму, на втором — создать, если пароли совпали.
func (m model) createKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	switch k {
	case "esc", "ctrl+c":
		m.dropPass()
		m.status = ""
	case "up", "shift+tab":
		m.pickField(0)
	case "down", "tab":
		m.warnWeak(m.pass)
		m.pickField(1)
	case "enter":
		switch {
		case len(m.newField().text) == 0:
		case m.field == 0:
			m.warnWeak(m.pass)
			m.pickField(1)
		case !equalRunes(m.pass.text, m.repeat.text):
			m.pass.wipe()
			m.repeat.wipe()
			m.pickField(0)
			m.fail(errDiffer)
		case m.pass.isKey():
			m.dropPass()
			m.fail(errPassIsKey)
		default:
			return m.startCreate()
		}
	default:
		m.typed(m.newField(), msg)
	}
	return m, nil
}

const errDiffer = plain("passwords differ")

// startCreate — создать архив в фоне. Пароль затирается сразу после вызова.
func (m model) startCreate() (tea.Model, tea.Cmd) {
	pass := m.pass.bytes()
	m.dropPass()
	m.begin("creating")
	u, p, agent := m.u, m.p, m.agent
	return m, m.jobs.do(func() tea.Msg { return createNow(u, p, agent, pass) })
}

// createNow — всё создание под замком; pass затирается.
func createNow(u udisks, p paths, agent *polkit.Agent, pass []byte) createdMsg {
	defer clear(pass)
	lock, err := lockWait(p, "creating", LockWait)
	if err != nil {
		return createdMsg{err: err}
	}
	defer lock.Close()
	if err := withAgent(agent, func() error { return createArchive(u, p, pass) }); err != nil {
		return createdMsg{err: err}
	}
	return createdMsg{depot: linkDepot(p)}
}

// passKey — клавиша в поле пароля архива: буквы — в поле, Enter —
// открыть, Esc — убрать поле.
func (m model) passKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	switch k {
	case "esc", "ctrl+c":
		m.dropPass()
		m.status = ""
	case "enter":
		if len(m.pass.text) > 0 {
			return m.startOpen(m.pass.bytes())
		}
	default:
		m.typed(&m.pass, msg)
	}
	return m, nil
}

// startOpen — открыть в фоне; pass (nil — уже расшифрован) затирается.
func (m model) startOpen(pass []byte) (tea.Model, tea.Cmd) {
	m.dropPass()
	u, p, agent := m.u, m.p, m.agent
	cmd := m.run("opening", func(ctx context.Context) tea.Msg {
		defer clear(pass)
		lock, err := lockWait(p, "opening", LockWait)
		if err != nil {
			return doneMsg{err: err}
		}
		defer lock.Close()
		var msg doneMsg
		msg.err = withAgent(agent, func() (err error) {
			msg.s, err = u.open(ctx, p, pass)
			return err
		})
		return msg
	})
	return m, cmd
}

// startClose — закрыть в фоне.
func (m model) startClose() (tea.Model, tea.Cmd) {
	m.begin("closing")
	u, p := m.u, m.p
	return m, m.jobs.do(func() tea.Msg {
		lock, err := lockWait(p, "closing", LockWait)
		if err != nil {
			return doneMsg{closing: true, err: err}
		}
		defer lock.Close()
		return closeWith(u, p)
	})
}

func (m model) exit() (tea.Model, tea.Cmd) {
	m.wipe()
	m.quit = true
	return m, tea.Sequence(tea.Raw(m.pics.Forget()), tea.Quit) // картинки значка — из памяти терминала
}
