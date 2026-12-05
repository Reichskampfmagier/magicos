package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeInstaller — скрипт вместо magicos-install: печатает строки, проверяет,
// что файл паролей есть и данные для плагина переданы, и выходит с кодом code.
func fakeInstaller(t *testing.T, ok bool) {
	t.Helper()
	dir := t.TempDir()
	last, code := installOK+".", "0"
	if !ok {
		last, code = "Error: no space left", "1"
	}
	script := "#!/bin/sh\n" +
		"for a; do case $prev in --creds) test -s \"$a\" || exit 3;; esac; prev=$a; done\n" +
		"test -s \"$MAGICOS_EXTRA\" || exit 4\n" +
		"echo 'Formatting /dev/nvme0n1p4'\nprintf '\\033[32mInstalling packages\\033[0m\\n'\n" +
		"echo '" + last + "'\nexit " + code + "\n"
	p := filepath.Join(dir, "magicos-install")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	installCmd, runDir = p, filepath.Join(dir, "run")
}

// run — установка до конца: сообщения от неё — в модель.
func run(t *testing.T, m model) model {
	t.Helper()
	m, cmd := m.startInstall()
	if !m.inst.on {
		t.Fatalf("not started: %q", m.saveErr)
	}
	for !m.inst.done {
		done := make(chan model)
		go func() { mm, _ := m.Update(cmd()); done <- mm.(model) }()
		select {
		case m = <-done:
			cmd = waitInstall(m.inst.ch)
		case <-time.After(5 * time.Second):
			t.Fatal("install hangs")
		}
	}
	return m
}

// Установка: вывод archinstall — справа, файл паролей удалён, клавиши не
// действуют, пока идёт; в конце — перезагрузка или лог.
func TestInstall(t *testing.T) {
	m := layoutModel(t)
	m.user.accounts = []account{{name: "alex", pass: []rune("pw"), admin: true}}

	fakeInstaller(t, true)
	m = run(t, m)
	if !m.inst.ok || m.cursor != itemInstall {
		t.Fatalf("ok %v err %q lines %v", m.inst.ok, m.inst.err, m.inst.lines)
	}
	if _, err := os.Stat(filepath.Join(runDir, "user_credentials.json")); !os.IsNotExist(err) {
		t.Error("creds file must be removed after install")
	}
	fr := frame(m)
	for _, s := range []string{"magicos is installed", "Installing packages", "enter reboot"} {
		if !strings.Contains(fr, s) {
			t.Errorf("frame has no %q:\n%s", s, fr)
		}
	}
	if strings.Contains(fr, "\x1b[32m") {
		t.Error("colors of archinstall must be stripped")
	}

	fakeInstaller(t, false)
	m = layoutModel(t)
	m.user.accounts = []account{{name: "alex", pass: []rune("pw"), admin: true}}
	m = run(t, m)
	if m.inst.ok || !strings.Contains(frame(m), "install.log") {
		t.Errorf("failure:\n%s", frame(m))
	}
	if m2 := press(m, "down"); m2.cursor != itemInstall {
		t.Error("keys must not move away from the install screen")
	}
}
