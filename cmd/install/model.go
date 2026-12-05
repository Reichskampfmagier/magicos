package main

import (
	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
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

	help     bool // h зажата: подсказки сеткой
	releases bool // терминал сообщает об отпускании клавиш

	logo   *theme.Pics // картинка логотипа у терминала
	cw, ch int         // размер знака в пикселях; 0 — неизвестен (логотип — знаками)

	width, height int
}

func newModel() model {
	m := model{st: theme.New(true), logo: theme.NewPics(logoID)}
	// Значения по умолчанию — заглушки до этапа 8.
	m.done[itemKeyboard], m.value[itemKeyboard] = true, "us"
	m.done[itemHostname], m.value[itemHostname] = true, "magicos"
	return m
}

// state — цвет пункта: настроен и курсор через него прошёл — зелёный
// (значение по умолчанию зеленеет, только когда его увидели); выше курсора
// и не настроен — пропущен, оранжевый ровный; под курсором и ниже — серый.
func (m model) state(i item) theme.State {
	switch {
	case i >= nSettings:
		return theme.Inactive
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

func (m model) Init() tea.Cmd { return tea.RequestBackgroundColor }

// Update — обработка сообщения и, если картинка логотипа устарела,
// передача новой терминалу.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	mm, cmd := m.update(msg)
	m = mm.(model)
	if spec, ok := m.logoSpec(); ok {
		cmd = tea.Batch(cmd, m.logo.Sync([]theme.PicSpec{spec}))
	}
	return m, cmd
}

func (m model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.RawMsg:
		m.logo.Delivered(msg)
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
	if k == "ctrl+c" {
		return m.quit()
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
		m.ask = false // Enter — установка, этап 9; пока просто снимает вопрос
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
		}
	case "f":
		if m.cursor == itemInstall && m.ready() {
			m.ask = true
		}
	}
	return m, nil
}

// insideKey — курсор в содержимом пункта. Пока заглушка: F отмечает
// обязательный пункт настроенным, чтобы видеть цвета меню; настоящее
// содержимое — этапы 4–8.
func (m model) insideKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "esc", "left", "q":
		m.inside = false
	case "f":
		i := m.cursor
		if !required[i] { // у остальных — значение по умолчанию, заглушке менять нечего
			return m, nil
		}
		m.done[i] = !m.done[i]
		m.value[i] = ""
		m.inside = false
		if m.done[i] {
			m.value[i] = "stub"
			m.move(min(m.cursor+1, m.last())) // настроили — курсор сам идёт к следующему пункту
		}
	}
	return m, nil
}

// quit — выход: картинки — из памяти терминала.
func (m model) quit() (tea.Model, tea.Cmd) {
	return m, tea.Sequence(tea.Raw(m.logo.Forget()), tea.Quit)
}

// hints — подсказки клавиш того, что сейчас под курсором.
func (m model) hints() []theme.KeyHint {
	switch {
	case m.ask:
		return []theme.KeyHint{{Key: "enter", Do: "install"}, {Key: "esc", Do: "cancel"}}
	case m.inside:
		h := []theme.KeyHint{{Key: "esc", Do: "back"}}
		if required[m.cursor] {
			h = append([]theme.KeyHint{{Key: "f", Do: "mark done (stub)"}}, h...)
		}
		return h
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
