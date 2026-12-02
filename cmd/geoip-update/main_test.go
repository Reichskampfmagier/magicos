package main

import (
	"bytes"
	"compress/gzip"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var today = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

func gz(s string) []byte {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	w.Write([]byte(s))
	w.Close()
	return b.Bytes()
}

// server — фальшивый DB-IP: файлы по имени; запросы записываются.
func server(t *testing.T, files map[string][]byte, notModified bool) *[]string {
	t.Helper()
	var asked []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		body, ok := files[r.URL.Path]
		switch {
		case !ok:
			http.NotFound(w, r)
		case notModified && r.Header.Get("If-Modified-Since") != "":
			w.WriteHeader(http.StatusNotModified)
		default:
			w.Write(body)
		}
	}))
	t.Cleanup(s.Close)
	base, now = s.URL+"/", func() time.Time { return today }
	check = func(path string) error {
		b, _ := os.ReadFile(path)
		if string(b) != "good" {
			return errors.New("not good")
		}
		return nil
	}
	return &asked
}

func read(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return "<none>"
	}
	return string(b)
}

func writeOld(t *testing.T, dir string, age time.Duration) {
	t.Helper()
	p := filepath.Join(dir, name)
	os.WriteFile(p, []byte("old"), 0o644)
	os.Chtimes(p, today.Add(-age), today.Add(-age))
}

func TestFirstRun(t *testing.T) {
	server(t, map[string][]byte{"/dbip-country-lite-2026-11.mmdb.gz": gz("good")}, false)
	dir := t.TempDir()
	if err := update(http.DefaultClient, dir); err != nil {
		t.Fatal(err)
	}
	if got := read(t, dir); got != "good" {
		t.Fatalf("db = %q", got)
	}
	st, _ := os.Stat(filepath.Join(dir, name))
	if st.Mode().Perm() != 0o644 {
		t.Errorf("mode %v: map users must read it", st.Mode().Perm())
	}
}

func TestFreshSkipped(t *testing.T) {
	asked := server(t, map[string][]byte{"/dbip-country-lite-2026-11.mmdb.gz": gz("good")}, false)
	dir := t.TempDir()
	writeOld(t, dir, 3*24*time.Hour)
	if err := update(http.DefaultClient, dir); err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 0 || read(t, dir) != "old" {
		t.Errorf("asked %v, db %q: a fresh database must stay untouched", *asked, read(t, dir))
	}
}

// Первое число, файла этого месяца ещё нет — берём прошлый.
func TestPreviousMonth(t *testing.T) {
	asked := server(t, map[string][]byte{"/dbip-country-lite-2026-10.mmdb.gz": gz("good")}, false)
	dir := t.TempDir()
	if err := update(http.DefaultClient, dir); err != nil {
		t.Fatal(err)
	}
	if read(t, dir) != "good" || len(*asked) != 2 {
		t.Errorf("asked %v, db %q", *asked, read(t, dir))
	}
}

// Тот же файл (304) — база та же, но проверка отмечена: следующая через неделю.
func TestNotModified(t *testing.T) {
	server(t, map[string][]byte{"/dbip-country-lite-2026-11.mmdb.gz": gz("good")}, true)
	dir := t.TempDir()
	writeOld(t, dir, 10*24*time.Hour)
	if err := update(http.DefaultClient, dir); err != nil {
		t.Fatal(err)
	}
	st, _ := os.Stat(filepath.Join(dir, name))
	if read(t, dir) != "old" || !st.ModTime().Equal(today) {
		t.Errorf("db %q, checked %v", read(t, dir), st.ModTime())
	}
}

// Битая база не заменяет старую и не оставляет мусора.
func TestBadKeepsOld(t *testing.T) {
	for what, body := range map[string][]byte{"not gzip": []byte("junk"), "bad db": gz("bad")} {
		server(t, map[string][]byte{"/dbip-country-lite-2026-11.mmdb.gz": body}, false)
		dir := t.TempDir()
		writeOld(t, dir, 10*24*time.Hour)
		if err := update(http.DefaultClient, dir); err == nil {
			t.Errorf("%s: no error", what)
		}
		if read(t, dir) != "old" {
			t.Errorf("%s: db %q", what, read(t, dir))
		}
		if ls, _ := os.ReadDir(dir); len(ls) != 1 {
			t.Errorf("%s: left %d files", what, len(ls))
		}
	}
}

func TestNothing(t *testing.T) {
	server(t, nil, false)
	if err := update(http.DefaultClient, t.TempDir()); err == nil {
		t.Error("no error without a database on the server")
	}
}
