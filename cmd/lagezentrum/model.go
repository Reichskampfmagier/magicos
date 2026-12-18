package main

import (
	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// Все сочетания приложения — с модификаторами, во всех панелях: буквы без
// модификаторов принадлежат тексту. Стрелки, Enter и Esc — у панели с
// фокусом.

// focus — где сейчас клавиши: Alt+←/→ переводит между панелями слева
// направо, спрятанную пропускает. Мышь тоже переводит фокус: он идёт за
// ней из панели в панель (mouse.go).
type focus int

const (
	focusTree focus = iota
	focusEditor
	nFocus
)

type model struct {
	st            theme.Styles
	width, height int
	set           settings
	focus         focus
	hover         focus // панель, над которой мышь была последней; noPanel — ни над какой
	menu          bool  // меню Alt+V (какие панели видны) открыто
	menuSel       int   // выбранный пункт меню
	help          bool  // подсказки сеткой (Ctrl+H зажата)
	releases      bool  // терминал сообщает об отпускании клавиш
	drag          bool  // мышь тянет границу между деревом и редактором
	err           string
}

type savedMsg struct{ err error }

func newModel(set settings, err error) model {
	m := model{st: theme.New(), set: set, focus: focusEditor, hover: noPanel}
	if err != nil {
		m.err = "settings: " + err.Error()
	}
	return m
}

func (m model) Init() tea.Cmd { return tea.RequestBackgroundColor }

// layout — раскладка под текущий размер окна и выбор в меню Alt+V.
func (m model) layout() layout {
	return newLayout(m.width, m.height, !m.set.HideTree, m.set.TreeW)
}

// shown — видна ли сейчас панель f (редактор виден всегда).
func (l layout) shown(f focus) bool {
	if f == focusTree {
		return l.tree
	}
	return true
}

// fixFocus — фокус ушёл со спрятанной панели: на редактор.
func (m *model) fixFocus() {
	if !m.layout().shown(m.focus) {
		m.focus = focusEditor
	}
}

// moveFocus — фокус на соседнюю видимую панель: d = -1 — левее, 1 — правее.
// Края нет дальше — фокус остаётся.
func (m *model) moveFocus(d int) {
	l := m.layout()
	for f := int(m.focus) + d; f >= 0 && f < int(nFocus); f += d {
		if l.shown(focus(f)) {
			m.focus = focus(f)
			return
		}
	}
}

// save — записать настройки в фоне.
func (m model) save() tea.Cmd {
	set := m.set
	return func() tea.Msg { return savedMsg{set.save()} }
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.Color)

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.fixFocus()

	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()

	case tea.KeyReleaseMsg:
		// Ctrl можно отпустить раньше H: смотрим только на букву.
		if k := theme.Key(tea.KeyPressMsg(msg)); m.help && m.releases && (k == "ctrl+h" || k == "h") {
			m.help = false
		}

	case tea.KeyPressMsg:
		return m.key(msg)

	case tea.MouseClickMsg:
		return m.click(msg.Mouse())
	case tea.MouseMotionMsg:
		return m.motion(msg.Mouse())
	case tea.MouseReleaseMsg:
		return m.release()

	case savedMsg:
		if msg.err != nil {
			m.err = "settings: " + msg.err.Error()
		}
	}
	return m, nil
}

// key — нажатая клавиша.
func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	switch k {
	case "ctrl+q":
		return m, tea.Quit
	case "ctrl+h":
		// Подсказки видны, пока Ctrl+H зажата. Если терминал не сообщает
		// об отпускании, Ctrl+H включает и выключает их.
		if !msg.IsRepeat {
			m.help = !m.help || m.releases
		}
		return m, nil
	}
	if m.menu {
		return m.menuKey(k)
	}
	switch k {
	case "alt+left":
		m.moveFocus(-1)
	case "alt+right":
		m.moveFocus(1)
	case "alt+v":
		m.menu, m.menuSel, m.help = true, 0, false
	case "esc":
		m.help = false
	}
	return m, nil
}

// hints — подсказки клавиш: при открытом меню — его, иначе — панели с
// фокусом и общие.
func (m model) hints() []theme.KeyHint {
	if m.menu {
		return m.menuHints()
	}
	var h []theme.KeyHint
	if m.layout().tree {
		h = append(h, theme.KeyHint{Key: "alt+←→", Do: "focus"})
	}
	return append(h, theme.KeyHint{Key: "alt+v", Do: "panels"}, theme.KeyHint{Key: "ctrl+q", Do: "quit"})
}
