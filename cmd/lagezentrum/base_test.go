package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Первая заметка — первая .md в корне базы; скрытые, папки и прочие
// файлы не в счёт.
func TestFirstNote(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{".hidden.md", "b.md", "a.txt", "c.md"} {
		os.WriteFile(filepath.Join(dir, n), nil, 0o600)
	}
	os.Mkdir(filepath.Join(dir, "a.md"), 0o700) // папка с именем заметки
	if got := firstNote(dir); got != "b.md" {
		t.Errorf("firstNote = %q, want b.md", got)
	}
	if got := firstNote(filepath.Join(dir, "нет")); got != "" {
		t.Errorf("без базы: %q", got)
	}
}

// Новая база — только в пустой или ещё не существующей папке, путь —
// полный или от «~».
func TestCreateBase(t *testing.T) {
	dir := t.TempDir()
	fresh := filepath.Join(dir, "a", "b")
	if err := createBase(fresh, true); err != nil {
		t.Fatal(err)
	}
	if !isBase(fresh) {
		t.Error("нет служебной папки")
	}
	for _, d := range TemplateDirs {
		if !isDir(filepath.Join(fresh, d)) {
			t.Errorf("нет папки шаблона %s", d)
		}
	}
	empty := filepath.Join(dir, "empty")
	os.Mkdir(empty, 0o700)
	if err := createBase(empty, false); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(empty); len(entries) != 1 {
		t.Errorf("чистый лист: %d записей, want 1 (служебная)", len(entries))
	}
	file := filepath.Join(dir, "file")
	os.WriteFile(file, nil, 0o600)
	for path, want := range map[string]error{fresh: errNotEmpty, file: errNotDir, "rel/dir": errFullPath} {
		if err := createBase(path, false); err != want {
			t.Errorf("%s: %v, want %v", path, err, want)
		}
	}
	home, _ := os.UserHomeDir()
	if p, err := expandPath("~/x/"); err != nil || p != filepath.Join(home, "x") {
		t.Errorf("~/x/ → %q %v", p, err)
	}
}

// Tab дописывает имя папки: одна — целиком с «/», несколько — общее
// начало; файлы и скрытые не предлагаются.
func TestComplete(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"Notes", "Novels", "Music", ".hidden"} {
		os.Mkdir(filepath.Join(dir, d), 0o700)
	}
	os.WriteFile(filepath.Join(dir, "Mu.txt"), nil, 0o600)
	for in, want := range map[string]string{
		dir + "/Mu":  dir + "/Music/",
		dir + "/No":  dir + "/No",
		dir + "/Not": dir + "/Notes/",
		dir + "/x":   dir + "/x",
		dir + "/.h":  dir + "/.hidden/",
		"Mu":         "Mu",
	} {
		if got := complete(in); got != want {
			t.Errorf("complete(%q) = %q, want %q", in, got, want)
		}
	}
	os.Mkdir(filepath.Join(dir, "Nova"), 0o700)
	if got := complete(dir + "/No"); got != dir+"/No" {
		t.Errorf("общее начало: %q", got)
	}
	if got := complete(dir + "/Nov"); got != dir+"/Nov" {
		t.Errorf("Nov: %q", got)
	}
}

// keys — модель после клавиш.
func keys(t *testing.T, m model, ks ...tea.KeyPressMsg) model {
	t.Helper()
	for _, k := range ks {
		m = press(t, m, k)
	}
	return m
}

var (
	enterKey = tea.KeyPressMsg{Code: tea.KeyEnter}
	downKey  = tea.KeyPressMsg{Code: tea.KeyDown}
	clearKey = tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModCtrl}
)

// setupModel — модель без базы, как при первом запуске.
func setupModel(t *testing.T, set settings) model {
	t.Helper()
	m := newModel(set, nil)
	mm, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m, _ = mm.(model).baseCheck()
	return m
}

// stopEd — завершить Neovim открытой базы.
func stopEd(m model) {
	if m.ed != nil {
		m.ed.stop()
	}
}

// openArkan — «arkancrypt открыл архив»: ссылка mnt и папка lagezentrum
// в нём. Возвращает папку базы в архиве.
func openArkan(t *testing.T, run string) string {
	t.Helper()
	mnt := filepath.Join(t.TempDir(), "media")
	os.MkdirAll(filepath.Join(mnt, "lagezentrum"), 0o700)
	os.MkdirAll(filepath.Join(run, "arkancrypt"), 0o700)
	os.Remove(filepath.Join(run, "arkancrypt", "mnt"))
	if err := os.Symlink(mnt, filepath.Join(run, "arkancrypt", "mnt")); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(mnt, "lagezentrum")
}

// fresh — свои домашняя папка и XDG_RUNTIME_DIR: папка по умолчанию и
// архив — у каждого теста свои. Возвращает XDG_RUNTIME_DIR.
func fresh(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	run := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", run)
	return run
}

// lineRow — ряд линии под логотипом.
func lineRow(t *testing.T, m model) int {
	t.Helper()
	for i, l := range strings.Split(ansi.Strip(m.render()), "\n") {
		if strings.Contains(l, "────") {
			return i
		}
	}
	t.Fatal("нет линии")
	return -1
}

// frameHasAll — в кадре всё из want.
func frameHasAll(t *testing.T, m model, want ...string) {
	t.Helper()
	frame := ansi.Strip(m.render())
	for _, w := range want {
		if !strings.Contains(frame, w) {
			t.Errorf("нет %q:\n%s", w, frame)
		}
	}
}

// Первый запуск: логотип, линия, «no data…», «press enter to create».
// Enter — «choose a path»; архив недоступен — «no access to archive»;
// своя папка — поле пути, только пустая; «choose a template» — blank;
// Enter создаёт базу, запоминает её место и открывает. Логотип и линия
// не двигаются. Esc — шаг назад.
func TestSetupFolder(t *testing.T) {
	fresh(t)
	m := setupModel(t, settings{})
	if m.open || m.locked || !m.setup.shown {
		t.Fatalf("не экран первого входа: open=%v locked=%v", m.open, m.locked)
	}
	frameHasAll(t, m, "Lagezentrum", NoDataLocal, "press enter to create", "ctrl+q quit")
	row := lineRow(t, m)

	m = keys(t, m, enterKey)
	frameHasAll(t, m, "choose a path:", "arkancrypt archive", "default folder (~/Lagezentrum)", "other folder…")
	if lineRow(t, m) != row {
		t.Error("линия сдвинулась")
	}
	// Архив недоступен — сообщение, шаг тот же; другой пункт — сообщение уходит.
	m = keys(t, m, enterKey)
	frameHasAll(t, m, NoAccess)
	if m.setup.step != stepStore {
		t.Fatal("архив выбран без доступа")
	}
	m = keys(t, m, downKey)
	if strings.Contains(ansi.Strip(m.render()), NoAccess) {
		t.Error("сообщение осталось")
	}

	// Своя папка: не пустая — ошибка.
	full := filepath.Join(t.TempDir(), "full")
	os.Mkdir(full, 0o700)
	os.WriteFile(filepath.Join(full, "x"), nil, 0o600)
	m = keys(t, m, downKey, enterKey, clearKey)
	if m.setup.step != stepPath {
		t.Fatal("нет поля пути")
	}
	m = keys(t, m, txt(full)...)
	m = keys(t, m, enterKey)
	frameHasAll(t, m, "folder not empty")
	if m.setup.step != stepPath || lineRow(t, m) != row {
		t.Fatal("не пустая папка принята, или линия сдвинулась")
	}
	// Буквы в поле — текст, а не команды; Backspace стирает знак.
	base := filepath.Join(t.TempDir(), "База")
	m = keys(t, m, clearKey)
	m = keys(t, m, txt(base+"x")...)
	m = keys(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if string(m.setup.path) != base {
		t.Fatalf("поле: %q", string(m.setup.path))
	}
	m = keys(t, m, enterKey)
	frameHasAll(t, m, "choose a template:", "recommended", "blank")
	if lineRow(t, m) != row {
		t.Error("линия сдвинулась")
	}
	// Esc — назад к полю, Enter — снова шаблон.
	m = keys(t, m, esc)
	if m.setup.step != stepPath || string(m.setup.path) != base {
		t.Fatalf("Esc: шаг %d, поле %q", m.setup.step, string(m.setup.path))
	}
	m = keys(t, m, enterKey, downKey, enterKey)
	if !m.open || m.set.Store != StoreFolder || m.set.Folder != base {
		t.Fatalf("база не создана: open=%v set=%+v err=%q", m.open, m.set, m.setup.err)
	}
	if !isBase(base) || isDir(filepath.Join(base, "Archive")) {
		t.Error("blank: не та папка")
	}
	stopEd(m)

	// Данные удалили — снова экран первого входа, своя папка в поле.
	os.RemoveAll(base)
	m, _ = m.baseCheck()
	if m.open || !m.setup.shown || m.setup.step != stepIntro || string(m.setup.path) != base {
		t.Errorf("после удаления: open=%v shown=%v step=%d path=%q", m.open, m.setup.shown, m.setup.step, string(m.setup.path))
	}
	// Esc и Backspace — назад; на вступлении — ничего.
	m = keys(t, m, enterKey, tea.KeyPressMsg{Code: tea.KeyBackspace}, esc)
	if m.setup.step != stepIntro || !m.setup.shown {
		t.Error("назад не сработал")
	}
}

// Папка по умолчанию с шаблоном recommended.
func TestSetupDefault(t *testing.T) {
	fresh(t)
	m := setupModel(t, settings{})
	m = keys(t, m, enterKey, downKey, enterKey, enterKey)
	d := defaultBase()
	if !m.open || m.set.Store != StoreFolder || m.set.Folder != d {
		t.Fatalf("не создана: open=%v set=%+v err=%q", m.open, m.set, m.setup.err)
	}
	for _, dir := range TemplateDirs {
		if !isDir(filepath.Join(d, dir)) {
			t.Errorf("нет папки шаблона %s", dir)
		}
	}
	// Дерево сразу показывает корневые папки шаблона.
	m = m.treeRead(readTree(m.base, "")().(treeReadMsg))
	if got := treeText(m); len(got) < len(TemplateDirs) {
		t.Errorf("дерево после создания: %q", got)
	} else {
		for _, dir := range TemplateDirs {
			if !slices.ContainsFunc(got, func(r string) bool { return strings.TrimSpace(ansi.Strip(r)) == "› "+dir }) {
				t.Errorf("в дереве нет %s: %q", dir, got)
			}
		}
	}
	stopEd(m)
}

// Шаблон blank — пустая база: только служебная папка, дерево — «empty».
func TestSetupBlank(t *testing.T) {
	fresh(t)
	m := setupModel(t, settings{})
	m = keys(t, m, enterKey, downKey, enterKey, downKey, enterKey)
	d := defaultBase()
	if !m.open || m.base != d {
		t.Fatalf("не создана: open=%v err=%q", m.open, m.setup.err)
	}
	if ls, _ := os.ReadDir(d); len(ls) != 1 || ls[0].Name() != MarkerDir {
		t.Errorf("в пустой базе: %v", ls)
	}
	m = m.treeRead(readTree(m.base, "")().(treeReadMsg))
	if got := treeText(m); len(got) == 0 || strings.TrimSpace(got[0]) != "empty" {
		t.Errorf("дерево пустой базы: %q", got)
	}
	stopEd(m)
}

// Поиск базы: настройки и скан, у архива приоритет; по настройкам база
// в архиве, а он недоступен — ждём архив.
func TestLocate(t *testing.T) {
	run := fresh(t)
	m := newModel(settings{}, nil)
	if _, _, found, locked := m.locate(); found || locked {
		t.Fatal("нашлось в пустоте")
	}
	d := defaultBase()
	createBase(d, false)
	if p, st, found, _ := m.locate(); !found || p != d || st != StoreFolder {
		t.Errorf("скан папки по умолчанию: %q %q %v", p, st, found)
	}
	other := filepath.Join(t.TempDir(), "other")
	createBase(other, false)
	m.set = settings{Store: StoreFolder, Folder: other}
	if p, _, _, _ := m.locate(); p != other {
		t.Errorf("настройки: %q", p)
	}
	m.set = settings{Store: StoreArkan}
	if _, _, found, locked := m.locate(); found || !locked {
		t.Error("архив по настройкам закрыт — должно ждать его")
	}
	a := openArkan(t, run)
	createBase(a, false)
	m.arkanOK = true
	for _, set := range []settings{{}, {Store: StoreFolder, Folder: other}, {Store: StoreArkan}} {
		m.set = set
		if p, st, _, _ := m.locate(); p != arkanBase() || st != StoreArkan {
			t.Errorf("%+v: %q %q, want архив", set, p, st)
		}
	}

	// Найденная сканом при запуске — открывается сразу и запоминается.
	os.RemoveAll(filepath.Dir(a))
	m = setupModel(t, settings{})
	if !m.open || m.setup.opening() || m.set.Folder != d {
		t.Errorf("скан при запуске: open=%v opening=%v set=%+v", m.open, m.setup.opening(), m.set)
	}
	stopEd(m)
}

// База нашлась во время создания: открыли архив с базой — создание
// отменяется, мигает «existing data found, opening», и открывается она.
// Своя папка, где уже есть база, — так же.
func TestSetupFound(t *testing.T) {
	run := fresh(t)
	m := setupModel(t, settings{})
	m = keys(t, m, enterKey, downKey, downKey, enterKey)
	a := openArkan(t, run)
	createBase(a, false)
	m, _ = m.baseCheck()
	if !m.setup.opening() || m.open {
		t.Fatal("нет «found»")
	}
	frameHasAll(t, m, FoundWord)
	m = keys(t, m, esc, enterKey)
	if !m.setup.opening() {
		t.Error("клавиши сбили открытие")
	}
	if _, cmd := m.blink(time.Now()); cmd == nil {
		t.Error("нет мигания")
	}
	m, _ = m.foundDone()
	if !m.open || m.base != arkanBase() || m.set.Store != StoreArkan {
		t.Fatalf("не открылась: open=%v base=%q set=%+v", m.open, m.base, m.set)
	}
	stopEd(m)

	fresh(t)
	other := filepath.Join(t.TempDir(), "other")
	createBase(other, false)
	m = setupModel(t, settings{})
	m = keys(t, m, enterKey, downKey, downKey, enterKey, clearKey)
	m = keys(t, m, txt(other)...)
	m = keys(t, m, enterKey)
	if !m.setup.opening() {
		t.Fatalf("своя папка с базой: шаг %d, err %q", m.setup.step, m.setup.err)
	}
	m, _ = m.foundDone()
	if !m.open || m.set.Folder != other {
		t.Errorf("не открылась: %+v", m.set)
	}
	stopEd(m)
}

// База в архиве: архив открыт — создаётся в нём; закрыли — «нет доступа»,
// клавиши не работают, кроме выхода.
func TestSetupArkan(t *testing.T) {
	run := fresh(t)
	m := setupModel(t, settings{})
	a := openArkan(t, run)
	m, _ = m.baseCheck()
	frameHasAll(t, m, NoData)
	m = keys(t, m, enterKey, enterKey, enterKey)
	if !m.open || m.set.Store != StoreArkan || !isBase(a) || !isDir(filepath.Join(a, "Knowledge")) {
		t.Fatalf("база в архиве не создана: open=%v set=%+v err=%q", m.open, m.set, m.setup.err)
	}
	stopEd(m)

	// Архив закрыли: ссылка никуда не ведёт.
	os.RemoveAll(filepath.Dir(a))
	m, _ = m.baseCheck()
	if m.open || !m.locked {
		t.Fatalf("закрытый архив: open=%v locked=%v", m.open, m.locked)
	}
	frame := ansi.Strip(m.render())
	if !strings.Contains(frame, NoAccess) || strings.Contains(frame, "enter") {
		t.Errorf("не экран «нет доступа»:\n%s", frame)
	}
	for _, k := range []tea.KeyPressMsg{ctrlI, altV, enterKey} {
		m = press(t, m, k)
	}
	if m.set.Write || m.menu || m.setup.step != stepIntro {
		t.Error("клавиши работают без доступа к архиву")
	}
	if _, cmd := m.Update(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl}); cmd == nil {
		t.Error("ctrl+q не выходит")
	}
}

// Каретка поля пути мигает тиком, пока поле на экране.
func TestSetupBlink(t *testing.T) {
	fresh(t)
	m := setupModel(t, settings{})
	m = keys(t, m, enterKey, downKey, downKey, enterKey)
	if !m.setup.ticking {
		t.Fatal("нет тика у поля")
	}
	m, cmd := m.blink(time.Now())
	if cmd == nil {
		t.Error("тик кончился, хотя поле на экране")
	}
	m = keys(t, m, esc)
	if _, cmd := m.blink(time.Now()); cmd != nil {
		t.Error("тик идёт без поля")
	}
}

// Базу открыли — Neovim запускается сам с первой заметкой, его рабочая
// папка — вне базы. Базу закрыли — Neovim завершается. Открыли снова —
// снова Neovim.
func TestBaseOpenClose(t *testing.T) {
	lv := newLive(t, "", 90, 14) // только окружение: Neovim этого live не нужен
	lv.m.ed.stop()
	base := filepath.Join(t.TempDir(), "lagezentrum")
	lv.m = lv.m.baseClosed()
	lv.m.envBase = base
	lv.update(baseCheckMsg{})
	if lv.m.open || lv.m.ed != nil {
		t.Fatal("открыта несуществующая база")
	}

	if err := createBase(base, false); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(base, "заметка.md"), []byte("текст в базе\n"), 0o600)
	lv.update(baseCheckMsg{})
	if !lv.m.setup.opening() {
		t.Fatal("база нашлась на экране создания — нет «found»")
	}
	lv.pump("открыта после «found»", func(m model) bool { return m.open })
	if lv.m.file != "заметка.md" {
		t.Fatalf("база не открылась: open=%v file=%q", lv.m.open, lv.m.file)
	}
	lv.pump("заметка в Neovim", screenHas("текст в базе"))
	if cwd, _ := lv.luaResult("return vim.fn.getcwd()").(string); cwd != lv.m.cwd {
		t.Errorf("рабочая папка Neovim %q, want %q", cwd, lv.m.cwd)
	}

	first := lv.m.ed
	os.RemoveAll(base)
	lv.update(baseCheckMsg{})
	if lv.m.open || lv.m.ed != nil || lv.m.file != "" {
		t.Fatal("пропажа базы не сбросила редактор")
	}
	select {
	case <-first.done:
	case <-time.After(2 * time.Second):
		t.Error("Neovim не завершился")
	}
	lv.settle()
	if lv.m.ed != nil {
		t.Error("перезапустился Neovim пропавшей базы")
	}

	createBase(base, false)
	os.WriteFile(filepath.Join(base, "заметка.md"), []byte("снова\n"), 0o600)
	lv.update(baseCheckMsg{})
	lv.pump("снова «found»", func(m model) bool { return m.open })
	lv.pump("снова открыта", screenHas("снова"))
}
