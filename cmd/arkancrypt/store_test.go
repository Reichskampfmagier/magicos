package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func testPaths(t *testing.T) paths {
	d := t.TempDir()
	return paths{
		Data:    filepath.Join(d, "share", "arkancrypt"),
		Runtime: filepath.Join(d, "run", "arkancrypt"),
		Home:    filepath.Join(d, "home"),
	}
}

func TestNewArchiveSparse(t *testing.T) {
	p := testPaths(t)
	if _, err := prepareData(p.Data); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(p.Data); st.Mode().Perm() != 0o700 {
		t.Errorf("data dir mode %v, want 0700", st.Mode().Perm())
	}
	f, err := newArchive(p.Archive())
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	st, _ := os.Stat(p.Archive())
	if st.Size() != Nominal {
		t.Errorf("size %d, want %d", st.Size(), Nominal)
	}
	if used := st.Sys().(*syscall.Stat_t).Blocks * 512; used > 1<<20 {
		t.Errorf("sparse file uses %d bytes on disk", used)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("archive mode %v, want 0600", st.Mode().Perm())
	}
}

// create никогда не перезаписывает существующий архив.
func TestNewArchiveRefusesExisting(t *testing.T) {
	p := testPaths(t)
	prepareData(p.Data)
	if err := os.WriteFile(p.Archive(), []byte("old data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !p.exists() {
		t.Fatal("exists() = false for existing archive")
	}
	if _, err := newArchive(p.Archive()); !errors.Is(err, errExists) {
		t.Fatalf("err = %v, want errExists", err)
	}
	if b, _ := os.ReadFile(p.Archive()); string(b) != "old data" {
		t.Errorf("archive changed: %q", b)
	}
}

func TestLockState(t *testing.T) {
	p := testPaths(t)
	a, err := lockState(p, "opening")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lockState(p, "opening"); err == nil {
		t.Fatal("second lock succeeded")
	}
	a.Close()
	b, err := lockState(p, "opening")
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	b.Close()
}

func TestLinks(t *testing.T) {
	p := testPaths(t)
	os.MkdirAll(p.Home, 0o755)
	mnt1, mnt2 := t.TempDir(), t.TempDir()
	os.Mkdir(filepath.Join(mnt2, "depot"), 0o755)
	os.WriteFile(filepath.Join(mnt2, "depot", "f"), []byte("x"), 0o600)

	if err := linkDepot(p); err != nil {
		t.Fatal(err)
	}
	if err := linkDepot(p); err != nil { // повторно — ничего не меняет
		t.Fatal(err)
	}
	// Архив закрыт: ссылка ведёт в никуда.
	if _, err := os.Stat(p.Depot()); err == nil {
		t.Error("~/Depot resolves while archive is closed")
	}
	if err := linkMount(p, mnt1); err != nil {
		t.Fatal(err)
	}
	if err := linkMount(p, mnt2); err != nil { // новое открытие — новая точка
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(p.Depot(), "f")); err != nil || string(b) != "x" {
		t.Errorf("~/Depot/f = %q, %v", b, err)
	}
}

// Чужие ~/Depot (папка или другая ссылка) не трогаем.
func TestDepotTaken(t *testing.T) {
	p := testPaths(t)
	os.MkdirAll(filepath.Join(p.Home, "Depot"), 0o755)
	if err := linkDepot(p); !errors.Is(err, errDepotTaken) {
		t.Errorf("dir: err = %v", err)
	}
	q := testPaths(t)
	os.MkdirAll(q.Home, 0o755)
	os.Symlink("/elsewhere", q.Depot())
	if err := linkDepot(q); !errors.Is(err, errDepotTaken) {
		t.Errorf("symlink: err = %v", err)
	}
	if cur, _ := os.Readlink(q.Depot()); cur != "/elsewhere" {
		t.Errorf("symlink changed to %q", cur)
	}
}
