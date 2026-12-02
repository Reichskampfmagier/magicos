package main

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
)

// device — устройство из lsblk: диск, раздел, LUKS-контейнер и т. п.
type device struct {
	Name        string    `json:"name"`
	Path        string    `json:"path"`
	Size        uint64    `json:"size"`
	FSType      *string   `json:"fstype"`
	Label       *string   `json:"label"`
	MountPoints []*string `json:"mountpoints"`
	Type        string    `json:"type"`
	Removable   bool      `json:"rm"`
	Hotplug     bool      `json:"hotplug"`
	Tran        *string   `json:"tran"`
	Children    []device  `json:"children"`
}

// loadDevices спрашивает у системы список блочных устройств.
// -b — размеры в байтах: так вывод не зависит от локали (1,8T против 1.8T).
func loadDevices() ([]device, error) {
	out, err := exec.Command("lsblk", "-J", "-b",
		"-o", "NAME,PATH,SIZE,FSTYPE,LABEL,MOUNTPOINTS,TYPE,RM,HOTPLUG,TRAN").Output()
	if err != nil {
		return nil, fmt.Errorf("lsblk: %w", err)
	}
	var data struct {
		BlockDevices []device `json:"blockdevices"`
	}
	if err := json.Unmarshal(out, &data); err != nil {
		return nil, fmt.Errorf("lsblk: %w", err)
	}
	return data.BlockDevices, nil
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// mounts — точки монтирования без пустых значений
// (у несмонтированных lsblk иногда отдаёт [null]).
func (d device) mounts() []string {
	var res []string
	for _, m := range d.MountPoints {
		if m != nil && *m != "" {
			res = append(res, *m)
		}
	}
	return res
}

func (d device) mounted() bool { return len(d.mounts()) > 0 }

// system — раздел нужен самой системе: корень, загрузка или swap.
// Если системное что-то внутри (например, корень в LUKS-контейнере),
// системным считается и сам контейнер.
func (d device) system() bool {
	if str(d.FSType) == "swap" {
		return true
	}
	for _, m := range d.mounts() {
		if m == "/" || m == "/boot" || strings.HasPrefix(m, "/boot/") || m == "[SWAP]" {
			return true
		}
	}
	for _, c := range d.Children {
		if c.system() {
			return true
		}
	}
	return false
}

// external — съёмный диск: флешка, карта памяти, внешний USB-диск.
// Решение принимает система (флаги ядра), а не список имён устройств.
// Проверяется у диска целиком, разделы наследуют.
func (d device) external() bool {
	t := str(d.Tran)
	return d.Removable || d.Hotplug || t == "usb" || t == "mmc"
}

// Служебные типы: на них нет файловой системы, которую можно смонтировать
// напрямую. Их содержимое (открытый LUKS, том LVM) — отдельные устройства.
var notMountable = map[string]bool{
	"swap":              true,
	"crypto_LUKS":       true,
	"LVM2_member":       true,
	"linux_raid_member": true,
	"zfs_member":        true,
}

// mountable — устройство можно смонтировать (или отмонтировать):
// на нём есть обычная файловая система и оно не нужно самой системе.
func (d device) mountable() bool {
	fs := str(d.FSType)
	return fs != "" && !notMountable[fs] && !d.system()
}

// humanSize — размер в коротком виде: 732M, 1.8T.
func humanSize(b uint64) string {
	const units = "BKMGTPE"
	v := float64(b)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	switch {
	case i == 0:
		return fmt.Sprintf("%dB", b)
	case v < 10:
		return fmt.Sprintf("%.1f%c", v, units[i])
	default:
		return fmt.Sprintf("%.0f%c", v, units[i])
	}
}
