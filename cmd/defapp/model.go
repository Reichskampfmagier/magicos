package main

import (
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

// QueryLimit — самый длинный запрос поиска или введённый тип, в знаках.
const QueryLimit = 64

// pickGap — строк запаса под списком приложений в виде выбора: поле,
// подсказки и нижний отступ (theme.BottomGap входит в theme.Gap).
const pickGap = 13

// Виды.
const (
	viewList = iota // связи
	viewAdd         // ввод нового типа
	viewPick        // выбор приложения для типа
)

// Сообщения.
type pulseMsg time.Time

// row — связь: key — MIME-тип (или что ввели сами), typ — показываемый
// тип (расширение или сам ключ), app — id приложения.
type row struct{ key, typ, app string }

type model struct {
	st    theme.Styles
	store *mimeStore
	mm    mimeMap
	apps  []appInfo
	names map[string]string

	rows   []row
	view   int
	cursor int
	ask    bool // «delete?» у выбранной строки

	field   []rune // вид добавления: вводимый тип
	query   []rune // вид выбора: фильтр приложений
	found   []int  // вид выбора: номера подходящих приложений (apps)
	sel     int
	top     int
	pickKey string // вид выбора: какой тип подвязываем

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

func newModel(store *mimeStore, mm mimeMap, l appList) model {
	m := model{st: theme.New(true), store: store, mm: mm, apps: l.apps, names: l.names, now: time.Now()}
	m.rebuildRows("")
	return m
}

func (m model) Init() tea.Cmd { return tea.RequestBackgroundColor }

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

// rebuildRows — строки из файла, отсортированные по типу. Выбор
// остаётся на прежнем ключе; selKey переносит его на указанный.
func (m *model) rebuildRows(selKey string) {
	keep := selKey
	if keep == "" && m.cursor >= 0 && m.cursor < len(m.rows) {
		keep = m.rows[m.cursor].key
	}
	m.rows = nil
	for _, e := range m.store.entries {
		m.rows = append(m.rows, row{key: e.key, typ: m.mm.toType(e.key), app: firstApp(e.value)})
	}
	slices.SortFunc(m.rows, func(a, b row) int {
		if c := strings.Compare(strings.ToLower(a.typ), strings.ToLower(b.typ)); c != 0 {
			return c
		}
		return strings.Compare(a.key, b.key)
	})
	m.cursor = -1
	for i := range m.rows {
		if keep != "" && m.rows[i].key == keep {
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
		m.scroll()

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
	case viewAdd:
		return m.addKey(msg)
	case viewPick:
		return m.pickKeyMsg(msg)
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
	case "enter":
		if r, ok := m.selected(); ok {
			return m.openPick(r.key)
		}
	case "a":
		return m.openAdd()
	case "x":
		if _, ok := m.selected(); ok {
			m.ask = true
		}
	case "h":
		m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
	}
	return m, nil
}

// delete — подтверждённый «delete?»: убрать связь и записать файл.
func (m model) delete() (tea.Model, tea.Cmd) {
	m.ask = false
	r, ok := m.selected()
	if !ok {
		return m, nil
	}
	m.store.remove(r.key)
	return m.write("", "save")
}

// write — записать файл и перестроить строки; выбор — на selKey.
// Не вышло — подпись в строке состояния.
func (m model) write(selKey, what string) (tea.Model, tea.Cmd) {
	m.status, m.statusErr = "", false
	if err := m.store.save(); err != nil {
		m.status, m.statusErr = what+" · "+err.Error(), true
		return m, nil
	}
	m.rebuildRows(selKey)
	return m, nil
}

// openPick — список приложений для типа key. Поле получается выделенным:
// каретка начинает мигать (m.picked), буквы фильтруют список.
func (m model) openPick(key string) (tea.Model, tea.Cmd) {
	m.pickKey, m.query = key, m.query[:0]
	m.help = false
	m.view = viewPick
	m.picked = m.now
	m.refilter()
	return m, m.beginPulse()
}

// openAdd — поле ввода нового типа.
func (m model) openAdd() (tea.Model, tea.Cmd) {
	m.field = m.field[:0]
	m.help = false
	m.view = viewAdd
	m.picked = m.now
	return m, m.beginPulse()
}

// backToList — из поля обратно к списку связей.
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

// refilter — подбирает приложения под запрос (по имени или id);
// выбор — первое.
func (m *model) refilter() {
	q := strings.ToLower(string(m.query))
	m.found = m.found[:0]
	for i, a := range m.apps {
		if q == "" || strings.Contains(strings.ToLower(a.Name), q) || strings.Contains(strings.ToLower(a.ID), q) {
			m.found = append(m.found, i)
		}
	}
	m.sel, m.top = 0, 0
}

func (m *model) move(d int) {
	if len(m.rows) == 0 {
		return
	}
	m.cursor = min(max(m.cursor+d, 0), len(m.rows)-1)
}

// moveSel сдвигает выбор приложения в виде выбора на d строк.
func (m *model) moveSel(d int) {
	if len(m.found) == 0 {
		return
	}
	m.sel = min(max(m.sel+d, 0), len(m.found)-1)
	m.scroll()
}

// scroll сдвигает видимую часть списка так, чтобы выбор был виден.
func (m *model) scroll() {
	n := m.listHeight()
	m.top = min(m.top, m.sel)
	m.top = max(m.top, m.sel-n+1)
	m.top = max(min(m.top, len(m.found)-n), 0)
}

// listHeight — сколько строк приложений влезает на экран.
func (m model) listHeight() int {
	if m.height > 0 {
		return max(m.height-pickGap, 1)
	}
	return max(len(m.found), 1)
}

func (m model) selected() (row, bool) {
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return row{}, false
	}
	return m.rows[m.cursor], true
}

// addKey — поле нового типа: буквы — просто буквы, Enter открывает список
// приложений для введённого типа, Esc отменяет. Пустое поле — отмена.
func (m model) addKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch theme.Key(msg) {
	case "esc":
		return m.backToList()
	case "ctrl+c":
		m.quit = true
		return m, tea.Quit
	case "enter":
		if len(m.field) == 0 {
			return m.backToList()
		}
		return m.openPick(m.mm.toMime(string(m.field)))
	}
	if out, ok := theme.EditText(msg, m.field, QueryLimit); ok {
		m.field = out
	}
	return m, nil
}

// pickKeyMsg — список приложений: буквы — фильтр, Enter подвязывает
// выбранное приложение, Esc возвращает.
func (m model) pickKeyMsg(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch theme.Key(msg) {
	case "esc":
		return m.backToList()
	case "ctrl+c":
		m.quit = true
		return m, tea.Quit
	case "enter":
		return m.bind()
	case "up":
		m.moveSel(-1)
		return m, nil
	case "down":
		m.moveSel(+1)
		return m, nil
	case "pgup":
		m.moveSel(-m.listHeight())
		return m, nil
	case "pgdown":
		m.moveSel(m.listHeight())
		return m, nil
	case "home":
		if len(m.found) > 0 {
			m.sel = 0
			m.scroll()
		}
		return m, nil
	case "end":
		if len(m.found) > 0 {
			m.sel = len(m.found) - 1
			m.scroll()
		}
		return m, nil
	}
	if out, ok := theme.EditText(msg, m.query, QueryLimit); ok {
		m.query = out
		m.refilter()
	}
	return m, nil
}

// bind — подвязать выбранное приложение к типу и записать файл.
func (m model) bind() (tea.Model, tea.Cmd) {
	if m.sel < 0 || m.sel >= len(m.found) {
		return m, nil
	}
	m.store.set(m.pickKey, m.apps[m.found[m.sel]].ID)
	m.view = viewList
	return m.write(m.pickKey, "save")
}

// hints — подсказки клавиш для того, что сейчас на экране.
func (m model) hints() []theme.KeyHint {
	switch m.view {
	case viewAdd:
		return []theme.KeyHint{{Key: "enter", Do: "add"}, {Key: "esc", Do: "cancel"}}
	case viewPick:
		return []theme.KeyHint{{Key: "↑↓", Do: "move"}, {Key: "enter", Do: "choose"}, {Key: "esc", Do: "back"}}
	}
	switch {
	case m.ask:
		return []theme.KeyHint{{Key: "enter", Do: "delete"}, {Key: "esc", Do: "cancel"}}
	case m.cursor < 0:
		return []theme.KeyHint{{Key: "a", Do: "add"}, {Key: "q", Do: "quit"}}
	}
	return []theme.KeyHint{
		{Key: "↑↓", Do: "move"},
		{Key: "enter", Do: "change"},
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
	case viewAdd:
		add(m.fieldLine(st, "type: ", string(m.field), ""))
	case viewPick:
		add(m.fieldLine(st, m.mm.toType(m.pickKey)+": ", string(m.query), "filter"))
		m.pickRows(st, add)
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
// следующего знака; поле пусто — каретка перед приглашением.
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

// listRows — строки связей («txt — nano»): выбранная подсвечена, у неё
// же чип вопроса, если стоит «delete?». Фон — от курсора до конца самой
// длинной строки, с полем справа.
func (m model) listRows(st theme.Styles, add func(string)) {
	if len(m.rows) == 0 {
		add("  " + st.Dim.Render("no associations"))
		return
	}
	typW := 0
	for _, r := range m.rows {
		typW = max(typW, lipgloss.Width(r.typ))
	}
	texts := make([]string, len(m.rows))
	full := 0
	for i, r := range m.rows {
		text := r.typ + strings.Repeat(" ", typW-lipgloss.Width(r.typ))
		if r.app != "" {
			name := m.names[r.app]
			if name == "" {
				name = r.app
			}
			text += " — " + name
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

// pickRows — строки приложений в виде выбора, с окном по высоте экрана.
// Фон выбранного — до конца самой длинной видимой строки, с полем справа.
func (m model) pickRows(st theme.Styles, add func(string)) {
	if len(m.found) == 0 {
		add("  " + st.Dim.Render("no apps"))
		return
	}
	n := m.listHeight()
	start := min(m.top, max(len(m.found)-n, 0))
	end := min(start+n, len(m.found))
	full := 0
	for i := start; i < end; i++ {
		full = max(full, lipgloss.Width(m.apps[m.found[i]].Name))
	}
	for i := start; i < end; i++ {
		a := m.apps[m.found[i]]
		if i != m.sel {
			add("  " + st.Row.Render(a.Name))
			continue
		}
		hl := st.Highlight(theme.Inactive)
		add(st.Cursor.Render(theme.GlyphCursor) +
			hl.Render(" "+a.Name+strings.Repeat(" ", full-lipgloss.Width(a.Name))+" "))
	}
}
