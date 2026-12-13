package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestTrashRoundTrip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	dir := t.TempDir() // тот же диск, что и дом

	f := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(f, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "b"), []byte("tree"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Trash([]string{f, sub}); err != nil {
		t.Fatal(err)
	}
	// оригиналов нет
	if _, err := os.Lstat(f); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file still there: %v", err)
	}
	if _, err := os.Lstat(sub); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dir still there: %v", err)
	}
	// в корзине есть
	tdir, err := TrashDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(os.Getenv("XDG_DATA_HOME"), "Trash")
	if tdir != want {
		t.Fatalf("TrashDir = %q, want %q", tdir, want)
	}
	if _, err := os.Lstat(filepath.Join(tdir, "files", "a.txt")); err != nil {
		t.Fatalf("no files/a.txt in trash: %v", err)
	}
	orig, err := TrashInfo(tdir, "a.txt")
	if err != nil || orig != f {
		t.Fatalf("TrashInfo = %q, %v; want %q", orig, err, f)
	}

	// восстановление
	if err := RestoreFromTrash(tdir, "a.txt"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(f)
	if err != nil || string(data) != "hello" {
		t.Fatalf("restored %q, err %v", data, err)
	}
	st, err := os.Stat(f)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("restored mode %v, err %v", st.Mode().Perm(), err)
	}
	if _, err := os.Lstat(filepath.Join(tdir, "info", "a.txt.trashinfo")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("trashinfo not removed: %v", err)
	}
	if err := RestoreFromTrash(tdir, "sub"); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(sub, "b")); err != nil || string(data) != "tree" {
		t.Fatalf("restored dir: %q, err %v", data, err)
	}
}

func TestTrashNameCollision(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	dirA := t.TempDir()
	dirB := t.TempDir()
	a := filepath.Join(dirA, "same.txt")
	b := filepath.Join(dirB, "same.txt")
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, []byte(p), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Trash([]string{a, b}); err != nil {
		t.Fatal(err)
	}
	tdir, err := TrashDir(dirA)
	if err != nil {
		t.Fatal(err)
	}
	files := filepath.Join(tdir, "files")
	ents, err := os.ReadDir(files)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 2 {
		t.Fatalf("want 2 entries in trash, got %d", len(ents))
	}
	// второе имя — с номером
	if _, err := os.Lstat(filepath.Join(files, "same 1.txt")); err != nil {
		t.Fatalf("no numbered entry: %v", err)
	}
}

func TestTrashRestoreMissingInfo(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	dir := t.TempDir()
	tdir, err := TrashDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tdir, "files"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tdir, "files", "ghost"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RestoreFromTrash(tdir, "ghost"); err == nil {
		t.Fatal("expected error restoring without trashinfo")
	}
}

// Корзина на другом диске: <корень ФС>/.Trash-<uid>. Проверяется на /dev/shm,
// если он есть и действительно на другом устройстве.
func TestTrashOtherDevice(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	shm := "/dev/shm"
	var homeSt, shmSt unix.Stat_t
	if err := unix.Lstat(home, &homeSt); err != nil {
		t.Fatal(err)
	}
	if err := unix.Lstat(shm, &shmSt); err != nil {
		t.Skip("no /dev/shm")
	}
	if homeSt.Dev == shmSt.Dev {
		t.Skip("/dev/shm on same device")
	}
	f := filepath.Join(shm, fmt.Sprintf("ex-trash-test-%d", os.Getpid()))
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Skipf("cannot write /dev/shm: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(f) })
	if _, err := Trash([]string{f}); err != nil {
		t.Fatal(err)
	}
	tdir, err := TrashDir(shm)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(shm, fmt.Sprintf(".Trash-%d", os.Getuid()))
	if tdir != want {
		t.Fatalf("TrashDir = %q, want %q", tdir, want)
	}
	if _, err := os.Lstat(filepath.Join(tdir, "files", fmt.Sprintf("ex-trash-test-%d", os.Getpid()))); err != nil {
		t.Fatalf("not in trash: %v", err)
	}
	// восстановится обратно
	if err := RestoreFromTrash(tdir, fmt.Sprintf("ex-trash-test-%d", os.Getpid())); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(f); err != nil {
		t.Fatalf("not restored: %v", err)
	}
	os.Remove(f)
}
