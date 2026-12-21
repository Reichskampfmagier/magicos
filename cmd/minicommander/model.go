package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// maxRows — максимум строк списка: 20 имён и две строки указателей
// «↑ N more» / «↓ N more»; на низком терминале меньше
// (WindowSizeMsg: min(maxRows, высота−3) — рамка 2 строки, подсказки 1).
const maxRows = 22

// menuKind — какое меню открыто (S/V заменяют область списка).
type menuKind int

const (
	menuNone     menuKind = iota
	menuSort              // S: сортировка
	menuColumns           // V: колонки
	menuCollide           // вставка при совпадении имён: r/s/k
	menuCopyText          // Alt+C: скопировать имена/пути
)

// cols — какие колонки видны (V).
type cols struct{ size, created, modified bool }

// shownCols — колонки, которые видны на деле: выбранные в V и та, по
// которой идёт сортировка (размер или дата) — она видна всегда.
func (m model) shownCols() cols {
	c := m.cols
	switch m.sortKey {
	case "size":
		c.size = true
	case "mtime":
		c.modified = true
	case "btime":
		c.created = true
	}
	return c
}

// any — видна ли хоть одна колонка.
func (c cols) any() bool { return c.size || c.created || c.modified }

type model struct {
	st      theme.Styles
	entries []entry
	cursor  int    // −1 — список пуст или не читается
	start   int    // первая видимая строка (окно прокрутки)
	dir     string // текущая папка, абсолютный путь
	outPath string // файл, куда Enter пишет путь
	rows    int    // видимых строк списка
	width   int    // ширина терминала

	// Мышь (mouse.go): где окно на экране и прошлый клик левой — для
	// двойного клика. frame nil — место окна неизвестно, клики не работают.
	frame        *theme.InlineFrame
	lastClick    time.Time
	lastClickRow int
	releases     bool // терминал сообщает об отпускании клавиш
	help         bool // h зажата — сетка подсказок вместо содержимого
	quit         bool
	noAccess     bool   // папка не читается — «no access» вместо списка
	gone         bool   // папки больше нет (удалили или переименовали) — «folder gone»
	err          string // ошибка последнего действия; снимается следующей клавишей или кликом

	// Картинки kitty: стрелка сортировки (sortpic.go). cw, ch — размер
	// клетки в пикселях; 0 — картинок нет, стрелка — знаком.
	cw, ch int
	pics   *theme.Pics

	// memo — память курсора на время работы: папка → имя строки, на
	// которой стоял курсор, когда из папки ушли. Не сохраняется между
	// запусками.
	memo map[string]string

	// Вид (этап 2).
	menu        menuKind        // открытое меню (S/V), иначе menuNone
	menuSel     int             // выбранная строка меню
	sortKey     string          // сортировка внутри групп: name, size, btime (создан), mtime (изменён)
	sortAsc     bool            // порядок: возрастание
	cols        cols            // видимые колонки (V)
	filterText  []rune          // текст поиска (Ctrl+F); остаётся, пока поиск не снят
	filterPos   int             // каретка поиска: индекс следующего знака (←/→)
	filterInput bool            // фокус в поле поиска (верхняя линия), а не в списке
	filter      string          // действующий поиск (нижний регистр) — по ходу ввода
	renameInput bool            // переименование сейчас вводится (N, в верхней линии)
	renameText  []rune          // вводимое новое имя (предзаполнено старым)
	renamePos   int             // каретка переименования: индекс следующего знака (←/→)
	renameOld   string          // старое имя переименоываемого файла
	sel         map[string]bool // выделенные имена (Space и модификаторы)
	anchor      string          // имя последней выделенной строки ("" нет): для shift+space

	view []entry // то, что видно: отфильтровано + отсортировано (навигация по нему)

	// Буфер обмена (этап 3): Ctrl+C/X кладёт файлы, Ctrl+V вставляет.
	bufCount       int             // файлов в буфере (0 — пусто); метка внизу окна
	bufCut         bool            // буфер — вырезанное (перемещение при вставке)
	bufPaths       map[string]bool // что в буфере (полные пути): фон строк — зелёный у копии, красный у вырезанного
	pendingCollide []string        // источники, ждущие решения о совпадении имён
	pendingCut     bool            // эта вставка — вырезанная
	pendingDone    []pastedFile    // уже вставленное этой вставкой (до решения о совпадениях)
	pendingDir     string          // папка этой вставки (куда нажали Ctrl+V)
	pendingSrcs    []string        // всё, что было в буфере этой вставки

	// Операции и отмена (этап 3).
	jr          journal   // журнал операций для Ctrl+Z (только в памяти)
	confirm     string    // вопрос у строки («trash?», «delete forever?», «wait?»), пусто — вопроса нет
	pendTrash   []string  // пути, ждущие подтверждения «trash?»
	pendRemove  []string  // пути, ждущие подтверждения «delete forever?»
	askedAt     time.Time // когда задан вопрос «delete forever?» (защита от двойного Enter)
	opsRunning  int       // сколько фоновых операций идёт сейчас
	prog        opProg    // прогресс-строка (нижняя линия во время операции)
	pendingQuit bool      // выйти, когда закончатся все фоновые операции

	// Открытие (этап 3): F — внешний редактор/просмотр.
	release func() error // снять интерфейс на время внешней программы (main.go: p.ReleaseTerminal)
	restore func() error // вернуть интерфейс после внешней программы

	// Каретка полей ввода (фильтр, переименование): мигает, пока поле
	// открыто; ритм — от момента выбора поля (picked), как в остальных
	// утилитах.
	now     time.Time // текущее время: перерисовка мигания
	picked  time.Time // когда поле получили: каретка коротко гаснет
	ticking bool      // тик мигания назначен

	watch   *watcher      // inotify-наблюдение за текущей папкой
	send    func(tea.Msg) // отправка сообщений в программу (Program.Send)
	started bool          // наблюдение запущено (при первом WindowSizeMsg)
}

// dirChangedMsg — inotify сообщил об изменении в папке.
type dirChangedMsg struct{}

// pulseMsg — тик мигания каретки: перерисовка каждый theme.PulseFrame.
type pulseMsg time.Time

// opProgressMsg — ход фоновой операции; opDoneMsg — её итог.
type opProgressMsg struct {
	desc        string
	done, total int64
}

// opDoneMsg — итог фоновой операции: apply применяет его к модели (в
// Update — модель меняется только там, не из горутины).
type opDoneMsg struct {
	desc  string
	apply func(*model)
}

// progFn — ход операции: (готово, всего) байт.
type progFn = func(done, total int64)

// progDelay — раньше этого строка прогресса не появляется: короткая
// операция не дёргает высоту окна. progEvery — чаще не перерисовываем.
const (
	progDelay = 300 * time.Millisecond
	progEvery = 100 * time.Millisecond
)

// opProg — состояние прогресс-строки (нижняя линия, пока идёт операция).
type opProg struct {
	active      bool
	desc        string
	done, total int64
}

// text — подпись прогресс-строки: проценты, если total известен, иначе
// байты; хода нет вовсе — просто «идёт».
func (p opProg) text() string {
	switch {
	case p.total > 0:
		return fmt.Sprintf("%s %d%%", p.desc, p.done*100/p.total)
	case p.done > 0:
		return fmt.Sprintf("%s %s", p.desc, formatBytes(p.done))
	}
	return p.desc + "…"
}

// formatBytes — число байт по-человечески: B/KiB/MiB/GiB, один знак после запятой.
func formatBytes(n int64) string {
	const k = 1024
	switch {
	case n < k:
		return fmt.Sprintf("%d B", n)
	case n < k*k:
		return fmt.Sprintf("%.1f KiB", float64(n)/k)
	case n < k*k*k:
		return fmt.Sprintf("%.1f MiB", float64(n)/(k*k))
	default:
		return fmt.Sprintf("%.1f GiB", float64(n)/(k*k*k))
	}
}

// runOp — файловая операция в фоне: fn работает в горутине и возвращает
// функцию, которая применит итог к модели (opDoneMsg → Update). Окно
// тем временем отвечает. Строка прогресса — не раньше progDelay и не
// чаще progEvery. Без программы (тесты, send nil) — сразу, на месте.
func (m *model) runOp(desc string, fn func(prog progFn) func(*model)) {
	if m.send == nil {
		if apply := fn(func(int64, int64) {}); apply != nil {
			apply(m)
		}
		return
	}
	m.opsRunning++
	send := m.send
	start := time.Now()
	var last time.Time
	prog := func(done, total int64) { // зовётся только из горутины операции
		now := time.Now()
		if now.Sub(start) < progDelay || now.Sub(last) < progEvery {
			return
		}
		last = now
		send(opProgressMsg{desc: desc, done: done, total: total})
	}
	// Операция без хода (удаление, отмена) тоже покажет, что идёт.
	shown := time.AfterFunc(progDelay, func() { send(opProgressMsg{desc: desc}) })
	go func() {
		apply := fn(prog)
		shown.Stop()
		send(opDoneMsg{desc: desc, apply: apply})
	}()
}

// busy — идёт файловая операция: новую не начинаем (словами — почему).
func (m *model) busy() bool {
	if m.opsRunning > 0 {
		m.err = "busy"
		return true
	}
	return false
}

func newModel(st theme.Styles, dir, outPath string) model {
	m := model{st: st, dir: filepath.Clean(dir), outPath: outPath, cursor: -1, rows: maxRows,
		sortKey: "name", sortAsc: true, sel: map[string]bool{}, anchor: "", now: time.Now(),
		pics: theme.NewPics(sortPicID), memo: map[string]string{}}
	m.load()
	return m
}

// pulse — тик мигания каретки: кадры theme.PulseFrame, фаза считается
// от часов (как во всех утилитах).
func pulse() tea.Cmd {
	return tea.Every(theme.PulseFrame, func(t time.Time) tea.Msg { return pulseMsg(t) })
}

// beginPulse — тик мигания каретки: если тик уже назначен, новый не нужен.
func (m *model) beginPulse() tea.Cmd {
	if m.ticking {
		return nil
	}
	m.ticking = true
	return pulse()
}

// selected — выделена ли запись с этим именем.
func (m model) selected(name string) bool { return m.sel[name] }

// applyFilter — применяет фильтр и сортировку: view становится тем, что
// видно (отфильтровано по подстроке в имени + отсортировано); entries —
// полный список (не меняется); курсор — на первую видимую строку.
func (m *model) applyFilter() {
	src := m.entries
	if m.filter != "" {
		out := make([]entry, 0, len(src))
		for _, e := range src {
			if strings.Contains(strings.ToLower(e.name), m.filter) {
				out = append(out, e)
			}
		}
		src = out
	}
	m.view = sortEntries(src, m.sortKey, m.sortAsc)
	m.cursor, m.start = -1, 0
	if len(m.view) > 0 {
		m.cursor = 0
	}
}

// load читает текущую папку. Не читается — «no access», список пуст.
// Ошибку последнего действия (m.err) не трогает: перечитывание по inotify
// не должно стирать её раньше, чем её увидят. Из выделения уходят имена,
// которых в папке больше нет.
func (m *model) load() {
	entries, err := readEntries(m.dir)
	m.gone = errors.Is(err, fs.ErrNotExist)
	if err != nil {
		m.noAccess, m.entries, m.view, m.cursor, m.start = !m.gone, nil, nil, -1, 0
		m.sel, m.anchor = map[string]bool{}, ""
		return
	}
	m.noAccess = false
	m.entries = entries
	m.pruneSel()
	m.applyFilter() // view = отфильтровано + отсортировано; курсор на первую
}

// pruneSel — убрать из выделения имена, которых нет в списке папки
// (удалены или переименованы, в том числе другой программой).
func (m *model) pruneSel() {
	if len(m.sel) == 0 {
		return
	}
	here := make(map[string]bool, len(m.entries))
	for _, e := range m.entries {
		here[e.name] = true
	}
	for name := range m.sel {
		if !here[name] {
			delete(m.sel, name)
		}
	}
	if !here[m.anchor] {
		m.anchor = ""
	}
}

// gotoDir переходит в папку: курсор — на landedOn (если она есть в
// списке), иначе на строку, где он стоял, когда из этой папки в последний
// раз уходили (память, как у yazi), иначе на первую. Наблюдение inotify
// пересоздаётся под новую папку.
func (m *model) gotoDir(dir, landedOn string) {
	if m.cursor >= 0 && m.cursor < len(m.view) {
		m.memo[m.dir] = m.view[m.cursor].name // запомнить, где стоял курсор
	}
	m.dir = filepath.Clean(dir)
	if landedOn == "" {
		landedOn = m.memo[m.dir]
	}
	m.clearSearch() // поиск — внутри папки: в другой папке он снят
	// Выделение — тоже внутри папки: оно хранит только имена, и в другой
	// папке те же имена значили бы чужие файлы.
	m.sel, m.anchor = map[string]bool{}, ""
	m.load()
	if landedOn != "" {
		for i, e := range m.view {
			if e.name == landedOn {
				m.cursor = i
				break
			}
		}
	}
	m.scroll()
	m.rewatch()
}

// rewatch — пересоздать inotify-наблюдение под текущую папку. Наблюдение
// нужно только реальной программе (send != nil): в тестах send нет, и
// фоновых горутин не создаётся.
func (m *model) rewatch() {
	if m.watch != nil {
		m.watch.Close()
		m.watch = nil
	}
	if m.send == nil {
		return
	}
	w, err := newWatcher(m.dir, m.onInotify)
	if err != nil {
		return // не удалось следить — список просто не обновляется сам
	}
	m.watch = w
}

// onInotify — callback inotify: сообщает модели об изменении (через
// канал горутине программы). Вызывается из горутки watcher'а.
func (m *model) onInotify(name string) {
	if m.send != nil {
		m.send(dirChangedMsg{})
	}
}

// stopWatch — остановить наблюдение при выходе.
func (m *model) stopWatch() {
	if m.watch != nil {
		m.watch.Close()
		m.watch = nil
	}
}

// enterDir — →: войти в папку под курсором. На файле — ничего.
func (m *model) enterDir() {
	if m.cursor < 0 || !m.view[m.cursor].dir {
		return
	}
	name := m.view[m.cursor].name
	m.gotoDir(filepath.Join(m.dir, name), "")
}

// upDir — ←: на уровень вверх, курсор встаёт на папку, из которой
// вышли. В корне — ничего.
func (m *model) upDir() {
	parent := filepath.Dir(m.dir)
	if parent == m.dir {
		return
	}
	m.gotoDir(parent, filepath.Base(m.dir))
}

// jumpRows — на сколько строк перематывает Ctrl+↑/↓.
const jumpRows = 5

// move двигает курсор на d строк, у краёв — не выходит.
func (m *model) move(d int) {
	n := len(m.view)
	if n == 0 {
		return
	}
	m.cursor = clamp(m.cursor+d, 0, n-1)
	m.scroll()
}

// page — PgUp/PgDn: страница (размер окна).
func (m *model) page(d int) { m.move(d * m.rows) }

// home/end — первая и последняя строка.
func (m *model) home() { m.move(-len(m.view)) }
func (m *model) end()  { m.move(+len(m.view)) }

// size — сколько строк списка показать: когда список длиннее окна, две
// строки отдаётся указателям «↑ N more» / «↓ N more» сверху и снизу
// (как в clock).
func (m model) size() int {
	if len(m.view) > m.rows {
		return max(m.rows-2, 1)
	}
	return m.rows
}

// scroll — окно следует за курсором минимально: сдвигается только когда
// курсор ушёл за край.
func (m *model) scroll() {
	n := len(m.view)
	size := m.size()
	if n == 0 || m.rows <= 0 || m.cursor < 0 {
		m.start = 0
		return
	}
	if m.cursor < m.start {
		m.start = m.cursor
	}
	if m.cursor >= m.start+size {
		m.start = m.cursor - size + 1
	}
	m.start = clamp(m.start, 0, max(0, n-size))
}

// window — диапазон видимых записей [lo, hi).
func (m model) window() (int, int) {
	return m.start, min(m.start+m.size(), len(m.view))
}

// quitCmd — выход: картинки убираются из терминала, потом программа
// завершается.
func (m model) quitCmd() tea.Cmd {
	return tea.Sequence(tea.Raw(m.pics.Forget()), tea.Quit)
}

// finish — Enter: записать текущую папку в файл результата и выйти.
// Папки больше нет — ближайшую существующую выше: cd в пустоту бесполезен.
// Не записалось — окно остаётся и говорит почему: иначе терминал молча
// остался бы на месте.
func (m *model) finish() {
	dir := m.dir
	for !exists(dir) && filepath.Dir(dir) != dir {
		dir = filepath.Dir(dir)
	}
	if m.outPath != "" {
		if err := os.WriteFile(m.outPath, []byte(dir+"\n"), 0o644); err != nil {
			m.err = "can't pass folder: " + err.Error()
			return
		}
	}
	m.quit = true
}

func clamp(v, lo, hi int) int { return min(max(v, lo), hi) }

func (m model) Init() tea.Cmd { return nil }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.rows = min(maxRows, max(1, msg.Height-3))
		m.frame.Resize(msg.Height)
		m.scroll()
		if !m.started {
			m.started = true
			m.rewatch() // наблюдение запускается при первом кадре (program уже работает)
		}
		if theme.GraphicsOK() {
			m.cw, m.ch = theme.CellSize() // шрифт могли сменить вместе с размером
		}
		return m, m.syncPics()

	case tea.RawMsg: // картинки ушли в терминал
		m.pics.Delivered(msg)

	case tea.KeyboardEnhancementsMsg:
		m.releases = msg.SupportsEventTypes()

	case pulseMsg:
		m.now = time.Time(msg)
		if !m.filterInput && !m.renameInput {
			m.ticking = false // поля нет — карточке мигать нечем
			return m, nil
		}
		return m, pulse()

	case dirChangedMsg: // inotify: папка изменилась — перечитать список
		m.reload() // курсор на той же записи, окно не прыгает

	case opProgressMsg: // ход фоновой операции — прогресс-строка
		if m.opsRunning > 0 { // опоздавший ход уже кончившейся — не показывать
			m.prog = opProg{active: true, desc: msg.desc, done: msg.done, total: msg.total}
		}

	case opDoneMsg: // итог фоновой операции: счётчик, итог, выход по pendingQuit
		if m.opsRunning > 0 {
			m.opsRunning--
		}
		if m.opsRunning == 0 {
			m.prog = opProg{}
		}
		if msg.apply != nil {
			msg.apply(&m)
		}
		if m.pendingQuit && m.opsRunning <= 0 {
			m.quit = true
			return m, m.quitCmd()
		}

	case tea.MouseMsg:
		return m.mouse(msg)

	case tea.PasteMsg: // вставка текста из терминала — в поле ввода, как набранная
		switch {
		case m.filterInput:
			m.filterText, m.filterPos = insertText(m.filterText, m.filterPos, msg.Content)
			if f := strings.ToLower(string(m.filterText)); f != m.filter {
				m.filter = f
				m.applyFilter()
				m.scroll()
			}
		case m.renameInput:
			m.renameText, m.renamePos = insertText(m.renameText, m.renamePos, msg.Content)
		}

	case tea.KeyReleaseMsg: // отпустили h — сетка подсказок снята
		if m.help && theme.Key(tea.KeyPressMsg(msg)) == "h" {
			m.help = false
		}

	case tea.KeyPressMsg:
		prevErr := m.err
		m.err = "" // ошибку прошлого действия видели — следующая клавиша её снимает
		// Фильтр вводится: буквы — просто буквы, а не команды.
		if m.filterInput {
			return m.filterKey(msg)
		}
		// Переименование вводится: то же правило для всех клавиш.
		if m.renameInput {
			return m.renameKey(msg)
		}
		k := theme.Key(msg)
		if k == "backspace" {
			k = "esc" // Backspace вне текстовых полей — то же, что Esc
		}
		// Сетка подсказок снимается любой другой клавишей: если терминал
		// потерял отпускание h, она не остаётся навсегда.
		if m.help && k != "h" {
			m.help = false
		}
		// Вопрос у строки («trash?», «delete forever?», «wait?»): Enter
		// подтверждает, повторное нажатие клавиши действия ничего не
		// меняет, любая другая клавиша снимает вопрос (общее правило
		// подтверждения).
		if m.confirm != "" {
			switch {
			case k == "enter" && m.confirm == "wait?":
				m.confirm = ""
				m.pendingQuit = true // выход после последней операции
			case k == "enter" && m.pendTrash != nil:
				m.trashConfirmed()
			case k == "enter" && m.pendRemove != nil:
				if time.Since(m.askedAt) < enterGuard {
					m.err = prevErr // Enter из той же серии, что и «trash?», — не ответ
					return m, nil
				}
				m.confirmRemove()
			case k == "x":
				m.err = prevErr // повторный X — вопрос и его причина остаются как были
			default:
				m.confirm, m.pendTrash, m.pendRemove = "", nil, nil
			}
			return m, nil
		}
		// Открытое меню S/V: буква варианта срабатывает сразу.
		if m.menu != menuNone {
			return m.menuKey(k)
		}
		switch k {
		case "esc", "q":
			if k == "esc" && m.filter != "" {
				m.clearSearch() // Esc сначала снимает поиск, потом закрывает
				m.applyFilter()
				m.scroll()
				return m, nil
			}
			if m.opsRunning > 0 {
				m.confirm = "wait?" // выход — после конца операций
				return m, nil
			}
			m.quit = true
			return m, m.quitCmd()
		case "up":
			if m.cursor <= 0 && m.filter != "" {
				return m, m.focusSearch() // с верхней строки — обратно в поиск
			}
			m.move(-1)
		case "down":
			m.move(+1)
		case "ctrl+up": // перемотка сразу на jumpRows строк
			m.move(-jumpRows)
		case "ctrl+down":
			m.move(+jumpRows)
		case "shift+up": // сразу в самый верх или низ
			m.home()
		case "shift+down":
			m.end()
		case "pgup":
			m.page(-1)
		case "pgdown":
			m.page(+1)
		case "home":
			m.home()
		case "end":
			m.end()
		case "left":
			m.upDir()
		case "right":
			m.enterDir()
		case "enter":
			if m.finish(); m.quit {
				return m, m.quitCmd()
			}
		case "h":
			m.help = !m.help || m.releases // без сообщений об отпускании — переключатель
		case "s":
			m.openMenu(menuSort)
		case "v":
			m.openMenu(menuColumns)
		case "ctrl+f":
			return m, m.focusSearch()
		case "ctrl+c":
			m.copyToBuffer(false)
		case "ctrl+x":
			m.copyToBuffer(true)
		case "ctrl+v":
			m.pasteBuffer()
		case "x":
			m.askTrash()
		case "n": // переименование (R по правилам — сброс)
			if m.startRename() {
				return m, m.beginPulse()
			}
		case "f":
			m.openTarget()
		case "alt+c":
			m.openMenu(menuCopyText)
		case "ctrl+z":
			m.undoOp()
		case "space":
			m.onlySelect(m.cursor)
		case "ctrl+space":
			m.toggleSelect(m.cursor)
		case "shift+space", "alt+space":
			m.rangeSelect(m.cursor)
		}
	}
	return m, nil
}

// fieldLimit — длиннее поле ввода не бывает (знаков).
const fieldLimit = 256

// insertText — вставить текст в поле на место каретки: переводы строк и
// прочие управляющие знаки выпадают (имя и поиск — одна строка), длина —
// не больше fieldLimit.
func insertText(text []rune, pos int, add string) ([]rune, int) {
	pos = clamp(pos, 0, len(text))
	var in []rune
	for _, r := range add {
		if r == utf8.RuneError || r < 0x20 || (r >= 0x7f && r < 0xa0) {
			continue
		}
		in = append(in, r)
	}
	in = in[:min(len(in), max(fieldLimit-len(text), 0))]
	out := make([]rune, 0, len(text)+len(in))
	out = append(append(append(out, text[:pos]...), in...), text[pos:]...)
	return out, pos + len(in)
}

// openMenu — открыть меню S/V; курсор — на первом варианте.
func (m *model) openMenu(k menuKind) {
	m.menu, m.menuSel, m.help = k, 0, false
}

// menuKey — клавиша при открытом меню. Во всех меню ↑↓ двигают
// подсветку, Enter или пробел выбирают подсвеченный вариант, буква
// варианта срабатывает сразу (в сортировке с Shift — в обратную сторону),
// Esc закрывает.
// Меню совпадения вставки: выбор (r/s/k) решает за все совпадения этой
// вставки и закрывает меню; Esc отменяет вставку совпавших.
func (m model) menuKey(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "up":
		m.menuSel = max(m.menuSel-1, 0)
		return m, nil
	case "down":
		m.menuSel = min(m.menuSel+1, len(m.menuItems())-1)
		return m, nil
	}
	if m.menu == menuCollide || m.menu == menuCopyText {
		if k == "enter" || k == "space" {
			if items := m.menuItems(); m.menuSel >= 0 && m.menuSel < len(items) {
				k = items[m.menuSel].key // подсвеченный вариант — как его буква
			}
		}
		switch {
		case m.menu == menuCollide && (k == "r" || k == "s" || k == "k"):
			m.resolveCollide(k)
			m.menu = menuNone
		case m.menu == menuCopyText && (k == "n" || k == "p"):
			m.copyTextChoice(k)
			m.menu = menuNone
		case k == "esc":
			m.cancelCollide()
			m.menu = menuNone
		}
		return m, nil
	}
	switch k {
	case "esc":
		m.menu = menuNone
	case "enter", "space", "shift+enter", "shift+space": // выбор — Enter или пробел; с Shift — обратный порядок
		m.applyMenuSel(strings.HasPrefix(k, "shift+"))
		if m.menu == menuSort {
			m.menu = menuNone // сортировка закрывается сразу после выбора
		}
		return m, nil
	}
	if m.menu == menuSort {
		// Сортировка — не меню настроек: после выбора сразу закрывается.
		// Буква — порядок по умолчанию (sortDefaultAsc), с Shift — обратный.
		key, rev := "", strings.HasPrefix(k, "shift+")
		switch strings.TrimPrefix(k, "shift+") {
		case "n":
			key = "name"
		case "s":
			key = "size"
		case "c":
			key = "btime"
		case "m":
			key = "mtime"
		default:
			return m, nil
		}
		m.setSort(key, sortDefaultAsc(key) != rev)
		m.menu = menuNone
		return m, nil
	}
	// menuColumns: s/c/m переключают колонки.
	switch k {
	case "s":
		m.cols.size = !m.cols.size
	case "c":
		m.cols.created = !m.cols.created
	case "m":
		m.cols.modified = !m.cols.modified
	}
	return m, nil
}

// applyMenuSel — Enter или пробел в меню S/V: применить подсвеченный
// вариант; rev (с Shift) — сортировка в обратную сторону.
// Меню колонок после выбора не закрывается (закрывает Esc), сортировка —
// закрывается (menuKey).
func (m *model) applyMenuSel(rev bool) {
	items := m.menuItems()
	if m.menuSel < 0 || m.menuSel >= len(items) {
		return
	}
	switch m.menu {
	case menuSort:
		key := sortKeyOf(items[m.menuSel].key)
		m.setSort(key, sortDefaultAsc(key) != rev)
	case menuColumns:
		switch items[m.menuSel].key {
		case "s":
			m.cols.size = !m.cols.size
		case "c":
			m.cols.created = !m.cols.created
		case "m":
			m.cols.modified = !m.cols.modified
		}
	}
}

// sortKeyOf — ключ сортировки по букве пункта меню S.
func sortKeyOf(letter string) string {
	switch letter {
	case "s":
		return "size"
	case "c":
		return "btime"
	case "m":
		return "mtime"
	}
	return "name"
}

// sortDefaultAsc — порядок сортировки по умолчанию: имя — по алфавиту,
// размер и дата — сначала больше и новее (по убыванию). Shift — обратный.
func sortDefaultAsc(key string) bool { return key == "name" }

// setSort — задать сортировку и перестроить вид.
func (m *model) setSort(key string, asc bool) {
	m.sortKey, m.sortAsc = key, asc
	m.applyFilter()
	m.scroll()
}

// filterKey — клавиша в поле поиска. Список фильтруется сразу по ходу
// ввода. Буквы — просто буквы, ←/→ двигают каретку, Backspace стирает
// знак перед кареткой, Ctrl/Alt+Backspace — всё. ↓ или Enter — вниз, к
// файлам: текст поиска остаётся в поле, список остаётся отфильтрованным.
// Esc снимает поиск.
func (m model) filterKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	text, pos, ok := theme.EditCaret(msg, m.filterText, m.filterPos, 256)
	m.filterText, m.filterPos = text, pos
	if ok {
		if f := strings.ToLower(string(m.filterText)); f != m.filter {
			m.filter = f
			m.applyFilter() // курсор — на первую найденную строку
			m.scroll()
		}
		return m, nil // текст поля изменён; команды не выполняем
	}
	switch theme.Key(msg) {
	case "down", "enter":
		m.filterInput = false // фокус — в список, на первую строку
		if m.filter == "" {
			m.filterText, m.filterPos = m.filterText[:0], 0
		}
	case "esc":
		m.clearSearch()
		m.applyFilter()
		m.scroll()
	}
	return m, nil
}

// focusSearch — фокус в поле поиска (Ctrl+F или ↑ с верхней строки):
// прежний текст остаётся, каретка — в конце; каретка мигает с момента
// выбора поля.
func (m *model) focusSearch() tea.Cmd {
	m.filterInput = true
	m.filterPos = len(m.filterText)
	m.now = time.Now()
	m.picked = m.now
	return m.beginPulse()
}

// clearSearch — снять поиск: поле закрыто, текст стёрт. Список
// перестраивает вызывающий (applyFilter).
func (m *model) clearSearch() {
	m.filterInput, m.filterText, m.filterPos, m.filter = false, m.filterText[:0], 0, ""
}

// startRename — N: имя файла под курсором становится полем ввода
// (предзаполнено старым именем); каретка мигает (m.picked). Курсора
// нет — ничего.
func (m *model) startRename() bool {
	if m.busy() || m.cursor < 0 || m.cursor >= len(m.view) {
		return false
	}
	m.renameInput = true
	m.renameOld = m.view[m.cursor].name
	m.renameText = []rune(m.renameOld)
	m.renamePos = len(m.renameText) // каретка — на месте следующего знака
	m.now = time.Now()              // ритм каретки — с момента выбора поля
	m.picked = m.now
	return true
}

// renameKey — клавиша при вводе нового имени: буквы — просто буквы,
// ←/→ двигают каретку, Backspace стирает знак перед кареткой,
// Ctrl/Alt+Backspace — всё; Enter применяет, Esc отменяет. Пустое имя
// отменяет ввод как Esc.
func (m model) renameKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	text, pos, ok := theme.EditCaret(msg, m.renameText, m.renamePos, 256)
	m.renameText, m.renamePos = text, pos
	if ok {
		return m, nil // текст поля изменён; команды не выполняем
	}
	switch theme.Key(msg) {
	case "enter":
		m.applyRename()
	case "esc":
		m.closeRename()
	}
	return m, nil
}

// closeRename — поле переименования закрыто, введённое забыто.
func (m *model) closeRename() {
	m.renameInput, m.renameText, m.renameOld = false, m.renameText[:0], ""
}

// checkName — новое имя годится для файла в этой папке: без «/» (иначе
// файл уехал бы в другую папку), не «.» и не «..», не длиннее предела ФС.
func checkName(name string) error {
	switch {
	case strings.ContainsRune(name, '/'):
		return errors.New("no / in names")
	case strings.ContainsRune(name, 0), name == ".", name == "..":
		return errors.New("bad name")
	case len(name) > maxName:
		return errors.New("name too long")
	}
	return nil
}

// sameFile — a и b — один и тот же файл (на флешке с FAT «a.txt» и
// «A.txt» — одно имя). Ссылки не разворачиваются: переименуется сама ссылка.
func sameFile(a, b string) bool {
	sa, err1 := os.Lstat(a)
	sb, err2 := os.Lstat(b)
	return err1 == nil && err2 == nil && os.SameFile(sa, sb)
}

// applyRename — Enter на поле переименования. Пустое или то же имя —
// отмена, как Esc. Негодное имя или имя, занятое другим файлом, — отказ
// словами, поле остаётся открытым: можно поправить. Смена только регистра
// там, где это один файл (FAT), — переименование. Поверх ничего не
// пишется. В журнал — «renamed»; курсор — на переименованном.
func (m *model) applyRename() {
	newName := string(m.renameText)
	old := m.renameOld
	if newName == "" || newName == old {
		m.closeRename()
		return
	}
	if err := checkName(newName); err != nil {
		m.err = err.Error()
		return
	}
	src, dst := filepath.Join(m.dir, old), filepath.Join(m.dir, newName)
	same := sameFile(src, dst)
	if exists(dst) && !same {
		m.err = newName + " exists"
		return
	}
	m.closeRename()
	var err error
	if same {
		err = renameFn(src, dst)
	} else {
		err = moveNoReplace(src, dst)
	}
	if err != nil {
		m.err = err.Error()
		return
	}
	m.jr.push(renamedEntry(src, dst, same))
	m.load()
	for i, e := range m.view {
		if e.name == newName {
			m.cursor = i
			break
		}
	}
	m.scroll()
}

// renamedEntry — запись журнала переименования: проверка — новое имя на
// месте, старого нет (при смене регистра на FAT это одно имя); отмена —
// вернуть старое имя, ничего не затирая.
func renamedEntry(src, dst string, same bool) opEntry {
	return opEntry{
		desc: "renamed",
		check: func() error {
			if !same {
				if err := goneCheck(src); err != nil {
					return err
				}
			}
			_, err := os.Lstat(dst)
			return err
		},
		undo: func() error {
			if same {
				return renameFn(dst, src)
			}
			return moveNoReplace(dst, src)
		},
	}
}

// editorFn / xdgOpenFn — швы для теста: открытие файла клавишей F.
// По умолчанию — настоящий запуск ($EDITOR в этом терминале; xdg-open).
var (
	editorFn = func(name string, args ...string) error {
		cmd := exec.Command(name, args...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		return cmd.Run()
	}
	xdgOpenFn = func(path string) error {
		bin, err := exec.LookPath("xdg-open")
		if err != nil {
			return fmt.Errorf("no xdg-open: %w", err)
		}
		cmd := exec.Command(bin, path)
		if err := cmd.Start(); err != nil {
			return err
		}
		go cmd.Wait() // xdg-open кончится сам — забрать его, не оставить зомби
		return nil
	}
)

// openTarget — F: открыть строку под курсором. Папка — войти (как →);
// текстовый файл — $EDITOR в этом терминале ($EDITOR пуст — xdg-open);
// остальное — xdg-open. Курсора нет — ничего.
func (m *model) openTarget() {
	if m.cursor < 0 || m.cursor >= len(m.view) {
		return
	}
	e := m.view[m.cursor]
	if e.dir {
		m.enterDir()
		return
	}
	path := filepath.Join(m.dir, e.name)
	// Канал, сокет, устройство: открыть их нечем, а чтение канала ждало
	// бы писателя вечно.
	if st, err := os.Stat(path); err != nil {
		m.err = err.Error()
		return
	} else if !st.Mode().IsRegular() {
		m.err = e.name + ": not a regular file"
		return
	}
	if ed := strings.Fields(os.Getenv("EDITOR")); IsTextFile(path) && len(ed) > 0 {
		// $EDITOR бывает с аргументами: «code --wait», «nvim -p».
		if err := m.runEditor(ed, path); err != nil {
			m.err = err.Error()
		}
		return
	}
	if err := xdgOpenFn(path); err != nil {
		m.err = err.Error()
	}
}

// runEditor — запустить $EDITOR над файлом: снять интерфейс (терминал
// принадлежит редактору), дождаться конца, вернуть интерфейс.
func (m *model) runEditor(ed []string, path string) error {
	if m.release != nil {
		if err := m.release(); err != nil {
			return err
		}
	}
	err := editorFn(ed[0], append(ed[1:len(ed):len(ed)], path)...)
	if m.restore != nil {
		m.restore()
	}
	return err
}

// copyTextChoice — меню Alt+C: n — имена, p — пути (по одному на
// строку) в обычный текстовый буфер.
func (m *model) copyTextChoice(choice string) {
	paths := m.targetPaths()
	if len(paths) == 0 {
		return
	}
	parts := make([]string, 0, len(paths))
	for _, p := range paths {
		if choice == "n" {
			parts = append(parts, filepath.Base(p))
		} else {
			parts = append(parts, p)
		}
	}
	if err := CopyTextBuffer(strings.Join(parts, "\n")); err != nil {
		m.err = err.Error()
	}
}

// toggleSelect — переключить выделение строки под курсором.
func (m *model) toggleSelect(i int) {
	if i < 0 || i >= len(m.view) {
		return
	}
	name := m.view[i].name
	if m.sel[name] {
		delete(m.sel, name)
	} else {
		m.sel[name] = true
	}
	m.anchor = name
}

// onlySelect — обычный Space: выделение — ровно строка под курсором,
// всё предыдущее снято.
func (m *model) onlySelect(i int) {
	if i < 0 || i >= len(m.view) {
		return
	}
	m.sel = map[string]bool{m.view[i].name: true}
	m.anchor = m.view[i].name
}

// rangeSelect — Shift+Space: всё между последней выделенной строкой
// (anchor) и текущей, включая обе. Диапазон добавляется к уже имеющемуся
// выделению: несколько диапазонов сосуществуют.
func (m *model) rangeSelect(i int) {
	if i < 0 || i >= len(m.view) {
		return
	}
	a := i
	if m.anchor != "" {
		for j := range m.view {
			if m.view[j].name == m.anchor {
				a = j
			}
		}
	}
	for j := min(a, i); j <= max(a, i); j++ {
		m.sel[m.view[j].name] = true
	}
	m.anchor = m.view[i].name
}

// selPaths — пути выделенных файлов (сортировкой — предсказуемый
// порядок); выделения нет — nil.
func (m model) selPaths() []string {
	if len(m.sel) == 0 {
		return nil
	}
	out := make([]string, 0, len(m.sel))
	for name := range m.sel {
		out = append(out, filepath.Join(m.dir, name))
	}
	slices.Sort(out)
	return out
}

// targetPaths — пути файлов для Alt+C (скопировать имена или пути):
// выделенные имена, иначе строка под курсором. Копирование, вырезание и
// удаление работают только с выделенным (selPaths).
func (m model) targetPaths() []string {
	if paths := m.selPaths(); len(paths) > 0 {
		return paths
	}
	if m.cursor >= 0 && m.cursor < len(m.view) {
		return []string{filepath.Join(m.dir, m.view[m.cursor].name)}
	}
	return nil
}

// copyToBuffer — положить выделенное в буфер обмена Wayland. Без активного
// выделения копирование и вырезание не происходят: буфер не трогаем.
func (m *model) copyToBuffer(cut bool) {
	paths := m.selPaths()
	if len(paths) == 0 {
		return
	}
	if err := CopyBuffer(paths, cut); err != nil {
		m.err = err.Error()
		return
	}
	m.setBuf(paths, cut)
}

// setBuf — что теперь в буфере: метка внизу и фон строк.
func (m *model) setBuf(paths []string, cut bool) {
	m.bufCount, m.bufCut = len(paths), cut && len(paths) > 0
	m.bufPaths = make(map[string]bool, len(paths))
	for _, p := range paths {
		m.bufPaths[filepath.Clean(p)] = true
	}
}

// inBuf — строка e текущей папки лежит в буфере.
func (m model) inBuf(e entry) bool {
	return m.bufPaths[filepath.Join(m.dir, e.name)]
}

// pasteBuffer — Ctrl+V: вставить буфер в текущую папку (в фоне). Копия
// внутри той же папки — сразу keep both (нумерация); цель занята — меню
// совпадения (решение r/s/k действует на все совпадения этой вставки);
// вырезание — перемещение (на другой диск — копия, потом удаление). Вся
// вставка — одна запись журнала «pasted», вместе с решениями меню
// совпадения: Ctrl+Z отменяет её целиком. Папка вставки — та, где нажали
// Ctrl+V, даже если пока шла вставка, ушли в другую.
//
// Вырезанное после вставки остаётся в буфере, только пока не переехало:
// переехало всё — буфер пуст, и вторая вставка тихо ничего не делает.
func (m *model) pasteBuffer() {
	if m.busy() {
		return
	}
	dir := m.dir
	m.runOp("paste", func(prog progFn) func(*model) {
		r := pasteFirst(dir, prog)
		return func(m *model) { m.pasteApplied(dir, r) }
	})
}

// pasteRes — итог первой части вставки (до меню совпадения).
type pasteRes struct {
	empty   bool         // в буфере нечего вставлять
	srcs    []string     // что было в буфере
	cut     bool         // вырезано
	done    []pastedFile // вставлено
	collide []string     // ждут решения о совпадении имён
	left    []string     // вырезанное, что осталось в буфере (решать нечего)
	err     error        // первая ошибка
}

// pasteFirst — первая часть вставки (в горутине): прочитать буфер,
// вставить всё, что не совпадает по имени; совпавшее ждёт решения.
func pasteFirst(dir string, prog progFn) pasteRes {
	srcs, cut, err := PasteBuffer()
	if errors.Is(err, errClipEmpty) {
		return pasteRes{empty: true}
	}
	if err != nil {
		return pasteRes{err: err}
	}
	r := pasteRes{srcs: srcs, cut: cut}
	note := func(err error) {
		if err != nil && r.err == nil {
			r.err = err
		}
	}
	here := realPath(dir)
	for _, src := range srcs {
		if err := selfPaste(src, here); err != nil {
			note(err)
			continue
		}
		base := filepath.Base(src)
		if realPath(filepath.Dir(src)) == here { // та же папка (в том числе через ссылку)
			if cut {
				continue // перемещение на себя — ничего
			}
			dst := filepath.Join(dir, UniqueName(dir, base))
			if err := CopyAny(src, dst, prog); err != nil {
				note(err)
				continue
			}
			r.done = append(r.done, pastedOf(src, dst, false, ""))
			continue
		}
		dst := filepath.Join(dir, base)
		if exists(dst) {
			r.collide = append(r.collide, src)
			continue
		}
		if err := pasteOne(src, dst, cut, prog); err != nil {
			note(err)
			continue
		}
		r.done = append(r.done, pastedOf(src, dst, cut, ""))
	}
	if cut && len(r.collide) == 0 {
		left, err := syncCut(srcs)
		r.left = left
		note(err)
	}
	return r
}

// pasteApplied — итог первой части вставки в модели: метка буфера,
// список, ошибка; есть совпадения — меню, иначе запись журнала.
func (m *model) pasteApplied(dir string, r pasteRes) {
	if r.empty {
		m.setBuf(nil, false)
		return // вставлять нечего — не ошибка
	}
	if r.srcs == nil {
		m.err = r.err.Error() // буфер не прочитался
		return
	}
	m.setBuf(r.srcs, r.cut)
	if r.cut && len(r.collide) == 0 {
		m.setBuf(r.left, true)
	}
	m.reload()
	if r.err != nil {
		m.err = r.err.Error()
	}
	if len(r.collide) > 0 {
		m.pendingCollide, m.pendingCut, m.pendingDone = r.collide, r.cut, r.done
		m.pendingDir, m.pendingSrcs = dir, r.srcs
		m.openMenu(menuCollide)
		return
	}
	m.pushPasted(r.done)
}

// syncCut — после вставки вырезанного в буфере остаётся то, что ещё на
// старом месте (не переехало: совпало и пропущено, ошибка). Не
// изменилось — буфер не трогаем; переехало всё — буфер пуст. Ответ —
// сколько осталось.
func syncCut(srcs []string) ([]string, error) {
	var left []string
	for _, s := range srcs {
		if exists(s) {
			left = append(left, s)
		}
	}
	switch {
	case len(left) == len(srcs):
		return left, nil
	case len(left) == 0:
		return nil, ClearBuffer()
	}
	return left, CopyBuffer(left, true)
}

// errIntoItself — папку вставляют в неё саму или в её подпапку.
var errIntoItself = errors.New("can't paste a folder into itself")

// errReplaceSource — замена убрала бы в корзину сам источник (или папку,
// где он лежит).
var errReplaceSource = errors.New("can't replace the source itself")

// realPath — путь без ссылок (как его видит ядро); не вышло — как есть.
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// within — p — это dir или лежит внутри dir.
func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, dir+"/") || dir == "/"
}

// selfPaste — src — папка, а here (настоящий путь) — она сама или внутри
// неё: копия ходила бы по кругу, перенос невозможен. Источника нет —
// эта ошибка.
func selfPaste(src, here string) error {
	st, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if st.IsDir() && within(here, realPath(src)) {
		return fmt.Errorf("%s: %w", filepath.Base(src), errIntoItself)
	}
	return nil
}

// replaceCheck — замена dst источником src не уберёт в корзину сам
// источник: dst — не он же и не папка, внутри которой он лежит.
func replaceCheck(src, dst string) error {
	if within(realPath(src), realPath(dst)) {
		return fmt.Errorf("%s: %w", filepath.Base(src), errReplaceSource)
	}
	s, err1 := os.Stat(src)
	d, err2 := os.Stat(dst)
	if err1 == nil && err2 == nil && os.SameFile(s, d) {
		return fmt.Errorf("%s: %w", filepath.Base(src), errReplaceSource)
	}
	return nil
}

// pasteOne — вставка одного источника: вырезанное перемещается, копия —
// CopyAny (файл, ссылка или папка целиком).
func pasteOne(src, dst string, cut bool, prog progFn) error {
	if cut {
		return Move(src, dst, prog)
	}
	return CopyAny(src, dst, prog)
}

// resolveCollide — решение о совпадениях имён этой вставки (в фоне): r —
// заменить (существующее уходит в корзину), s — пропустить, k — оставить
// оба (вставка получает номер). Вставка не вышла — заменённое
// возвращается из корзины на место. Журнал — одна запись на всю вставку.
func (m *model) resolveCollide(dec string) {
	srcs, cut, done, dir, all := m.pendingCollide, m.pendingCut, m.pendingDone, m.pendingDir, m.pendingSrcs
	m.clearPending()
	m.runOp("paste", func(prog progFn) func(*model) {
		var fail error
		note := func(err error) {
			if err != nil && fail == nil {
				fail = err
			}
		}
		for _, src := range srcs {
			base := filepath.Base(src)
			dst := filepath.Join(dir, base)
			oldName := ""
			switch dec {
			case "s":
				continue // пропустить: не вставлять
			case "r":
				if err := replaceCheck(src, dst); err != nil {
					note(err)
					continue
				}
				name, err := trashOne(dst)
				if err != nil {
					note(err)
					continue
				}
				oldName = name
			case "k":
				dst = filepath.Join(dir, UniqueName(dir, base))
			}
			if err := pasteOne(src, dst, cut, prog); err != nil {
				note(err)
				if oldName != "" { // старое — обратно на место
					if tdir, terr := TrashDir(dst); terr == nil {
						note(RestoreFromTrash(tdir, oldName))
					}
				}
				continue
			}
			done = append(done, pastedOf(src, dst, cut, oldName))
		}
		var left []string
		if cut {
			l, err := syncCut(all)
			left = l
			note(err)
		}
		return func(m *model) {
			m.pushPasted(done)
			if cut {
				m.setBuf(left, true)
			}
			m.reload()
			if fail != nil {
				m.err = fail.Error()
			}
		}
	})
}

// cancelCollide — Esc в меню совпадения: совпавшие не вставляются, то,
// что уже вставлено этой вставкой, остаётся (и отменяется Ctrl+Z);
// невставленное вырезанное остаётся в буфере.
func (m *model) cancelCollide() {
	done, cut, all := m.pendingDone, m.pendingCut, m.pendingSrcs
	m.clearPending()
	m.pushPasted(done)
	if !cut {
		return
	}
	m.runOp("paste", func(progFn) func(*model) {
		left, err := syncCut(all)
		return func(m *model) {
			m.setBuf(left, true)
			if err != nil {
				m.err = err.Error()
			}
		}
	})
}

// clearPending — вставка больше не ждёт решения о совпадениях.
func (m *model) clearPending() {
	m.pendingCollide, m.pendingCut, m.pendingDone = nil, false, nil
	m.pendingDir, m.pendingSrcs = "", nil
}

// pastedFile — одна вставленная вещь: откуда (src), куда (dst), вырезана
// ли; oldName — то, что было на месте dst и ушло в корзину (замена).
// file, size, mtime — снимок вставленного файла: отмена не тронет файл,
// который успели изменить.
type pastedFile struct {
	src, dst string
	cut      bool
	oldName  string
	file     bool
	size     int64
	mtime    time.Time
}

// pastedOf — запись о вставке со снимком вставленного.
func pastedOf(src, dst string, cut bool, oldName string) pastedFile {
	p := pastedFile{src: src, dst: dst, cut: cut, oldName: oldName}
	if st, err := os.Lstat(dst); err == nil && st.Mode().IsRegular() {
		p.file, p.size, p.mtime = true, st.Size(), st.ModTime()
	}
	return p
}

// pushPasted — запись журнала на всю вставку (если что-то вставлено).
func (m *model) pushPasted(done []pastedFile) {
	if len(done) > 0 {
		m.jr.push(pastedEntry(done))
	}
}

// pastedEntry — запись журнала вставки. Проверка: вставленное на месте
// (файл — как в снимке), вырезанного на старом месте нет, заменённое в
// корзине. Отмена — с конца: вырезанное едет обратно, копия уходит в
// корзину (не насовсем), заменённое возвращается из корзины. Поверх
// ничего не пишется.
func pastedEntry(items []pastedFile) opEntry {
	return opEntry{
		desc: "pasted",
		check: func() error {
			for _, it := range items {
				if it.cut {
					if err := goneCheck(it.src); err != nil {
						return err
					}
				}
				if it.file {
					if err := statCheck(it.dst, it.size, it.mtime); err != nil {
						return err
					}
				} else if _, err := os.Lstat(it.dst); err != nil {
					return err
				}
				if it.oldName != "" {
					if err := inTrash(it.dst, []string{it.oldName}); err != nil {
						return err
					}
				}
			}
			return nil
		},
		undo: func() error {
			for i := len(items) - 1; i >= 0; i-- {
				it := items[i]
				var err error
				if it.cut {
					err = moveNoReplace(it.dst, it.src)
				} else {
					_, err = trashOne(it.dst)
				}
				if err != nil {
					return err
				}
				if it.oldName != "" {
					tdir, err := TrashDir(it.dst)
					if err != nil {
						return err
					}
					if err := RestoreFromTrash(tdir, it.oldName); err != nil {
						return err
					}
				}
			}
			return nil
		},
	}
}

// deletedEntry — запись журнала удаления в корзину (X): проверка —
// оригиналы исчезли, копии в корзине на месте; отмена — вернуть из корзины.
func deletedEntry(paths, names []string) opEntry {
	return opEntry{
		desc: "deleted",
		check: func() error {
			for _, p := range paths {
				if err := goneCheck(p); err != nil {
					return err
				}
			}
			return inTrash(paths[0], names)
		},
		undo: func() error {
			tdir, err := TrashDir(paths[0])
			if err != nil {
				return err
			}
			for _, n := range names {
				if err := RestoreFromTrash(tdir, n); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

// inTrash — все имена лежат в корзине для пути path.
func inTrash(path string, names []string) error {
	tdir, err := TrashDir(path)
	if err != nil {
		return err
	}
	for _, n := range names {
		if _, err := os.Lstat(filepath.Join(tdir, "files", n)); err != nil {
			return fmt.Errorf("%s: not in trash", n)
		}
	}
	return nil
}

// enterGuard — сколько после появления вопроса «delete forever?» Enter не
// считается ответом: он задаётся сразу за Enter на «trash?», и второй
// Enter той же привычной серии не должен удалить насовсем.
const enterGuard = 500 * time.Millisecond

// trashQuestion — вопрос X: сколько уйдёт в корзину (выделенное может
// быть скрыто поиском, поэтому число видно сразу).
func trashQuestion(n int) string {
	if n == 1 {
		return "trash?"
	}
	return fmt.Sprintf("trash %d?", n)
}

// askTrash — X: вопрос «trash?» у строки; выделенное уходит в корзину
// после Enter. Без выделения ничего не происходит: строка под курсором не
// удаляется.
func (m *model) askTrash() {
	if m.busy() {
		return
	}
	paths := m.selPaths()
	if len(paths) == 0 {
		return
	}
	m.confirm, m.pendTrash = trashQuestion(len(paths)), paths
}

// trashConfirmed — Enter на «trash?»: каждый путь — в корзину отдельно
// (в фоне). Ушедшее в корзину — в журнал (Ctrl+Z вернёт), даже если с
// другими путями не вышло. Не вышло — причина видна, и только для тех
// путей, что ещё на месте и не держат смонтированный диск, — отдельный
// вопрос «delete forever?» (удаление насовсем).
func (m *model) trashConfirmed() {
	paths := m.pendTrash
	m.confirm, m.pendTrash = "", nil
	m.runOp("trash", func(progFn) func(*model) {
		var done, names, left []string
		var fail error
		failed := 0
		for _, p := range paths {
			name, err := trashOne(p)
			if err != nil {
				failed++
				if fail == nil {
					fail = err
				}
				if _, serr := os.Lstat(p); serr == nil && !hasMount(p) {
					left = append(left, p)
				}
				continue
			}
			done, names = append(done, p), append(names, name)
		}
		return func(m *model) {
			if len(done) > 0 {
				m.jr.push(deletedEntry(done, names))
			}
			m.reload() // ушедшее из папки уходит и из выделения
			if fail == nil {
				return
			}
			m.err = "not trashed: " + fail.Error()
			if failed > 1 {
				m.err = fmt.Sprintf("%d not trashed: %s", failed, fail)
			}
			if len(left) > 0 {
				m.confirm, m.pendRemove, m.askedAt = "delete forever?", left, time.Now()
			}
		}
	})
}

// confirmRemove — Enter на вопросе «delete forever?»: удалить насовсем
// (в фоне; RemoveAll необратим, в журнал не попадает).
func (m *model) confirmRemove() {
	paths := m.pendRemove
	m.confirm, m.pendRemove = "", nil
	m.runOp("delete", func(progFn) func(*model) {
		var fail error
		for _, p := range paths {
			var err error
			if hasMount(p) { // диск могли смонтировать, пока висел вопрос
				err = fmt.Errorf("%s: %w", filepath.Base(p), errMount)
			} else {
				err = RemoveAll(p)
			}
			if err != nil && fail == nil {
				fail = err
			}
		}
		return func(m *model) {
			m.reload() // удалённое уходит и из выделения
			if fail != nil {
				m.err = fail.Error()
			}
		}
	})
}

// undoOp — Ctrl+Z: отменить последнюю операцию журнала (в фоне). Отказ —
// причина словами, запись остаётся; успех — запись снята, список
// перечитан. Пока отмена идёт, другие операции не начинаются, поэтому
// последняя запись к её концу та же.
func (m *model) undoOp() {
	if m.busy() {
		return
	}
	e, ok := m.jr.peek()
	if !ok {
		m.err = errNothingToUndo.Error()
		return
	}
	m.runOp("undo", func(progFn) func(*model) {
		err := undoEntry(e)
		return func(m *model) {
			if err != nil {
				m.err = err.Error()
				return
			}
			m.jr.pop()
			m.reload()
		}
	})
}

// reload — перечитать папку, сохранив курсор на той же записи и окно на
// том же месте (если записи больше нет — курсор на той же строке).
func (m *model) reload() {
	keep, row, start := "", m.cursor, m.start
	if m.cursor >= 0 && m.cursor < len(m.view) {
		keep = m.view[m.cursor].name
	}
	m.load()
	if len(m.view) == 0 {
		return
	}
	m.cursor = clamp(row, 0, len(m.view)-1)
	for i, e := range m.view {
		if e.name == keep {
			m.cursor = i
			break
		}
	}
	m.start = start
	m.scroll()
}
