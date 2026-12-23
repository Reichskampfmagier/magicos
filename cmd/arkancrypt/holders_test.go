package main

import (
	"bufio"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// start запускает программу на время теста; готова — когда напечатала строку.
func start(t *testing.T, c *exec.Cmd) *exec.Cmd {
	t.Helper()
	c.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	if l, err := bufio.NewReader(out).ReadString('\n'); err != nil || strings.TrimSpace(l) != "ready" {
		c.Process.Kill()
		t.Skipf("%s: %q %v", c.Path, l, err)
	}
	return c
}

// hide — программа, которая прячет, что у неё открыто; текущая папка — dir.
func hide(t *testing.T, dir string) *exec.Cmd {
	c := exec.Command(os.Args[0])
	c.Dir, c.Env = dir, append(os.Environ(), hideEnv+"=1")
	return start(t, c)
}

// sandbox — программа в своём дереве папок (как flatpak и контейнеры): папка
// dir там называется /mnt. inside — программа в ней и находится.
func sandbox(t *testing.T, dir string, inside bool) *exec.Cmd {
	cd := "cd /"
	if inside {
		cd = "cd /mnt"
	}
	return start(t, exec.Command("unshare", "--user", "--map-root-user", "--mount", "--propagation", "private",
		"sh", "-c", `mount --bind "$1" /mnt && `+cd+` && echo ready && exec sleep 60`, "sh", dir))
}

func pids(hs []holder) []int {
	var out []int
	for _, h := range hs {
		out = append(out, h.PID)
	}
	return out
}

// deviceOf — номер и имя файловой системы, на которой лежит папка.
func deviceOf(dir string) (m mountLine) {
	for _, l := range readMounts("/proc/self/mountinfo") {
		if inside(dir, l.point) && len(l.point) >= len(m.point) {
			m = l
		}
	}
	return m
}

// Программа в песочнице держит архив под другим именем папки — её видно.
func TestHoldersInSandbox(t *testing.T) {
	dir := t.TempDir()
	in := sandbox(t, dir, true)
	hs := scanDev("/proc", dir, deviceOf(dir).dev, os.Getpid())
	if !slices.Contains(pids(hs), in.Process.Pid) {
		t.Errorf("sandboxed holder not found: %+v", hs)
	}
}

// Программа, которая ждёт соединений в файле внутри архива, держит его, хотя
// среди открытого у неё — только номер сокета.
func TestHoldersSocket(t *testing.T) {
	dir := t.TempDir()
	c := exec.Command(os.Args[0])
	c.Dir, c.Env = "/", append(os.Environ(), listenEnv+"="+dir+"/my socket")
	start(t, c)
	hs := holders(dir)
	if len(hs) != 1 || hs[0].PID != c.Process.Pid || hs[0].File != dir+"/my socket" {
		t.Errorf("holders %+v, want %d", hs, c.Process.Pid)
	}
	if hs := holders(t.TempDir()); len(hs) != 0 {
		t.Errorf("holders of another folder %+v", hs)
	}
}

// Программа, которая прячет свои файлы: держатели её не показывают, но на
// подозрении она есть — если запущена после открытия архива.
func TestHidden(t *testing.T) {
	dir := t.TempDir()
	before := time.Now()
	c := hide(t, dir)
	if hs := holders(dir); len(hs) != 0 {
		t.Fatalf("not hidden: %+v", hs)
	}
	hs := hidden("/proc", before)
	if !slices.Contains(pids(hs), c.Process.Pid) {
		t.Errorf("not found: %+v", hs)
	}
	for _, h := range hs {
		if h.Name == "sway" || h.Name == "(sd-pam)" || h.PID == os.Getppid() {
			t.Errorf("must never be suspected: %+v", h)
		}
	}
	if hs := hidden("/proc", time.Now().Add(time.Minute)); slices.Contains(pids(hs), c.Process.Pid) {
		t.Error("started before the archive was opened, still suspected")
	}
	if hs := hidden("/proc", time.Time{}); hs != nil {
		t.Errorf("opening time unknown, still suspected: %+v", hs)
	}
}

// Архив смонтирован ещё и в чужом дереве папок: его видно по имени устройства.
func TestPinners(t *testing.T) {
	dir := t.TempDir()
	c := sandbox(t, dir, false)
	hs := pinners("/proc", []string{deviceOf(dir).source})
	if got := pids(hs); !slices.Contains(got, c.Process.Pid) || slices.Contains(got, os.Getpid()) {
		t.Errorf("pinners %+v", hs)
	}
	if hs := pinners("/proc", nil); len(hs) != 0 {
		t.Errorf("no names, still found: %+v", hs)
	}
}

func TestStartedAt(t *testing.T) {
	c := exec.Command("sleep", "60")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { c.Process.Kill(); c.Wait() }()
	if d := time.Since(startedAt("/proc/" + itoa(c.Process.Pid))); d < -time.Second || d > 5*time.Second {
		t.Errorf("started %v ago", d)
	}
}
