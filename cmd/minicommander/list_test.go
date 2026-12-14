package main

import (
	"os"
	"path/filepath"
	"testing"
)

// TestReadEntries — папки всегда первыми, внутри групп порядок байтовый
// по имени (точка раньше заглавных, заглавные раньше строчных), скрытые
// файлы видны, симлинк на папку — папка.
func TestReadEntries(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"Zebra.txt", "apple.txt", ".hidden"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sub, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	got, err := readEntries(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []entry{
		{name: "link", dir: true},
		{name: "sub", dir: true},
		{name: ".hidden", dir: false},
		{name: "Zebra.txt", dir: false},
		{name: "apple.txt", dir: false},
	}
	if len(got) != len(want) {
		t.Fatalf("entries: got %d, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i].name != want[i].name || got[i].dir != want[i].dir {
			t.Fatalf("entry %d: got %+v, want %+v", i, got[i], want[i])
		}
	}
}

// TestReadEntriesNoAccess — папка без прав даёт ошибку, а не пустой
// список. Тесты идут от обычного пользователя: root прошёл бы chmod 000,
// и тогда проверка ничего не доказывает.
func TestReadEntriesNoAccess(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "locked")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sub, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o755) })
	if _, err := readEntries(sub); err == nil {
		t.Fatal("unreadable dir: expected error, got nil")
	}
}

// TestReadEntriesBrokenSymlink — битый симлинк виден как файл,
// ошибки нет.
func TestReadEntriesBrokenSymlink(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink(filepath.Join(dir, "nowhere"), filepath.Join(dir, "dangling")); err != nil {
		t.Fatal(err)
	}
	got, err := readEntries(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].name != "dangling" || got[0].dir {
		t.Fatalf("got %+v", got)
	}
}

// У папки есть дата изменения (для колонки и сортировки), размера нет.
func TestDirMtime(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "d"), 0o755); err != nil {
		t.Fatal(err)
	}
	es, err := readEntries(dir)
	if err != nil || len(es) != 1 {
		t.Fatalf("entries %+v err %v", es, err)
	}
	if es[0].mtime.IsZero() || es[0].size != -1 {
		t.Fatalf("папка: mtime %v size %d", es[0].mtime, es[0].size)
	}
}
