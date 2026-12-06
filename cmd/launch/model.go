package main

import (
	"net"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/menuwin"
	"magicos/internal/theme"
)

// QueryLimit — самый длинный запрос поиска, в знаках.
const QueryLimit = 64

// SlotRows — строк в сетке слотов: две колонки, 1…5 слева, 6…0 справа.
const SlotRows = NSlots / 2

// Сообщения.
type (
	appsMsg  []app // свежий список приложений
	pulseMsg time.Time
	savedMsg struct{ err error }
	watchMsg struct{ conn net.Conn } // подписка на события окон sway
)

// slotMenu — меню слотов (alt+a, alt+f): куда положить приложение.
type slotMenu struct {
	open bool
	id   string // приложение, которое кладём
	name string
	sel  int // выбранный слот
	ask  int // слот с вопросом «replace?» (занят другим); -1 — вопроса нет
}

type model struct {
	apps  []app
	byID  map[string]int // id → номер в apps
	query []rune
	found []int // номера приложений (apps), подходящих под запрос, по порядку
	sel   int   // выбранная строка в found
	top   int   // первая видимая строка списка

	// Выбор в сетке слотов (только при пустом запросе: при наборе слоты
	// спрятаны).
	inSlots bool
	slot    int

	wins  []window // окна sway: что уже запущено
	watch net.Conn // подписка на события окон sway; nil — sway недоступен

	st      state // слоты и частота запусков (launch.json)
	stateOK bool  // состояние прочиталось: только тогда его можно записывать
	menu    slotMenu

	width, height int
	sty           theme.Styles
	now           time.Time
	picked        time.Time // когда поле поиска получило ввод: каретка коротко гаснет
	shown         bool      // окно на экране (фокус у него): идёт мигание каретки
	ticking       bool
	help          bool // alt+h зажата: подсказки сеткой
	releases      bool // терминал сообщает об отпускании клавиш

	err string // что-то не вышло: подпись в нижней рамке
}

func newModel(apps []app, st state, stateErr error) model {
	m := model{st: st, stateOK: stateErr == nil, sty: theme.New(true), now: time.Now()}
	m.setApps(apps)
	m.reset()
	if stateErr != nil {
		m.err = "state · " + stateErr.Error() // файл не трогаем, пока его не поправят
	}
	return m
}

func (m model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, loadWindows(), func() tea.Msg {
		conn, _ := watchWindows() // sway недоступен — просто без отметок «запущено»
		return watchMsg{conn}
	})
}

// running — окна приложения a (пусто — не запущено).
func (m model) running(a app) []window { return windowsOf(a, m.wins) }

// open — главное действие (Enter, alt+цифра): запущенное — переключиться
// на его окно (повторно — на следующее), иначе запустить.
func (m model) open(a app) (tea.Model, tea.Cmd) {
	m.err = ""
	if ws := m.running(a); len(ws) > 0 {
		return m, focusWindow(nextWindow(ws).ID)
	}
	return m, launch(a)
}

// reload перечитывает приложения в фоне: их могли поставить или удалить,
// пока лаунчер был спрятан.
func reload() tea.Cmd {
	return func() tea.Msg { return appsMsg(loadApps(systemEnv())) }
}

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

// save записывает состояние в фоне.
func (m model) save() tea.Cmd {
	if !m.stateOK {
		return nil
	}
	st := m.st
	st.Launches = cloneLaunches(st.Launches)
	return func() tea.Msg { return savedMsg{st.save()} }
}

func cloneLaunches(l map[string]launches) map[string]launches {
	out := make(map[string]launches, len(l))
	for k, v := range l {
		out[k] = v
	}
	return out
}

func (m *model) setApps(apps []app) {
	m.apps = apps
	m.byID = make(map[string]int, len(apps))
	for i, a := range apps {
		m.byID[a.ID] = i
	}
}

// slotsShown — видна ли сетка слотов: только при пустом запросе.
func (m model) slotsShown() bool { return len(m.query) == 0 }

// slotApp — приложение в слоте i; ok — слот не пустой и приложение есть
// в системе.
func (m model) slotApp(i int) (app, bool) {
	k, ok := m.byID[m.st.Slots[i]]
	if !ok || m.st.Slots[i] == "" {
		return app{}, false
	}
	return m.apps[k], true
}

// reset — как при каждом показе: пустой запрос; выбор — на слоте 1, если
// хоть один слот занят, иначе в начале списка.
func (m *model) reset() {
	m.query = m.query[:0]
	m.err = ""
	m.menu = slotMenu{}
	m.help = false
	m.refilter()
	m.inSlots, m.slot = false, 0
	for i := range NSlots {
		if _, ok := m.slotApp(i); ok {
			m.inSlots = true
			break
		}
	}
}

// refilter заново подбирает приложения под запрос; выбор — первое.
func (m *model) refilter() {
	m.found = search(m.apps, string(m.query), m.rank())
	m.sel, m.top = 0, 0
	if !m.slotsShown() {
		m.inSlots = false
	}
}

// rank — частота запусков на сейчас: для порядка результатов поиска.
func (m model) rank() func(id string) float64 {
	now := m.now
	st := m.st
	return func(id string) float64 { return st.score(id, now) }
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		m.sty = theme.ForBackground(msg.IsDark(), msg.Color)

	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.scroll()

	case tea.FocusMsg:
		// Окно показали (win+d): запрос — заново, список и окна — свежие.
		m.shown = true
		m.now = time.Now()
		m.reset()
		m.picked = m.now
		cmds := []tea.Cmd{reload(), loadWindows()}
		if !m.ticking {
			m.ticking = true
			cmds = append(cmds, pulse())
		}
		return m, tea.Batch(cmds...)

	case tea.BlurMsg:
		m.shown = false // окно спрятали: мигание останавливается

	case pulseMsg:
		m.now = time.Time(msg)
		if !m.shown {
			m.ticking = false
			return m, nil
		}
		return m, pulse()

	case appsMsg:
		id := m.selectedID()
		m.setApps(msg)
		m.found = search(m.apps, string(m.query), m.rank())
		m.sel = 0
		for i, k := range m.found {
			if m.apps[k].ID == id {
				m.sel = i
			}
		}
		m.scroll()

	case watchMsg:
		m.watch = msg.conn
		return m, nextWindowEvent(m.watch)

	case windowEventMsg:
		return m, tea.Batch(loadWindows(), nextWindowEvent(m.watch))

	case windowsMsg:
		if msg.err == nil {
			m.wins = msg.wins
		}

	case focusedMsg:
		if msg.err != nil {
			m.err = "focus · " + msg.err.Error()
			return m, nil
		}
		m.reset()
		return m, menu.Hide()

	case launchedMsg:
		if msg.err != nil {
			m.err = msg.err.Error()
			return m, nil // окно остаётся: видно, что не вышло
		}
		m.st.launched(msg.id, time.Now())
		save := m.save()
		m.reset()
		return m, tea.Batch(save, menu.Hide())

	case savedMsg:
		if msg.err != nil {
			m.err = "save · " + msg.err.Error()
		}

	case menuwin.HideMsg:
		if msg.Err != nil {
			m.err = "hide · " + msg.Err.Error()
		}

	case tea.KeyReleaseMsg:
		// Отпустили h (Alt могли отпустить раньше) — сетка подсказок уходит.
		if k := theme.Key(tea.KeyPressMsg(msg)); m.help && m.releases && (k == "alt+h" || k == "h") {
			m.help = false
		}

	case tea.KeyPressMsg:
		if m.menu.open {
			return m.menuKey(msg)
		}
		return m.key(msg)
	}
	return m, nil
}

// key — нажатая клавиша. Буквы и цифры — текст поиска; команды — с Alt.
func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if i, ok := altSlot(k); ok { // alt+1 … alt+0 — приложение из слота
		if a, ok := m.slotApp(i); ok {
			return m.open(a)
		}
		return m, nil
	}
	switch k {
	case "esc", "ctrl+c":
		m.reset()
		return m, menu.Hide()
	case "enter":
		if a, ok := m.selected(); ok {
			return m.open(a)
		}
		return m, nil
	case "shift+enter": // новый экземпляр, даже если уже запущено
		if a, ok := m.selected(); ok {
			m.err = ""
			return m, launch(a)
		}
		return m, nil
	case "alt+h":
		m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
		return m, nil
	case "alt+a", "alt+f": // положить в слот или переложить
		if a, ok := m.selected(); ok {
			m.menu = slotMenu{open: true, id: a.ID, name: a.Name, ask: -1}
			if j := m.st.slotOf(a.ID); j >= 0 {
				m.menu.sel = j
			} else {
				m.menu.sel = m.firstFree()
			}
		}
		return m, nil
	case "alt+x": // убрать из слота — сразу: это легко вернуть
		if a, ok := m.selected(); ok && m.st.slotOf(a.ID) >= 0 {
			m.st.unpin(a.ID)
			return m, m.save()
		}
		return m, nil
	case "up":
		m.move(-1)
		return m, nil
	case "down":
		m.move(+1)
		return m, nil
	case "left", "right":
		if m.inSlots {
			m.slot = (m.slot + SlotRows) % NSlots // в другую колонку, в том же ряду
		}
		return m, nil
	case "pgup":
		m.move(-max(m.listHeight()-1, 1))
		return m, nil
	case "pgdown":
		m.move(max(m.listHeight()-1, 1))
		return m, nil
	case "backspace":
		if len(m.query) == 0 {
			return m, nil // на пустом запросе — ничего (а не Esc)
		}
	}
	if q, ok := theme.EditText(msg, m.query, QueryLimit); ok {
		m.query = q
		m.err = ""
		m.picked = m.now
		m.refilter()
	}
	return m, nil
}

// altSlot — номер слота для alt+1 … alt+0.
func altSlot(k string) (int, bool) {
	if len(k) != len("alt+1") || k[:4] != "alt+" || k[4] < '0' || k[4] > '9' {
		return 0, false
	}
	return (int(k[4]-'0') + 9) % 10, true
}

// firstFree — первый пустой слот; все заняты — первый.
func (m model) firstFree() int {
	for i, id := range m.st.Slots {
		if id == "" {
			return i
		}
	}
	return 0
}

// menuKey — клавиша в меню слотов. Цифра или Enter выбирает слот; занятый
// другим приложением — вопрос «replace?», его подтверждает Enter. Esc
// снимает вопрос, без вопроса — закрывает меню; любая другая клавиша
// тоже снимает вопрос.
func (m model) menuKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	if k == "backspace" {
		k = "esc" // Backspace вне поля — то же, что Esc
	}
	asked := m.menu.ask
	m.menu.ask = -1
	switch k {
	case "esc":
		if asked < 0 {
			m.menu = slotMenu{}
		}
		return m, nil
	case "up":
		m.menu.sel = (m.menu.sel + NSlots - 1) % NSlots
		return m, nil
	case "down":
		m.menu.sel = (m.menu.sel + 1) % NSlots
		return m, nil
	case "left", "right":
		m.menu.sel = (m.menu.sel + SlotRows) % NSlots
		return m, nil
	case "enter":
		if asked >= 0 {
			return m.pinTo(asked) // подтверждение
		}
		return m.chooseSlot(m.menu.sel)
	}
	if len(k) == 1 && k[0] >= '0' && k[0] <= '9' {
		i := (int(k[0]-'0') + 9) % 10
		m.menu.sel = i
		if asked == i {
			m.menu.ask = i // та же цифра ещё раз — вопрос остаётся, подтверждает Enter
			return m, nil
		}
		return m.chooseSlot(i)
	}
	return m, nil
}

// chooseSlot — выбран слот i: пустой или свой — сразу, занятый другим —
// вопрос.
func (m model) chooseSlot(i int) (tea.Model, tea.Cmd) {
	if id := m.st.Slots[i]; id != "" && id != m.menu.id {
		if _, ok := m.byID[id]; ok { // приложения из слота уже нет — место свободно
			m.menu.ask = i
			return m, nil
		}
	}
	return m.pinTo(i)
}

// pinTo кладёт приложение меню в слот i и закрывает меню. Выбор — на нём.
func (m model) pinTo(i int) (tea.Model, tea.Cmd) {
	m.st.pin(m.menu.id, i)
	m.menu = slotMenu{}
	if m.inSlots {
		m.slot = i
	}
	return m, m.save()
}

// move сдвигает выбор на d строк. При пустом запросе сетка слотов и
// список — одно целое: вниз из нижнего ряда слотов — в список, вверх из
// начала списка — в нижний ряд слотов.
func (m *model) move(d int) {
	if m.inSlots {
		row := m.slot%SlotRows + d
		switch {
		case row < 0:
			row = 0
		case row >= SlotRows:
			if len(m.found) > 0 {
				m.inSlots = false
				m.sel = min(row-SlotRows, len(m.found)-1)
				m.scroll()
				return
			}
			row = SlotRows - 1
		}
		m.slot = m.slot/SlotRows*SlotRows + row
		return
	}
	if len(m.found) == 0 {
		if m.slotsShown() && d < 0 {
			m.inSlots, m.slot = true, SlotRows-1
		}
		return
	}
	if m.sel+d < 0 && m.slotsShown() {
		m.inSlots, m.slot = true, SlotRows-1
		return
	}
	m.sel = min(max(m.sel+d, 0), len(m.found)-1)
	m.scroll()
}

// scroll сдвигает видимую часть списка так, чтобы выбор был виден.
func (m *model) scroll() {
	h := max(m.listHeight(), 1)
	m.top = min(m.top, m.sel)
	m.top = max(m.top, m.sel-h+1)
	m.top = max(min(m.top, len(m.found)-h), 0)
}

// selected — выбранное приложение: в слоте или в списке.
func (m model) selected() (app, bool) {
	if m.inSlots {
		return m.slotApp(m.slot)
	}
	if m.sel < 0 || m.sel >= len(m.found) {
		return app{}, false
	}
	return m.apps[m.found[m.sel]], true
}

func (m model) selectedID() string {
	a, _ := m.selected()
	return a.ID
}
