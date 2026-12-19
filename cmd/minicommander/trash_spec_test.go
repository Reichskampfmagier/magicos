package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// homeTrash — дом и $XDG_DATA_HOME во временной папке; ответ — папка
// корзины и папка для файлов (тот же диск).
func homeTrash(t *testing.T) (string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	return filepath.Join(home, ".local", "share", "Trash"), t.TempDir()
}

// Имя на 250 байт (125 русских букв): «<имя>.trashinfo» длиннее предела
// ФС. В корзине имя укорочено по границе буквы, сведения есть, путь в них
// полный; восстановление возвращает полное имя.
func TestTrashLongName(t *testing.T) {
	tdir, dir := homeTrash(t)
	long := strings.Repeat("ж", 123) + ".txt" // 246 + 4 = 250 байт
	f := filepath.Join(dir, long)
	if err := os.WriteFile(f, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	name, err := trashOne(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(name)+len(infoExt) > maxName || !utf8.ValidString(name) || !strings.HasSuffix(name, ".txt") {
		t.Fatalf("имя в корзине %q (%d байт)", name, len(name))
	}
	if orig, err := TrashInfo(tdir, name); err != nil || orig != f {
		t.Fatalf("TrashInfo = %q, %v", orig, err)
	}
	if err := RestoreFromTrash(tdir, name); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(f); err != nil || string(data) != "data" {
		t.Fatalf("после восстановления: %q %v", data, err)
	}
}

// Особые знаки в пути: в info-файле закодированы (одна строка Path=),
// читаются обратно точно.
func TestTrashPathEscaped(t *testing.T) {
	tdir, dir := homeTrash(t)
	for _, n := range []string{"a\nb", "100% done", "%20x", "пробел и ё", "q?#&=+"} {
		f := filepath.Join(dir, n)
		if err := os.WriteFile(f, []byte(n), 0o644); err != nil {
			t.Fatal(err)
		}
		name, err := trashOne(f)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(tdir, "info", name+infoExt))
		if err != nil {
			t.Fatal(err)
		}
		if lines := strings.Split(strings.TrimSpace(string(data)), "\n"); len(lines) != 3 {
			t.Fatalf("%q: info в %d строк:\n%s", n, len(lines), data)
		}
		if orig, err := TrashInfo(tdir, name); err != nil || orig != f {
			t.Fatalf("%q: TrashInfo = %q, %v", n, orig, err)
		}
	}
}

// Случай из аудита: удалили «a\nb», появился «a» — Ctrl+Z возвращает
// «a\nb» на своё место, «a» не тронут.
func TestTrashRestoreNewlineName(t *testing.T) {
	tdir, dir := homeTrash(t)
	ab, a := filepath.Join(dir, "a\nb"), filepath.Join(dir, "a")
	if err := os.WriteFile(ab, []byte("ab"), 0o644); err != nil {
		t.Fatal(err)
	}
	name, err := trashOne(ab)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a, []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RestoreFromTrash(tdir, name); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]string{ab: "ab", a: "a"} {
		if data, err := os.ReadFile(p); err != nil || string(data) != want {
			t.Fatalf("%q: %q %v, want %q", p, data, err, want)
		}
	}
}

// На исходном месте снова есть файл: восстановление отказывает, ни новый
// файл, ни копия в корзине не тронуты.
func TestRestoreNoOverwrite(t *testing.T) {
	tdir, dir := homeTrash(t)
	f := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(f, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	name, err := trashOne(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RestoreFromTrash(tdir, name); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("err %v, want «exists»", err)
	}
	if data, _ := os.ReadFile(f); string(data) != "new" {
		t.Fatalf("новый файл затёрт: %q", data)
	}
	if data, _ := os.ReadFile(filepath.Join(tdir, "files", name)); string(data) != "old" {
		t.Fatalf("копия в корзине: %q", data)
	}
}

// Имя занято только сведениями (info без files — чужой обрыв): не
// перезаписываются, берётся следующее имя.
func TestTrashReservesName(t *testing.T) {
	tdir, dir := homeTrash(t)
	if err := prepareTrash(tdir); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(tdir, "info", "same.txt"+infoExt)
	if err := os.WriteFile(orphan, []byte("[Trash Info]\nPath=/elsewhere\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(dir, "same.txt")
	if err := os.WriteFile(f, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	name, err := trashOne(f)
	if err != nil || name != "same 1.txt" {
		t.Fatalf("имя %q, %v", name, err)
	}
	if data, _ := os.ReadFile(orphan); !strings.Contains(string(data), "/elsewhere") {
		t.Fatal("чужие сведения перезаписаны")
	}
}

// Перенос не вышел — сведений не остаётся.
func TestTrashMoveFailCleansInfo(t *testing.T) {
	tdir, dir := homeTrash(t)
	f := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(f, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	real := renameFn
	t.Cleanup(func() { renameFn = real })
	renameFn = func(string, string) error { return errors.New("boom") }
	if _, err := trashOne(f); err == nil {
		t.Fatal("ожидалась ошибка")
	}
	if ents, _ := os.ReadDir(filepath.Join(tdir, "info")); len(ents) != 0 {
		t.Fatalf("остались сведения: %v", ents)
	}
	if !exists(f) {
		t.Fatal("файл пропал")
	}
}

// Относительный $XDG_DATA_HOME не замечается (спецификация XDG).
func TestTrashDirRelativeXDG(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "relative/data")
	got, err := TrashDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, ".local", "share", "Trash"); got != want {
		t.Fatalf("TrashDir = %q, want %q", got, want)
	}
}

// Корзина в корне другого диска: подложенная ссылка или файл вместо
// .Trash-<uid> — отказ; своя папка — годится.
func TestTopTrashChecks(t *testing.T) {
	root := t.TempDir()
	tdir := filepath.Join(root, fmt.Sprintf(".Trash-%d", os.Getuid()))
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, tdir); err != nil {
		t.Fatal(err)
	}
	if err := prepareTrash(tdir); err == nil {
		t.Fatal("ссылка вместо корзины принята")
	}
	if ents, _ := os.ReadDir(elsewhere); len(ents) != 0 {
		t.Fatal("по ссылке что-то создано")
	}
	os.Remove(tdir)
	if err := os.WriteFile(tdir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareTrash(tdir); err == nil {
		t.Fatal("файл вместо корзины принят")
	}
	os.Remove(tdir)
	if err := prepareTrash(tdir); err != nil {
		t.Fatalf("своя корзина: %v", err)
	}
	if st, err := os.Stat(tdir); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("права корзины: %v %v", st.Mode().Perm(), err)
	}
}

// В корзине на другом диске путь относительный — от корня диска; выйти
// выше корня через «..» нельзя.
func TestTopTrashRelativePath(t *testing.T) {
	root := t.TempDir()
	tdir := filepath.Join(root, fmt.Sprintf(".Trash-%d", os.Getuid()))
	if err := prepareTrash(tdir); err != nil {
		t.Fatal(err)
	}
	write := func(name, path string) {
		body := "[Trash Info]\nPath=" + path + "\nDeletionDate=2026-12-18T12:00:00\n"
		if err := os.WriteFile(filepath.Join(tdir, "info", name+infoExt), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("ok", "docs/my%20file.txt")
	if got, err := TrashInfo(tdir, "ok"); err != nil || got != filepath.Join(root, "docs", "my file.txt") {
		t.Fatalf("TrashInfo = %q, %v", got, err)
	}
	write("evil", "../../etc/passwd")
	if got, err := TrashInfo(tdir, "evil"); err == nil {
		t.Fatalf("выход за корень принят: %q", got)
	}
}

// Имена копий: скрытый файл, двойное расширение архива, папка с точкой,
// «расширение» с пробелом.
func TestUniqueNameKinds(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{".bashrc", "a.tar.gz", "v1.2 final"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "photos.2024"), 0o755); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{
		".bashrc":     ".bashrc 1",
		"a.tar.gz":    "a 1.tar.gz",
		"photos.2024": "photos.2024 1",
		"v1.2 final":  "v1.2 final 1",
	} {
		if got := UniqueName(dir, in); got != want {
			t.Errorf("UniqueName(%q) = %q, want %q", in, got, want)
		}
	}
}

// moveNoReplace: занято — отказ, оба на месте; свободно — переносит.
func TestMoveNoReplace(t *testing.T) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	for p, s := range map[string]string{src: "src", dst: "dst"} {
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := moveNoReplace(src, dst); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("err %v, want «exists»", err)
	}
	if data, _ := os.ReadFile(dst); string(data) != "dst" {
		t.Fatalf("dst затёрт: %q", data)
	}
	os.Remove(dst)
	if err := moveNoReplace(src, dst); err != nil || exists(src) {
		t.Fatalf("перенос: %v, src на месте %v", err, exists(src))
	}
}

// Замена папки при вставке и Ctrl+Z: вставленная папка — в корзину,
// старая — на место (раньше отмена падала «file exists»).
func TestReplaceUndoDir(t *testing.T) {
	fakeClip(t)
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	for p, s := range map[string]string{"d/f": "from-a", "sub/d/f": "from-b"} {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18})
	m = mm.(model)
	m = press(m, keyPress(' '), ctrl('c'))                      // d — первая строка
	m = press(m, keyPress(tea.KeyDown), keyPress(tea.KeyRight)) // в sub
	m = press(m, ctrl('v'))
	if m.menu != menuCollide {
		t.Fatalf("menu %d", m.menu)
	}
	m = press(m, keyPress('r'))
	if data, _ := os.ReadFile(filepath.Join(m.dir, "d", "f")); string(data) != "from-a" {
		t.Fatalf("после замены: %q", data)
	}
	m = press(m, ctrl('z'))
	if m.err != "" {
		t.Fatalf("отмена: %s", m.err)
	}
	if data, _ := os.ReadFile(filepath.Join(m.dir, "d", "f")); string(data) != "from-b" {
		t.Fatalf("после ctrl+z: %q", data)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "d", "f")); string(data) != "from-a" {
		t.Fatalf("источник: %q", data)
	}
}
