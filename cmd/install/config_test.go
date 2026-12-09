package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// parts — разделы из файла настроек: создаваемые и удаляемые.
func parts(t *testing.T, cfg []byte) (dev map[string]any, create, del []map[string]any) {
	t.Helper()
	var c map[string]any
	if err := json.Unmarshal(cfg, &c); err != nil {
		t.Fatal(err)
	}
	dc := c["disk_config"].(map[string]any)
	dev = dc["device_modifications"].([]any)[0].(map[string]any)
	for _, p := range dev["partitions"].([]any) {
		p := p.(map[string]any)
		switch p["status"] {
		case "create":
			create = append(create, p)
		case "delete":
			del = append(del, p)
		}
	}
	return dev, create, del
}

func mibOf(p map[string]any, k string) int64 {
	return int64(p[k].(map[string]any)["value"].(float64))
}

// Место рядом с Windows: удалённый раздел — delete, новые — подряд в месте
// под Linux, целыми МиБ, без выхода за его края; ESP Windows — общий
// (/efi, как есть), /boot — XBOOTLDR рядом с ним; шифрование —
// / и /home; пароли — в своём файле, у администратора sudo.
func TestConfig(t *testing.T) {
	m := layoutModel(t)
	m.user.accounts = []account{{name: "alex", pass: []rune("Secret 1"), admin: true}, {name: "kid", pass: []rune("x")}}
	m.layout.crypt, m.layout.pass = true, [2][]rune{[]rune("disk pass"), []rune("disk pass")}
	m.zone = "Europe/Kyiv"

	cfg, err := m.installConfig()
	if err != nil {
		t.Fatal(err)
	}
	dev, create, del := parts(t, cfg)
	if dev["device"] != "/dev/nvme0n1" || dev["wipe"] != false {
		t.Errorf("device %v wipe %v", dev["device"], dev["wipe"])
	}
	if len(del) != 1 || *ptr(del[0]["dev_path"].(string)) != "/dev/nvme0n1p2" {
		t.Errorf("delete %v", del)
	}
	r := m.space.linux
	pos := int64((r.start + mib - 1) / mib)
	var names []string
	for _, p := range create {
		names = append(names, p["obj_id"].(string))
		if mibOf(p, "start") != pos {
			t.Errorf("%s starts at %d, want %d", p["obj_id"], mibOf(p, "start"), pos)
		}
		pos += mibOf(p, "size")
	}
	if pos > int64(r.end/mib) {
		t.Errorf("partitions end at %d MiB, region ends at %d", pos, r.end/mib)
	}
	if strings.Join(names, " ") != "boot root home swap" {
		t.Errorf("partitions %v", names)
	}
	if create[0]["fs_type"] != "fat32" || !strings.Contains(string(cfg), `"bls_boot"`) || !strings.Contains(string(cfg), `"Systemd-boot"`) {
		t.Error("uefi dual boot: /boot must be a fat32 XBOOTLDR with systemd-boot")
	}
	var esp map[string]any
	for _, p := range dev["partitions"].([]any) {
		if p := p.(map[string]any); p["status"] == "existing" {
			esp = p
		}
	}
	if esp == nil || esp["dev_path"] != "/dev/nvme0n1p1" || esp["mountpoint"] != "/efi" || len(esp["flags"].([]any)) != 1 {
		t.Errorf("shared esp %v", esp)
	}
	for _, s := range []string{`"encryption_type": "luks"`, `"timezone": "Europe/Kyiv"`, `"kernels"`, `"enabled": true`} {
		if !strings.Contains(string(cfg), s) {
			t.Errorf("config has no %s", s)
		}
	}
	if strings.Contains(string(cfg), "Secret") || strings.Contains(string(cfg), "disk pass") {
		t.Error("passwords in the config file")
	}

	creds, _ := m.installCreds(false)
	for _, s := range []string{`"!password": "Secret 1"`, `"sudo": true`, `"username": "kid"`, `"encryption_password": "disk pass"`} {
		if !strings.Contains(string(creds), s) {
			t.Errorf("creds have no %s:\n%s", s, creds)
		}
	}
	if masked, _ := m.installCreds(true); strings.Contains(string(masked), "Secret") {
		t.Error("masked creds show the password")
	}

	// --dry-run: файлы — на диск, только себе.
	dryDir = t.TempDir()
	m.dry = true
	if dir, e := m.saveConfig(); e != "" || dir != dryDir {
		t.Fatalf("save: %q %q", dir, e)
	}
	st, err := os.Stat(filepath.Join(dryDir, "user_credentials.json"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("creds file: %v %v", err, st)
	}

	extra, _ := m.installExtra()
	if !strings.Contains(string(extra), `xkb_layout \"us\"`) || !strings.Contains(string(extra), `"swap_crypt": true`) || !strings.Contains(string(extra), ".config/magicos/layout.conf") {
		t.Errorf("extra:\n%s", extra)
	}
	if _, err := os.Stat(filepath.Join(dryDir, extraName)); err != nil {
		t.Error(err)
	}

	// btrfs: один раздел с подтомами, снимки snapper.
	m.layout.setFS(fsBtrfs)
	cfg, _ = m.installConfig()
	_, create, _ = parts(t, cfg)
	if len(create) != 3 || create[1]["fs_type"] != "btrfs" || !strings.Contains(string(cfg), `"@home"`) || !strings.Contains(string(cfg), "Snapper") {
		t.Errorf("btrfs: %d partitions\n%s", len(create), cfg)
	}
}

// Без UEFI: весь диск заново (MBR у archinstall — не больше трёх
// разделов), /boot — ext4, GRUB, swap — только zram.
func TestConfigBIOS(t *testing.T) {
	uefi, uefiOff = func() bool { return false }, true
	defer func() { uefiOff = false }()
	ramMiB = func() int64 { return 16 * gib }
	m := diskModel(t)
	m = press(press(to(t, m, "sda"), "f"), "enter")
	m = press(m, "right")
	cfg, _ := m.installConfig()
	dev, create, del := parts(t, cfg)
	if dev["wipe"] != true || len(del) != 0 || len(create) > 3 {
		t.Fatalf("bios: wipe %v, %d deleted, %d created", dev["wipe"], len(del), len(create))
	}
	if create[0]["fs_type"] != "ext4" || !strings.Contains(string(cfg), `"Grub"`) || strings.Contains(string(cfg), "linux-home") || strings.Contains(string(cfg), `"esp"`) {
		t.Errorf("bios boot:\n%s", cfg)
	}
}

// UEFI: ESP только на другом диске — свой ESP и GRUB с os-prober, с
// записью в прошивке; ESP нет нигде — свой ESP и systemd-boot.
func TestConfigUEFIOtherDisk(t *testing.T) {
	m := diskModel(t)
	m = press(press(to(t, m, "sda"), "f"), "enter")
	m = press(m, "right")
	cfg, _ := m.installConfig()
	_, create, _ := parts(t, cfg)
	if create[0]["fs_type"] != "fat32" || create[0]["mountpoint"] != "/boot" || !strings.Contains(string(cfg), `"Grub"`) ||
		!strings.Contains(string(cfg), `"removable": false`) || strings.Contains(string(cfg), `"existing"`) {
		t.Errorf("esp on another disk:\n%s", cfg)
	}
	if extra, _ := m.installExtra(); !strings.Contains(string(extra), `"os_prober": true`) {
		t.Errorf("extra:\n%s", extra)
	}

	m.space.disks[0].segs[0].esp = false // ESP нет нигде
	cfg, _ = m.installConfig()
	if !strings.Contains(string(cfg), `"Systemd-boot"`) || !strings.Contains(string(cfg), `"esp"`) {
		t.Errorf("no esp anywhere:\n%s", cfg)
	}
}

// BIOS, старая таблица MBR рядом с Windows: / один на всё. Одно свободное
// место в таблице — /boot внутри / (флаг boot у корня), шифровать нельзя;
// два — свой /boot, шифровать можно. Логические разделы — нельзя.
func TestConfigMBR(t *testing.T) {
	uefi, uefiOff = func() bool { return false }, true
	defer func() { uefiOff = false }()
	ramMiB = func() int64 { return 16 * gib }
	m := diskModel(t)
	m.space.disks[0].table = "dos" // p1, p2, свободно, p3, свободно: занято три места из четырёх
	m = press(press(to(t, m, "free 49G"), "f"), "enter")
	m = press(m, "right")
	l := m.layout
	if !l.compact || !l.bootless || l.size[partRoot] != 0 || l.total != int64((l.region.end-l.region.start)>>20) {
		t.Fatalf("one slot: compact %v bootless %v sizes %v total %d", l.compact, l.bootless, l.size, l.total)
	}
	if fr := frame(m); !strings.Contains(fr, "inside /") || !strings.Contains(fr, "shares /home (msdos table)") {
		t.Errorf("frame:\n%s", fr)
	}
	m.layout.row = rowCrypt
	m = press(m, "enter")
	if m.layout.crypt || !strings.Contains(m.layout.msg, "one free slot") {
		t.Errorf("crypt with one slot: %v %q", m.layout.crypt, m.layout.msg)
	}
	cfg, _ := m.installConfig()
	_, create, _ := parts(t, cfg)
	if len(create) != 1 || create[0]["mountpoint"] != "/" || create[0]["flags"].([]any)[0] != "boot" || !strings.Contains(string(cfg), `"Grub"`) {
		t.Fatalf("one slot config:\n%s", cfg)
	}

	// Windows C: удалён — два места: свой /boot, шифровать можно.
	m = press(m, "left")
	m = press(press(to(t, m, "nvme0n1p2"), "x"), "enter")
	m = press(m, "right")
	if m.layout.bootless || !m.layout.compact {
		t.Fatalf("two slots: bootless %v compact %v", m.layout.bootless, m.layout.compact)
	}
	cfg, _ = m.installConfig()
	_, create, _ = parts(t, cfg)
	var names []string
	for _, p := range create {
		names = append(names, p["obj_id"].(string)+":"+p["fs_type"].(string))
	}
	if strings.Join(names, " ") != "boot:ext4 root:ext4" {
		t.Errorf("two slots: %v", names)
	}

	// Логические разделы — рядом нельзя.
	m = press(m, "left")
	m.space.disks[0].segs[0].partn = 5
	m = press(press(to(t, m, "nvme0n1p2"), "x"), "enter") // вернуть C:
	m = press(press(to(t, m, "free 49G"), "x"), "enter")  // место под Linux — сброс
	m = press(to(t, m, "free 49G"), "f")
	if m.space.ask != askNone || !strings.Contains(m.space.msg, "logical") {
		t.Errorf("logical: ask %d msg %q", m.space.ask, m.space.msg)
	}
}

// BIOS, другая система на другом диске — в конце подсказка про порядок
// загрузки; на UEFI её нет.
func TestBootNote(t *testing.T) {
	uefi, uefiOff = func() bool { return false }, true
	defer func() { uefiOff = false }()
	m := diskModel(t)
	m = press(press(to(t, m, "sda"), "f"), "enter")
	if n := m.bootNote(); !strings.Contains(n, "boot from sda") {
		t.Errorf("bios note %q", n)
	}
	uefi = func() bool { return true }
	if n := m.bootNote(); n != "" {
		t.Errorf("uefi note %q", n)
	}
}
