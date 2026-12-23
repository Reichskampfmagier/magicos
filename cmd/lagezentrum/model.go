package main

import (
	tea "charm.land/bubbletea/v2"
	"os"
	"strings"
	"time"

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
	hover         focus                // панель, над которой мышь была последней; noPanel — ни над какой
	mouseY        int                  // строка терминала, где мышь была в прошлый раз (motion)
	lit           map[string]time.Time // файлы, чей знак ещё тусклый: когда открылись (treemarks.go)
	menu          bool                 // меню Alt+V (какие панели видны) открыто
	menuSel       int                  // выбранный пункт меню
	help          bool                 // подсказки сеткой (Ctrl+H зажата)
	releases      bool                 // терминал сообщает об отпускании клавиш
	drag          bool                 // мышь тянет границу между деревом и редактором
	err           string

	base     string      // путь к базе (base.go); "" — без неё (тесты)
	envBase  string      // тестовая папка вместо места из настроек (BaseEnv)
	open     bool        // база на месте: можно работать
	locked   bool        // база в архиве arkancrypt, а он недоступен
	arkanOK  bool        // папка базы в архиве доступна (архив открыт)
	setup    setupForm   // экран первого входа (setup.go)
	logoPics *theme.Pics // картинка логотипа у терминала (logo.go)
	sortPics *theme.Pics // стрелки сортировки у терминала (sort.go)
	markPics *theme.Pics // метки дерева у терминала (treemarks.go)
	dropPic  *dropLine   // линия перемещения у терминала (treemarks.go)
	bgKnown  bool        // цвет фона известен (или ждать его больше нечего): можно слать логотип
	cw, ch   int         // размер знака в пикселях; 0 — неизвестен (логотип — словом)
	now      time.Time   // время последнего тика: мигание каретки
	checked  bool        // базу уже проверяли: до этого экран пуст, а не «sealed»
	mounts   *os.File    // таблица монтирования: по ней видно, что архив открыли или закрыли
	cwd      string      // рабочая папка Neovim — вне архива
	out      *sender     // куда шлёт сообщения новый Neovim
	ed       *editor     // встроенный Neovim (nvim.go); nil — без него (тесты)
	tabs     []string    // вкладки: файлы от корня базы, "" — пустая (tabs.go)
	nums     []int       // постоянные номера вкладок 1…9, по возрастанию
	tab      int         // текущая вкладка
	req      int         // номер последнего запроса вкладок к Neovim (tabs.go)

	conflicts   map[string]bool // файлы с правками, изменённые снаружи (conflict.go)
	conflictSel int             // пункт меню конфликта
	tree        treeState       // дерево базы (tree.go)
	watch       *treeWatch      // inotify: изменения в базе снаружи (watch.go); nil — без него
	file        string          // открытый файл, от корня базы
	scr         *screen         // экран Neovim (screen.go); nil — ещё не нарисован
	nvimDown    bool            // Neovim не запустился или завершился
	pos         [2]int          // курсор в тексте: строка и столбец в знаках, с 1; 0 — неизвестно
	asked       [2]int          // размер сетки, который у Neovim уже попросили
	restarts    []time.Time     // когда Neovim перезапускали (quit.go)
	pressed     bool            // левую кнопку нажали в тексте: движение — выделение в Neovim
	press       pressPlace      // где её нажали (mouse.go)
	format      formatMenu      // меню форматирования (format.go)
	headPics    *headPics       // картинки крупных заголовков у терминала (heads.go)
	nearHeads   nvimHeadsMsg    // заголовки на экране и рядом
	argNext     bool            // следующая клавиша — аргумент f, t, r: знак как набран (keymap.go)
}

type savedMsg struct{ err error }

func newModel(set settings, err error) model {
	m := model{st: theme.New(), set: set, focus: focusEditor, hover: noPanel, logoPics: theme.NewPics(LogoID), sortPics: theme.NewPics(SortPicID), markPics: theme.NewPics(MarkPicID), dropPic: &dropLine{}, headPics: newHeadPics()}
	if err != nil {
		m.err = "settings: " + err.Error()
	}
	return m
}

func (m model) Init() tea.Cmd {
	if m.out == nil { // тесты: без программы и без базы
		return tea.RequestBackgroundColor
	}
	// База на месте — Neovim запускается (baseCheck). Цвета — пока по
	// запасному фону, придёт настоящий — заново.
	return tea.Batch(tea.RequestBackgroundColor, m.watchBase(), bgTimeout())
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
	was, tabs, open := m.focus, m.tabs, m.open
	m, cmd := m.update(msg)
	var flick tea.Cmd
	if open { // при открытии базы вкладки восстанавливаются сразу яркими
		var moves [][2]string
		if op, ok := msg.(treeOpMsg); ok {
			moves = op.moves
		}
		m, flick = m.lightUp(tabs, moves)
	}
	if was == focusEditor && m.focus != focusEditor {
		m.ed.save() // фокус ушёл из редактора — автосохранение (init.lua)
	}
	return m.syncSize(), tea.Batch(cmd, flick, m.syncLogo(), m.syncSortPics(), m.syncMarkPics(), m.syncDrop(), m.syncHeads())
}

// isAlt — сама клавиша Alt.
func isAlt(k tea.Key) bool { return k.Code == tea.KeyLeftAlt || k.Code == tea.KeyRightAlt }

func (m model) update(msg tea.Msg) (model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.Color)
		m.bgKnown = true
		if m.ed != nil {
			m.ed.lua(highlightLua, hlGroups(m.st)) // оттенки — от настоящего фона
		}

	case bgTimeoutMsg:
		m.bgKnown = true // терминал не ответил: логотип — с запасными цветами

	case tea.BlurMsg:
		m.ed.save() // окно терминала потеряло фокус — автосохранение
		return m, m.saveTree()

	case tea.RawMsg:
		m.logoPics.Delivered(msg) // картинка логотипа ушла в терминал (logo.go)
		m.sortPics.Delivered(msg) // стрелки сортировки (sort.go)
		m.markPics.Delivered(msg) // метки дерева (treemarks.go)
		m.dropPic.delivered(msg)
		m.headPics.pics.Delivered(msg) // заголовки (heads.go)

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if theme.GraphicsOK() {
			m.cw, m.ch = theme.CellSize() // шрифт могли сменить вместе с размером
		}
		m.fixFocus()

	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()

	case tea.KeyReleaseMsg:
		if m.tree.drag && isAlt(tea.Key(msg)) {
			m.tree.alt = false
		}
		// Ctrl можно отпустить раньше H: смотрим только на букву.
		if k := theme.Key(tea.KeyPressMsg(msg)); m.help && m.releases && (k == "ctrl+h" || k == "h") {
			m.help = false
		}

	case tea.KeyPressMsg:
		if m.tree.drag && isAlt(tea.Key(msg)) {
			m.tree.alt = true // вид меняется сразу, без движения мыши
			return m, nil
		}
		return m.key(msg)

	case tea.PasteMsg:
		return m.paste(msg.Content) // textkeys.go
	case nvimHeadsMsg:
		m.nearHeads = msg
	case nvimFormatMsg:
		m.format.on = msg
	case nvimCopyMsg:
		m.err = ""
		return m, copyText(string(msg))
	case clipErrMsg:
		m.err = "clipboard: " + msg.err.Error()

	case mountsMsg:
		return m.mountsChanged(msg) // base.go
	case baseCheckMsg:
		return m.baseCheck()
	case flickMsg:
		return m.flick(time.Time(msg)) // treemarks.go
	case blinkMsg:
		return m.blink(time.Time(msg))
	case treeReadMsg:
		return m.treeRead(msg), nil // tree.go
	case treeChangedMsg:
		return m.treeChanged(msg) // tree.go
	case treeOpMsg:
		return m.opDone(msg) // treeops.go
	case treeSavedMsg:
		if msg.err != nil {
			m.err = "tree: " + msg.err.Error()
		}
	case foundMsg:
		return m.foundDone() // setup.go

	case tea.MouseClickMsg, tea.MouseMotionMsg, tea.MouseReleaseMsg, tea.MouseWheelMsg:
		if !m.open {
			return m, nil // закрытый архив: мыши делать нечего
		}
		return m.mouse(msg)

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
		return m.exited(msg) // quit.go
	case nvimConflictMsg:
		return m.conflict(msg), nil // conflict.go
	case nvimFileMsg:
		return m.fileOpened(msg), nil // quit.go
	case nvimClosedMsg:
		m = m.closed(msg)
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

// syncSize — место текста изменилось (окно, панели, граница): попросить
// у Neovim сетку того же размера.
func (m model) syncSize() model {
	l := m.layout()
	if m.ed == nil || m.nvimDown || l.small || m.asked == [2]int{l.textW, l.h} {
		return m
	}
	if m.ed.resize(l.textW, l.h) {
		m.asked = [2]int{l.textW, l.h}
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
	// Без файла (no file) править нечего: Neovim получает только «:» и
	// то, что набирается в командной строке, — чтобы открыть или создать
	// файл (:e заметка.md).
	if m.file == "" {
		// Командная строка открыта — или только что открыта «:» и Neovim
		// ещё не ответил (guessMode, keymap.go).
		cmd := m.scr != nil && (m.scr.cmdLineOn() || strings.HasPrefix(m.scr.mode, "cmdline"))
		if !cmd && keys != ":" {
			return m, nil
		}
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
	}
	if !m.open { // базы нет: экран первого входа или нет доступа к архиву
		if m.setup.shown && !m.locked {
			return m.setupKey(msg)
		}
		return m, nil
	}
	switch k {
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
	if m.format.open {
		return m.formatMenuKey(k)
	}
	if tabsKey(k) && m.tree.field == nil && !m.tree.create && !m.tree.menu {
		m.tree.confirm = ""
		m, cmd := m.tabKey(k)                  // tabs.go
		return m, tea.Batch(cmd, m.saveTree()) // вкладки — в базу сразу: окно могут и закрыть
	}
	text := textKeys[k] && m.focus == focusEditor && m.file != "" // а не дереву (textkeys.go)
	if m.inConflict() && m.focus == focusEditor && (!treeKeys[k] || text) && k != "alt+left" && k != "alt+right" && k != "alt+v" {
		return m.conflictKey(k) // conflict.go: пока не выбрано, редактору клавиши не идут
	}
	if text {
		return m.textKey(msg, k)
	}
	if m.focus == focusEditor {
		if mm, cmd, ok := m.formatKey(msg, k); ok { // format.go
			return mm, cmd
		}
	}
	if treeKeys[k] && m.focus == focusEditor && m.layout().tree && m.tree.kids != nil {
		m.focus = focusTree // сочетание дерева из редактора (treeops.go)
		return m.treeKey(msg)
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
		return m.treeKey(msg)
	}
	return m, nil
}

// hints — подсказки клавиш: при открытом меню — его, иначе — панели с
// фокусом и общие.
func (m model) hints() []theme.KeyHint {
	if !m.open {
		if m.setup.shown && !m.locked {
			return m.setupHints()
		}
		return []theme.KeyHint{{Key: "ctrl+q", Do: "quit"}}
	}
	if m.menu {
		return m.menuHints()
	}
	if m.format.open {
		return formatHints()
	}
	var h []theme.KeyHint
	if m.inConflict() && m.focus == focusEditor {
		h = conflictHints()
	}
	if m.focus == focusTree && m.layout().tree {
		if m.tree.menu {
			return m.sortHints()
		}
		if h, ok := m.opsHints(); ok {
			return h
		}
		h = append(h, theme.KeyHint{Key: "↑↓", Do: "move"}, theme.KeyHint{Key: "←→", Do: "fold"},
			theme.KeyHint{Key: "space", Do: "select"},
			theme.KeyHint{Key: "enter", Do: "open"}, theme.KeyHint{Key: "ctrl+a", Do: "new"},
			theme.KeyHint{Key: "ctrl+n", Do: "rename"}, theme.KeyHint{Key: "alt+x", Do: "delete"},
			theme.KeyHint{Key: "ctrl+x/v", Do: "move"}, theme.KeyHint{Key: "ctrl+z", Do: "undo"},
			theme.KeyHint{Key: "ctrl+shift+z", Do: "redo"},
			theme.KeyHint{Key: "ctrl+s", Do: "sort"})
	}
	if m.focus == focusEditor && m.set.Write && m.file != "" && !m.inConflict() {
		h = append(h, theme.KeyHint{Key: "ctrl+b", Do: "bold/italic"}, theme.KeyHint{Key: "ctrl+shift+b", Do: "format"},
			theme.KeyHint{Key: "alt+↑↓", Do: "heading"})
	}
	if m.layout().tree {
		h = append(h, theme.KeyHint{Key: "alt+←→", Do: "focus"})
	}
	if len(m.tabs) > 1 {
		h = append(h, theme.KeyHint{Key: "ctrl+1…9", Do: "tab"})
	}
	if len(m.tabs) > 0 {
		h = append(h, theme.KeyHint{Key: "ctrl+w", Do: "close"})
	}
	return append(h, theme.KeyHint{Key: "ctrl+i", Do: modeName(!m.set.Write)},
		theme.KeyHint{Key: "alt+v", Do: "panels"}, theme.KeyHint{Key: "ctrl+q", Do: "quit"})
}
