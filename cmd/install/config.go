package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"

	"magicos/internal/layouts"
)

// Файлы для archinstall 4.5: настройки (user_configuration.json) и пароли
// (user_credentials.json). Установщик их только собирает — разметку,
// шифрование, загрузчик, пользователей делает archinstall, запущенный с
// --silent (этап 9г). Что archinstall не умеет — плагин (этап 9в).
//
// Пароли — открытым текстом в поле «!password»: archinstall сам превращает
// их в хеш (yescrypt из libcrypt). Файл паролей лежит в /run (в памяти,
// только root) и удаляется сразу после установки.

const mib = 1 << 20

// aiSize — размер в формате archinstall: МиБ и сектор диска.
type aiSize struct {
	Sector aiUnit `json:"sector_size"`
	Unit   string `json:"unit"`
	Value  int64  `json:"value"`
}

type aiUnit struct {
	Unit  string `json:"unit"`
	Value uint64 `json:"value"`
}

// aiPart — раздел: создать, удалить.
type aiPart struct {
	Btrfs        []aiSubvol `json:"btrfs"`
	DevPath      *string    `json:"dev_path"`
	Flags        []string   `json:"flags"`
	FS           *string    `json:"fs_type"`
	Size         aiSize     `json:"size"`
	MountOptions []string   `json:"mount_options"`
	Mountpoint   *string    `json:"mountpoint"`
	ID           string     `json:"obj_id"`
	Start        aiSize     `json:"start"`
	Status       string     `json:"status"`
	Type         string     `json:"type"`
}

type aiSubvol struct {
	Name       string `json:"name"`
	Mountpoint string `json:"mountpoint"`
}

type aiDevice struct {
	Device     string   `json:"device"`
	Partitions []aiPart `json:"partitions"`
	Wipe       bool     `json:"wipe"`
}

type aiEncryption struct {
	Type       string   `json:"encryption_type"`
	Partitions []string `json:"partitions"`
	LVM        []string `json:"lvm_volumes"`
}

type aiDisk struct {
	ConfigType string          `json:"config_type"`
	Devices    []aiDevice      `json:"device_modifications"`
	Encryption *aiEncryption   `json:"disk_encryption,omitempty"`
	Btrfs      *aiBtrfsOptions `json:"btrfs_options,omitempty"`
}

type aiBtrfsOptions struct {
	Snapshot struct {
		Type string `json:"type"`
	} `json:"snapshot_config"`
}

func ptr(s string) *string { return &s }

// diskConfig — разметка: удалённые на шаге space разделы, /boot и строки
// шага layout по порядку в месте под Linux. Весь диск под Linux — диск
// заново (wipe): новая таблица разделов.
func (m model) diskConfig() aiDisk {
	f, l := &m.space, &m.layout
	d := f.disks[f.linux.disk]
	sz := func(v int64) aiSize { return aiSize{aiUnit{"B", d.logSec}, "MiB", v} }

	wipe := true // все разделы диска удалены — размечаем заново
	for _, s := range d.segs {
		if s.kind == segPart && !f.deleted[s.path] {
			wipe = false
		}
	}
	var parts []aiPart
	if !wipe {
		for _, s := range d.segs {
			if s.kind != segPart || !f.deleted[s.path] {
				continue
			}
			// Тип файловой системы удаляемому не нужен, а имена lsblk
			// (vfat, crypto_LUKS) archinstall не все знает.
			parts = append(parts, aiPart{
				Btrfs: []aiSubvol{}, DevPath: ptr(s.path), Flags: []string{},
				Size: aiSize{aiUnit{"B", d.logSec}, "B", int64(s.size())}, MountOptions: []string{},
				ID: "delete-" + s.name, Start: aiSize{aiUnit{"B", d.logSec}, "B", int64(s.start)},
				Status: "delete", Type: "primary",
			})
		}
	}

	// Место под Linux — целыми МиБ: начало вверх, конец вниз.
	pos := int64((f.linux.start + mib - 1) / mib)
	end := int64(f.linux.end / mib)
	size := l.size
	if over := bootSize + size[partRoot] + size[partHome] + size[partSwap] - (end - pos); over > 0 {
		size[partHome] -= over // округление краёв — за счёт /home
	}
	add := func(id string, mb int64, fs, mount string, flags []string, opts []string, sub []aiSubvol) {
		p := aiPart{
			Btrfs: sub, Flags: flags, FS: ptr(fs), Size: sz(mb), MountOptions: opts,
			ID: id, Start: sz(pos), Status: "create", Type: "primary",
		}
		if mount != "" {
			p.Mountpoint = ptr(mount)
		}
		if p.Btrfs == nil {
			p.Btrfs = []aiSubvol{}
		}
		parts = append(parts, p)
		pos += mb
	}

	if uefi() {
		add("boot", bootSize, "fat32", "/boot", []string{"boot", "esp"}, []string{}, nil)
	} else {
		add("boot", bootSize, "ext4", "/boot", []string{"boot"}, []string{}, nil)
	}
	var crypt []string
	if l.fs == fsBtrfs {
		add("root", size[partHome], "btrfs", "", []string{}, []string{"compress=zstd"}, []aiSubvol{
			{"@", "/"}, {"@home", "/home"}, {"@log", "/var/log"}, {"@pkg", "/var/cache/pacman/pkg"},
		})
		crypt = []string{"root"}
	} else {
		add("root", size[partRoot], "ext4", "/", []string{}, []string{}, nil)
		// Пометка linux-home есть только в GPT; без UEFI archinstall
		// размечает старой таблицей MBR, и там её нет.
		home := []string{}
		if uefi() {
			home = []string{"linux-home"}
		}
		add("home", size[partHome], "ext4", "/home", home, []string{}, nil)
		crypt = []string{"root", "home"}
	}
	if size[partSwap] > 0 {
		add("swap", size[partSwap], "linux-swap", "", []string{"swap"}, []string{}, nil)
	}

	out := aiDisk{
		ConfigType: "manual_partitioning",
		Devices:    []aiDevice{{Device: d.path, Partitions: parts, Wipe: wipe}},
	}
	if l.crypt {
		out.Encryption = &aiEncryption{Type: "luks", Partitions: crypt, LVM: []string{}}
	}
	if l.fs == fsBtrfs {
		out.Btrfs = &aiBtrfsOptions{}
		out.Btrfs.Snapshot.Type = "Snapper" // снимки — откат после неудачного обновления
	}
	return out
}

// installConfig — файл настроек archinstall.
func (m model) installConfig() ([]byte, error) {
	boot := "Systemd-boot"
	if !uefi() {
		boot = "Grub"
	}
	zone := m.zone
	if zone == "" {
		zone = tzFallback
	}
	cfg := map[string]any{
		"archinstall-language": "English",
		"script":               "guided",
		"kernels":              []string{"linux-lts"},
		"app_config":           map[string]any{"audio_config": map[string]any{"audio": "pipewire"}},
		"network_config":       map[string]any{"type": "iwd"},
		"profile_config": map[string]any{
			"profile": map[string]any{"main": "Minimal", "details": []string{}}, "gfx_driver": nil, "greeter": nil,
		},
		"bootloader_config": map[string]any{"bootloader": boot, "uki": false, "removable": uefi()},
		"disk_config":       m.diskConfig(),
		"hostname":          m.value[itemHostname],
		// Консоль — всегда us: пароль при входе печатается латиницей.
		// Раскладки sway — отдельно (плагин, этап 9в).
		"locale_config": map[string]any{"kb_layout": "us", "sys_enc": "UTF-8", "sys_lang": "en_US"},
		"swap":          map[string]any{"enabled": true, "algorithm": "zstd"}, // zram — всегда
		"timezone":      zone,
		"ntp":           true,
	}
	return json.MarshalIndent(cfg, "", "  ")
}

// installCreds — файл паролей archinstall: пользователи (первый —
// администратор, sudo) и пароль шифрования. Пароля root нет: root
// заблокирован, всё — через sudo. mask — вместо паролей точки (--dry-run).
func (m model) installCreds(mask bool) ([]byte, error) {
	pw := func(p []rune) string {
		if mask {
			return "••••" + strconv.Itoa(len(p))
		}
		return string(p)
	}
	var users []map[string]any
	for _, a := range m.user.accounts {
		users = append(users, map[string]any{"username": a.name, "!password": pw(a.pass), "sudo": a.admin})
	}
	creds := map[string]any{"users": users}
	if m.layout.crypt {
		creds["encryption_password"] = pw(m.layout.pass[0])
	}
	return json.MarshalIndent(creds, "", "  ")
}

// extraName — файл для плагина MagicOS (archinstall-plugin.py): то, чего
// archinstall не умеет. Плагин находит его по переменной MAGICOS_EXTRA.
const extraName = "magicos.json"

// installExtra — данные для плагина: файл раскладок sway (в /etc/skel —
// у каждого нового пользователя) и шифровать ли swap случайным ключом.
func (m model) installExtra() ([]byte, error) {
	return json.MarshalIndent(map[string]any{
		"layout_conf": layouts.SwayConf(m.kbd.ls, false),
		"layout_path": layouts.ConfDir + "/" + layouts.LayoutFile,
		"swap_crypt":  m.layout.crypt && m.layout.size[partSwap] > 0,
	}, "", "  ")
}

// dryDir — куда --dry-run кладёт файлы; тесты подменяют.
var dryDir = filepath.Join(os.TempDir(), "magicos-install")

// saveConfig — --dry-run: сохранить файлы archinstall (пароли — точками),
// чтобы их можно было посмотреть и проверить archinstall --dry-run.
// Настоящая установка — этап 9г.
func (m model) saveConfig() (string, string) {
	if !m.dry {
		return "", "installing is not ready yet: stage 9г"
	}
	cfg, err := m.installConfig()
	if err != nil {
		return "", err.Error()
	}
	creds, err := m.installCreds(true)
	if err != nil {
		return "", err.Error()
	}
	extra, err := m.installExtra()
	if err != nil {
		return "", err.Error()
	}
	if err := os.MkdirAll(dryDir, 0o700); err != nil {
		return "", err.Error()
	}
	for name, b := range map[string][]byte{"user_configuration.json": cfg, "user_credentials.json": creds, extraName: extra} {
		if err := os.WriteFile(filepath.Join(dryDir, name), append(b, '\n'), 0o600); err != nil {
			return "", err.Error()
		}
	}
	return dryDir, ""
}
