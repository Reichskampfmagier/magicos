package main

import (
	"os"
	"path/filepath"
	"testing"
)

// Имена файлов — как у iwd (man iwd.network, NAMING); путь не выходит
// из каталога, что бы ни было в имени.
func TestFileName(t *testing.T) {
	for in, want := range map[string]string{
		"home-5g":        "home-5g",
		"oreshnik letit": "oreshnik letit",
		"Кафе!":          "=d09ad0b0d184d0b521",
		"../etc/shadow":  "=2e2e2f6574632f736861646f77",
		"a/b":            "=612f62",
		".":              "=2e",
	} {
		if got := fileName(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestParse(t *testing.T) {
	for _, c := range []struct {
		file, pass string
		psk        bool
	}{
		{"[Security]\nPassphrase=hunter22\nPreSharedKey=abcd\n", "hunter22", true},
		{"[Security]\nPreSharedKey=0123abcd\n", "", true},
		{"[Settings]\nPassphrase=nope\n[Security]\nPassphrase = x y;z=1\n", "x y;z=1", false},
		{"[Security]\nPassphrase=\\sspace\\\\back\\ttab\n", " space\\back\ttab", false},
		{"# comment\n[Security]\r\nPassphrase=crlf\r\n", "crlf", false},
		{"[Settings]\nAutoConnect=true\n", "", false},
	} {
		pass, psk := parse([]byte(c.file))
		if pass != c.pass || psk != c.psk {
			t.Errorf("%q: %q %v, want %q %v", c.file, pass, psk, c.pass, c.psk)
		}
	}
}

// По символической ссылке не идём, читаем только обычный файл.
func TestReadNoSymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real.psk")
	os.WriteFile(real, []byte("[Security]\nPassphrase=x\n"), 0o600)
	link := filepath.Join(dir, "link.psk")
	os.Symlink(real, link)
	if _, err := read(real); err != nil {
		t.Fatal(err)
	}
	if _, err := read(link); err == nil {
		t.Fatal("followed a symlink")
	}
	if _, err := read(dir); err == nil {
		t.Fatal("read a directory")
	}
}
