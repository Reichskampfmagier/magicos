package main

import (
	"errors"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Экран первого входа: базы нет — при первом запуске или после того, как
// данные удалили. Сверху логотип, под ним линия; оба на месте, что бы ни
// было под линией. Шаги — под линией, подпись шага — в линии слева:
//
//   - вступление: «no data … found», «press enter to create»;
//   - choose a path: архив arkancrypt, папка по умолчанию или своя папка
//     (поле с путём, Tab дописывает имя папки);
//   - choose a template: recommended (корневые папки) или blank.
//
// Каждый пункт — строка, выбор — Enter, Esc — шаг назад. Архив
// недоступен — серое «no access to archive»: что с ним, Lagezentrum не
// знает и не советует. Своя папка — только пустая (или ещё не
// существующая).
//
// База одна. Нашлась, пока экран открыт (открыли архив с базой, выбрали
// папку, где уже есть база), — создание отменяется: оранжевое мигающее
// «existing data found, opening», и через FoundShow открывается она.

// Шаги экрана.
const (
	stepIntro = iota
	stepStore
	stepPath
	stepTemplate
)

// Пункты «choose a path».
const (
	whereArkan = iota
	whereDefault
	whereOther
)

// Пункты «choose a template».
const (
	tplRecommended = iota
	tplBlank
)

// SetupW — длина линии экрана первого входа: от её левого края —
// пункты шагов.
const SetupW = 40

// PathMax — самый длинный путь в поле, в знаках (как PATH_MAX в Linux).
const PathMax = 4096

// DefaultFolder — папка по умолчанию для базы вне архива: её же
// сканирует поиск базы (base.go).
const DefaultFolder = "~/Lagezentrum"

// FoundShow — сколько мигает «existing data found, opening», прежде чем
// база откроется: чтобы было видно, что произошло.
const FoundShow = 2 * time.Second

// TemplateDirs — корневые папки шаблона recommended.
var TemplateDirs = []string{"Berichte", "Überblick", "Areas", "Projects", "Knowledge", "Archive"}

// Ошибки создания — короткими словами.
var (
	errNotEmpty = errors.New("folder not empty")
	errNotDir   = errors.New("not a folder")
	errFullPath = errors.New("full path needed")
)

// Подписи экрана.
const (
	NoAccess    = "no access to archive" // архив недоступен (закрыт, не создан — Lagezentrum не знает)
	NoData      = "no data in default directory or arkancrypt archive found"
	NoDataLocal = "no data in default directory, archive not accessible"
	FoundWord   = "existing data found, opening"
)

// setupForm — экран первого входа.
type setupForm struct {
	shown   bool      // экран на месте: базы нет
	step    int       // шаг (stepIntro…)
	sel     int       // выбранный пункт шага
	where   int       // где хранить (whereArkan…), выбранное
	path    []rune    // своя папка, как набрана
	denied  bool      // выбрали архив, а он недоступен
	err     string    // что не так: словом
	picked  time.Time // когда выбрали поле пути: каретка сразу гаснет
	ticking bool      // идёт тик мигания

	found      time.Time // когда нашлась база (FoundWord); нулевое — нет
	foundPath  string
	foundStore string
}

// newSetup — экран первого входа. Своя папка из настроек — в поле.
func newSetup(set settings) setupForm {
	f := setupForm{shown: true, path: []rune("~/")}
	if set.Store == StoreFolder && set.Folder != "" {
		f.path = []rune(set.Folder)
		if set.Folder != defaultBase() {
			f.where = whereOther
		} else {
			f.where = whereDefault
		}
	}
	return f
}

// opening — нашлась база: идёт FoundWord.
func (f setupForm) opening() bool { return !f.found.IsZero() }

// foundMsg — FoundShow прошло: открыть найденную базу.
type foundMsg struct{}

// foundBase — база нашлась, пока открыт экран первого входа.
func (m model) foundBase(path, store string) (model, tea.Cmd) {
	m.now = time.Now()
	f := &m.setup
	f.found, f.foundPath, f.foundStore = m.now, path, store
	tick := m.startTick()
	return m, tea.Batch(tick, tea.Tick(FoundShow, func(time.Time) tea.Msg { return foundMsg{} }))
}

// foundDone — открыть найденную базу, если она ещё на месте; нет —
// искать заново.
func (m model) foundDone() (model, tea.Cmd) {
	f := m.setup
	if !f.opening() || m.open {
		return m, nil
	}
	m.setup.found = time.Time{}
	if isBase(f.foundPath) {
		return m.openBase(f.foundPath, f.foundStore)
	}
	return m.baseCheck()
}

// blinkMsg — тик мигания (каретка поля, FoundWord).
type blinkMsg time.Time

func blinkTick() tea.Cmd {
	return tea.Tick(theme.PulseFrame, func(t time.Time) tea.Msg { return blinkMsg(t) })
}

// animated — на экране мигает что-то (тогда нужен тик).
func (m model) animated() bool {
	if m.open {
		return m.tree.field != nil // поле имени в дереве (treeops.go)
	}
	f := m.setup
	return !m.locked && f.shown && (f.step == stepPath || f.opening())
}

// startTick — запустить тик мигания, если он нужен и ещё не идёт.
func (m *model) startTick() tea.Cmd {
	if m.animated() && !m.setup.ticking {
		m.setup.ticking = true
		return blinkTick()
	}
	return nil
}

// blink — тик мигания: дальше, пока мигает.
func (m model) blink(t time.Time) (model, tea.Cmd) {
	m.now = t
	if !m.animated() {
		m.setup.ticking = false
		return m, nil
	}
	return m, blinkTick()
}

// count — сколько пунктов у шага.
func (f setupForm) count() int {
	switch f.step {
	case stepStore:
		return 3
	case stepTemplate:
		return 2
	}
	return 0
}

// setupKey — клавиша на экране первого входа.
func (m model) setupKey(msg tea.KeyPressMsg) (model, tea.Cmd) {
	m.now = time.Now()
	f := &m.setup
	if f.opening() {
		return m, nil // база уже открывается
	}
	k := theme.Key(msg)
	inField := f.step == stepPath
	switch {
	case k == "esc", k == "backspace" && !inField:
		m.back()
	case k == "enter":
		m, cmd := m.choose()
		if cmd != nil {
			return m, cmd // база открывается
		}
		return m, m.startTick()
	case (k == "up" || k == "down") && f.count() > 0:
		if k == "up" {
			f.sel = max(f.sel-1, 0)
		} else {
			f.sel = min(f.sel+1, f.count()-1)
		}
		f.denied, f.err = false, ""
	case k == "tab" && inField:
		f.path = []rune(complete(string(f.path)))
		f.err = ""
	case inField:
		if p, ok := theme.EditText(msg, f.path, PathMax); ok {
			f.path = p
			f.err = ""
		}
	}
	return m, m.startTick()
}

// back — шаг назад.
func (m *model) back() {
	f := &m.setup
	f.denied, f.err = false, ""
	switch f.step {
	case stepStore:
		f.step = stepIntro
	case stepPath:
		f.step, f.sel = stepStore, whereOther
	case stepTemplate:
		if f.where == whereOther {
			f.step, f.picked = stepPath, m.now
		} else {
			f.step, f.sel = stepStore, f.where
		}
	}
}

// choose — Enter: дальше по шагам, на последнем — создать базу.
func (m model) choose() (model, tea.Cmd) {
	f := &m.setup
	f.denied, f.err = false, ""
	switch f.step {
	case stepIntro:
		f.step, f.sel = stepStore, f.where
	case stepStore:
		switch f.sel {
		case whereArkan:
			if !m.arkanOK {
				f.denied = true
				return m, nil
			}
		case whereDefault:
			if d := defaultBase(); isBase(d) { // в папке уже есть база
				return m.foundBase(d, StoreFolder)
			}
			if err := precheck(DefaultFolder); err != nil {
				f.err = errWord(err)
				return m, nil
			}
		case whereOther:
			f.where, f.step, f.picked = whereOther, stepPath, m.now
			return m, nil
		}
		f.where, f.step, f.sel = f.sel, stepTemplate, tplRecommended
	case stepPath:
		path, err := expandPath(string(f.path))
		if err != nil {
			f.err = errWord(err)
			return m, nil
		}
		if isBase(path) {
			return m.foundBase(path, StoreFolder)
		}
		if err := precheck(path); err != nil {
			f.err = errWord(err)
			return m, nil
		}
		f.step, f.sel = stepTemplate, tplRecommended
	case stepTemplate:
		return m.create()
	}
	return m, nil
}

// create — последний Enter: создать базу и открыть её.
func (m model) create() (model, tea.Cmd) {
	f := &m.setup
	var path, store string
	switch f.where {
	case whereArkan:
		if !m.arkanOK {
			f.denied = true
			return m, nil
		}
		path, store = arkanBase(), StoreArkan
	case whereDefault:
		path, store = defaultBase(), StoreFolder
	default:
		p, err := expandPath(string(f.path))
		if err != nil {
			f.err = errWord(err)
			return m, nil
		}
		path, store = p, StoreFolder
	}
	if err := createBase(path, f.sel == tplRecommended); err != nil {
		f.err = errWord(err)
		return m, nil
	}
	return m.openBase(path, store)
}

// expandPath — набранный путь полностью: «~» — домашняя папка. Путь
// должен быть полным: рабочая папка Lagezentrum служебная, от неё
// считать нечего.
func expandPath(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "~" || strings.HasPrefix(s, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		s = home + s[1:]
	}
	if !filepath.IsAbs(s) {
		return "", errFullPath
	}
	return filepath.Clean(s), nil
}

// precheck — годится ли папка для новой базы (без изменений на диске).
func precheck(s string) error {
	path, err := expandPath(s)
	if err != nil {
		return err
	}
	fi, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil // создадим
	case err != nil:
		return err
	case !fi.IsDir():
		return errNotDir
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return errNotEmpty
	}
	return nil
}

// createBase — новая база в пустой (или ещё не существующей) папке:
// служебная папка и, с шаблоном, корневые папки.
func createBase(path string, template bool) error {
	switch err := precheck(path); {
	case err != nil:
		return err
	case !isDir(path):
		if err := os.MkdirAll(path, 0o700); err != nil {
			return err
		}
	}
	if err := os.Mkdir(filepath.Join(path, MarkerDir), 0o700); err != nil {
		return err
	}
	if template {
		for _, d := range TemplateDirs {
			if err := os.Mkdir(filepath.Join(path, d), 0o700); err != nil {
				return err
			}
		}
	}
	return nil
}

// errWord — ошибка коротко: без пути, только суть («permission denied»).
func errWord(err error) string {
	if err == nil {
		return ""
	}
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// complete — Tab в поле пути: дописать имя папки. Одна подходящая — она
// целиком и «/», несколько — их общее начало.
func complete(s string) string {
	dir, prefix := "", s
	if i := strings.LastIndex(s, "/"); i >= 0 {
		dir, prefix = s[:i+1], s[i+1:]
	}
	if dir == "" {
		return s
	}
	full, err := expandPath(dir)
	if err != nil {
		return s
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		return s
	}
	var names []string
	for _, e := range entries {
		n := e.Name()
		if !strings.HasPrefix(n, prefix) || (strings.HasPrefix(n, ".") && !strings.HasPrefix(prefix, ".")) {
			continue
		}
		if isDir(filepath.Join(full, n)) { // и ссылки на папки
			names = append(names, n)
		}
	}
	switch len(names) {
	case 0:
		return s
	case 1:
		return dir + names[0] + "/"
	}
	common := names[0]
	for _, n := range names[1:] {
		for !strings.HasPrefix(n, common) {
			_, size := lastRune(common)
			common = common[:len(common)-size]
		}
	}
	return dir + common
}

// lastRune — последний знак строки и его длина в байтах.
func lastRune(s string) (rune, int) {
	r := []rune(s)
	if len(r) == 0 {
		return 0, 0
	}
	return r[len(r)-1], len(string(r[len(r)-1]))
}

// lineRow — ряд линии экрана первого входа: чуть выше середины, один и
// тот же на всех шагах.
func (m model) lineRow() int { return (m.height-1)/2 - 2 }

// logoRoom — сколько строк логотипу над линией: пустая строка под ним и
// хотя бы одна над ним.
func (m model) logoRoom() int { return m.lineRow() - 2 }

// setupView — экран первого входа. Логотип и линия стоят на одном месте
// на всех шагах: линия — чуть выше середины экрана, шаг — под ней.
// Вступление — по центру линии (может быть шире её), пункты — от её
// левого края.
func (m model) setupView(st theme.Styles) string {
	f := m.setup
	w := max(min(m.width-2, SetupW), 20)
	fg := func(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }
	center := func(s string) string { return lipgloss.PlaceHorizontal(m.width, lipgloss.Center, s) }
	left := strings.Repeat(" ", max((m.width-w)/2, 0))

	label := ""
	switch {
	case f.opening():
	case f.step == stepStore, f.step == stepPath:
		label = "choose a path:"
	case f.step == stepTemplate:
		label = "choose a template:"
	}
	line := st.FrameLine(w)
	if label != "" {
		line = st.FrameLine(2) + st.Dim.Render(" "+label+" ") + st.FrameLine(max(w-4-lipgloss.Width(label), 0))
	}

	// item — пункт; под курсором — с фоном на всю ширину линии. desc —
	// пояснение справа.
	item := func(i int, s, desc string) string {
		if desc != "" {
			desc = "  " + desc
		}
		if i != f.sel {
			return left + "  " + st.Row.Render(s) + st.Dim.Render(desc)
		}
		hl := st.Highlight(theme.Inactive)
		r := st.Cursor.Render(theme.GlyphCursor) + hl.Render(" "+s) + hl.Foreground(st.Gray[1]).Render(desc)
		return left + r + hl.Render(strings.Repeat(" ", max(w-lipgloss.Width(r), 0)))
	}

	var body []string
	switch {
	case f.opening():
		body = []string{"", center(fg(st.Pulse(m.now).Progress).Render(FoundWord))}
	case f.step == stepIntro:
		msg := NoData
		if !m.arkanOK {
			msg = NoDataLocal
		}
		body = []string{"",
			center(st.Dim.Render(msg)),
			center(st.Dim.Render("press ") + st.Row.Render("enter") + st.Dim.Render(" to create")),
		}
	case f.step == stepStore:
		body = []string{
			item(whereArkan, "arkancrypt archive", ""),
			item(whereDefault, "default folder ("+DefaultFolder+")", ""),
			item(whereOther, "other folder…", ""),
		}
	case f.step == stepPath:
		// Длинный путь — его конец: набирают в конце.
		path := f.path
		if room := w - 4; len(path) > room {
			path = append([]rune("…"), path[len(path)-room+1:]...)
		}
		caret := fg(st.Blink(m.now, f.picked)).Render(theme.GlyphCaret)
		body = []string{left + "  " + fg(st.Gray[3]).Render(string(path)) + caret}
	case f.step == stepTemplate:
		body = []string{
			item(tplRecommended, pad("recommended", 11), "starter folders"),
			item(tplBlank, pad("blank", 11), "empty base"),
		}
	}
	switch {
	case f.opening():
	case f.denied && !m.arkanOK:
		body = append(body, left+"  "+fg(st.Paused).Render(NoAccess))
	case f.err != "":
		body = append(body, left+"  "+st.Error.Render(theme.GlyphError+" "+f.err))
	}

	return m.logoFrame(st, line, body)
}

// logoFrame — экран с логотипом: логотип, под ним линия line на
// постоянном ряду чуть выше середины, под линией body, внизу подсказки.
// Общий у экрана первого входа и экрана «нет доступа к архиву».
func (m model) logoFrame(st theme.Styles, line string, body []string) string {
	w := max(min(m.width-2, SetupW), 20)
	left := strings.Repeat(" ", max((m.width-w)/2, 0))
	var rows []string
	for _, l := range m.logoLines(m.logoRoom()) {
		rows = append(rows, lipgloss.PlaceHorizontal(m.width, lipgloss.Center, l))
	}
	logoH := len(rows)
	rows = append(rows, "", left+line)
	rows = append(rows, body...)

	h := m.height - 1
	top := max(m.lineRow()-logoH-1, 0)
	out := make([]string, 0, h)
	for range top {
		out = append(out, "")
	}
	out = append(out, rows...)
	for len(out) < h {
		out = append(out, "")
	}
	out = out[:h]
	return strings.Join(out, "\n") + "\n" + m.hintRow(st)
}

// setupHints — подсказки экрана первого входа.
func (m model) setupHints() []theme.KeyHint {
	f := m.setup
	h := func(k, d string) theme.KeyHint { return theme.KeyHint{Key: k, Do: d} }
	quit := h("ctrl+q", "quit")
	switch {
	case f.opening():
		return []theme.KeyHint{quit}
	case f.step == stepIntro:
		return []theme.KeyHint{h("enter", "create"), quit}
	case f.step == stepPath:
		return []theme.KeyHint{h("enter", "next"), h("tab", "complete"), h("esc", "back"), quit}
	}
	return []theme.KeyHint{h("enter", "choose"), h("↑↓", "select"), h("esc", "back"), quit}
}
