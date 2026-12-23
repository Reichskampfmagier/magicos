package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Ключ восстановления: 8 групп по 4 знака Crockford base32; набранный как
// угодно (строчными, без дефисов, O вместо 0) — тот же ключ.
func TestRecoveryKeyForm(t *testing.T) {
	k, err := newRecoveryKey()
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^([0-9A-HJKMNP-TV-Z]{4}-){7}[0-9A-HJKMNP-TV-Z]{4}$`).Match(k) {
		t.Fatalf("key %q", k)
	}
	if got := recoveryForm(k); string(got) != string(k) {
		t.Errorf("canonical form changed: %q", got)
	}
	typed := strings.ToLower(strings.ReplaceAll(string(k), "-", " "))
	if got := recoveryForm([]byte(typed)); string(got) != string(k) {
		t.Errorf("typed %q → %q", typed, got)
	}
	if got := recoveryForm([]byte("abcd-efgh-jkmn-pqrs-tvwx-yz0o-iiLL-1234")); string(got) != "ABCD-EFGH-JKMN-PQRS-TVWX-YZ00-1111-1234" {
		t.Errorf("O/I/L: %q", got)
	}
	for _, p := range []string{"hunter2", "correct horse battery staple", "ABCD-EFGH-JKMN-PQRS-TVWX-YZ01-2345-678U"} {
		if looksLikeKey([]byte(p)) {
			t.Errorf("%q looks like a key", p)
		}
	}
}

func TestParseSlots(t *testing.T) {
	s, err := parseSlots(`{"keyslots":{"0":{"type":"luks2"},"3":{"type":"luks2"}},"tokens":{}}`)
	if err != nil || len(s) != 2 {
		t.Fatalf("%v %v", s, err)
	}
	// Слот жетона (FIDO2, TPM) — не наш: его не видно и он не удаляется.
	s, err = parseSlots(`{"keyslots":{"0":{},"1":{},"3":{}},"tokens":{"0":{"type":"systemd-fido2","keyslots":["1"]}}}`)
	if err != nil || len(s) != 2 || s[0] != 0 || s[1] != 3 {
		t.Fatalf("token slot counted: %v %v", s, err)
	}
}

// testLuks — маленький LUKS2 в файле с быстрым pbkdf2 (как настоящий, но
// за миллисекунды). Нет cryptsetup — тест пропускается.
func testLuks(t *testing.T, pass string) string {
	t.Helper()
	if _, err := exec.LookPath("cryptsetup"); err != nil {
		t.Skip("no cryptsetup")
	}
	fast := []string{"--pbkdf", "pbkdf2", "--pbkdf-force-iterations", "1000"}
	oldP, oldK := pbkdfPass, pbkdfKey
	pbkdfPass, pbkdfKey = fast, fast
	t.Cleanup(func() { pbkdfPass, pbkdfKey = oldP, oldK })
	f := filepath.Join(t.TempDir(), ArchiveName)
	if err := os.WriteFile(f, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	os.Truncate(f, 32<<20)
	args := append([]string{"luksFormat", "--type", "luks2", "--batch-mode"}, fast...)
	if _, err := cryptsetup(nil, []byte(pass), append(args, "--key-file=-", f)...); err != nil {
		t.Fatal(err)
	}
	return f
}

// Пароль меняется, старый больше не открывает; ключ добавляется,
// открывает, удаляется; ключ вместо пароля не принимается.
func TestKeysOnFile(t *testing.T) {
	f := testLuks(t, "old pass")
	if err := changePass(f, []byte("wrong"), []byte("new pass")); !errors.Is(err, errWrongPass) {
		t.Fatalf("wrong old: %v", err)
	}
	if err := changePass(f, []byte("old pass"), []byte("new pass")); err != nil {
		t.Fatal(err)
	}
	if _, err := passSlot(f, []byte("old pass")); !errors.Is(err, errWrongPass) {
		t.Fatalf("old pass still opens: %v", err)
	}
	key, err := addRecoveryKey(f, []byte("new pass"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := addRecoveryKey(f, []byte("new pass")); !errors.Is(err, errKeyExists) {
		t.Fatalf("second key: %v", err)
	}
	if _, err := passSlot(f, key); err != nil {
		t.Fatalf("key does not open: %v", err)
	}
	if err := removeRecoveryKey(f, key); !errors.Is(err, errKeyAsPass) {
		t.Fatalf("key as password: %v", err)
	}
	if err := removeRecoveryKey(f, []byte("new pass")); err != nil {
		t.Fatal(err)
	}
	if _, err := passSlot(f, key); !errors.Is(err, errWrongPass) {
		t.Fatalf("removed key still opens: %v", err)
	}
	if _, err := passSlot(f, []byte("new pass")); err != nil {
		t.Fatalf("password lost: %v", err)
	}
	if s, _ := keySlots(f); len(s) != 1 {
		t.Fatalf("slots %v", s)
	}
}

// Бэкап разреженный и маленький; второй в ту же минуту не затирает первый;
// восстановление — только когда архива нет, файл тот же и снова LUKS.
func TestBackupRestore(t *testing.T) {
	// Временная папка теста бывает в tmpfs с малым местом: порог тут не проверяем.
	defer func(f func(string) (uint64, error)) { freeSpace = f }(freeSpace)
	freeSpace = func(string) (uint64, error) { return 1 << 50, nil }
	src := testLuks(t, "pass")
	p := testPaths(t)
	os.MkdirAll(p.Data, 0o700)
	os.MkdirAll(p.Home, 0o700)
	if err := os.Rename(src, p.Archive()); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 18, 9, 5, 0, 0, time.Local)
	b, err := makeBackup(context.Background(), p, now)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(b) != "arkancrypt-2026-12-18-0905.tar.zst" {
		t.Errorf("name %s", b)
	}
	if _, err := makeBackup(context.Background(), p, now); !errors.Is(err, errBackupExists) {
		t.Errorf("same minute: %v", err)
	}
	if bs := listBackups(p); len(bs) != 1 || bs[0].Path != b || bs[0].Size == 0 {
		t.Errorf("list %v", bs)
	}
	if err := restoreBackup(context.Background(), p, b); !errors.Is(err, errExists) {
		t.Errorf("restore over an archive: %v", err)
	}
	orig, _ := os.ReadFile(p.Archive())
	os.Remove(p.Archive())
	if err := restoreBackup(context.Background(), p, b); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p.Archive())
	if string(got) != string(orig) {
		t.Error("restored archive differs")
	}
	if _, err := passSlot(p.Archive(), []byte("pass")); err != nil {
		t.Errorf("restored archive does not open: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(p.Data, ".restore-*")); len(left) != 0 {
		t.Errorf("temp left: %v", left)
	}
	// Не бэкап — отказ, архив не появляется.
	os.Remove(p.Archive())
	junk := filepath.Join(p.Home, "arkancrypt-junk.tar.zst")
	os.WriteFile(junk, []byte("junk"), 0o600)
	if err := restoreBackup(context.Background(), p, junk); err == nil || p.exists() {
		t.Errorf("junk restored: %v", err)
	}
}

// Меню S → password: три поля; пароли не совпали — сообщение, повтор
// стирается; Esc — форма убрана, поля затёрты.
func TestPasswordForm(t *testing.T) {
	m := newModel(testPaths(t), udisks{}, nil)
	m.loaded = true
	m.snap = snapshot{exists: true, s: archState{Stage: stMounted, Mount: "/m"}}
	m = key(m, 's', "s")
	m = key(m, tea.KeyDown, "")
	m = key(m, tea.KeyDown, "")
	m = key(m, tea.KeyEnter, "")
	if m.form != formPass {
		t.Fatal("enter on password did not open the form")
	}
	for _, s := range []string{"a", "enter", "b", "enter", "c", "enter"} {
		if s == "enter" {
			m = key(m, tea.KeyEnter, "")
		} else {
			m = key(m, rune(s[0]), s)
		}
	}
	if m.status != "passwords differ" || len(m.repeat.text) != 0 || m.working != "" {
		t.Fatalf("mismatch: %q working=%q", m.status, m.working)
	}
	m = key(m, tea.KeyEscape, "")
	if m.form != formNone || len(m.old.text)+len(m.pass.text) != 0 || !m.settings {
		t.Fatal("esc must drop the form only")
	}
	// Ключа нет — X ничего не делает; есть — X: поле пароля и «remove key?».
	m.setSel, m.slots = setRecovery, 1
	if m = key(m, 'x', "x"); m.form != formNone {
		t.Fatal("x without a key")
	}
	m.slots = 2
	if m = key(m, 'x', "x"); m.form != formDelKey {
		t.Fatal("x did not ask to remove the key")
	}
}

// B — «backup?» только на закрытом архиве; R — только когда архива нет;
// бэкапов нет — сообщение.
func TestBackupKeys(t *testing.T) {
	m := newModel(testPaths(t), udisks{}, nil)
	m.loaded = true
	m.snap = snapshot{exists: true}
	if m = key(m, 'b', "b"); m.confirm != "backup" {
		t.Fatal("b did not ask backup?")
	}
	if m = key(m, 'x', "x"); m.confirm != "" || m.working != "" {
		t.Fatal("other key must drop the question")
	}
	if m = key(m, 'r', "r"); m.choosing {
		t.Fatal("r with an archive")
	}
	open := m
	open.snap = snapshot{exists: true, s: archState{Stage: stMounted, Mount: "/m"}}
	if key(open, 'b', "b").confirm != "" {
		t.Fatal("b on an open archive")
	}
	none := m
	none.snap = snapshot{}
	if mm := key(none, 'r', "r"); mm.choosing || mm.status != errNoBackups.Error() {
		t.Fatalf("no backups: %q", mm.status)
	}
	os.MkdirAll(none.p.Home, 0o700)
	os.WriteFile(filepath.Join(none.p.Home, "arkancrypt-2026-12-18-0905.tar.zst"), []byte("x"), 0o600)
	if mm := key(none, 'r', "r"); !mm.choosing || len(mm.backups) != 1 {
		t.Fatal("r did not list backups")
	}
}
