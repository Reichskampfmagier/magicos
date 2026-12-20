package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// fakeMounts — список точек монтирования для hasMount: корень и points.
func fakeMounts(t *testing.T, points ...string) {
	t.Helper()
	var b strings.Builder
	b.WriteString("22 1 0:21 / / rw,relatime - ext4 /dev/sda1 rw\n")
	for i, p := range points {
		fmt.Fprintf(&b, "%d 22 0:%d / %s rw,relatime - vfat /dev/sdb%d rw\n",
			30+i, 40+i, strings.ReplaceAll(p, " ", `\040`), i+1)
	}
	f := filepath.Join(t.TempDir(), "mountinfo")
	if err := os.WriteFile(f, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	old := mountsFile
	mountsFile = f
	t.Cleanup(func() { mountsFile = old })
}

// filesDir — папка с файлами names; модель стоит в ней.
func filesDir(t *testing.T, names ...string) (model, string) {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m := newModel(theme.New(), dir, filepath.Join(t.TempDir(), "out"))
	mm, _ := m.Update(tea.WindowSizeMsg{Height: 18})
	return mm.(model), dir
}

// Выделение не переезжает в другую папку: в sub лежит файл с тем же
// именем, что выделен снаружи, — X там ничего не спрашивает и не трогает.
func TestSelectionStaysInDir(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m, dir := filesDir(t, "same.txt")
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "same.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.load()
	m = press(m, keyPress(tea.KeyDown), keyPress(' ')) // same.txt (папка sub — первая)
	if !m.selected("same.txt") {
		t.Fatalf("sel %v", m.sel)
	}
	m = press(m, keyPress(tea.KeyUp), keyPress(tea.KeyRight)) // в sub
	if m.dir != sub || len(m.sel) != 0 || m.anchor != "" {
		t.Fatalf("в sub: dir %q sel %v anchor %q", m.dir, m.sel, m.anchor)
	}
	m = press(m, keyPress('x'))
	if m.confirm != "" {
		t.Fatalf("X без выделения задал вопрос %q", m.confirm)
	}
	m = press(m, keyPress(tea.KeyLeft)) // обратно — выделение не вернулось
	if len(m.sel) != 0 {
		t.Fatalf("после возврата sel %v", m.sel)
	}
	if data, err := os.ReadFile(filepath.Join(sub, "same.txt")); err != nil || string(data) != "keep" {
		t.Fatalf("sub/same.txt: %q %v", data, err)
	}
}

// Имя, которого в папке больше нет (удалила другая программа), уходит из
// выделения при перечитывании.
func TestSelectionPruned(t *testing.T) {
	m, dir := filesDir(t, "a.txt", "b.txt")
	m = press(m, keyPress(' '), keyPress(tea.KeyDown), ctrl(' ')) // a и b
	if len(m.sel) != 2 {
		t.Fatalf("sel %v", m.sel)
	}
	if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	mm, _ := m.Update(dirChangedMsg{})
	m = mm.(model)
	if len(m.sel) != 1 || !m.selected("b.txt") {
		t.Fatalf("после удаления снаружи sel %v", m.sel)
	}
}

// Один из выделенных исчез до Enter: остальное уходит в корзину и в
// журнал (Ctrl+Z вернёт), причина видна, удалить насовсем нечего — вопроса нет.
func TestTrashPartial(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m, dir := filesDir(t, "a.txt", "b.txt")
	m = press(m, keyPress(' '), keyPress(tea.KeyDown), ctrl(' '), keyPress('x'))
	if m.confirm != "trash 2?" {
		t.Fatalf("confirm %q, want «trash 2?»", m.confirm)
	}
	if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil { // до Enter, без inotify
		t.Fatal(err)
	}
	m = press(m, keyPress(tea.KeyEnter))
	if !strings.Contains(m.err, "not trashed") {
		t.Fatalf("err %q", m.err)
	}
	if m.confirm != "" || m.pendRemove != nil {
		t.Fatalf("вопрос без повода: %q %v", m.confirm, m.pendRemove)
	}
	if _, err := os.Lstat(filepath.Join(dir, "b.txt")); err == nil {
		t.Fatal("b.txt не ушёл в корзину")
	}
	if len(m.jr.entries) != 1 {
		t.Fatalf("журнал: %d записей", len(m.jr.entries))
	}
	m = press(m, ctrl('z'))
	if data, err := os.ReadFile(filepath.Join(dir, "b.txt")); err != nil || string(data) != "b.txt" {
		t.Fatalf("после ctrl+z: %q %v", data, err)
	}
}

// Смонтированный диск не уходит ни в корзину, ни насовсем: остальное
// выделенное — уходит; вопрос «delete forever?» его не включает.
func TestTrashMountRefused(t *testing.T) {
	m, dir := filesDir(t, "f.txt")
	disk := filepath.Join(dir, "disk")
	if err := os.Mkdir(disk, 0o755); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(disk)
	if err != nil {
		t.Fatal(err)
	}
	fakeMounts(t, real)
	m.load()
	// Выделены disk и f.txt — у каждого случая своё (словарь общий у копий модели).
	both := func() model {
		mm := m
		mm.sel = map[string]bool{"disk": true, "f.txt": true}
		return mm
	}

	t.Run("корзина есть", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		m := press(both(), keyPress('x'), keyPress(tea.KeyEnter))
		if !strings.Contains(m.err, "mounted drive inside") {
			t.Fatalf("err %q", m.err)
		}
		if m.confirm != "" {
			t.Fatalf("вопрос %q про смонтированный диск", m.confirm)
		}
		if _, err := os.Stat(disk); err != nil {
			t.Fatalf("disk тронут: %v", err)
		}
		if _, err := os.Lstat(filepath.Join(dir, "f.txt")); err == nil {
			t.Fatal("f.txt не ушёл в корзину")
		}
		if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("f.txt"), 0o644); err != nil {
			t.Fatal(err) // вернуть для следующего случая
		}
	})
	t.Run("корзины нет", func(t *testing.T) {
		t.Setenv("HOME", "/nonexistent-home-for-ex-test")
		m := press(both(), keyPress('x'), keyPress(tea.KeyEnter))
		want := []string{filepath.Join(dir, "f.txt")}
		if m.confirm != "delete forever?" || len(m.pendRemove) != 1 || m.pendRemove[0] != want[0] {
			t.Fatalf("confirm %q pendRemove %v, want только f.txt", m.confirm, m.pendRemove)
		}
	})
}

// Путь из mountinfo: \040 и подобные — знаки.
func TestUnescapeMount(t *testing.T) {
	for in, want := range map[string]string{
		`/run/media/u/My\040Disk`: "/run/media/u/My Disk",
		`/a\134b`:                 `/a\b`,
		`/plain`:                  "/plain",
		`/tail\04`:                `/tail\04`,
	} {
		if got := unescapeMount(in); got != want {
			t.Errorf("unescapeMount(%q) = %q, want %q", in, got, want)
		}
	}
}

// hasMount: сам путь, вложенная точка — да; соседнее имя с тем же
// началом и ссылка — нет; список не читается — да.
func TestHasMount(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"disk", "disk2", "outer/inner", "My Disk"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(dir, "disk2"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	fakeMounts(t, filepath.Join(dir, "disk2"), filepath.Join(dir, "outer/inner"), filepath.Join(dir, "My Disk"))
	for name, want := range map[string]bool{
		"disk": false, "disk2": true, "outer": true, "My Disk": true, "link": false,
	} {
		if got := hasMount(filepath.Join(dir, name)); got != want {
			t.Errorf("hasMount(%s) = %v, want %v", name, got, want)
		}
	}
	mountsFile = filepath.Join(dir, "no-such-file")
	if !hasMount(filepath.Join(dir, "disk")) {
		t.Error("список не читается — должно быть «да»")
	}
}

// Ошибка действия переживает перечитывание папки по inotify и снимается
// следующей клавишей.
func TestErrorSurvivesReload(t *testing.T) {
	m, _ := filesDir(t, "a.txt")
	m.err = "boom"
	mm, _ := m.Update(dirChangedMsg{})
	m = mm.(model)
	if m.err != "boom" {
		t.Fatalf("inotify стёр ошибку: %q", m.err)
	}
	if !strings.Contains(viewAt(t, m, 80, 18), "boom") {
		t.Fatal("ошибки не видно")
	}
	m = press(m, keyPress(tea.KeyDown))
	if m.err != "" {
		t.Fatalf("клавиша не сняла ошибку: %q", m.err)
	}
}

// Текущую папку удалили: «folder gone», а не «no access»; Enter пишет
// ближайшую существующую папку выше.
func TestDirGone(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	m := newModel(theme.New(), dir, out)
	if err := os.RemoveAll(filepath.Join(root, "a")); err != nil {
		t.Fatal(err)
	}
	mm, _ := m.Update(dirChangedMsg{})
	m = mm.(model)
	if !m.gone || m.noAccess || !strings.Contains(viewAt(t, m, 80, 18), "folder gone") {
		t.Fatalf("gone %v noAccess %v", m.gone, m.noAccess)
	}
	m = press(m, keyPress(tea.KeyEnter))
	if data, _ := os.ReadFile(out); string(data) != root+"\n" {
		t.Fatalf("out %q, want %q", data, root)
	}
}
