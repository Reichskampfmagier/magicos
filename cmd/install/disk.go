package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Диски — только чтение: lsblk (без прав root) даёт диски, разделы, их
// начала и размеры, по ним считаются свободные места между разделами.
// Ничего на дисках установщик до установки не меняет: пометки «удалить» и
// «под Linux» живут в памяти (space.go), применяет их установка (этап 9).
//
// Показываются настоящие диски (у них есть устройство в /sys/class/block:
// не zram, не loop), кроме того, с которого загрузилась живая среда.

// sector — единица начала раздела в lsblk (START) и в sysfs: всегда 512
// байт, какой бы ни был сектор у самого диска.
const sector = 512

const (
	alignStart = 1 << 20  // первый МиБ диска — таблица разделов и выравнивание
	gptTail    = 1 << 20  // конец диска — запасная таблица GPT (с запасом)
	minFree    = 16 << 20 // свободное место меньше — не показываем
	partMin    = 1 << 20  // «раздел» меньше — служебный (extended у MBR)
)

// blockDev — устройство из lsblk.
type blockDev struct {
	Name        string     `json:"name"`
	Path        string     `json:"path"`
	Type        string     `json:"type"`
	Start       *uint64    `json:"start"` // в секторах по 512 байт
	Size        uint64     `json:"size"`
	Rota        bool       `json:"rota"`
	Tran        *string    `json:"tran"`
	Model       *string    `json:"model"`
	FSType      *string    `json:"fstype"`
	Label       *string    `json:"label"`
	PartType    *string    `json:"parttypename"`
	PartTypeID  *string    `json:"parttype"` // тип раздела кодом: GUID у GPT, 0xef у MBR
	PartN       int        `json:"partn"`    // номер раздела на диске
	PTType      *string    `json:"pttype"`   // таблица разделов: gpt, dos
	LogSec      uint64     `json:"log-sec"`  // логический сектор диска, байт
	MountPoints []*string  `json:"mountpoints"`
	RO          bool       `json:"ro"`
	Children    []blockDev `json:"children"`
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return strings.TrimSpace(*p)
}

// mounts — точки монтирования устройства и всего, что внутри него.
func (d blockDev) mounts() []string {
	var out []string
	for _, m := range d.MountPoints {
		if m != nil && *m != "" {
			out = append(out, *m)
		}
	}
	for _, c := range d.Children {
		out = append(out, c.mounts()...)
	}
	return out
}

// diskKind — какой это диск: от этого зависит картинка.
type diskKind int

const (
	kindSSD  diskKind = iota // SATA SSD (и прочие без вращения)
	kindNVMe                 // NVMe
	kindHDD                  // жёсткий диск
)

var kindNames = [...]string{"ssd", "nvme", "hdd"}

// segKind — кусок диска.
type segKind int

const (
	segPart segKind = iota // раздел
	segFree                // свободное место
)

// segment — кусок диска по порядку: раздел или свободное место. start,
// end — байты от начала диска.
type segment struct {
	kind       segKind
	name, path string
	fs, label  string
	ptype      string // тип раздела словами: «EFI System», «Linux filesystem»
	start, end uint64
	busy       bool // смонтирован: удалять нельзя
	esp        bool // раздел EFI (ESP): загрузчики систем, в том числе Windows
	biosBoot   bool // служебный раздел GRUB на GPT без UEFI (bios_grub)
	partn      int  // номер раздела на диске: его меняет sfdisk -N
}

// Коды раздела EFI (ESP): в GPT и в старой таблице MBR.
const (
	espGUID = "c12a7328-f81f-11d2-ba4b-00a0c93ec93b"
	espMBR  = "0xef"

	// biosBootGUID — служебный раздел GRUB (bios_grub): на диске GPT без
	// UEFI в нём лежит сам GRUB.
	biosBootGUID = "21686148-6449-6e6f-744e-656564454649"
)

// isESP — код типа раздела — раздел EFI.
func isESP(code string) bool {
	code = strings.ToLower(code)
	return code == espGUID || code == espMBR
}

// bitlocker — раздел зашифрован BitLocker: изменить его размер может только Windows.
func (s segment) bitlocker() bool { return strings.EqualFold(s.fs, "BitLocker") }

func (s segment) size() uint64 { return s.end - s.start }

// disk — диск со всеми кусками по порядку.
type disk struct {
	name, path, model string
	kind              diskKind
	size              uint64
	table             string // таблица разделов: gpt, dos (старая MBR), "" — нет
	logSec            uint64 // логический сектор, байт: 512 или 4096
	segs              []segment
}

// busy — на диске что-то смонтировано.
func (d disk) busy() bool {
	for _, s := range d.segs {
		if s.busy {
			return true
		}
	}
	return false
}

// disksMsg — диски прочитаны.
type disksMsg struct {
	disks []disk
	err   error
}

// realDisk — у диска есть устройство (не zram, не loop); тесты подменяют.
var realDisk = func(name string) bool {
	_, err := os.Stat(filepath.Join("/sys/class/block", name, "device"))
	return err == nil
}

// liveMedium — точка монтирования живой среды: её диск не показываем.
const liveMedium = "/run/archiso"

// loadDisks — диски из lsblk.
func loadDisks() ([]disk, error) {
	out, err := exec.Command("lsblk", "-J", "-b", "-o",
		"NAME,PATH,TYPE,START,SIZE,ROTA,TRAN,MODEL,FSTYPE,LABEL,PARTTYPENAME,PARTTYPE,PARTN,PTTYPE,LOG-SEC,MOUNTPOINTS,RO").Output()
	if err != nil {
		return nil, fmt.Errorf("lsblk: %w", err)
	}
	return parseDisks(out)
}

// parseDisks — диски из вывода lsblk -J -b.
func parseDisks(js []byte) ([]disk, error) {
	var data struct {
		BlockDevices []blockDev `json:"blockdevices"`
	}
	if err := json.Unmarshal(js, &data); err != nil {
		return nil, fmt.Errorf("lsblk: %w", err)
	}
	var out []disk
	for _, b := range data.BlockDevices {
		if b.Type != "disk" || b.RO || b.Size == 0 || !realDisk(b.Name) {
			continue
		}
		live := false
		for _, m := range b.mounts() {
			live = live || strings.HasPrefix(m, liveMedium)
		}
		if live {
			continue
		}
		out = append(out, newDisk(b))
	}
	return out, nil
}

// newDisk — диск из lsblk: разделы по порядку и свободные места между ними.
func newDisk(b blockDev) disk {
	d := disk{name: b.Name, path: b.Path, model: str(b.Model), size: b.Size, table: str(b.PTType), logSec: b.LogSec}
	if d.logSec == 0 {
		d.logSec = sector
	}
	switch {
	case str(b.Tran) == "nvme":
		d.kind = kindNVMe
	case b.Rota:
		d.kind = kindHDD
	}
	for _, c := range b.Children {
		if c.Type != "part" || c.Start == nil || c.Size < partMin {
			continue
		}
		start := *c.Start * sector
		code := strings.ToLower(str(c.PartTypeID))
		d.segs = append(d.segs, segment{
			kind: segPart, name: c.Name, path: c.Path, partn: c.PartN,
			fs: str(c.FSType), label: str(c.Label), ptype: str(c.PartType),
			start: start, end: start + c.Size, busy: len(c.mounts()) > 0,
			esp: isESP(code), biosBoot: code == biosBootGUID,
		})
	}
	d.refree()
	return d
}

// refree — свободные места заново: между разделами по порядку. Зовётся,
// когда размер раздела меняется (в памяти, до установки).
func (d *disk) refree() {
	var parts []segment
	for _, s := range d.segs {
		if s.kind == segPart {
			parts = append(parts, s)
		}
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i].start < parts[j].start })
	d.segs = nil
	pos := uint64(alignStart)
	end := d.usableEnd()
	free := func(to uint64) {
		if to > pos && to-pos >= minFree {
			d.segs = append(d.segs, segment{kind: segFree, start: pos, end: to})
		}
	}
	for _, p := range parts {
		free(p.start)
		d.segs = append(d.segs, p)
		pos = max(pos, p.end)
	}
	free(end)
}

// usableEnd — докуда можно размечать: последний МиБ диска — запасная
// таблица GPT (и выравнивание у MBR).
func (d disk) usableEnd() uint64 { return d.size - min(gptTail, d.size) }

// seg — номер куска с устройством path; -1 — нет.
func (d disk) seg(path string) int {
	for i, s := range d.segs {
		if s.kind == segPart && s.path == path {
			return i
		}
	}
	return -1
}

// logical — в старой таблице MBR есть логические разделы (номер 5 и
// дальше): рядом с ними MagicOS не ставится — archinstall их не умеет.
func (d disk) logical() bool {
	for _, s := range d.segs {
		if s.kind == segPart && s.partn >= 5 && d.table == "dos" {
			return true
		}
	}
	return false
}

// humanSize — размер коротко: 732M, 1.8T.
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
	}
	return fmt.Sprintf("%.0f%c", v, units[i])
}

// espRows — разделы EFI на всех дисках (диск и кусок), по порядку дисков.
// Есть такой — MagicOS ставит свой загрузчик рядом с чужими (dual boot).
func espRows(disks []disk) []rowRef {
	var out []rowRef
	for i, d := range disks {
		for j, s := range d.segs {
			if s.kind == segPart && s.esp {
				out = append(out, rowRef{i, j})
			}
		}
	}
	return out
}
