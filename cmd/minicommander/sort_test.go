package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// sortEntries: папки всегда первыми; внутри групп — по key; asc/desc.
func TestSortEntries(t *testing.T) {
	now := time.Now()
	e := []entry{
		{name: "b.txt", dir: false, size: 20, mtime: now.Add(-2 * time.Hour)},
		{name: "a.txt", dir: false, size: 50, mtime: now.Add(-1 * time.Hour)},
		{name: "zdir", dir: true, size: -1, mtime: now.Add(-3 * time.Hour)},
		{name: "adir", dir: true, size: -1, mtime: now.Add(-4 * time.Hour)},
	}

	// name, asc
	got := sortEntries(e, "name", true)
	if got[0].name != "adir" || got[1].name != "zdir" || got[2].name != "a.txt" || got[3].name != "b.txt" {
		t.Fatalf("name asc: %+v", got)
	}
	// name, desc — папки первыми, но внутри обратный порядок
	got = sortEntries(e, "name", false)
	if got[0].name != "zdir" || got[1].name != "adir" || got[2].name != "b.txt" || got[3].name != "a.txt" {
		t.Fatalf("name desc: %+v", got)
	}
	// size, asc — по размеру файла (папки первыми, между собой по имени)
	got = sortEntries(e, "size", true)
	if got[2].name != "b.txt" || got[3].name != "a.txt" {
		t.Fatalf("size asc: %+v", got)
	}
	// mtime, desc — свежие файлы первыми
	got = sortEntries(e, "mtime", false)
	if got[2].name != "a.txt" || got[3].name != "b.txt" {
		t.Fatalf("mtime desc: %+v", got)
	}
	// пустой список — не паникует
	if got := sortEntries(nil, "name", true); len(got) != 0 {
		t.Fatalf("empty: %+v", got)
	}
}

// fmtDate: моложе двух дней — относительное («3 h ago»), старше — день.месяц.год.
func TestFmtDate(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		d    time.Time
		want string
	}{
		{now.Add(-30 * time.Minute), "30 m ago"},
		{now.Add(-3 * time.Hour), "3 h ago"},
		{now.Add(-48 * time.Hour), "2 d ago"},
		{now.Add(-48 * time.Hour), "2 d ago"},
		{now.AddDate(0, 0, -365), "12.12.2025"},
	}
	for _, c := range cases {
		if got := fmtDate(c.d, now); got != c.want {
			t.Fatalf("fmtDate(%v) = %q, want %q", c.d, got, c.want)
		}
	}
}

// statEntry: размер и время файла; папка — size -1 (прочерк).
func TestStatEntry(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(f, []byte("12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := entry{name: "file.txt"}
	if err := statEntry(f, &e); err != nil {
		t.Fatal(err)
	}
	if e.size != 5 {
		t.Fatalf("size %d", e.size)
	}
	if e.mtime.IsZero() {
		t.Fatal("mtime zero")
	}
	// папка
	d := filepath.Join(dir, "sub")
	if err := os.Mkdir(d, 0o755); err != nil {
		t.Fatal(err)
	}
	e2 := entry{name: "sub", dir: true}
	if err := statEntry(d, &e2); err != nil {
		t.Fatal(err)
	}
	if e2.size != -1 {
		t.Fatalf("dir size %d", e2.size)
	}
	// отсутствующий файл — ошибка
	e3 := entry{name: "nope"}
	if err := statEntry(filepath.Join(dir, "nope"), &e3); err == nil {
		t.Fatal("expected error for missing file")
	}
}

// Размер в колонке округлён: байты до килобайта, дальше K/M/G по 1024,
// меньше 10 — с одним знаком после точки.
func TestFmtSize(t *testing.T) {
	for _, tc := range []struct {
		n    int64
		want string
	}{
		{0, "0"}, {512, "512"}, {1023, "1023"}, {1024, "1.0K"}, {1536, "1.5K"},
		{34 * 1024, "34K"}, {5 << 20, "5.0M"}, {120 << 20, "120M"}, {3 << 30, "3.0G"},
	} {
		if got := fmtSize(tc.n); got != tc.want {
			t.Errorf("fmtSize(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}
