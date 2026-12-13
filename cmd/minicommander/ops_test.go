package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestCopyFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(src, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	var done, total int64
	if err := CopyFile(src, filepath.Join(dir, "b.txt"), func(d, tot int64) { done, total = d, tot }); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "b.txt"))
	if err != nil || string(data) != "hello" {
		t.Fatalf("copy %q err %v", data, err)
	}
	st, err := os.Stat(filepath.Join(dir, "b.txt"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v err %v", st.Mode().Perm(), err)
	}
	if done != 5 || total != 5 {
		t.Fatalf("progress done=%d total=%d, want 5/5", done, total)
	}
}

func TestCopyTree(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "tree")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "f1"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "f2"), []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "dst")
	if err := CopyTree(src, dst, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dst, "sub", "f2"))
	if err != nil || string(data) != "two" {
		t.Fatalf("tree copy: %q err %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(dst, "f1")); err != nil {
		t.Fatalf("f1 missing: %v", err)
	}
	// оригинал цел
	if _, err := os.Stat(filepath.Join(src, "f1")); err != nil {
		t.Fatalf("source damaged: %v", err)
	}
}

func TestMoveSameDir(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(src, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Move(src, filepath.Join(dir, "b.txt"), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(src); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source still there: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "b.txt"))
	if err != nil || string(data) != "x" {
		t.Fatalf("moved %q err %v", data, err)
	}
}

// Междустройства: rename отвечает EXDEV — оригинал удаляется только
// после успешной копии.
func TestMoveCrossDevice(t *testing.T) {
	realRename := renameFn
	t.Cleanup(func() { renameFn = realRename })
	dir := t.TempDir()
	src := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(src, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}

	renameFn = func(string, string) error { return unix.EXDEV }
	if err := Move(src, filepath.Join(dir, "b.txt"), nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "b.txt"))
	if err != nil || string(data) != "data" {
		t.Fatalf("cross-device move: %q err %v", data, err)
	}
	if _, err := os.Lstat(src); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source not removed after cross-device move: %v", err)
	}

	// Ошибка копии — оригинал цел.
	renameFn = func(string, string) error { return unix.EXDEV }
	src2 := filepath.Join(dir, "c.txt")
	if err := os.WriteFile(src2, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	badDst := filepath.Join(dir, "nodir", "c.txt") // папки нет — копия упадёт
	if err := Move(src2, badDst, nil); err == nil {
		t.Fatal("expected error copying to missing dir")
	}
	if data, err := os.ReadFile(src2); err != nil || string(data) != "keep" {
		t.Fatalf("source damaged after failed move: %q err %v", data, err)
	}
}

func TestUniqueName(t *testing.T) {
	dir := t.TempDir()
	if got := UniqueName(dir, "f.txt"); got != "f.txt" {
		t.Fatalf("free name: %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := UniqueName(dir, "f.txt"); got != "f 1.txt" {
		t.Fatalf("first collision: %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "f 1.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := UniqueName(dir, "f.txt"); got != "f 2.txt" {
		t.Fatalf("second collision: %q", got)
	}
	// имя без расширения
	if got := UniqueName(dir, "nofile"); got != "nofile" {
		t.Fatalf("no-ext free: %q", got)
	}
	if err := os.Mkdir(filepath.Join(dir, "nofile"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := UniqueName(dir, "nofile"); got != "nofile 1" {
		t.Fatalf("no-ext collision: %q", got)
	}
}

func TestIsTextFile(t *testing.T) {
	dir := t.TempDir()
	text := filepath.Join(dir, "t.txt")
	if err := os.WriteFile(text, []byte("plain text"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !IsTextFile(text) {
		t.Fatal("text file reported as binary")
	}
	bin := filepath.Join(dir, "b.bin")
	if err := os.WriteFile(bin, []byte{0x01, 0x00, 0x02}, 0o644); err != nil {
		t.Fatal(err)
	}
	if IsTextFile(bin) {
		t.Fatal("binary with NUL reported as text")
	}
	if IsTextFile(filepath.Join(dir, "missing")) {
		t.Fatal("missing file reported as text")
	}
}
