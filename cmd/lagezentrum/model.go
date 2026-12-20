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

	ed       *editor // встроенный Neovim (nvim.go); nil — без него (тесты)
	dir      string  // папка базы: в ней Neovim открывает файлы
	file     string  // открытый файл, от корня базы
	scr      *screen // экран Neovim (screen.go); nil — ещё не нарисован
	nvimDown bool    // Neovim не запустился или завершился
	pos      [2]int  // курсор в тексте: строка и столбец в знаках, с 1; 0 — неизвестно
	asked    [2]int  // размер сетки, который у Neovim уже попросили
	pressed  bool    // левую кнопку нажали в тексте: движение — выделение в Neovim
	argNext  bool    // следующая клавиша — аргумент f, t, r: знак как набран (keymap.go)
}

type savedMsg struct{ err error }

func newModel(set settings, err error) model {
	m := model{st: theme.New(), set: set, focus: focusEditor, hover: noPanel}
	if err != nil {
		m.err = "settings: " + err.Error()
	}
	return m
}

func (m model) Init() tea.Cmd {
	if m.ed == nil {
		return tea.RequestBackgroundColor
	}
	// Размер окна ещё неизвестен: Neovim начинает с 80×24, потом
	// подгоняется (syncSize). Цвета — пока по запасному фону, придёт
	// настоящий — заново.
	m.ed.lua(highlightLua, hlGroups(m.st))
	m.setMode() // режим, выбранный в прошлый раз
	cmd := m.ed.start(m.dir, m.file, 80, 24)
	m.demoMarks() // после открытия файла: запросы идут по очереди
	return tea.Batch(tea.RequestBackgroundColor, cmd)
}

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

// Update — после любого сообщения сетка Neovim подгоняется под место
// редактора.
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m, cmd := m.update(msg)
	return m.syncSize(), cmd
}

func (m model) update(msg tea.Msg) (model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.Color)
		if m.ed != nil {
			m.ed.lua(highlightLua, hlGroups(m.st)) // оттенки — от настоящего фона
		}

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
		return m.release(msg.Mouse())
	case tea.MouseWheelMsg:
		return m.wheel(msg.Mouse())

	case savedMsg:
		if msg.err != nil {
			m.err = "settings: " + msg.err.Error()
		}

	case redrawMsg:
		if m.scr == nil {
			m.scr = newScreen()
		}
		if err := m.scr.apply(msg.events); err != nil {
			m.err = "nvim: " + err.Error()
		}
	case nvimStartedMsg:
		if msg.err != nil {
			m.nvimDown, m.err = true, "nvim: "+msg.err.Error()
		}
	case nvimExitedMsg:
		m.nvimDown, m.scr, m.pos = true, nil, [2]int{}
	case nvimSelectMsg:
		if m.scr != nil {
			m.scr.selecting = bool(msg)
		}
	case nvimCursorMsg:
		m.pos = [2]int{msg.line, msg.col}
	case nvimErrMsg:
		if !m.nvimDown {
			m.err = "nvim: " + msg.err.Error()
		}
	}
	return m, nil
}

// syncSize — место редактора изменилось (окно, панели, граница): попросить
// у Neovim сетку того же размера.
func (m model) syncSize() model {
	l := m.layout()
	if m.ed == nil || m.nvimDown || l.small || m.asked == [2]int{l.editW, l.h} {
		return m
	}
	if m.ed.resize(l.editW, l.h) {
		m.asked = [2]int{l.editW, l.h}
	}
	return m
}

// toNvim — клавиша в Neovim.
func (m model) toNvim(msg tea.KeyPressMsg) (model, tea.Cmd) {
	if m.ed == nil || m.nvimDown {
		return m, nil
	}
	keys, arg := m.keysFor(msg) // раскладка — keymap.go
	if keys == "" {
		return m, nil
	}
	m.argNext = arg
	if m.scr != nil {
		m.scr.clearMessages() // их место займут ответы на эту клавишу
	}
	if !m.ed.input(keys) {
		m.err = "nvim: " + errLost.Error()
	}
	return m, nil
}

// key — нажатая клавиша.
func (m model) key(msg tea.KeyPressMsg) (model, tea.Cmd) {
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
	case "ctrl+i":
		return m.toggleMode()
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
		if m.help { // подсказки, когда терминал не сообщает об отпускании
			m.help = false
			break
		}
		if m.focus == focusEditor {
			if mm, ok := m.escKey(); ok {
				return mm, nil
			}
		}
		fallthrough
	default:
		// Всё, что не сочетание приложения, — панели с фокусом.
		if m.focus == focusEditor {
			return m.toNvim(msg)
		}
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
	return append(h, theme.KeyHint{Key: "ctrl+i", Do: modeName(!m.set.Write)},
		theme.KeyHint{Key: "alt+v", Do: "panels"}, theme.KeyHint{Key: "ctrl+q", Do: "quit"})
}
