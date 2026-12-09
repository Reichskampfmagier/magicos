package main

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/menuwin"
	"magicos/internal/theme"
)

// QueryLimit — самый длинный запрос поиска, в знаках.
const QueryLimit = 64

// Вопросы у строки: их подтверждает Enter.
const (
	askNone   = iota
	askDelete // alt+x: «delete?» у выбранной записи
	askClear  // alt+r: «clear?» — вся история, кроме закрепов
)

// Сообщения.
type (
	// loadedMsg — история и что сейчас в буфере.
	loadedMsg struct {
		hist  []entry
		curID string // запись истории, которая сейчас в буфере ("" — никакая)
		cur   []byte // что сейчас в буфере
		err   error
	}
	copiedMsg struct{ err error } // запись положена в буфер (или нет)
	doneMsg   struct{ err error } // история изменилась: удаление, очистка, снятый закреп
	pinnedMsg struct {            // содержимое записи для закрепа
		p   pin
		err error
	}
	savedMsg struct{ err error }
	pulseMsg time.Time
)

// row — строка списка: закреп (pin ≥ 0) или запись истории (hist ≥ 0).
type row struct{ pin, hist int }

type model struct {
	st      state // закрепы
	stateOK bool  // файл закрепов прочитался: только тогда его можно записывать
	hist    []entry
	curID   string
	cur     []byte

	query []rune
	rows  []row // подходящие под запрос: сначала закрепы, потом история
	npins int   // сколько из rows — закрепы
	sel   int
	top   int
	ask   int // вопрос у выбранной строки (askDelete) или у всей истории (askClear)

	width, height int
	sty           theme.Styles
	now           time.Time
	picked        time.Time // когда поле поиска получило ввод: каретка коротко гаснет
	shown         bool
	ticking       bool
	help          bool // alt+h зажата: подсказки сеткой
	releases      bool // терминал сообщает об отпускании клавиш

	err string // что-то не вышло: подпись в нижней рамке
}

func newModel(st state, stateErr error) model {
	m := model{st: st, stateOK: stateErr == nil, sty: theme.New(true), now: time.Now()}
	if stateErr != nil {
		m.err = "pins · " + stateErr.Error() // файл не трогаем, пока его не поправят
	}
	m.refilter()
	return m
}

func (m model) Init() tea.Cmd { return tea.Batch(tea.RequestBackgroundColor, load()) }

// load читает историю и буфер в фоне. В буфере — та запись истории,
// содержимое которой совпадает с ним; проверяется только первая: всё
// скопированное служба сразу кладёт наверх.
func load() tea.Cmd {
	return func() tea.Msg {
		hist, err := listHistory()
		msg := loadedMsg{hist: hist, cur: current(), err: err}
		if len(hist) > 0 && len(msg.cur) > 0 {
			if data, err := decode(hist[0].ID); err == nil && same(data, msg.cur) {
				msg.curID = hist[0].ID
			}
		}
		return msg
	}
}

func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

// save записывает закрепы в фоне.
func (m model) save() tea.Cmd {
	if !m.stateOK {
		return nil
	}
	st := state{Pins: append([]pin(nil), m.st.Pins...)}
	return func() tea.Msg { return savedMsg{st.save()} }
}

// pinned — закреп с таким же превью, как у записи истории e (-1 — нет):
// такая запись в истории не показывается, она уже наверху.
func (m model) pinned(e entry) int {
	for i, p := range m.st.Pins {
		if p.Preview == e.Preview {
			return i
		}
	}
	return -1
}

// refilter заново подбирает строки под запрос; выбор — первая.
func (m *model) refilter() {
	vs := queryVariants(string(m.query))
	m.rows = m.rows[:0]
	for i, p := range m.st.Pins {
		if matches(p.Preview, vs) {
			m.rows = append(m.rows, row{pin: i, hist: -1})
		}
	}
	m.npins = len(m.rows)
	for i, e := range m.hist {
		if m.pinned(e) < 0 && matches(e.Preview, vs) {
			m.rows = append(m.rows, row{pin: -1, hist: i})
		}
	}
	m.sel, m.top = 0, 0
	m.scroll()
}

// reset — как при каждом показе: пустой запрос, выбор в начале.
func (m *model) reset() {
	m.query = m.query[:0]
	m.err = ""
	m.ask = askNone
	m.help = false
	m.refilter()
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
		// Окно показали (win+v): запрос — заново, история — свежая.
		m.shown = true
		m.now = time.Now()
		m.reset()
		m.picked = m.now
		cmds := []tea.Cmd{load()}
		if !m.ticking {
			m.ticking = true
			cmds = append(cmds, pulse())
		}
		return m, tea.Batch(cmds...)

	case tea.BlurMsg:
		m.shown = false
		m.ask = askNone

	case pulseMsg:
		m.now = time.Time(msg)
		if !m.shown {
			m.ticking = false
			return m, nil
		}
		return m, pulse()

	case loadedMsg:
		if msg.err != nil {
			m.err = "history · " + msg.err.Error()
		}
		keep, at := m.selectedKey(), m.sel
		m.hist, m.curID, m.cur = msg.hist, msg.curID, msg.cur
		m.refilter()
		m.sel = at
		m.selectKey(keep)

	case copiedMsg:
		if msg.err != nil {
			m.err = "copy · " + msg.err.Error()
			return m, load() // окно остаётся: видно, что не вышло; список — свежий
		}
		m.reset()
		return m, menu.Hide()

	case doneMsg:
		if msg.err != nil {
			m.err = msg.err.Error()
		}
		return m, load()

	case pinnedMsg:
		if msg.err != nil {
			m.err = "pin · " + msg.err.Error()
			return m, nil
		}
		m.st.Pins = append(m.st.Pins, msg.p)
		m.refilter()
		m.sel = m.npins - 1 // выбор — на новом закрепе
		m.scroll()
		return m, m.save()

	case savedMsg:
		if msg.err != nil {
			m.err = "save · " + msg.err.Error()
		}

	case menuwin.HideMsg:
		if msg.Err != nil {
			m.err = "hide · " + msg.Err.Error()
		}

	case tea.KeyReleaseMsg:
		if k := theme.Key(tea.KeyPressMsg(msg)); m.help && m.releases && (k == "alt+h" || k == "h") {
			m.help = false
		}

	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

// key — нажатая клавиша. Буквы и цифры — текст поиска; команды — с Alt.
// Вопрос («delete?», «clear?») подтверждает Enter; повторное нажатие
// клавиши действия его не меняет; Esc только снимает его, любая другая
// клавиша — тоже снимает и делает своё.
func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := theme.Key(msg)
	asked := m.ask
	if asked != askNone {
		switch {
		case k == "enter":
			m.ask = askNone
			return m.confirm(asked)
		case k == "esc" || k == "backspace" && len(m.query) == 0:
			m.ask = askNone
			return m, nil
		case k == "alt+x" && asked == askDelete, k == "alt+r" && asked == askClear:
			return m, nil // двойное нажатие не выполняет действие
		}
		m.ask = askNone
	}
	switch k {
	case "esc", "ctrl+c":
		m.reset()
		return m, menu.Hide()
	case "enter":
		return m.copySelected()
	case "alt+f": // закрепить или снять закреп
		return m.togglePin()
	case "alt+x":
		if len(m.rows) > 0 {
			m.ask = askDelete
		}
		return m, nil
	case "alt+r":
		if len(m.hist) > 0 {
			m.ask = askClear
		}
		return m, nil
	case "alt+up":
		return m.movePin(-1)
	case "alt+down":
		return m.movePin(+1)
	case "alt+h":
		m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
		return m, nil
	case "up":
		m.move(-1)
		return m, nil
	case "down":
		m.move(+1)
		return m, nil
	case "pgup":
		m.move(-max(m.listHeight()-1, 1))
		return m, nil
	case "pgdown":
		m.move(max(m.listHeight()-1, 1))
		return m, nil
	case "home":
		m.move(-len(m.rows))
		return m, nil
	case "end":
		m.move(len(m.rows))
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

// copySelected кладёт выбранную запись в буфер; потом окно прячется.
func (m model) copySelected() (tea.Model, tea.Cmd) {
	r, ok := m.selected()
	if !ok {
		return m, nil
	}
	m.err = ""
	if r.pin >= 0 {
		p := m.st.Pins[r.pin]
		return m, func() tea.Msg { return copiedMsg{copyData(p.content(), p.Mime)} }
	}
	e := m.hist[r.hist]
	return m, func() tea.Msg {
		data, err := decodeEntry(e)
		if err == nil {
			err = copyData(data, e.Mime)
		}
		return copiedMsg{err}
	}
}

// decodeEntry — содержимое записи e. Список в окне мог устареть: служба
// снова скопировала то же самое, и cliphist перенёс запись наверх под
// новым номером («id … not found»). Тогда — та же запись (то же превью)
// в свежем списке.
func decodeEntry(e entry) ([]byte, error) {
	data, err := decode(e.ID)
	if err == nil {
		return data, nil
	}
	hist, lerr := listHistory()
	if lerr != nil {
		return nil, err
	}
	if f, ok := findSame(hist, e); ok {
		return decode(f.ID)
	}
	return nil, err
}

// findSame — запись в hist с тем же превью и типом, что у e.
func findSame(hist []entry, e entry) (entry, bool) {
	for _, h := range hist {
		if h.Preview == e.Preview && h.Mime == e.Mime && h.Image == e.Image {
			return h, true
		}
	}
	return entry{}, false
}

// togglePin — alt+f: запись истории — закрепить (в конец закрепов),
// закреп — снять сразу: это легко вернуть. Снятый закреп возвращается в
// историю: если его там уже нет (очистили), он кладётся туда заново.
func (m model) togglePin() (tea.Model, tea.Cmd) {
	r, ok := m.selected()
	if !ok {
		return m, nil
	}
	if r.hist >= 0 {
		e := m.hist[r.hist]
		return m, func() tea.Msg {
			data, err := decode(e.ID)
			return pinnedMsg{newPin(e, data), err}
		}
	}
	p := m.st.Pins[r.pin]
	m.st.Pins = removeAt(m.st.Pins, r.pin)
	m.refilter()
	cmds := []tea.Cmd{m.save()}
	if !m.inHistory(p) {
		cmds = append(cmds, func() tea.Msg { return doneMsg{store(p.content())} })
	}
	return m, tea.Batch(cmds...)
}

// inHistory — есть ли запись закрепа p в истории.
func (m model) inHistory(p pin) bool {
	for _, e := range m.hist {
		if e.Preview == p.Preview {
			return true
		}
	}
	return false
}

// confirm выполняет подтверждённое Enter действие.
func (m model) confirm(what int) (tea.Model, tea.Cmd) {
	switch what {
	case askClear: // вся история; закрепы остаются
		return m, func() tea.Msg { return doneMsg{wipe()} }
	case askDelete:
		r, ok := m.selected()
		if !ok {
			return m, nil
		}
		if r.hist >= 0 {
			e := m.hist[r.hist]
			return m, func() tea.Msg { return doneMsg{deleteEntries([]entry{e})} }
		}
		// Закреп удаляется совсем: и из истории, иначе он там тут же
		// показался бы снова.
		p := m.st.Pins[r.pin]
		m.st.Pins = removeAt(m.st.Pins, r.pin)
		var gone []entry
		for _, e := range m.hist {
			if e.Preview == p.Preview {
				gone = append(gone, e)
			}
		}
		m.refilter()
		return m, tea.Batch(m.save(), func() tea.Msg { return doneMsg{deleteEntries(gone)} })
	}
	return m, nil
}

// movePin — alt+↑/↓: сдвинуть выбранный закреп. Только без запроса:
// порядок видно целиком.
func (m model) movePin(d int) (tea.Model, tea.Cmd) {
	r, ok := m.selected()
	if !ok || r.pin < 0 || len(m.query) > 0 {
		return m, nil
	}
	j := r.pin + d
	if j < 0 || j >= len(m.st.Pins) {
		return m, nil
	}
	m.st.Pins[r.pin], m.st.Pins[j] = m.st.Pins[j], m.st.Pins[r.pin]
	m.refilter()
	m.sel = j
	m.scroll()
	return m, m.save()
}

func removeAt(ps []pin, i int) []pin {
	return append(append([]pin(nil), ps[:i]...), ps[i+1:]...)
}

// move сдвигает выбор на d строк.
func (m *model) move(d int) {
	if len(m.rows) == 0 {
		return
	}
	m.sel = min(max(m.sel+d, 0), len(m.rows)-1)
	m.scroll()
}

// scroll сдвигает видимую часть так, чтобы выбор был виден.
func (m *model) scroll() {
	h := max(m.listHeight(), 1)
	if m.sel >= m.npins {
		h-- // линия между закрепами и историей — тоже строка
	}
	h = max(h, 1)
	m.top = min(m.top, m.sel)
	m.top = max(m.top, m.sel-h+1)
	m.top = max(min(m.top, len(m.rows)-h), 0)
}

// selected — выбранная строка.
func (m model) selected() (row, bool) {
	if m.sel < 0 || m.sel >= len(m.rows) {
		return row{}, false
	}
	return m.rows[m.sel], true
}

// selectedKey — превью выбранной строки: по нему выбор остаётся на месте,
// когда история перечитана.
func (m model) selectedKey() string {
	r, ok := m.selected()
	switch {
	case !ok:
		return ""
	case r.pin >= 0:
		return "pin\x00" + m.st.Pins[r.pin].Preview
	}
	return "hist\x00" + m.hist[r.hist].ID
}

func (m *model) selectKey(k string) {
	old := m.sel
	for i := range m.rows {
		m.sel = i
		if m.selectedKey() == k {
			m.scroll()
			return
		}
	}
	m.sel = min(old, max(len(m.rows)-1, 0)) // строки больше нет — выбор на том же месте
	m.scroll()
}

// isCurrent — в буфере ли сейчас строка r.
func (m model) isCurrent(r row) bool {
	if r.pin >= 0 {
		return same(m.st.Pins[r.pin].content(), m.cur)
	}
	return m.hist[r.hist].ID == m.curID
}
