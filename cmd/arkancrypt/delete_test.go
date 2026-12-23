package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestDeleteLeft(t *testing.T) {
	at := time.Now()
	for _, c := range []struct {
		after time.Duration
		want  int
	}{{0, 10}, {time.Millisecond, 10}, {time.Second, 9}, {9500 * time.Millisecond, 1}, {DeleteWait, 0}, {time.Minute, 0}} {
		if got := deleteLeft(at, at.Add(c.after)); got != c.want {
			t.Errorf("after %v: %d, want %d", c.after, got, c.want)
		}
	}
}

// X на delete archive — «delete?» с отсчётом и поле пароля; Enter до конца
// отсчёта ничего не делает, повторное X — просто буква в поле; после
// отсчёта Enter с паролем удаляет. Esc снимает вопрос.
func TestDeleteCountdown(t *testing.T) {
	m := newModel(testPaths(t), udisks{}, nil)
	m.loaded = true
	m.snap = snapshot{exists: true, s: archState{Stage: stMounted, Mount: "/m"}}
	m = key(m, 's', "s")
	m.setSel = setDelete
	if m = key(m, 'x', "x"); m.form != formDelete || m.delAt.IsZero() {
		t.Fatal("x must ask delete? with a password field")
	}
	for _, r := range "pass" {
		m = key(m, r, string(r))
	}
	if m = key(m, tea.KeyEnter, ""); m.working != "" || m.form != formDelete {
		t.Fatal("enter must wait for the countdown")
	}
	if m = key(m, tea.KeyEscape, ""); m.form != formNone || !m.settings {
		t.Fatal("esc must drop the question and keep settings")
	}
	m = key(m, 'x', "x")
	for _, r := range "pass" {
		m = key(m, r, string(r))
	}
	m.delAt = time.Now().Add(-DeleteWait)
	next, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m = next.(model); m.working != "deleting" || m.form != formNone || cmd == nil {
		t.Fatalf("enter after the countdown must delete, working %q", m.working)
	}
}

// Удаление на настоящем файле LUKS: чужой пароль и ключ вместо пароля —
// ничего не удаляется; занято — тоже; иначе файла нет, слоты затёрты, наша
// ссылка ~/Depot убрана, чужая — нет.
func TestDeleteArchive(t *testing.T) {
	f := testLuks(t, "pass")
	p := paths{Data: filepath.Dir(f), Runtime: t.TempDir(), Home: t.TempDir()}
	closed := func() doneMsg { return doneMsg{closing: true} }
	if msg := deleteArchive(p, closed, []byte("wrong")); !errors.Is(msg.err, errWrongPass) {
		t.Fatalf("wrong pass: %v", msg.err)
	}
	key, err := addRecoveryKey(f, []byte("pass"))
	if err != nil {
		t.Fatal(err)
	}
	if msg := deleteArchive(p, closed, key); !errors.Is(msg.err, errKeyAsPass) {
		t.Fatalf("key as pass: %v", msg.err)
	}
	busy := func() doneMsg { return doneMsg{closing: true, s: archState{Stage: stMounted}, err: errBusy} }
	if msg := deleteArchive(p, busy, []byte("pass")); !errors.Is(msg.err, errBusy) {
		t.Fatalf("busy: %v", msg.err)
	}
	if !p.exists() {
		t.Fatal("archive deleted after an error")
	}

	os.Symlink(filepath.Join(p.MountLink(), "depot"), p.Depot())
	if msg := deleteArchive(p, closed, []byte("pass")); msg.err != nil {
		t.Fatal(msg.err)
	}
	if p.exists() {
		t.Error("archive still there")
	}
	if _, err := os.Lstat(p.Depot()); err == nil {
		t.Error("our ~/Depot link left behind")
	}

	os.Mkdir(p.Depot(), 0o700)
	unlinkDepot(p)
	if _, err := os.Stat(p.Depot()); err != nil {
		t.Error("someone else's ~/Depot removed")
	}
}

// cryptsetup erase затирает слоты: файл после него не открыть паролем.
func TestEraseSlots(t *testing.T) {
	f := testLuks(t, "pass")
	if _, err := cryptsetup(nil, nil, "erase", "--batch-mode", f); err != nil {
		t.Fatal(err)
	}
	if _, err := passSlot(f, []byte("pass")); err == nil {
		t.Error("erased header still opens")
	}
	if s, _ := keySlots(f); len(s) != 0 {
		t.Errorf("slots left: %v", s)
	}
}
