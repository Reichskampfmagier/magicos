package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func cmds(steps []prepStep) string {
	var out []string
	for _, s := range steps {
		l := s.String()
		if s.stdin != "" {
			l += " <<< " + strings.TrimSpace(s.stdin)
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// Сжать ntfs: проверка, файловая система, потом раздел — в секторах диска.
func TestPrepShrinkNTFS(t *testing.T) {
	d := testDisks(t)[0]
	s := d.segs[1]
	s.partn = 2
	steps, err := resizeSteps(d, s, resizeOp{200 << 30, 120 << 30})
	if err != nil {
		t.Fatal(err)
	}
	want := `ntfsresize --no-progress-bar -s 128849018880 -n /dev/nvme0n1p2
ntfsresize --no-progress-bar -s 128849018880 /dev/nvme0n1p2 <<< y
sfdisk --no-reread -N 2 /dev/nvme0n1 <<< ,251658240
partx -u /dev/nvme0n1
udevadm settle`
	if got := cmds(steps); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// Расширить ext4: сначала раздел (4K-секторы), потом проверка и вся
// файловая система.
func TestPrepGrowExt4(t *testing.T) {
	d := disk{path: "/dev/sda", logSec: 4096}
	s := segment{kind: segPart, name: "sda3", path: "/dev/sda3", fs: "ext4", partn: 3}
	steps, err := resizeSteps(d, s, resizeOp{100 << 30, 150 << 30})
	if err != nil {
		t.Fatal(err)
	}
	want := `sfdisk --no-reread -N 3 /dev/sda <<< ,39321600
partx -u /dev/sda
udevadm settle
e2fsck -f -p /dev/sda3
resize2fs /dev/sda3`
	if got := cmds(steps); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if steps[3].okMax != 1 {
		t.Error("e2fsck: exit 1 (fixed) must be ok")
	}
}

// Сжать btrfs: подключить, сжать, отключить, потом раздел.
func TestPrepShrinkBtrfs(t *testing.T) {
	d := disk{path: "/dev/sdb", logSec: 512}
	s := segment{kind: segPart, name: "sdb1", path: "/dev/sdb1", fs: "btrfs", partn: 1}
	steps, _ := resizeSteps(d, s, resizeOp{100 << 30, 40 << 30})
	got := cmds(steps)
	for _, w := range []string{"mount -t btrfs /dev/sdb1 " + prepMount, "btrfs filesystem resize 42949672960 " + prepMount,
		"umount " + prepMount, "sfdisk --no-reread -N 1 /dev/sdb <<< ,83886080"} {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in\n%s", w, got)
		}
	}
	if strings.Index(got, "umount") > strings.Index(got, "sfdisk") {
		t.Errorf("partition before filesystem:\n%s", got)
	}
}

// Без номера раздела — ошибка, ничего не делается.
func TestPrepNoPartN(t *testing.T) {
	d := testDisks(t)[0]
	if _, err := resizeSteps(d, d.segs[1], resizeOp{200 << 30, 120 << 30}); err == nil {
		t.Error("partn 0 must fail")
	}
}

// fakePrep — команды подготовки не запускаются, а записываются; fail —
// какая «не выходит» (код 1).
func fakePrep(t *testing.T, fail string) *[]string {
	var ran []string
	old := prepCommand
	prepCommand = func(name string, args ...string) *exec.Cmd {
		ran = append(ran, name)
		if name == fail {
			return exec.Command("sh", "-c", "echo boom; exit 1")
		}
		return exec.Command("true")
	}
	t.Cleanup(func() { prepCommand = old })
	return &ran
}

// Установка с пометкой размера: сначала подготовка, потом archinstall.
// Подготовка не вышла — archinstall не запускается, пароли удалены, лог —
// подготовки.
func TestInstallPrep(t *testing.T) {
	m := layoutModel(t)
	m.user.accounts = []account{{name: "alex", pass: []rune("pw"), admin: true}}
	d := &m.space.disks[0]
	d.segs[1].partn = 2
	m.space.resized = map[string]resizeOp{d.segs[1].path: {d.segs[1].size(), 100 << 30}}

	fakeInstaller(t, true)
	ran := fakePrep(t, "")
	m = run(t, m)
	if !m.inst.ok || len(*ran) != 5 || (*ran)[0] != "ntfsresize" {
		t.Fatalf("ok %v err %q ran %v", m.inst.ok, m.inst.err, *ran)
	}

	fakeInstaller(t, true)
	ran = fakePrep(t, "sfdisk")
	m.inst = installRun{}
	m = run(t, m)
	if m.inst.ok || !strings.Contains(m.inst.err, "preparing the disk failed: sfdisk") || m.inst.log != filepath.Join(runDir, prepLogName) {
		t.Fatalf("err %q log %q", m.inst.err, m.inst.log)
	}
	if len(*ran) != 3 {
		t.Errorf("went on after failure: %v", *ran)
	}
	if b, _ := os.ReadFile(m.inst.log); !strings.Contains(string(b), "boom") {
		t.Errorf("prep log: %q", b)
	}
	if _, err := os.Stat(filepath.Join(runDir, "user_credentials.json")); !os.IsNotExist(err) {
		t.Error("credentials left on disk")
	}
	if strings.Contains(strings.Join(m.inst.lines, "\n"), "Installing packages") {
		t.Error("archinstall ran after a failed preparation")
	}
}

// BIOS, диск GPT рядом с другими: перед archinstall — bios_grub в первом
// МиБ места под Linux, разделы archinstall — сразу за ним.
func TestPrepBiosGrub(t *testing.T) {
	uefi, uefiOff = func() bool { return false }, true
	defer func() { uefiOff = false }()
	m := diskModel(t)
	m.space.disks[0].table = "gpt"
	m = press(press(to(t, m, "free 49G"), "f"), "enter")
	m = press(m, "right")
	steps, err := m.prepSteps()
	if err != nil {
		t.Fatal(err)
	}
	r := m.space.linux
	start := (r.start + mib - 1) / mib * mib
	want := "sfdisk --no-reread --append /dev/nvme0n1 <<< start=" + strconv.FormatUint(start/512, 10) +
		", size=2048, type=21686148-6449-6E6F-744E-656564454649"
	if got := cmds(steps); !strings.HasPrefix(got, want) {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	cfg, _ := m.installConfig()
	_, create, _ := parts(t, cfg)
	if mibOf(create[0], "start") != int64(start/mib)+1 {
		t.Errorf("first partition at %d MiB, bios_grub at %d", mibOf(create[0], "start"), start/mib)
	}
	if !strings.Contains(string(cfg), `"Grub"`) {
		t.Error("bios: grub")
	}

	// Есть уже свой bios_grub — не создаётся.
	m.space.disks[0].segs[0].biosBoot = true
	if steps, _ := m.prepSteps(); len(steps) != 0 {
		t.Errorf("bios_grub exists: %s", cmds(steps))
	}
}
