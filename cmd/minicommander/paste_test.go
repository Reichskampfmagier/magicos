package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/sys/unix"

	"magicos/internal/theme"
)

// tree — файлы по относительным путям (папки создаются сами).
func tree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, s := range files {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// at — модель, стоящая в папке dir; буфер обмена — поддельный, в нём
// paths (cut — вырезаны).
func at(t *testing.T, dir string, cut bool, paths ...string) model {
	t.Helper()
	fakeClip(t)
	if len(paths) > 0 {
		if err := CopyBuffer(paths, cut); err != nil {
			t.Fatal(err)
		}
	}
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18})
	return mm.(model)
}

func readStr(p string) string {
	data, err := os.ReadFile(p)
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(data)
}

// Папку нельзя вставить в неё саму или в её подпапку: ни копией, ни
// переносом; ничего не создаётся.
func TestPasteIntoItself(t *testing.T) {
	for _, cut := range []bool{false, true} {
		dir := t.TempDir()
		tree(t, dir, map[string]string{"a/b/f": "f"})
		for _, into := range []string{"a", "a/b"} {
			m := at(t, filepath.Join(dir, into), cut, filepath.Join(dir, "a"))
			m = press(m, ctrl('v'))
			if !strings.Contains(m.err, "into itself") {
				t.Fatalf("cut=%v в %s: err %q", cut, into, m.err)
			}
			if exists(filepath.Join(dir, into, "a")) || len(m.jr.entries) != 0 {
				t.Fatalf("cut=%v в %s: что-то вставлено", cut, into)
			}
		}
		if readStr(filepath.Join(dir, "a/b/f")) != "f" {
			t.Fatal("источник тронут")
		}
	}
}

// Замена папки, внутри которой лежит источник, — отказ: источник и папка
// целы, меню закрыто.
func TestReplaceParentRefused(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	tree(t, dir, map[string]string{"sub/sub/f": "f", "sub/other": "o"})
	m := at(t, dir, false, filepath.Join(dir, "sub", "sub"))
	m = press(m, ctrl('v'))
	if m.menu != menuCollide {
		t.Fatalf("menu %d", m.menu)
	}
	m = press(m, keyPress('r'))
	if !strings.Contains(m.err, "source itself") {
		t.Fatalf("err %q", m.err)
	}
	if readStr(filepath.Join(dir, "sub/sub/f")) != "f" || readStr(filepath.Join(dir, "sub/other")) != "o" {
		t.Fatal("папка или источник тронуты")
	}
}

// Папка открыта через ссылку, файл в буфере — по настоящему пути: это та
// же папка — копия с номером, меню замены нет (раньше replace убирал в
// корзину сам источник).
func TestPasteSameDirViaLink(t *testing.T) {
	root := t.TempDir()
	tree(t, root, map[string]string{"real/f.txt": "f"})
	if err := os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	m := at(t, filepath.Join(root, "link"), false, filepath.Join(root, "real", "f.txt"))
	m = press(m, ctrl('v'))
	if m.menu != menuNone || m.err != "" {
		t.Fatalf("menu %d err %q", m.menu, m.err)
	}
	if readStr(filepath.Join(root, "real", "f.txt")) != "f" || readStr(filepath.Join(root, "real", "f 1.txt")) != "f" {
		t.Fatal("нет копии с номером или источник тронут")
	}
}

// Папка «только для чтения» копируется целиком и с теми же правами; время
// изменения файлов и папок сохраняется.
func TestCopyKeepsModesAndTimes(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "ro"), filepath.Join(dir, "copy")
	tree(t, dir, map[string]string{"ro/in/f": "f"})
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, p := range []string{"ro/in/f", "ro/in", "ro"} {
		if err := os.Chtimes(filepath.Join(dir, p), old, old); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{filepath.Join(src, "in"), src} {
		if err := os.Chmod(p, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { forceRemove(src); forceRemove(dst) })
	if err := CopyAny(src, dst, nil); err != nil {
		t.Fatal(err)
	}
	if readStr(filepath.Join(dst, "in", "f")) != "f" {
		t.Fatal("содержимое не скопировано")
	}
	for _, p := range []string{"in/f", "in", "."} {
		st, err := os.Stat(filepath.Join(dst, p))
		if err != nil {
			t.Fatal(err)
		}
		if !st.ModTime().Equal(old) {
			t.Errorf("%s: время %v, want %v", p, st.ModTime(), old)
		}
		if st.IsDir() && st.Mode().Perm() != 0o555 {
			t.Errorf("%s: права %v", p, st.Mode().Perm())
		}
	}
}

// Канал внутри папки: копия отказывает до начала (ничего не создано);
// перенос на другой диск — тоже, оригинал цел.
func TestCopySpecialRefused(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, map[string]string{"d/f": "f"})
	if err := unix.Mkfifo(filepath.Join(dir, "d", "pipe"), 0o644); err != nil {
		t.Skip("mkfifo:", err)
	}
	if err := CopyAny(filepath.Join(dir, "d"), filepath.Join(dir, "c"), nil); !errors.Is(err, errSpecial) {
		t.Fatalf("err %v", err)
	}
	if exists(filepath.Join(dir, "c")) {
		t.Fatal("копия создана")
	}
	real := renameFn
	t.Cleanup(func() { renameFn = real })
	renameFn = func(string, string) error { return unix.EXDEV }
	if err := Move(filepath.Join(dir, "d"), filepath.Join(dir, "m"), nil); !errors.Is(err, errSpecial) {
		t.Fatalf("move err %v", err)
	}
	if !exists(filepath.Join(dir, "d", "pipe")) || exists(filepath.Join(dir, "m")) {
		t.Fatal("перенос тронул оригинал или оставил копию")
	}
}

// Ошибка посередине копии — недоделанная копия удаляется.
func TestCopyPartialCleanup(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root читает всё")
	}
	dir := t.TempDir()
	tree(t, dir, map[string]string{"d/a": "a", "d/b": "b"})
	if err := os.Chmod(filepath.Join(dir, "d", "b"), 0); err != nil {
		t.Fatal(err)
	}
	if err := CopyAny(filepath.Join(dir, "d"), filepath.Join(dir, "c"), nil); err == nil {
		t.Fatal("ожидалась ошибка")
	}
	if exists(filepath.Join(dir, "c")) {
		t.Fatal("недоделанная копия осталась")
	}
}

// Ссылки: копия и перенос на другой диск — ссылкой туда же (раньше копия
// ссылки на папку падала, а перенос превращал ссылку в файл).
func TestSymlinksStayLinks(t *testing.T) {
	dir := t.TempDir()
	tree(t, dir, map[string]string{"target/f": "f", "file": "x"})
	for name, target := range map[string]string{"dirlink": "target", "filelink": "file", "broken": "nowhere"} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	real := renameFn
	t.Cleanup(func() { renameFn = real })
	for _, name := range []string{"dirlink", "filelink", "broken"} {
		want, _ := os.Readlink(filepath.Join(dir, name))
		if err := CopyAny(filepath.Join(dir, name), filepath.Join(dir, name+".copy"), nil); err != nil {
			t.Fatalf("копия %s: %v", name, err)
		}
		renameFn = func(string, string) error { return unix.EXDEV }
		if err := Move(filepath.Join(dir, name), filepath.Join(dir, name+".moved"), nil); err != nil {
			t.Fatalf("перенос %s: %v", name, err)
		}
		renameFn = real
		for _, got := range []string{name + ".copy", name + ".moved"} {
			if l, err := os.Readlink(filepath.Join(dir, got)); err != nil || l != want {
				t.Errorf("%s: %q %v, want ссылку на %q", got, l, err, want)
			}
		}
	}
}

// Ctrl+Z после копирования — копия уходит в корзину, источник цел.
func TestPasteCopyUndo(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	tree(t, dir, map[string]string{"a/f.txt": "f", "b/keep": "k"})
	m := at(t, filepath.Join(dir, "b"), false, filepath.Join(dir, "a", "f.txt"))
	m = press(m, ctrl('v'))
	if readStr(filepath.Join(dir, "b", "f.txt")) != "f" || len(m.jr.entries) != 1 {
		t.Fatalf("вставка: журнал %d", len(m.jr.entries))
	}
	m = press(m, ctrl('z'))
	if m.err != "" || exists(filepath.Join(dir, "b", "f.txt")) || readStr(filepath.Join(dir, "a", "f.txt")) != "f" {
		t.Fatalf("после ctrl+z: err %q", m.err)
	}
}

// Вырезать и заменить — одна запись журнала; один Ctrl+Z возвращает и
// вырезанное на старое место, и заменённое.
func TestCutReplaceUndoOnce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	tree(t, dir, map[string]string{"x.txt": "from-a", "sub/x.txt": "from-b"})
	m := at(t, filepath.Join(dir, "sub"), true, filepath.Join(dir, "x.txt"))
	m = press(m, ctrl('v'), keyPress('r'))
	if readStr(filepath.Join(dir, "sub", "x.txt")) != "from-a" || exists(filepath.Join(dir, "x.txt")) {
		t.Fatal("замена не прошла")
	}
	if len(m.jr.entries) != 1 {
		t.Fatalf("журнал: %d записей, want 1", len(m.jr.entries))
	}
	m = press(m, ctrl('z'))
	if m.err != "" {
		t.Fatalf("ctrl+z: %s", m.err)
	}
	if readStr(filepath.Join(dir, "x.txt")) != "from-a" || readStr(filepath.Join(dir, "sub", "x.txt")) != "from-b" {
		t.Fatalf("после ctrl+z: %q / %q", readStr(filepath.Join(dir, "x.txt")), readStr(filepath.Join(dir, "sub", "x.txt")))
	}
}

// Вставка при замене не вышла — заменённое возвращается на место.
func TestReplaceFailRestoresOld(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	tree(t, dir, map[string]string{"sub/pipe": "old"})
	if err := unix.Mkfifo(filepath.Join(dir, "pipe"), 0o644); err != nil {
		t.Skip("mkfifo:", err)
	}
	m := at(t, filepath.Join(dir, "sub"), false, filepath.Join(dir, "pipe"))
	m = press(m, ctrl('v'), keyPress('r'))
	if !strings.Contains(m.err, "not copied") {
		t.Fatalf("err %q", m.err)
	}
	if readStr(filepath.Join(dir, "sub", "pipe")) != "old" || len(m.jr.entries) != 0 {
		t.Fatalf("старое не вернулось: %q, журнал %d", readStr(filepath.Join(dir, "sub", "pipe")), len(m.jr.entries))
	}
}

// Esc в меню совпадения: то, что вставилось без совпадения, остаётся и
// отменяется одним Ctrl+Z.
func TestCollideEscKeepsJournal(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	tree(t, dir, map[string]string{"a/x.txt": "a", "a/y.txt": "y", "b/x.txt": "b"})
	m := at(t, filepath.Join(dir, "b"), false, filepath.Join(dir, "a", "x.txt"), filepath.Join(dir, "a", "y.txt"))
	m = press(m, ctrl('v'))
	if m.menu != menuCollide || readStr(filepath.Join(dir, "b", "y.txt")) != "y" {
		t.Fatalf("menu %d", m.menu)
	}
	m = press(m, keyPress(tea.KeyEsc))
	if len(m.jr.entries) != 1 {
		t.Fatalf("журнал: %d", len(m.jr.entries))
	}
	m = press(m, ctrl('z'))
	if exists(filepath.Join(dir, "b", "y.txt")) || readStr(filepath.Join(dir, "b", "x.txt")) != "b" {
		t.Fatal("ctrl+z не отменил вставку")
	}
}

// Негодное новое имя: отказ словами, поле открыто, файл на месте.
func TestRenameBadNames(t *testing.T) {
	for _, bad := range []string{"../moved.txt", "a/b", ".", ".."} {
		m, _ := fixture(t)
		m = press(m, keyPress(tea.KeyDown), keyPress('n'), ctrl(tea.KeyBackspace)) // Zebra.txt
		for _, r := range bad {
			m = press(m, typeKey(r))
		}
		m = press(m, keyPress(tea.KeyEnter))
		if !m.renameInput || m.err == "" {
			t.Fatalf("%q: поле %v, err %q", bad, m.renameInput, m.err)
		}
		if !exists(filepath.Join(m.dir, "Zebra.txt")) || exists(filepath.Join(filepath.Dir(m.dir), "moved.txt")) {
			t.Fatalf("%q: файл переехал", bad)
		}
	}
}

// F на канале: не виснет, отказ словами; IsTextFile на канале — сразу false.
func TestOpenFifo(t *testing.T) {
	dir := t.TempDir()
	if err := unix.Mkfifo(filepath.Join(dir, "pipe"), 0o644); err != nil {
		t.Skip("mkfifo:", err)
	}
	done := make(chan bool, 1)
	go func() { done <- IsTextFile(filepath.Join(dir, "pipe")) }()
	select {
	case text := <-done:
		if text {
			t.Fatal("канал — текст?")
		}
	case <-time.After(time.Second):
		t.Fatal("IsTextFile повис на канале")
	}
	m := at(t, dir, false)
	m = press(m, keyPress('f'))
	if !strings.Contains(m.err, "not a regular file") {
		t.Fatalf("err %q", m.err)
	}
}

// Вставка в фоне: Ctrl+V сразу возвращает управление; пока идёт, ушли в
// другую папку — вставленное всё равно в той, где нажали Ctrl+V.
func TestPasteInBackground(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	tree(t, dir, map[string]string{"a/f.txt": "f", "b/keep": "k"})
	m := at(t, filepath.Join(dir, "b"), false, filepath.Join(dir, "a", "f.txt"))
	c := &msgCollector{}
	m.send = c.send
	m = press(m, ctrl('v'))
	if m.opsRunning != 1 {
		t.Fatalf("opsRunning %d", m.opsRunning)
	}
	m = press(m, keyPress(tea.KeyLeft)) // ушли вверх, пока идёт вставка
	var done tea.Msg
	for _, msg := range c.wait(1) {
		if _, ok := msg.(opDoneMsg); ok {
			done = msg
		}
	}
	if done == nil {
		t.Fatal("итога нет")
	}
	mm, _ := m.Update(done)
	m = mm.(model)
	if readStr(filepath.Join(dir, "b", "f.txt")) != "f" || m.opsRunning != 0 || len(m.jr.entries) != 1 {
		t.Fatalf("после итога: ops %d журнал %d", m.opsRunning, len(m.jr.entries))
	}
}
