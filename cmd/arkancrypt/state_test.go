package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/godbus/dbus/v5"

	"magicos/internal/theme"
)

func v(x any) dbus.Variant { return dbus.MakeVariant(x) }

func cstr(s string) []byte { return append([]byte(s), 0) }

// Полусостояния распознаются по объектам udisks2.
func TestFindIn(t *testing.T) {
	const arch = "/home/a/.local/share/arkancrypt/archive.img"
	loop := map[string]map[string]dbus.Variant{
		ifLoop:  {"BackingFile": v(cstr(arch)), "SetupByUID": v(uint32(1000))},
		ifBlock: {"Device": v(cstr("/dev/loop3"))},
	}
	other := map[string]map[string]dbus.Variant{
		ifLoop: {"BackingFile": v(cstr("/other.img")), "SetupByUID": v(uint32(1000))},
	}
	clear := func(mps ...string) map[string]map[string]dbus.Variant {
		var raw [][]byte
		for _, m := range mps {
			raw = append(raw, cstr(m))
		}
		return map[string]map[string]dbus.Variant{
			ifBlock: {"CryptoBackingDevice": v(dbus.ObjectPath("/l/loop3"))},
			ifFS:    {"MountPoints": v(raw)},
		}
	}
	cases := []struct {
		name string
		objs managed
		want stage
	}{
		{"closed", managed{"/l/loop1": other}, stClosed},
		{"loop only", managed{"/l/loop1": other, "/l/loop3": loop}, stLoop},
		{"unlocked", managed{"/l/loop3": loop, "/l/dm0": clear()}, stUnlocked},
		{"mounted", managed{"/l/loop3": loop, "/l/dm0": clear("/run/media/a/arkancrypt")}, stMounted},
	}
	for _, c := range cases {
		s := findIn(c.objs, arch, 1000)
		if s.Stage != c.want {
			t.Errorf("%s: stage %v, want %v", c.name, s.Stage, c.want)
		}
		if c.want == stMounted && s.Mount != "/run/media/a/arkancrypt" {
			t.Errorf("%s: mount %q", c.name, s.Mount)
		}
		if c.want >= stLoop && s.Device != "/dev/loop3" {
			t.Errorf("%s: device %q", c.name, s.Device)
		}
	}
	if s := findIn(managed{"/l/loop3": loop}, arch, 1001); !s.Other {
		t.Error("loop of another user not detected")
	}
}

func TestParseSwaps(t *testing.T) {
	in := `Filename				Type		Size		Used		Priority
/dev/zram0                              partition	8388604		0		100
/dev/sda2                               partition	8388604		0		-2
/swap\040file                           file		1048572		0		-3
`
	safe := func(name, kind string) bool { return strings.HasPrefix(name, "/dev/zram") }
	got := parseSwaps(strings.NewReader(in), safe)
	if len(got) != 2 || got[0] != "/dev/sda2" || got[1] != "/swap file" {
		t.Errorf("got %q", got)
	}
}

// Держатели — как у fuser -m: текущая папка, открытые файлы и файлы,
// отображённые в память.
func TestHolders(t *testing.T) {
	mount := t.TempDir()
	os.WriteFile(filepath.Join(mount, "mapped"), make([]byte, 4096), 0o600)
	os.WriteFile(filepath.Join(mount, "opened"), []byte("x"), 0o600)

	// Чужой процесс с текущей папкой внутри.
	cwd := exec.Command("sleep", "30")
	cwd.Dir = mount
	if err := cwd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cwd.Process.Kill()

	// Отображение в память без открытого дескриптора.
	f, _ := os.Open(filepath.Join(mount, "mapped"))
	mem, err := syscall.Mmap(int(f.Fd()), 0, 4096, syscall.PROT_READ, syscall.MAP_SHARED)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Munmap(mem)

	hs := scanHolders("/proc", mount, -1)
	byPID := map[int]holder{}
	for _, h := range hs {
		byPID[h.PID] = h
	}
	if h, ok := byPID[cwd.Process.Pid]; !ok || h.File != mount || h.Name != "sleep" {
		t.Errorf("cwd holder: %+v %v", h, ok)
	}
	if h, ok := byPID[os.Getpid()]; !ok || h.File != filepath.Join(mount, "mapped") {
		t.Errorf("mmap holder: %+v %v", h, ok)
	}

	// Сам arkancrypt себя не считает.
	for _, h := range scanHolders("/proc", mount, os.Getpid()) {
		if h.PID == os.Getpid() {
			t.Error("self listed")
		}
	}
	// Папка рядом с похожим именем — не внутри.
	if hs := scanHolders("/proc", mount+"x", -1); len(hs) != 0 {
		t.Errorf("prefix match: %+v", hs)
	}
}

func TestOpenFileHolder(t *testing.T) {
	mount := t.TempDir()
	path := filepath.Join(mount, "opened")
	os.WriteFile(path, []byte("x"), 0o600)
	cmd := exec.Command("sleep", "30")
	f, _ := os.Open(path)
	cmd.ExtraFiles = []*os.File{f}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	defer cmd.Process.Kill()
	for _, h := range scanHolders("/proc", mount, os.Getpid()) {
		if h.PID == cmd.Process.Pid && h.File == path {
			return
		}
	}
	t.Error("open file holder not found")
}

// Числа с единицами, ширина не прыгает.
func TestHumanSize(t *testing.T) {
	for _, n := range []uint64{0, 999, 1000, 12_345_678, 5 << 30, 1 << 40} {
		if w := len(humanSize(n)); w != 8 {
			t.Errorf("humanSize(%d) = %q, width %d", n, humanSize(n), w)
		}
	}
}

// Свободное место меряется, порог — 5 ГБ.
func TestFreeSpace(t *testing.T) {
	free, err := freeSpace(t.TempDir())
	if err != nil || free == 0 {
		t.Fatalf("free %d, %v", free, err)
	}
	m := newModel(testPaths(t), udisks{}, nil)
	m.loaded = true
	m.snap = snapshot{exists: true, free: MinFree - 1}
	if st, w := m.view(); st != theme.Active || w != "sealed" {
		t.Errorf("closed & low: %v %q", st, w)
	}
	if _, warns := m.snap.notes(); len(warns) != 1 {
		t.Errorf("low space must warn: %q", warns)
	}
}

func key(m model, code rune, text string) model {
	next, _ := m.Update(tea.KeyPressMsg{Code: code, Text: text})
	return next.(model)
}

// close? снимается любой клавишей, кроме Enter; повторное F ничего не меняет,
// а shift и ctrl сами по себе — не нажатие.
func TestCloseConfirm(t *testing.T) {
	m := newModel(testPaths(t), udisks{}, nil)
	m.loaded = true
	m.snap = snapshot{exists: true, s: archState{Stage: stMounted, Mount: "/m"}}
	m = key(m, 'f', "f")
	if m.confirm != "close" {
		t.Fatal("f did not ask close?")
	}
	m = key(m, 'f', "f")
	if m.confirm != "close" || m.working != "" {
		t.Fatal("second f must change nothing")
	}
	if m = key(m, tea.KeyLeftShift, ""); m.confirm != "close" {
		t.Fatal("shift alone must not drop the question")
	}
	m = key(m, tea.KeyEscape, "")
	if m.confirm != "" || m.quit {
		t.Fatal("esc must only drop the question")
	}
}

// Enter на закрытом — поле пароля; буквы в нём — просто буквы.
func TestPasswordField(t *testing.T) {
	m := newModel(testPaths(t), udisks{}, nil)
	m.loaded = true
	m.snap = snapshot{exists: true, free: MinFree}
	m = key(m, tea.KeyEnter, "")
	if !m.asking {
		t.Fatal("enter did not ask password")
	}
	m = key(m, 'q', "q")
	m = key(m, 'f', "f")
	if m.quit || m.confirm != "" || string(m.pass.text) != "qf" {
		t.Fatalf("letters are not text: quit=%v %q", m.quit, string(m.pass.text))
	}
	// Ввод не отображается.
	if out := ansi.Strip(m.View().Content); strings.Contains(out, "qf") {
		t.Error("password shown")
	}
	m = key(m, tea.KeyEscape, "")
	if m.asking || len(m.pass.text) != 0 {
		t.Error("esc did not drop the field")
	}
}

// Окно рисуется на любой ширине, строки не шире терминала.
func TestViewWidths(t *testing.T) {
	m := newModel(testPaths(t), udisks{}, nil)
	m.loaded = true
	m.snap = snapshot{exists: true, s: archState{Stage: stMounted, Mount: "/run/media/a/arkancrypt"},
		holders: []holder{{PID: 42, Name: "vim", File: "/run/media/a/arkancrypt/depot/notes.txt"}},
		swaps:   []string{"/dev/sda2"}}
	for _, w := range []int{30, 40, 60, 200} {
		m.width = w
		for _, l := range strings.Split(m.View().Content, "\n") {
			if lw := ansi.StringWidth(l); lw > w {
				t.Errorf("width %d: line %d wide: %q", w, lw, ansi.Strip(l))
			}
		}
	}
	out := ansi.Strip(m.View().Content)
	for _, s := range []string{"busy · vim", "health:", "data in archive:", "home free:", "unencrypted swap"} {
		if !strings.Contains(out, s) {
			t.Errorf("view lacks %q", s)
		}
	}
	m.panicView = true
	out = ansi.Strip(m.View().Content)
	for _, s := range []string{"vim 42", "~/Depot/notes.txt"} {
		if !strings.Contains(out, s) {
			t.Errorf("panic view lacks %q", s)
		}
	}
}

// status --json: цвет — имя из Theme.qml, держатели — через ~/Depot,
// предупреждения те же, что в окне.
func TestStatusJSON(t *testing.T) {
	p := testPaths(t)
	sn := snapshot{exists: true, free: MinFree - 1, used: 3 << 30, hasUsed: true,
		s:       archState{Stage: stMounted, Mount: "/m"},
		holders: []holder{{PID: 7, Name: "nvim", File: "/m/depot/a.txt"}},
		swaps:   []string{"/dev/sda2"}}
	out := statusOf(p, sn)
	if out.State != "busy" || out.Word != "busy" || out.Glyph != theme.GlyphBusy {
		t.Errorf("state %+v", out)
	}
	if len(out.Busy) != 1 || out.Busy[0] != "nvim" || !out.Open || out.Health.Word != "unknown" {
		t.Errorf("busy %q open %v health %+v", out.Busy, out.Open, out.Health)
	}
	if len(out.Warnings) != 2 || out.Data != "3.2 GB" {
		t.Errorf("warnings %q data %q", out.Warnings, out.Data)
	}
	if out := statusOf(p, snapshot{exists: true, free: MinFree}); out.State != "active" || out.Word != "sealed" || out.Open {
		t.Errorf("sealed: %+v", out)
	}
	sn.health = health{known: true, errs: map[string]int{"corruption": 2}}
	if h := statusOf(p, sn).Health; h.State != "error" || h.Word != "2 errors" || h.Note != "corruption 2" {
		t.Errorf("health %+v", h)
	}
}

// Окно постоянного размера: строки во всю ширину, рамка замкнута при
// любом содержимом; служба запускает окно этого размера.
func TestWindowFits(t *testing.T) {
	m := newModel(testPaths(t), udisks{}, nil)
	m.loaded, m.window = true, true
	m.width, m.height = WindowCols, WindowRows
	many := make([]holder, 9)
	for i := range many {
		many[i] = holder{PID: 40 + i, Name: []string{"vim", "bash", "libreoffice"}[i%3], File: "/m/depot/notes.txt"}
	}
	for _, sn := range []snapshot{
		{exists: true, free: MinFree},
		{exists: false, free: MinFree},
		{exists: true, free: MinFree, s: archState{Stage: stMounted, Mount: "/m"},
			holders: many, swaps: []string{"/dev/sda2", "/dev/sdb2"}},
	} {
		m.snap = sn
		withKey := m
		withKey.shownKey = []byte("ABCD-EFGH-JKMN-PQRS-TVWX-YZ01-2345-6789")
		choosing := m
		choosing.choosing = true
		for _, f := range []string{"/h/arkancrypt-2026-12-18-0905.tar.zst", "/h/b", "/h/c", "/h/d", "/h/e", "/h/f", "/h/g", "/h/i", "/h/j", "/h/k"} {
			choosing.backups = append(choosing.backups, backup{Path: f, Size: 1 << 30})
		}
		form := key(m, 's', "s")
		if form.settings {
			form.setSel = setPassword
			form = key(form, tea.KeyEnter, "")
		}
		panicked := m
		panicked.panicView, panicked.panicAt = true, time.Now()
		for _, mm := range []model{m, key(m, tea.KeyEnter, ""), key(m, 's', "s"), withKey, choosing, form, panicked} {
			if mm.settings && mm.snap.s.Stage != stMounted {
				t.Error("settings opened on a closed archive")
			}
			mm.status = "files in use"
			lines := strings.Split(mm.View().Content, "\n")
			if len(lines) != WindowRows {
				t.Errorf("%d rows, want %d", len(lines), WindowRows)
			}
			for _, l := range lines {
				if w := ansi.StringWidth(l); w != WindowCols {
					t.Errorf("line %d wide, want %d: %q", w, WindowCols, ansi.Strip(l))
				}
				if strings.Contains(l, "…") && !mm.panicView && !mm.choosing {
					t.Errorf("cut: %q", ansi.Strip(l))
				}
			}
			if !mm.choosing && !strings.Contains(mm.View().Content, "files in use") {
				t.Errorf("status message lost:\n%s", ansi.Strip(mm.View().Content))
			}
		}
	}
	b, err := os.ReadFile("../../dist/systemd/user/" + WindowUnit)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{fmt.Sprintf("initial_window_width=%dc", WindowCols),
		fmt.Sprintf("initial_window_height=%dc", WindowRows), "--class " + AppID} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%s lacks %q", WindowUnit, want)
		}
	}
}

func TestFitNames(t *testing.T) {
	names := []string{"nvim", "bash", "libreoffice"}
	for _, c := range []struct {
		room int
		want string
	}{
		{0, "nvim, bash, libreoffice"},
		{100, "nvim, bash, libreoffice"},
		{12, "nvim +2"},
		{13, "nvim, bash +1"},
		{3, "+3"},
	} {
		if got := fitNames(names, c.room); got != c.want {
			t.Errorf("fitNames(%d) = %q, want %q", c.room, got, c.want)
		}
	}
}
