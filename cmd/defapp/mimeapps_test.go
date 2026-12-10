package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Нет файла — пустое хранилище; после сохранения файл создан.
func TestStoreMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mimeapps.list")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.entries) != 0 {
		t.Fatalf("absent file must be empty: %v", s.entries)
	}
	s.set("text/plain", "nano.desktop")
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	s2, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(s2.entries) != 1 || s2.entries[0].key != "text/plain" || s2.entries[0].value != "nano.desktop" {
		t.Fatalf("after save: %+v", s2.entries)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "[Default Applications]\ntext/plain=nano.desktop\n" {
		t.Fatalf("file content: %q", data)
	}
}

// Чужие разделы, комментарии и пустые строки при сохранении не трогаются.
func TestStoreSections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mimeapps.list")
	writeTestFile(t, path,
		"[Default Applications]\n"+
			"text/plain=nano.desktop;\n"+
			"\n"+
			"# comment\n"+
			"image/png=imv.desktop\n"+
			"\n"+
			"[Added Associations]\n"+
			"text/plain=firefox.desktop\n")
	s, err := loadStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.entries) != 2 {
		t.Fatalf("entries: %v", s.entries)
	}
	s.set("text/plain", "firefox.desktop") // существующая — заменить
	s.set("x-scheme-handler/http", "firefox.desktop")
	s.remove("image/png")
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	for _, want := range []string{
		"[Default Applications]\n",
		"# comment\n",
		"[Added Associations]\n",
		"x-scheme-handler/http=firefox.desktop\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("file lost %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "imv") || strings.Contains(got, "nano") {
		t.Errorf("changed associations still in file:\n%s", got)
	}
	if n := strings.Count(got, "text/plain=firefox.desktop"); n != 2 {
		t.Errorf("default replaced, added associations untouched, count %d:\n%s", n, got)
	}
	s2, err := loadStore(path)
	if err != nil || len(s2.entries) != 2 {
		t.Fatalf("reload: %v %v", s2, err)
	}
	if s2.entries[0] != (mimeEntry{"text/plain", "firefox.desktop"}) ||
		s2.entries[1] != (mimeEntry{"x-scheme-handler/http", "firefox.desktop"}) {
		t.Fatalf("entries: %+v", s2.entries)
	}
}

// Написание заголовка из файла сохраняется (в спецификации — единственное число).
func TestStoreSingularHeader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mimeapps.list")
	writeTestFile(t, path, "[Default Application]\ntext/plain=nano.desktop\n")
	s, err := loadStore(path)
	if err != nil || len(s.entries) != 1 {
		t.Fatalf("%+v %v", s, err)
	}
	s.set("text/html", "firefox.desktop")
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "[Default Application]\n") || strings.Contains(string(data), "[Default Applications]") {
		t.Errorf("header changed: %q", data)
	}
}

func TestFirstApp(t *testing.T) {
	if got := firstApp("nano.desktop;firefox.desktop;"); got != "nano.desktop" {
		t.Errorf("first: %q", got)
	}
	if got := firstApp(""); got != "" {
		t.Errorf("empty: %q", got)
	}
	if got := firstApp(";;"); got != "" {
		t.Errorf("empty: %q", got)
	}
}

// Перевод через системные таблицы: порядок в globs2, веса, запас mime.types.
func TestMimeMap(t *testing.T) {
	dir := t.TempDir()
	g := filepath.Join(dir, "globs2")
	mt := filepath.Join(dir, "mime.types")
	writeTestFile(t, g,
		"# comment\n"+
			"80:text/html:*.html\n"+
			"80:text/html:*.htm\n"+
			"50:text/plain:*.txt\n"+
			"50:text/plain:*.asc\n"+
			"50:image/jpeg:*.jfif\n"+
			"50:image/jpeg:*.jpg\n"+
			"10:text/low:*.dup\n"+
			"50:text/high:*.dup\n"+
			"50:image/png:*.png\n")
	writeTestFile(t, mt, "# comment\ntext/x-addon  js\napplication/x-fallback  fbk1 fbk2\nimage/jpeg jpg jpeg jfif\n")
	mm := loadMimeMapFrom(g, mt)

	for key, want := range map[string]string{
		"text/html":              "html", // первое расширение в порядке таблицы
		"text/plain":             "txt",
		"text/low":               "dup",
		"text/x-addon":           "js", // из mime.types
		"application/x-fallback": "fbk1",
		"image/jpeg":             "jpg",                   // порядок mime.types, а не globs2 (там первым шёл jfif)
		"x-scheme-handler/http":  "x-scheme-handler/http", // нет расширения — сам ключ
	} {
		if got := mm.toType(key); got != want {
			t.Errorf("toType(%q) = %q, want %q", key, got, want)
		}
	}
	for in, want := range map[string]string{
		"txt":        "text/plain",
		".HTML":      "text/html", // точка и регистр — неважно
		"dup":        "text/high", // решает вес
		"js":         "text/x-addon",
		"fbk2":       "application/x-fallback",
		"markdown":   "markdown",   // неизвестно — как ввели
		"Text/Plain": "text/plain", // строка с «/» — MIME-тип
		"":           "",
	} {
		if got := mm.toMime(in); got != want {
			t.Errorf("toMime(%q) = %q, want %q", in, got, want)
		}
	}
}
