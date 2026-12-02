package main

import (
	"os"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/polkit"
	"magicos/internal/power"
	"magicos/internal/theme"
)

// ListEvery — как часто перечитывать назначенные действия: таймер
// сработал, обновление закончилось или упало.
const ListEvery = time.Second

// Сообщения.
type (
	pulseMsg time.Time // частый кадр: что-то мигает
	tickMsg  time.Time // раз в секунду: перечитать назначенное, отсчёт
	listMsg  struct {
		ps        []power.Pending
		autosleep power.Autosleep
		log       []string // вывод службы показанного действия (обновление)
		err       error
	}
	doneMsg struct {
		r      power.Request
		cancel bool // отменяли, а не назначали
		err    error
	}
	updatesMsg struct {
		u   power.Updates
		err error
	}
	authRequestMsg struct{ req polkit.Request }
	authResultMsg  struct{ err error }
	closedMsg      struct{ err error } // принудительное меню закрыто (forcedClose)
)

type model struct {
	b      backend
	st     theme.Styles
	width  int
	height int // высота — только для окна (--window)
	now    time.Time

	pending   []power.Pending
	autosleep power.Autosleep // положение автосна в системе (для цепочки)
	cursor    int             // строка первого меню (индекс в actions())
	opts      *options        // второе меню; nil — первое
	asking    bool            // у строки курсора вопрос «cancel?»

	busy    bool        // идёт назначение или отмена
	status  string      // строка под меню
	statusS theme.State // её цвет
	auth    *authField  // пароль системы; nil — не спрашивают
	dropped bool        // от пароля отказались: отказ systemd — это «canceled»

	releases   bool // терминал сообщает об отпускании клавиш
	help       bool // h зажата: подсказки сеткой
	quit       bool
	ticking    bool           // идут частые кадры
	window     bool           // в своём окне (--window): без отступа снизу, на весь экран окна
	forced     bool           // принудительное меню sleep-saver (--forced, тоже в окне)
	locked     bool           // --locked: таймер выхода после закрытия нельзя отменить
	host       string         // имя машины — в заголовке
	boot       time.Time      // когда загрузилась система; нулевое — не узнали
	updates    *power.Updates // что ждёт обновления; nil — ещё проверяем
	updatesErr string         // проверить не вышло
	kernels    []string       // пакеты установленных ядер (для «incl.» во время обновления)
	log        []string       // вывод идущего или упавшего обновления: ход pacman
	moved      time.Time      // когда курсор встал на строку списка: её шаг в цепочке коротко гаснет

	graphics bool   // терминал умеет картинки (kitty): наконечник стрелки — картинкой
	arrowKey string // что за картинка наконечника у терминала; "" — ещё никакой
}

func newModel(b backend) model {
	now := time.Now()
	host, _ := os.Hostname()
	return model{b: b, st: theme.New(true), now: now, host: host, boot: power.Boot(now), kernels: power.Kernels()}
}

func (m model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.list(), tick(), m.waitAuth(), m.checkUpdates())
}

// tick — раз в секунду, всегда: назначенное могло сработать или упасть.
func tick() tea.Cmd {
	return tea.Every(ListEvery, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// pulsing — нужны ли частые кадры (theme.PulseFrame), как в clock: что-то
// мигает — назначенное действие или идущее обновление, шаг цепочки,
// который правят в меню, пустая стрелка, пока действие не выбрано, место
// ввода пароля.
func (m model) pulsing() bool {
	for _, p := range m.pending {
		if p.Status != power.Failed {
			return true
		}
	}
	return m.auth != nil || m.busy || m.choosing() || (m.opts != nil && m.opts.inside && m.opts.current() != fConfirm)
}

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

// list перечитывает назначенные действия в фоне.
func (m model) list() tea.Cmd {
	b := m.b
	return func() tea.Msg {
		ps, err := b.List()
		var log []string
		if len(ps) > 0 && ps[0].Update && ps[0].Status != power.Waiting {
			log, _ = b.Log(ps[0]) // не прочли — шкалы не будет, только подпись
		}
		return listMsg{ps, b.Autosleep(), log, err}
	}
}

// checkUpdates узнаёт в фоне, что ждёт обновления (несколько секунд).
func (m model) checkUpdates() tea.Cmd {
	b := m.b
	return func() tea.Msg {
		u, err := b.Updates()
		return updatesMsg{u, err}
	}
}

// waitAuth ждёт, когда polkit попросит пароль системы.
func (m model) waitAuth() tea.Cmd {
	b := m.b
	return func() tea.Msg { return authRequestMsg{b.NextAuth()} }
}

// pendingFor — назначенное действие a; nil — нет.
func (m model) pendingFor(a power.Action) *power.Pending {
	for i := range m.pending {
		if m.pending[i].Action == a {
			return &m.pending[i]
		}
	}
	return nil
}

// cancelable — показанное назначенное действие, которое можно отменить
// (или убрать упавшее); nil — нечего или нельзя: идущее обновление
// прерывать нельзя.
func (m model) cancelable() *power.Pending {
	p := m.shown()
	if p == nil || (p.Status == power.Running && p.System()) || (p.Status == power.Waiting && p.Locked) {
		return nil
	}
	return p
}

// Update — шаг модели; если после него что-то мигает, а частых кадров
// нет — запустить их.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	mm, cmd := m.update(msg)
	m = mm.(model)
	if !m.quit && !m.ticking && m.pulsing() {
		m.ticking, m.now = true, time.Now()
		cmd = tea.Batch(cmd, pulse())
	}
	return m, cmd
}

func (m model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.IsDark(), msg.Color)
		return m, m.syncArrow()

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if m.arrowKey != "" {
			return m, m.syncArrow() // масштаб шрифта мог поменять размер клетки
		}

	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()

	case pulseMsg:
		m.now = time.Time(msg)
		if !m.pulsing() {
			m.ticking = false // мигать больше нечему
			return m, nil
		}
		return m, pulse()

	case tickMsg:
		if !m.ticking {
			m.now = time.Time(msg)
		}
		return m, tea.Batch(m.list(), tick())

	case listMsg:
		if msg.err != nil {
			m.status, m.statusS = describe(msg.err), theme.Error
			break
		}
		m.pending, m.autosleep, m.log = msg.ps, msg.autosleep, msg.log
		if m.asking && m.cancelable() == nil {
			m.asking = false // пока спрашивали, таймер сработал
		}

	case doneMsg:
		m.busy = false
		m.auth = nil
		dropped := m.dropped
		m.dropped = false
		if msg.err != nil {
			m.status, m.statusS = describe(msg.err), theme.Error
			if dropped {
				m.status = "canceled" // отказались сами — systemd отвечает «нет доступа»
			}
			return m, m.list()
		}
		m.status = ""
		if !msg.cancel {
			if msg.r.Delay.Mode == power.Now && !msg.r.Update {
				return m.exit() // выход, сон, перезагрузка — окно больше не нужно
			}
			m.opts = nil // назначено: дальше — экран выполнения
		}
		return m, m.list()

	case updatesMsg:
		if msg.err != nil {
			m.updatesErr = "unavailable"
			break
		}
		m.updates, m.updatesErr = &msg.u, ""

	case authRequestMsg:
		if m.busy && m.auth == nil {
			m.auth = &authField{req: msg.req, picked: time.Now()}
		} else {
			go func() { msg.req.Reply <- nil }() // пароль сейчас никто не ждёт — отказ
		}
		return m, m.waitAuth()

	case closedMsg:
		m.busy = false
		if msg.err != nil {
			m.status, m.statusS = describe(msg.err), theme.Error // меню остаётся
			return m, m.list()
		}
		return m.exit()

	case authResultMsg:
		if a := m.auth; a != nil {
			a.checking = false
			if msg.err != nil {
				a.err, a.picked = msg.err.Error(), time.Now()
			} else {
				m.auth = nil // принят — дальше ответит systemd
			}
		}

	case tea.KeyReleaseMsg:
		if m.help && m.releases && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
		}

	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

// actionKeys — буква каждого действия: выбирает его сразу, откуда угодно.
var actionKeys = map[string]power.Action{"l": power.Logout, "s": power.Suspend, "r": power.Reboot, "p": power.Poweroff}

// ForcedActions — действия принудительного меню: сна нет.
var ForcedActions = []power.Action{power.Logout, power.Reboot, power.Poweroff}

// actions — действия меню сверху вниз.
func (m model) actions() []power.Action {
	if m.forced {
		return ForcedActions
	}
	return power.Actions
}

// actionKey — действие по букве; false — буква не действия этого меню.
func (m model) actionKey(k string) (power.Action, bool) {
	a, ok := actionKeys[k]
	return a, ok && slices.Contains(m.actions(), a)
}

// Экран выбора — список действий и под ним блок выбранного. Если что-то
// уже назначено, вместо него — экран выполнения (execLines); выбрать
// новое — после отмены.
//
//
//	› logout
//	  suspend
//	  reboot
//	  poweroff
//	  ──────────────────────────────
//	  action:    poweroff    confirm
//	  when       now   in 00:30   at 23:00
//	  update     off   on
//
// Курсор ходит ↑/↓ по списку и дальше вниз по блоку. Enter (или F, или
// буква действия) выбирает действие, и курсор переходит на строку when, а
// не на confirm: двойной Enter ничего не выполнит. Выполняет действие
// только Enter на строке action. Esc снимает выбор, без выбора — выход.

func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if k == "ctrl+c" {
		return m.close()
	}
	if m.auth != nil {
		return m.authKey(msg, k)
	}
	if m.busy {
		return m, nil // ждём systemd
	}
	if k == "h" {
		m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
		return m, nil
	}
	if k == "backspace" {
		k = "esc" // вне поля пароля Backspace — то же, что Esc
	}
	m.status = ""
	if o := m.opts; o != nil && o.inside {
		return m.optionsKey(k)
	}
	if m.asking {
		return m.askKey(k)
	}
	if m.executing() {
		return m.execKey(k)
	}
	last := len(m.actions()) - 1
	switch k {
	case "q":
		return m.close()
	case "esc":
		if m.opts != nil {
			m.opts = nil // снять выбор
			return m, nil
		}
		return m.close()
	case "up", "k":
		m.cursor, m.moved = max(m.cursor-1, 0), time.Now()
	case "down", "j":
		if m.cursor == last && m.opts != nil {
			m.opts.inside, m.opts.row = true, 0 // вниз, в блок выбранного
			m.opts.pickedNow()
			break
		}
		m.cursor, m.moved = min(m.cursor+1, last), time.Now()
	case "enter", "f":
		m.choose(m.actions()[m.cursor])
	default:
		if a, ok := m.actionKey(k); ok {
			m.choose(a)
		}
	}
	return m, nil
}

// execKey — клавиша на экране выполнения: X — «cancel?» (у упавшего —
// «dismiss?»), Esc и Q — закрыть окно: назначенное живёт в systemd. Пока
// идёт обновление, отменить нельзя. Выбрать другое — после отмены.
func (m model) execKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "q", "esc":
		return m.close()
	case "x":
		if m.cancelable() != nil {
			m.asking = true
		}
	}
	return m, nil
}

// choose — выбрать действие a: курсор — на первую строку параметров
// (when, а в принудительном меню — следующую за action). Срок и
// обновление прежнего выбора сохраняются, если у a они есть.
func (m *model) choose(a power.Action) {
	o := newOptions(a, m.now, m.b.Autosleep())
	if m.forced {
		o = newForced(a, m.b.Autosleep())
	}
	if p := m.opts; p != nil {
		o.when, o.in, o.at = p.when, p.in, p.at
		if a.CanUpdate() && p.action.CanUpdate() && !o.updateFixed() && !p.updateFixed() {
			o.update, o.onErr = p.update, p.onErr
		}
		if a == p.action {
			o.autosleep = p.autosleep
		}
	}
	o.inside, o.row = true, min(1, len(o.fields())-1)
	o.pickedNow()
	m.cursor, m.asking = slices.Index(m.actions(), a), false
	m.opts = &o
}

// askKey — пока у строки вопрос «cancel?»: Enter подтверждает, X ещё раз
// ничего не меняет, любая другая клавиша снимает вопрос и больше ничего
// не делает.
func (m model) askKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "x":
		return m, nil
	case "enter":
		m.asking = false
		p := m.cancelable()
		if p == nil {
			return m, nil
		}
		m.busy, m.dropped = true, false
		b, pp := m.b, *p
		return m, func() tea.Msg { return doneMsg{r: pp.Request, cancel: true, err: b.Cancel(pp)} }
	}
	m.asking = false
	return m, nil
}

// optionsKey — клавиша, когда курсор в блоке выбранного.
func (m model) optionsKey(k string) (tea.Model, tea.Cmd) {
	o := m.opts
	switch k {
	case "esc":
		m.cursor, m.opts = slices.Index(m.actions(), o.action), nil // снять выбор
	case "q":
		return m.close()
	case "up", "k":
		if o.row == 0 {
			o.inside, m.cursor = false, len(m.actions())-1 // наверх, в список
			break
		}
		o.move(-1)
	case "down", "j":
		o.move(+1)
	case "left":
		o.choose(-1)
	case "right":
		o.choose(+1)
	case "enter":
		if o.current() != fConfirm {
			return m, nil // Enter подтверждает только на строке подтверждения
		}
		r := o.request()
		if _, err := r.Delay.Deadline(m.now); err != nil {
			m.status, m.statusS = "set a time", theme.Error
			return m, nil
		}
		m.busy, m.dropped = true, false
		b := m.b
		return m, func() tea.Msg { return doneMsg{r: r, err: b.Schedule(r)} }
	default:
		if a, ok := m.actionKey(k); ok {
			m.choose(a)
		} else if len(k) == 1 && k[0] >= '0' && k[0] <= '9' && o.current() == fWhen {
			o.digit(int(k[0] - '0'))
		}
	}
	return m, nil
}

// authKey — клавиша в поле пароля системы: буквы — в поле, Enter —
// проверить, Esc или Backspace на пустом поле — отказаться.
func (m model) authKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	a := m.auth
	if a.checking {
		return m, nil // ждём ответ помощника polkit
	}
	switch k {
	case "esc":
		m.dropAuth()
		return m, nil
	case "backspace":
		if len(a.text) == 0 {
			m.dropAuth()
			return m, nil
		}
	case "enter":
		if len(a.text) == 0 {
			return m, nil
		}
		pass := []byte(string(a.text))
		a.wipe()
		a.checking, a.err = true, ""
		req := a.req
		return m, func() tea.Msg {
			req.Reply <- pass
			return authResultMsg{<-req.Result}
		}
	}
	if text, ok := theme.EditText(msg, a.text, 256); ok {
		a.text = text
	}
	return m, nil
}

// dropAuth — отказаться от пароля: polkit ответит systemd отказом, и
// назначение вернётся с ошибкой «canceled».
func (m *model) dropAuth() {
	a := m.auth
	a.wipe()
	m.auth, m.dropped = nil, true
	go func() { a.req.Reply <- nil }()
}

// close — закрыть меню по просьбе человека (q, Esc). Принудительное меню
// перед этим ставит выход через ForcedLogoutIn и оставляет отметку для
// sleep-saver (forcedClose).
func (m model) close() (tea.Model, tea.Cmd) {
	if !m.forced {
		return m.exit()
	}
	if m.auth != nil {
		m.dropAuth()
	}
	m.busy, m.status = true, ""
	b := m.b
	locked := m.locked
	return m, func() tea.Msg { return closedMsg{forcedClose(b, time.Now(), locked)} }
}

// exit — закрыть окно: пустой кадр стирает меню.
func (m model) exit() (tea.Model, tea.Cmd) {
	if m.auth != nil {
		m.dropAuth()
	}
	m.quit = true
	if m.arrowKey != "" {
		return m, tea.Sequence(tea.Raw(forgetArrows(m.st)), tea.Quit)
	}
	return m, tea.Quit
}
