package main

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// luksHome — пути, в которых уже лежит маленький настоящий архив.
func luksHome(t *testing.T) paths {
	t.Helper()
	for _, bin := range []string{"tar", "zstd"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip("no " + bin)
		}
	}
	f := testLuks(t, "pass")
	p := testPaths(t)
	os.MkdirAll(p.Home, 0o700)
	os.MkdirAll(p.Data, 0o700)
	if err := os.Rename(f, p.Archive()); err != nil {
		t.Fatal(err)
	}
	old := freeSpace
	freeSpace = func(string) (uint64, error) { return 1 << 50, nil }
	t.Cleanup(func() { freeSpace = old })
	return p
}

// names — что лежит в папке, и скрытое тоже.
func names(dir string) string {
	es, _ := os.ReadDir(dir)
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return strings.Join(out, " ")
}

// Архив — ссылка на другой диск: в бэкапе сам файл, а не ссылка. Права у
// бэкапа и восстановленного архива — только хозяину.
func TestBackupOfLink(t *testing.T) {
	p := luksHome(t)
	far := filepath.Join(t.TempDir(), "far.img")
	os.Rename(p.Archive(), far)
	os.Symlink(far, p.Archive())
	file, err := makeBackup(context.Background(), p, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o600 || names(p.Home) != filepath.Base(file) {
		t.Errorf("mode %v, home: %s", fi.Mode(), names(p.Home))
	}
	os.Remove(p.Archive())
	os.Remove(far)
	if err := restoreBackup(context.Background(), p, file); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(p.Archive())
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 || names(p.Data) != ArchiveName {
		t.Fatalf("%v %v, folder: %s", fi, err, names(p.Data))
	}
	if _, err := passSlot(p.Archive(), []byte("pass")); err != nil {
		t.Errorf("password no longer fits: %v", err)
	}
}

// Отменили — ни бэкапа, ни архива, ни мусора.
func TestBackupCanceled(t *testing.T) {
	p := luksHome(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := makeBackup(ctx, p, time.Now()); !isCanceled(err) || names(p.Home) != "" {
		t.Errorf("backup: %v, home: %q", err, names(p.Home))
	}
	file, err := makeBackup(context.Background(), p, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(p.Archive())
	if err := restoreBackup(ctx, p, file); err == nil || names(p.Data) != "" {
		t.Errorf("restore: %v, folder: %q", err, names(p.Data))
	}
}

// Недописанное убитым arkancrypt убирает следующая работа; чужое — нет.
func TestLeftoversSwept(t *testing.T) {
	p := luksHome(t)
	os.WriteFile(p.Home+"/.arkancrypt-123.part", []byte("half"), 0o600)
	os.WriteFile(p.Home+"/arkancrypt-notes.txt", nil, 0o600)
	os.Mkdir(p.Data+"/"+restorePrefix+"77", 0o700)
	os.WriteFile(p.Data+"/"+restorePrefix+"77/"+ArchiveName, []byte("half"), 0o600)
	os.WriteFile(p.Data+"/"+newPrefix+"20260101-000000", nil, 0o600)
	os.WriteFile(p.Data+"/mine", nil, 0o600)
	file, err := makeBackup(context.Background(), p, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got := names(p.Home); got != filepath.Base(file)+" arkancrypt-notes.txt" {
		t.Errorf("home: %s", got)
	}
	sweep(udisks{}, p)
	if got := names(p.Data); got != ArchiveName+" mine" {
		t.Errorf("folder: %s", got)
	}
}

// Упала вторая команда — первая не ждёт читателя вечно.
func TestPipeBroken(t *testing.T) {
	done := make(chan error, 1)
	go func() {
		done <- pipe(context.Background(), exec.Command("yes"), exec.Command("false"), &bytes.Buffer{})
	}()
	select {
	case err := <-done:
		if err == nil || !strings.HasPrefix(err.Error(), "false") {
			t.Errorf("blames %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("hangs")
	}
}

// packed — «бэкап» с тем, что положит в него fill.
func packed(t *testing.T, fill func(w *tar.Writer)) string {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	fill(w)
	w.Close()
	file := filepath.Join(t.TempDir(), "arkancrypt-x.tar.zst")
	c := exec.Command("zstd", "-q", "-o", file)
	c.Stdin = &b
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	return file
}

// Подложенный или испорченный бэкап архивом не становится, и следа от него
// нет.
func TestRestoreRefuses(t *testing.T) {
	p := luksHome(t)
	good, err := makeBackup(context.Background(), p, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	luks, _ := os.ReadFile(p.Archive())
	os.Remove(p.Archive())
	put := func(name string, kind byte, link string, body []byte) string {
		return packed(t, func(w *tar.Writer) {
			w.WriteHeader(&tar.Header{Name: name, Typeflag: kind, Linkname: link, Size: int64(len(body)), Mode: 0o644})
			w.Write(body)
		})
	}
	secret := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(secret, []byte("mine"), 0o600)
	half := filepath.Join(t.TempDir(), "half.tar.zst")
	b, _ := os.ReadFile(good)
	os.WriteFile(half, b[:len(b)/2], 0o600)
	text := filepath.Join(t.TempDir(), "text.tar.zst")
	os.WriteFile(text, []byte("just text"), 0o600)

	for what, file := range map[string]string{
		"link":         put(ArchiveName, tar.TypeSymlink, secret, nil),
		"other name":   put("other.img", tar.TypeReg, "", luks[:1<<20]),
		"outside":      put("../"+ArchiveName, tar.TypeReg, "", luks[:1<<20]),
		"not LUKS":     put(ArchiveName, tar.TypeReg, "", bytes.Repeat([]byte("x"), 1<<20)),
		"cut in half":  half,
		"not a backup": text,
		"folder":       t.TempDir(),
		"nothing":      p.Home + "/none",
		// Файл, а вторым — ссылка с тем же именем: встала бы на его место.
		"file then link": packed(t, func(w *tar.Writer) {
			w.WriteHeader(&tar.Header{Name: ArchiveName, Typeflag: tar.TypeReg, Size: 1 << 20, Mode: 0o644})
			w.Write(luks[:1<<20])
			w.WriteHeader(&tar.Header{Name: ArchiveName, Typeflag: tar.TypeSymlink, Linkname: secret})
		}),
	} {
		if err := restoreBackup(context.Background(), p, file); err == nil || p.exists() || names(p.Data) != "" {
			t.Errorf("%s: %v, folder: %q", what, err, names(p.Data))
		}
	}
	if b, _ := os.ReadFile(secret); string(b) != "mine" {
		t.Errorf("file behind the link: %q", b)
	}
	if err := restoreBackup(context.Background(), p, good); err != nil {
		t.Errorf("good backup: %v", err)
	}
}

// Место на диске: мало — не начинать; кончается по ходу — остановить.
func TestBackupSpace(t *testing.T) {
	p := luksHome(t)
	file, err := makeBackup(context.Background(), p, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	freeSpace = func(string) (uint64, error) { return 1 << 20, nil }
	if _, err := makeBackup(context.Background(), p, time.Now()); err == nil || !strings.Contains(explain(err), "low space") {
		t.Errorf("backup: %v", err)
	}
	os.Remove(p.Archive())
	if err := restoreBackup(context.Background(), p, file); err == nil || !strings.Contains(explain(err), "low space") || p.exists() {
		t.Errorf("restore: %v", err)
	}
	ctx, stop := guardSpace(context.Background(), p.Data)
	defer stop()
	select {
	case <-ctx.Done():
		if err := context.Cause(ctx); !strings.Contains(explain(err), "low space") {
			t.Errorf("cause: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("full disk not noticed")
	}
}

// Открытый архив не копируется: копия была бы несогласованной.
func TestBackupNeedsClosed(t *testing.T) {
	d, u, p := testDisks(t)
	d.attach(t, p.Archive(), "loop")
	if _, err := backupNow(context.Background(), u, p); !errors.Is(err, errBackupOpen) || names(p.Home) != "" {
		t.Errorf("%v, home: %q", err, names(p.Home))
	}
	if peekLock(p) != "" {
		t.Error("lock is left")
	}
}

// arkancrypt create от начала до конца: поля, слабый пароль — предупреждение,
// архив создан и заперт, ~/Depot ведёт в него.
func TestCreateWindow(t *testing.T) {
	d, u, p := testDisks(t)
	os.Remove(p.Archive())
	m := typeText(newCreateModel(p, u, nil), "short")
	if m, _ = press(m, tea.KeyEnter); m.status != weakNote || m.field != 1 {
		t.Errorf("status %q, field %d", m.status, m.field)
	}
	next, _ := m.Update(tea.PasteMsg{Content: "short\n"})
	m, cmd := press(next.(createModel), tea.KeyEnter)
	if !m.working || cmd == nil || len(m.fields[0].text) != 0 {
		t.Fatalf("working %v, password left %v", m.working, len(m.fields[0].text) != 0)
	}
	next, _ = m.Update(cmd())
	if m = next.(createModel); !m.done || !strings.HasPrefix(m.status, "created") {
		t.Fatalf("done %v, status %q", m.done, m.status)
	}
	to, _ := os.Readlink(p.Depot())
	if d.count() != 0 || names(p.Data) != ArchiveName || to != p.depotTarget() || p.fault() != "" {
		t.Errorf("loops %d, folder %s, depot %s, fault %q", d.count(), names(p.Data), to, p.fault())
	}
}
