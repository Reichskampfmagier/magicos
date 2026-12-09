package main

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/logo"
	"magicos/internal/theme"
	"magicos/internal/wifi"
)

// Установщик — двойное меню: слева пункты, справа содержимое пункта под
// курсором. Пункты — всё, что нужно обычному человеку, по порядку:
// интернет, раскладка, имя машины, пользователь, диск; последний — install.
// Остального установщик не спрашивает: кому нужно больше, ставит обычный
// Arch, а потом пакет magicos.
//
// Курсор — в левом столбце; Enter (или →) переходит в правую часть, Esc
// (или ←) — обратно.

// item — пункт меню.
type item int

const (
	itemNetwork item = iota
	itemKeyboard
	itemHostname
	itemUser
	itemDisk
	itemInstall

	nSettings = itemInstall // пунктов-настроек
)

var itemNames = [...]string{"network", "keyboard", "hostname", "user", "disk", "install"}

// required — без этого install недоступен; у остальных есть значение по
// умолчанию, их можно не трогать.
var required = [nSettings]bool{itemNetwork: true, itemUser: true, itemDisk: true}

type model struct {
	st  theme.Styles
	dry bool // --dry-run: без установки

	cursor item              // пункт под курсором
	inside bool              // курсор в правой части: в содержимом пункта
	done   [nSettings]bool   // пункт настроен (или у него значение по умолчанию)
	seen   [nSettings]bool   // курсор уже прошёл через пункт: только тогда он зелёный
	value  [nSettings]string // что выбрано: «wlan0 · home», «alex», «nvme0n1»
	ask    bool              // у install стоит «install?»

	saved   string // --dry-run: куда сохранены файлы archinstall
	saveErr string
	inst    installRun // установка (install.go)

	wasReady bool      // всё настроено — на прошлом кадре
	readyAt  time.Time // когда всё стало настроено: кнопка install мигает

	help     bool // h зажата: подсказки сеткой
	releases bool // терминал сообщает об отпускании клавиш

	// Сеть (network.go): провод — сам, Wi-Fi — мини-версия утилиты wifi
	// справа.
	wifi    wifi.Model
	wifiOK  bool   // окно Wi-Fi есть (iwd на шине)
	wifiErr string // почему его нет
	cable   link   // подключение по проводу
	cableOK bool

	user   userForm   // пункт user (user.go)
	host   hostForm   // пункт hostname (hostname.go)
	kbd    kbdForm    // пункт keyboard (keyboard.go)
	space  spaceForm  // пункт disk, шаг space (space.go)
	layout layoutForm // пункт disk, шаг layout (layout.go)

	tz   tzState // часовой пояс (timezone.go): без пункта, по IP
	zone string  // «Europe/Kyiv»; пусто — ещё не узнали

	now     time.Time // время кадра: мигание места ввода
	ticking bool      // идёт таймер мигания

	logo     *theme.Pics // картинка логотипа у терминала
	lock     *theme.Pics // замок в пункте user (lock.go)
	arrows   *theme.Pics // наконечники стрелок в цепочке шагов
	diskPics *theme.Pics // картинка диска в пункте disk (diskpic.go)
	monoPics *theme.Pics // монолит в шаге layout (monolith.go)
	cw, ch   int         // размер знака в пикселях; 0 — неизвестен (логотип — знаками)

	width, height int
}

func newModel() model {
	m := model{st: theme.New(true), logo: theme.NewPics(logo.ID), lock: theme.NewPics(lockID), arrows: theme.NewPics(arrowID), diskPics: theme.NewPics(diskPicID), monoPics: theme.NewPics(monoID)}
	m.space.deleted = map[string]bool{}
	m.space.resized = map[string]resizeOp{}
	m.space.probes = map[string]probeMsg{}
	// Значения по умолчанию — заглушки до этапа 8.
	m.kbd.ls = defaultLayouts()
	m.done[itemKeyboard], m.value[itemKeyboard] = true, kbdValue(m.kbd.ls)
	m.done[itemHostname], m.value[itemHostname] = true, hostDefault
	return m
}

// state — цвет пункта: настроен и курсор через него прошёл — зелёный
// (значение по умолчанию зеленеет, только когда его увидели); выше курсора
// и не настроен — пропущен, оранжевый ровный; под курсором и ниже — серый.
func (m model) state(i item) theme.State {
	switch {
	case i >= nSettings:
		return theme.Inactive
	case m.inside && i == m.cursor:
		return theme.Paused // в пункте что-то делают — оранжевый
	case m.green(i):
		return theme.Active
	case i < m.cursor:
		return theme.Paused
	default:
		return theme.Inactive
	}
}

// green — пункт настроен, и курсор через него прошёл.
func (m model) green(i item) bool { return m.done[i] && m.seen[i] }

// untouched — до пункта ещё не дошли (он ниже курсора и не зелёный): он
// тусклый.
func (m model) untouched(i item) bool { return i < nSettings && !m.green(i) && i > m.cursor }

// move ставит курсор на пункт to; пункт, с которого он ушёл, — пройден.
func (m *model) move(to item) {
	if m.cursor < nSettings && to != m.cursor {
		m.seen[m.cursor] = true
	}
	m.cursor = to
}

// last — самый нижний пункт, куда может встать курсор: install — только
// когда всё обязательное задано.
func (m model) last() item {
	if m.ready() {
		return itemInstall
	}
	return itemInstall - 1
}

// ready — всё обязательное настроено: install доступен.
func (m model) ready() bool { return len(m.missing()) == 0 }

// missing — обязательные пункты, которые ещё не настроены.
func (m model) missing() []string {
	var n []string
	for i := range nSettings {
		if required[i] && !m.done[i] {
			n = append(n, itemNames[i])
		}
	}
	return n
}

func (m model) Init() tea.Cmd {
	cmds := []tea.Cmd{tea.RequestBackgroundColor, func() tea.Msg { l, ok := wired(); return wiredMsg{l, ok} },
		func() tea.Msg { d, err := loadDisks(); return disksMsg{d, err} }}
	if m.wifiOK {
		cmds = append(cmds, m.wifi.Init())
	}
	return tea.Batch(cmds...)
}

// Update — обработка сообщения и, если картинка логотипа устарела,
// передача новой терминалу.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	mm, cmd := m.update(msg)
	m = mm.(model)
	m.syncNetwork()
	if r := m.ready(); r != m.wasReady {
		m.wasReady = r
		if r {
			m.readyAt = time.Now() // всё настроено — install мигает, зовёт к себе
		}
	}
	cmd = tea.Batch(cmd, m.tick(), m.syncZone())
	if spec, ok := m.logoSpec(); ok {
		cmd = tea.Batch(cmd, m.logo.Sync([]theme.PicSpec{spec}))
	}
	if w, _ := m.size(); m.cursor == itemUser && m.lockFits(m.rightWidth(w)) {
		cmd = tea.Batch(cmd, m.lock.Sync([]theme.PicSpec{m.lockSpec()}))
	}
	if w, _ := m.size(); m.cursor == itemDisk && !m.layout.on && m.diskPicFits(m.rightWidth(w)) {
		cmd = tea.Batch(cmd, m.diskPics.Sync([]theme.PicSpec{m.diskSpec()}))
	}
	if w, _ := m.size(); m.cursor == itemDisk && m.layout.on && m.monoFits(m.rightWidth(w)) {
		cmd = tea.Batch(cmd, m.monoPics.Sync([]theme.PicSpec{m.monoSpec()}))
	}
	cmd = tea.Batch(cmd, m.arrows.Sync(m.arrowSpecs()))
	return m, cmd
}

func (m model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, key := msg.(tea.KeyPressMsg); !key {
		var cmd tea.Cmd
		m, cmd = m.toWifi(msg) // всё, кроме клавиш, окну Wi-Fi — всегда: оно живёт и закрытым
		mm, own := m.own(msg)
		return mm, tea.Batch(cmd, own)
	}
	return m.own(msg)
}

func (m model) own(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case installLineMsg, installDoneMsg:
		return m.installMsg(msg)
	case tzMsg:
		m.setZone(msg)
	case pulseMsg:
		m.ticking, m.now = false, time.Time(msg)
	case wiredMsg:
		was := m.cableOK
		m.cable, m.cableOK = msg.l, msg.ok
		var cmd tea.Cmd
		if was != m.cableOK && m.width > 0 { // строка провода над окном Wi-Fi появилась или пропала
			m, cmd = m.toWifi(tea.WindowSizeMsg{Width: m.width, Height: m.height})
		}
		return m, tea.Batch(cmd, wiredAfter())
	case probeMsg:
		m.probeDone(msg)
	case disksMsg:
		f := &m.space
		f.loaded, f.disks = true, msg.disks
		if msg.err != nil {
			f.loadErr = msg.err.Error()
		}
	case wifi.DoneMsg:
		return m.leaveNetwork(), nil
	case tea.RawMsg:
		for _, p := range []*theme.Pics{m.logo, m.lock, m.arrows, m.diskPics, m.monoPics} {
			p.Delivered(msg)
		}
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.IsDark(), msg.Color)
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if theme.GraphicsOK() {
			m.cw, m.ch = theme.CellSize() // шрифт могли сменить вместе с размером
		}
	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()
	case tea.KeyReleaseMsg:
		if m.help && m.releases && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
		}
	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if m.inst.on {
		return m.installKey(k) // идёт или прошла установка
	}
	if k == "ctrl+c" {
		return m.quit()
	}
	if m.inside && m.cursor == itemNetwork && m.wifiOK {
		return m.toWifi(msg) // клавиши — окну Wi-Fi, выход из него — DoneMsg
	}
	if m.inside && m.cursor == itemUser {
		return m.userKey(msg, k) // буквы — в поле, а не команды
	}
	if m.inside && m.cursor == itemHostname {
		return m.hostKey(msg, k)
	}
	if m.inside && m.cursor == itemKeyboard {
		return m.kbdKey(msg, k) // буквы поиска — в поле
	}
	if m.inside && m.cursor == itemDisk && m.layout.on && (m.layout.edit || m.layout.typing) {
		return m.layoutEdit(msg) // цифры — в поле
	}
	if m.inside && m.cursor == itemDisk && !m.layout.on && m.space.size.on {
		return m.sizeKey(msg) // цифры — в поле размера раздела
	}
	if k == "backspace" {
		k = "esc" // вне полей ввода Backspace — то же, что Esc
	}
	if k == "h" {
		m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
		return m, nil
	}
	if m.ask && k == "f" {
		return m, nil // повторное F ничего не меняет
	}
	if m.ask { // «install?»: Enter — да, всё остальное снимает вопрос
		m.ask = false
		if k == "enter" && m.dry {
			m.saved, m.saveErr = m.saveConfig()
		} else if k == "enter" {
			return m.startInstall()
		}
		return m, nil
	}
	if m.inside {
		return m.insideKey(k)
	}
	switch k {
	case "q":
		return m.quit()
	case "up", "k":
		m.move(max(m.cursor-1, 0))
	case "down", "j":
		m.move(min(m.cursor+1, m.last()))
	case "enter", "right", "l":
		if m.cursor < nSettings {
			m.inside = true
			if m.cursor == itemUser {
				m.user.pick(m.user.sel, time.Now())
			}
			if m.cursor == itemHostname {
				m.host.open(m.value[itemHostname], time.Now())
			}
		}
	case "f":
		if m.cursor == itemInstall && m.ready() {
			m.ask = true
		}
	}
	return m, nil
}

// insideKey — курсор в содержимом пункта: у disk — список дисков, у
// остальных (keyboard, hostname — этап 8) пока только выход.
func (m model) insideKey(k string) (tea.Model, tea.Cmd) {
	if m.cursor == itemDisk && m.layout.on {
		return m.layoutKey(k)
	}
	if m.cursor == itemDisk {
		return m.diskKey(k)
	}
	switch k {
	case "esc", "left", "q":
		m.inside = false
	}
	return m, nil
}

// quit — выход: картинки — из памяти терминала.
func (m model) quit() (tea.Model, tea.Cmd) {
	m.user.wipe() // пароли — из памяти
	m.layout.wipePass()
	return m, tea.Sequence(tea.Raw(m.logo.Forget()+m.lock.Forget()+m.arrows.Forget()+m.diskPics.Forget()+m.monoPics.Forget()), tea.Quit)
}

type pulseMsg time.Time

// tick запускает таймер мигания, если что-то вводится и таймер ещё не идёт.
func (m *model) tick() tea.Cmd {
	looking := m.cursor == itemInstall && (m.tz == tzLooking || m.inst.on && !m.inst.done) // мигает «looking up…» или установка
	looking = looking || m.wasReady && time.Since(m.readyAt) < readyFlash                  // мигает кнопка install
	if m.ticking || !looking && !(m.inside && (m.cursor == itemUser || m.cursor == itemDisk || m.cursor == itemHostname || m.cursor == itemKeyboard)) {
		return nil
	}
	m.ticking, m.now = true, time.Now()
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

// hints — подсказки клавиш того, что сейчас под курсором.
func (m model) hints() []theme.KeyHint {
	switch {
	case m.inst.on:
		return m.runHints()
	case m.ask:
		return []theme.KeyHint{{Key: "enter", Do: "install"}, {Key: "esc", Do: "cancel"}}
	case m.inside && m.cursor == itemNetwork && m.wifiOK:
		return m.wifi.Hints()
	case m.inside && m.cursor == itemUser:
		return m.userHints()
	case m.inside && m.cursor == itemHostname:
		return m.hostHints()
	case m.inside && m.cursor == itemKeyboard:
		return m.kbdHints()
	case m.inside && m.cursor == itemDisk && m.layout.on:
		return m.layoutHints()
	case m.inside && m.cursor == itemDisk:
		return m.diskHints()
	case m.inside:
		return []theme.KeyHint{{Key: "esc", Do: "back"}}
	}
	h := []theme.KeyHint{{Key: "↑↓", Do: "move"}}
	switch {
	case m.cursor < nSettings:
		h = append(h, theme.KeyHint{Key: "enter", Do: "open"})
	case m.ready():
		h = append(h, theme.KeyHint{Key: "f", Do: "install"})
	}
	return append(h, theme.KeyHint{Key: "q", Do: "quit"})
}
