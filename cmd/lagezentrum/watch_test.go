package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/sys/unix"
)

// watchModel — дерево базы с наблюдением inotify; сообщения наблюдения —
// в канал.
func watchModel(t *testing.T) (model, chan tea.Msg) {
	t.Helper()
	m := treeModel(t, treeBase(t))
	ch := make(chan tea.Msg, 64)
	w, err := newTreeWatch(m.base, func(msg tea.Msg) { ch <- msg })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	m.watch = w
	m.syncWatch()
	return m, ch
}

// changed — дождаться изменения снаружи и отдать его модели.
func changed(t *testing.T, m model, ch chan tea.Msg) model {
	t.Helper()
	select {
	case msg := <-ch:
		return drive(t, m, msg)
	case <-time.After(2 * time.Second):
		t.Fatal("изменение не пришло")
	}
	return m
}

// quiet — изменений нет.
func quiet(t *testing.T, ch chan tea.Msg, what string) {
	t.Helper()
	select {
	case msg := <-ch:
		t.Errorf("%s: пришло %v", what, msg)
	case <-time.After(3 * Coalesce):
	}
}

// Файл, созданный снаружи, появляется сам — в корне и в раскрытой папке;
// курсор остаётся на своём файле; удалили файл под курсором — курсор на
// его месте. Скрытые имена и свёрнутые папки дерево не дёргают.
func TestTreeWatch(t *testing.T) {
	m, ch := watchModel(t)
	b := m.base
	m = at(t, m, "Б.md")
	os.WriteFile(filepath.Join(b, "аа.md"), nil, 0o600) // встаёт выше курсора
	m = changed(t, m, ch)
	if !slices.Contains(treeText(m), "   аа") || m.tree.cur != "Б.md" {
		t.Fatalf("в корне: курсор %q, %q", m.tree.cur, treeText(m))
	}
	// Раскрытая папка — тоже.
	m = at(t, m, "Папка")
	m = drive(t, m, rightKey)
	if got := m.watch.dirs; len(got) != 2 {
		t.Fatalf("следит за %v", got)
	}
	os.WriteFile(filepath.Join(b, "Папка", "снаружи.md"), nil, 0o600)
	m = changed(t, m, ch)
	if !slices.Contains(treeText(m), "     снаружи") {
		t.Fatalf("в папке: %q", treeText(m))
	}
	// Удалили файл под курсором — курсор на его месте (следующая строка).
	m = at(t, m, "аа.md")
	i := m.tree.index()
	os.Remove(filepath.Join(b, "аа.md"))
	m = changed(t, m, ch)
	if m.tree.index() != i || m.tree.cur != "Б.md" {
		t.Fatalf("курсор после удаления: %q (%d, был %d)", m.tree.cur, m.tree.index(), i)
	}
	// Скрытые имена (служебная папка, временные файлы) — не в счёт.
	os.WriteFile(filepath.Join(b, ".n.123.lagezentrum~"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(b, MarkerDir, "tree.json"), []byte("{}"), 0o600)
	quiet(t, ch, "скрытое")
	// Сохранённая заметка (временный файл переименован в неё) — видно.
	os.Rename(filepath.Join(b, ".n.123.lagezentrum~"), filepath.Join(b, "Б.md"))
	m = changed(t, m, ch)
	// Свернули — за папкой больше не следят.
	m = at(t, m, "Папка")
	m = drive(t, m, leftKey)
	os.WriteFile(filepath.Join(b, "Папка", "ещё.md"), nil, 0o600)
	quiet(t, ch, "свёрнутая")
	// Папку удалили снаружи — она пропала из дерева и из раскрытых.
	m = drive(t, m, rightKey)
	os.RemoveAll(filepath.Join(b, "Папка"))
	m = changed(t, m, ch)
	if m.tree.open["Папка"] || slices.Contains(treeText(m), " ⌄ Папка") {
		t.Fatalf("удалённая папка: %q", treeText(m))
	}
}

// Наблюдение не держит диск: смонтированную папку можно отмонтировать.
// Нужны свои пространства имён (unshare -rm); иначе тест пропускается.
// Запуск: LZ_UMOUNT=1 unshare -rm go test -run TestWatchUnmount .
func TestWatchUnmount(t *testing.T) {
	if os.Getenv("LZ_UMOUNT") == "" {
		t.Skip("только под unshare -rm (LZ_UMOUNT=1)")
	}
	mnt := t.TempDir()
	if err := unix.Mount("none", mnt, "tmpfs", 0, ""); err != nil {
		t.Skip("mount: ", err)
	}
	os.MkdirAll(filepath.Join(mnt, MarkerDir), 0o700)
	os.Mkdir(filepath.Join(mnt, "папка"), 0o700)
	w, err := newTreeWatch(mnt, func(tea.Msg) {})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.set([]string{"", "папка"})
	if err := unix.Unmount(mnt, 0); err != nil {
		t.Fatalf("umount при наблюдении: %v", err)
	}
}
