package main

// aliastool — строчная утилита MagicOS для алиасов шелла входа. Показывает
// алиасы из rc-файла (~/.bashrc или ~/.zshrc): F или Enter правит команду
// выбранного алиаса, a добавляет новый (имя + команда), x убирает с
// подтверждением. Свои алиасы утилита держит в блоке-маркерах rc-файла.

import (
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// NameLimit — самое длинное имя алиаса, в знаках.
const NameLimit = 64

// CommandLimit — самая длинная команда, в знаках.
const CommandLimit = 256

// Виды.
const (
	viewList    = iota // список алиасов
	viewAddName        // ввод нового имени
	viewAddCmd         // ввод команды нового алиаса
	viewEditCmd        // правка команды выбранного алиаса
)

// Сообщения.
type pulseMsg time.Time

type model struct {
	st    theme.Styles
	store *store

	rows   []entry
	view   int
	cursor int
	ask    bool // «delete?» у выбранной строки

	field   []rune // поле ввода: имя при добавлении, команда при добавке и правке
	newName string // viewAddCmd: имя, введённое на предыдущем шаге
	editing entry  // viewEditCmd: строка, которую правим

	width, height int
	quit          bool
	status        string
	statusErr     bool
	help          bool // h зажата: подсказки сеткой
	releases      bool // терминал сообщает об отпускании клавиш

	now     time.Time
	picked  time.Time // когда поле получило выбор: каретка коротко гаснет
	ticking bool
}

func newModel(s *store) model {
	m := model{st: theme.New(true), store: s, now: time.Now()}
	m.rebuildRows("")
	return m
}

func (m model) Init() tea.Cmd { return tea.RequestBackgroundColor }

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

// rebuildRows — строки из файла, отсортированные по имени. Выбор остаётся
// на прежнем имени; такой строки больше нет — выбор в конец списка.
func (m *model) rebuildRows(selName string) {
	keep := selName
	if keep == "" && m.cursor >= 0 && m.cursor < len(m.rows) {
		keep = m.rows[m.cursor].name
	}
	m.rows = nil
	for _, e := range m.store.entries() {
		m.rows = append(m.rows, e)
	}
	slices.SortStableFunc(m.rows, func(a, b entry) int {
		return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name))
	})
	m.cursor = -1
	for i := range m.rows {
		if keep != "" && m.rows[i].name == keep {
			m.cursor = i
			break
		}
	}
	switch {
	case m.cursor >= 0:
	case keep != "" && len(m.rows) > 0:
		m.cursor = len(m.rows) - 1 // выбранной строки больше нет — выбор в конце
	case len(m.rows) > 0:
		m.cursor = 0
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.st = theme.ForBackground(msg.IsDark(), msg.Color)

	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height

	case pulseMsg:
		m.now = time.Time(msg)
		if m.view == viewList {
			m.ticking = false // поля нет — карточке мигать нечем
			return m, nil
		}
		return m, pulse()

	case tea.KeyReleaseMsg:
		// Отпустили h (Alt могли отпустить раньше) — сетка подсказок уходит.
		if k := theme.Key(tea.KeyPressMsg(msg)); m.help && m.releases && k == "h" {
			m.help = false
		}

	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch m.view {
	case viewAddName:
		return m.addNameKey(msg)
	case viewAddCmd, viewEditCmd:
		return m.cmdKey(msg)
	}
	return m.listKey(msg)
}

// listKey — нажатая клавиша. Вопрос («delete?») подтверждает Enter;
// повторное нажатие клавиши действия его не меняет; Esc только снимает
// его, любая другая клавиша — тоже снимает и делает своё.
func (m model) listKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if k == "backspace" {
		k = "esc" // Backspace вне текстовых полей — то же, что Esc
	}
	if m.ask {
		switch k {
		case "enter":
			return m.delete()
		case "esc":
			m.ask = false
			return m, nil
		case "x":
			return m, nil // двойное нажатие не выполняет действие
		}
		m.ask = false
	}
	switch k {
	case "q", "ctrl+c", "esc":
		m.quit = true
		return m, tea.Quit
	case "up", "k":
		m.move(-1)
	case "down", "j":
		m.move(+1)
	case "enter", "f":
		if _, ok := m.selected(); ok {
			return m.openEdit()
		}
	case "a":
		return m.openAddName()
	case "x":
		if _, ok := m.selected(); ok {
			m.ask = true
		}
	case "h":
		m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
	}
	return m, nil
}

// delete — подтверждённый «delete?»: убрать алиас и записать файл.
func (m model) delete() (tea.Model, tea.Cmd) {
	m.ask = false
	e, ok := m.selected()
	if !ok {
		return m, nil
	}
	m.store.remove(e)
	return m.write("")
}

// write — записать файл и перестроить строки; выбор — на keepName.
// Не вышло — подпись в строке состояния.
func (m model) write(keepName string) (tea.Model, tea.Cmd) {
	if err := m.store.save(); err != nil {
		m.status, m.statusErr = "save · "+err.Error(), true
		return m, nil
	}
	m.rebuildRows(keepName)
	m.status, m.statusErr = "saved · restart shell", false
	return m, nil
}

// openEdit — поле команды выбранного алиаса: предзаполнено текущим
// значением, каретка мигает (m.picked).
func (m model) openEdit() (tea.Model, tea.Cmd) {
	e, ok := m.selected()
	if !ok {
		return m, nil
	}
	m.editing = e
	m.field = []rune(e.value)
	m.help = false
	m.view = viewEditCmd
	m.picked = m.now
	return m, m.beginPulse()
}

// openAddName — поле нового имени алиаса.
func (m model) openAddName() (tea.Model, tea.Cmd) {
	m.field = m.field[:0]
	m.newName = ""
	m.help = false
	m.view = viewAddName
	m.picked = m.now
	return m, m.beginPulse()
}

// backToList — из поля обратно к списку алиасов.
func (m model) backToList() (tea.Model, tea.Cmd) {
	m.view = viewList
	return m, nil
}

// beginPulse — тик мигания каретки: если тик уже назначен, новый не нужен.
func (m *model) beginPulse() tea.Cmd {
	if m.ticking {
		return nil
	}
	m.ticking = true
	return pulse()
}

func (m *model) move(d int) {
	if len(m.rows) == 0 {
		return
	}
	m.cursor = min(max(m.cursor+d, 0), len(m.rows)-1)
}

func (m model) selected() (entry, bool) {
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return entry{}, false
	}
	return m.rows[m.cursor], true
}

// addNameKey — поле имени: буквы — просто буквы, Enter проверяет имя
// (валидность и дубль) и открывает поле команды, Esc отменяет.
func (m model) addNameKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch theme.Key(msg) {
	case "esc":
		return m.backToList()
	case "ctrl+c":
		m.quit = true
		return m, tea.Quit
	case "enter":
		name := string(m.field)
		if !validName(name) {
			m.status, m.statusErr = "bad name", true
			return m, nil
		}
		for _, e := range m.store.entries() {
			if e.name == name {
				m.status, m.statusErr = "exists", true
				return m, nil
			}
		}
		m.newName = name
		m.field = m.field[:0]
		m.view = viewAddCmd
		m.picked = m.now
		return m, m.beginPulse()
	}
	if out, ok := theme.EditText(msg, m.field, NameLimit); ok {
		m.field = out
	}
	return m, nil
}

// cmdKey — поле команды: буквы — просто буквы, Enter пишет файл,
// Esc отменяет. Пустая команда — «empty command», из поля не выходим.
func (m model) cmdKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch theme.Key(msg) {
	case "esc":
		return m.backToList()
	case "ctrl+c":
		m.quit = true
		return m, tea.Quit
	case "enter":
		if len(m.field) == 0 {
			m.status, m.statusErr = "empty command", true
			return m, nil
		}
		return m.commit()
	}
	if out, ok := theme.EditText(msg, m.field, CommandLimit); ok {
		m.field = out
	}
	return m, nil
}

// commit — записать введённую команду: новый алиас (viewAddCmd) или правку
// выбранного (viewEditCmd); выбор встаёт на эту строку.
func (m model) commit() (tea.Model, tea.Cmd) {
	if m.view == viewEditCmd {
		m.store.set(m.editing, string(m.field))
		m.view = viewList
		return m.write(m.editing.name)
	}
	if err := m.store.add(m.newName, string(m.field)); err != nil {
		m.status, m.statusErr = "exists", true
		return m, nil
	}
	m.view = viewList
	return m.write(m.newName)
}

// hints — подсказки клавиш для того, что сейчас на экране.
func (m model) hints() []theme.KeyHint {
	switch m.view {
	case viewAddName:
		return []theme.KeyHint{{Key: "enter", Do: "next"}, {Key: "esc", Do: "cancel"}}
	case viewAddCmd, viewEditCmd:
		return []theme.KeyHint{{Key: "enter", Do: "save"}, {Key: "esc", Do: "cancel"}}
	}
	switch {
	case m.ask:
		return []theme.KeyHint{{Key: "enter", Do: "delete"}, {Key: "esc", Do: "cancel"}}
	case m.cursor < 0:
		return []theme.KeyHint{{Key: "a", Do: "add"}, {Key: "q", Do: "quit"}}
	}
	return []theme.KeyHint{
		{Key: "↑↓", Do: "move"},
		{Key: "f", Do: "change"},
		{Key: "a", Do: "add"},
		{Key: "x", Do: "delete"},
		{Key: "q", Do: "quit"},
	}
}

func (m model) View() tea.View {
	if m.quit {
		v := tea.NewView("") // пустой кадр — окно стирается
		v.KeyboardEnhancements = theme.Keyboard
		return v
	}
	v := tea.NewView(m.render())
	v.KeyboardEnhancements = theme.Keyboard // клавиши на любой раскладке
	return v
}

func (m model) render() string {
	st := m.st.Pulse(m.now)
	w := m.width
	if w <= 0 {
		w = 80
	}
	var out []string
	add := func(s string) { out = append(out, ansi.Truncate(s, w, "…")) }

	hints := m.hints()
	bar, fits := theme.HintBar(hints, w-2)

	switch m.view {
	case viewAddName:
		add(m.fieldLine(st, "name: ", string(m.field), ""))
	case viewAddCmd:
		add(m.fieldLine(st, m.newName+": ", string(m.field), ""))
	case viewEditCmd:
		add(m.fieldLine(st, m.editing.name+": ", string(m.field), ""))
	default:
		if m.help && !fits {
			for _, r := range st.HintGrid(hints, w-2) {
				add("  " + r)
			}
		} else {
			m.listRows(st, add)
		}
	}

	if m.status != "" {
		s := st.Dim
		if m.statusErr {
			s = st.Error
		}
		add("  " + s.Render(m.status))
	}
	if m.view != viewList && !fits {
		add("  " + st.Hint.Render(theme.HintLine(hints))) // не влезает — обрезаем
	} else {
		add("  " + st.Hint.Render(bar))
	}
	return strings.Join(out, "\n") + theme.Gap() // окно чуть выше низа терминала
}

// fieldLine — поле ввода: подпись, текст и мигающая каретка на месте
// следующего знака; поле пусто — каретка после подписи.
func (m model) fieldLine(st theme.Styles, label, text, placeholder string) string {
	caret := lipgloss.NewStyle().Foreground(st.Blink(m.now, m.picked)).Render(theme.GlyphCaret)
	b := "  " + st.Header.Render(label)
	if text != "" {
		return b + st.Selected.Render(text) + caret
	}
	b += caret
	if placeholder != "" {
		b += st.Dim.Render(placeholder)
	}
	return b
}

// listRows — строки алиасов («имя — команда»): выбранная подсвечена, у неё
// же чип вопроса, если стоит «delete?». Фон — от курсора до конца самой
// длинной строки, с полем справа.
func (m model) listRows(st theme.Styles, add func(string)) {
	if len(m.rows) == 0 {
		add("  " + st.Dim.Render("no aliases"))
		return
	}
	nameW := 0
	for _, r := range m.rows {
		nameW = max(nameW, lipgloss.Width(r.name))
	}
	texts := make([]string, len(m.rows))
	full := 0
	for i, r := range m.rows {
		text := r.name + strings.Repeat(" ", nameW-lipgloss.Width(r.name))
		if r.value != "" {
			text += " — " + r.value
		}
		texts[i] = text
		full = max(full, lipgloss.Width(text))
	}
	for i, text := range texts {
		if i != m.cursor {
			add("  " + st.Row.Render(strings.TrimRight(text, " ")))
			continue
		}
		hl := st.Highlight(theme.Inactive)
		l := st.Cursor.Render(theme.GlyphCursor) +
			hl.Render(" "+text+strings.Repeat(" ", full-lipgloss.Width(text))+" ")
		if m.ask {
			l += " " + m.st.Chip(theme.Alert, "delete?")
		}
		add(l)
	}
}
