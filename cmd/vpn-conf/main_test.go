package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"magicos/internal/wg"
)

const (
	keyA = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	keyB = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA="
)

// sandbox — свои /etc/wireguard и /sys/class/net, systemctl — заглушка,
// которая пишет вызовы в sysLog.
var sysLog string

func sandbox(t *testing.T) {
	t.Helper()
	dir, sysNet = t.TempDir(), t.TempDir()
	sysLog = filepath.Join(t.TempDir(), "log")
	stub := filepath.Join(t.TempDir(), "systemctl")
	os.WriteFile(stub, []byte("#!/bin/sh\necho \"$*\" >> "+sysLog+"\n"), 0o755)
	old := systemctl
	systemctl = stub
	t.Cleanup(func() { systemctl = old })
}

func code(err error) int {
	var e *exitErr
	if errors.As(err, &e) {
		return e.code
	}
	if err != nil {
		return exitFailed
	}
	return 0
}

func input(name string) *strings.Reader {
	return strings.NewReader(`{"name":"` + name + `","private_key":"` + keyA + `","address":["10.2.0.2/32"],` +
		`"dns":["10.2.0.1"],"public_key":"` + keyB + `","endpoint":"198.51.100.7:51820","keepalive":25}`)
}

func TestAddListDelete(t *testing.T) {
	sandbox(t)
	if err := run([]string{"add", "nl-124"}, input("nl-124"), nil); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dir, "nl-124.conf"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("file: %v %v", st, err)
	}
	// Второй раз — не перезаписывает.
	if c := code(run([]string{"add", "nl-124"}, input("nl-124"), nil)); c != exitExists {
		t.Errorf("add twice: %d", c)
	}
	// Чужой конфиг рядом — не виден и не удаляется.
	os.WriteFile(filepath.Join(dir, "mine.conf"), []byte("[Interface]\nPrivateKey = "+keyA+"\n[Peer]\n"), 0o600)
	var out bytes.Buffer
	if err := run([]string{"list"}, nil, &out); err != nil || out.String() != "nl-124\t198.51.100.7:51820\n" {
		t.Errorf("list: %q %v", out.String(), err)
	}
	if c := code(run([]string{"delete", "mine"}, nil, nil)); c != exitNotFound {
		t.Errorf("deleted a foreign config: %d", c)
	}
	// Включённое — не удаляется.
	os.Mkdir(filepath.Join(sysNet, "nl-124"), 0o755)
	if c := code(run([]string{"delete", "nl-124"}, nil, nil)); c != exitActive {
		t.Errorf("deleted an active one: %d", c)
	}
	os.Remove(filepath.Join(sysNet, "nl-124"))
	os.Remove(sysLog)
	if err := run([]string{"delete", "nl-124"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(sysLog); strings.TrimSpace(string(b)) != "disable --quiet wg-quick@nl-124.service" {
		t.Errorf("delete must disable only its own unit: %q", b)
	}
	if _, err := os.Stat(filepath.Join(dir, "mine.conf")); err != nil {
		t.Error("foreign config is gone")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".magicos-*")); len(left) != 0 {
		t.Errorf("temp files left: %v", left)
	}
}

func TestAddRejects(t *testing.T) {
	sandbox(t)
	for name, c := range map[string]struct {
		args []string
		in   string
	}{
		"path in name":   {[]string{"add", "../x"}, ""},
		"name mismatch":  {[]string{"add", "a"}, `{"name":"b"}`},
		"unknown field":  {[]string{"add", "a"}, `{"name":"a","post_up":"sh"}`},
		"bad key":        {[]string{"add", "a"}, `{"name":"a","private_key":"x"}`},
		"no args":        {nil, ""},
		"delete outside": {[]string{"delete", "../../etc/passwd"}, ""},
	} {
		if got := code(run(c.args, strings.NewReader(c.in), nil)); got != exitUsage {
			t.Errorf("%s: exit %d", name, got)
		}
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Errorf("files written: %v", ents)
	}
}

// Ссылка вместо конфига — не читается и не удаляется.
func TestSymlink(t *testing.T) {
	sandbox(t)
	target := filepath.Join(t.TempDir(), "x.conf")
	os.WriteFile(target, []byte(wg.Marker+"\n[Interface]\n[Peer]\n"), 0o600)
	os.Symlink(target, filepath.Join(dir, "link.conf"))
	var out bytes.Buffer
	run([]string{"list"}, nil, &out)
	if out.Len() != 0 || code(run([]string{"delete", "link"}, nil, nil)) == 0 {
		t.Error("followed a symlink")
	}
}

// Автозапуск: включается только выбранное подключение MagicOS, у остальных
// своих — снимается; чужие конфиги не трогаются.
func TestAutostart(t *testing.T) {
	sandbox(t)
	log := sysLog

	for _, n := range []string{"nl", "us"} {
		if err := run([]string{"add", n}, input(n), nil); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(dir, "mine.conf"), []byte("[Interface]\n[Peer]\n"), 0o600)
	calls := func() string {
		b, _ := os.ReadFile(log)
		os.Remove(log)
		return strings.TrimSpace(string(b))
	}
	if err := run([]string{"autostart", "us"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := calls(); got != "disable --quiet wg-quick@nl.service\nenable --quiet wg-quick@us.service" {
		t.Errorf("autostart us:\n%s", got)
	}
	if err := run([]string{"autostart", "-"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := calls(); got != "disable --quiet wg-quick@nl.service\ndisable --quiet wg-quick@us.service" {
		t.Errorf("autostart none:\n%s", got)
	}
	for _, bad := range []string{"mine", "nope", "../x"} {
		if run([]string{"autostart", bad}, nil, nil) == nil {
			t.Errorf("autostart %q allowed", bad)
		}
	}
	if got := calls(); got != "" {
		t.Errorf("systemctl called for a foreign config: %s", got)
	}
}
