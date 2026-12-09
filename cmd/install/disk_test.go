package main

import (
	"strings"
	"testing"

	"magicos/internal/theme"
)

// lsblkJSON — два диска, zram и флешка живой среды. На nvme0n1: EFI,
// Windows (ntfs), 50G свободно, смонтированный корень; sda — чистый HDD.
const lsblkJSON = `{"blockdevices":[
 {"name":"nvme0n1","path":"/dev/nvme0n1","type":"disk","start":null,"size":512110190592,"rota":false,"tran":"nvme","model":"Fast SSD","ro":false,"mountpoints":[null],
  "children":[
   {"name":"nvme0n1p1","path":"/dev/nvme0n1p1","type":"part","start":2048,"size":536870912,"fstype":"vfat","parttypename":"EFI System","parttype":"C12A7328-F81F-11D2-BA4B-00A0C93EC93B","mountpoints":[null]},
   {"name":"nvme0n1p2","path":"/dev/nvme0n1p2","type":"part","start":1050624,"size":214748364800,"fstype":"ntfs","label":"Windows","parttypename":"Microsoft basic data","mountpoints":[null]},
   {"name":"nvme0n1p3","path":"/dev/nvme0n1p3","type":"part","start":524288000,"size":161061273600,"fstype":"ext4","parttypename":"Linux filesystem","mountpoints":["/"]}
  ]},
 {"name":"sda","path":"/dev/sda","type":"disk","start":null,"size":1000204886016,"rota":true,"tran":"sata","model":"Big HDD","ro":false,"mountpoints":[null]},
 {"name":"zram0","path":"/dev/zram0","type":"disk","start":null,"size":8589934592,"rota":false,"ro":false,"mountpoints":["[SWAP]"]},
 {"name":"sdb","path":"/dev/sdb","type":"disk","start":null,"size":16000000000,"rota":false,"tran":"usb","ro":false,"mountpoints":[null],
  "children":[{"name":"sdb1","path":"/dev/sdb1","type":"part","start":0,"size":1200000000,"fstype":"iso9660","mountpoints":["/run/archiso/bootmnt"]}]}
]}`

func testDisks(t *testing.T) []disk {
	t.Helper()
	old := realDisk
	realDisk = func(n string) bool { return n != "zram0" }
	defer func() { realDisk = old }()
	d, err := parseDisks([]byte(lsblkJSON))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Разбор lsblk: zram и живая среда не видны; между разделами — свободные
// места, у пустого диска — всё свободно; вид диска по типу.
func TestParseDisks(t *testing.T) {
	d := testDisks(t)
	if len(d) != 2 || d[0].name != "nvme0n1" || d[1].name != "sda" {
		t.Fatalf("disks %+v", d)
	}
	if d[0].kind != kindNVMe || d[1].kind != kindHDD {
		t.Errorf("kinds %d %d", d[0].kind, d[1].kind)
	}
	var kinds []string
	for _, s := range d[0].segs {
		if s.kind == segFree {
			kinds = append(kinds, "free "+humanSize(s.size()))
		} else {
			kinds = append(kinds, s.name)
		}
	}
	got := strings.Join(kinds, ", ")
	if want := "nvme0n1p1, nvme0n1p2, free 49G, nvme0n1p3, free 77G"; got != want {
		t.Errorf("segments: %s, want %s", got, want)
	}
	if !d[0].segs[3].busy || !d[0].busy() {
		t.Error("mounted root not busy")
	}
	if len(d[1].segs) != 1 || d[1].segs[0].kind != segFree {
		t.Errorf("empty disk: %+v", d[1].segs)
	}
}

func diskModel(t *testing.T) model {
	if !uefiOff {
		uefi = func() bool { return true } // машина тестов может быть без UEFI
	}
	m := newModel()
	m.width, m.height = 160, 50
	m = update(m, disksMsg{disks: testDisks(t)})
	m.cursor = itemDisk
	return press(m, "enter")
}

// to ставит курсор на строку с текстом name.
func to(t *testing.T, m model, name string) model {
	t.Helper()
	f := &m.space
	for i, r := range f.rows() {
		d := f.disks[r.disk]
		n := d.name
		if r.seg >= 0 {
			if n = d.segs[r.seg].name; d.segs[r.seg].kind == segFree {
				n = "free " + humanSize(d.segs[r.seg].size())
			}
		}
		if n == name {
			m.space.row = i
			return m
		}
	}
	t.Fatalf("no row %q", name)
	return m
}

// Пометки: X → Enter — к удалению, F на свободном — под Linux вместе с
// соседним помеченным; повторная клавиша не подтверждает; смонтированное
// не трогается; X на Linux — сброс.
func TestSpace(t *testing.T) {
	m := diskModel(t)
	if f := frame(m); !strings.Contains(f, "nvme0n1p2") || !strings.Contains(f, "space") {
		t.Fatalf("list:\n%s", f)
	}

	m = to(t, m, "free 49G")
	m = press(m, "f")
	if m.space.ask != askLinux {
		t.Fatalf("f on 49G free: ask %d, msg %q", m.space.ask, m.space.msg)
	}
	m = press(m, "esc")
	if m.space.ask != askNone || !m.inside {
		t.Fatal("esc must only clear the question")
	}

	m = to(t, m, "nvme0n1p2")
	m = press(press(m, "x"), "x") // повторное X — ничего
	if m.space.ask != askDelete || !strings.Contains(frame(m), "delete?") {
		t.Fatal("x: no delete? question")
	}
	m = press(m, "enter")
	if !m.space.deleted["/dev/nvme0n1p2"] || !strings.Contains(frame(m), "will be deleted") {
		t.Fatal("not marked for deletion")
	}

	// F на свободном — место под Linux: свободное и помеченный Windows подряд.
	m = press(press(to(t, m, "free 49G"), "f"), "enter")
	l := m.space.linux
	if !l.ok || humanSize(l.end-l.start) != "249G" || m.done[itemDisk] {
		t.Fatalf("linux region %+v (%s), done %v (not yet: layout not visited)", l, humanSize(l.end-l.start), m.done[itemDisk])
	}
	m = press(press(m, "right"), "left") // в layout и обратно — теперь готов
	if !m.done[itemDisk] {
		t.Fatal("after visiting layout disk must be done")
	}
	if m.value[itemDisk] != "nvme0n1 · 249G" {
		t.Errorf("value %q", m.value[itemDisk])
	}

	// Смонтированный корень — нельзя; диск с ним — тоже.
	m = press(to(t, m, "nvme0n1p3"), "x")
	if m.space.ask != askNone || !strings.Contains(m.space.msg, "in use") {
		t.Errorf("busy partition: ask %d, msg %q", m.space.ask, m.space.msg)
	}
	m = press(to(t, m, "nvme0n1"), "f")
	if m.space.ask != askNone || !strings.Contains(m.space.msg, "in use") {
		t.Errorf("busy disk: ask %d, msg %q", m.space.ask, m.space.msg)
	}

	// X на месте под Linux — сброс.
	m = press(press(to(t, m, "nvme0n1p2"), "x"), "enter")
	if m.space.linux.ok || m.done[itemDisk] {
		t.Fatal("reset: linux still set")
	}

	// Весь диск sda.
	m = press(press(to(t, m, "sda"), "f"), "enter")
	if l := m.space.linux; !l.ok || l.disk != 1 || m.value[itemDisk] != "sda · 932G" {
		t.Errorf("whole disk: %+v, value %q", l, m.value[itemDisk])
	}
}

// Картинка диска: у каждого вида что-то нарисовано, ячейка под Linux —
// зелёная.
func TestDiskPicture(t *testing.T) {
	st := theme.New(true)
	cells := []cellLook{{frac: 0.01, c: st.Gray[2], fill: true}, {frac: 0.5, c: st.Active, fill: true, cur: true}, {frac: 0.49, c: st.Faint(st.Gray[2])}}
	for _, k := range []diskKind{kindSSD, kindNVMe, kindHDD} {
		img := drawDisk(st, 120, 160, 1, k, cells).Image()
		green := 0
		for i := 0; i < len(img.Pix); i += 4 {
			r, g, a := img.Pix[i], img.Pix[i+1], img.Pix[i+3]
			if a > 200 && int(g) > int(r)+40 {
				green++
			}
		}
		if green < 50 {
			t.Errorf("%s: %d green pixels", kindNames[k], green)
		}
	}

	m := diskModel(t)
	m.cw, m.ch = 10, 20
	if !m.diskPicFits(m.rightWidth(m.width)) {
		t.Fatal("picture does not fit at 160 columns")
	}
	if f := frame(m); !strings.Contains(f, "nvme · 477G") {
		t.Errorf("no disk caption:\n%s", f)
	}
}

// Картинка — по настоящему типу диска под курсором; K ничего не меняет.
func TestDiskKindReal(t *testing.T) {
	m := diskModel(t)
	m.dry = true
	m.cw, m.ch = 10, 20
	m = press(m, "k")
	if m.space.kindOf(0) != kindNVMe || m.space.kindOf(1) != kindHDD {
		t.Fatalf("kinds %d %d", m.space.kindOf(0), m.space.kindOf(1))
	}
	m = to(t, m, "sda")
	if f := frame(m); !strings.Contains(f, "hdd · 932G") {
		t.Errorf("cursor on sda: no hdd caption:\n%s", f)
	}
}

// Без UEFI — GRUB: рядом с другими разделами можно (dual boot), swap —
// zram, у /boot подпись «bios · grub». На UEFI диск со старой таблицей MBR —
// только целиком.
func TestBIOS(t *testing.T) {
	uefi, uefiOff = func() bool { return false }, true
	defer func() { uefiOff = false }()
	ramMiB = func() int64 { return 16 * gib }
	m := diskModel(t)
	m = press(press(to(t, m, "free 49G"), "f"), "enter")
	if !m.space.linux.ok {
		t.Fatalf("bios, part of a disk: msg %q", m.space.msg)
	}
	m = press(press(to(t, m, "sda"), "f"), "enter")
	m = press(m, "right")
	l := m.layout
	if !l.on || l.size[partSwap] != 0 || l.total != int64((l.region.end-l.region.start)>>20)-bootSize {
		t.Fatalf("bios layout: on %v, swap %d, total %d", l.on, l.size[partSwap], l.total)
	}
	if fr := frame(m); !strings.Contains(fr, "bios · grub") || !strings.Contains(fr, "zram") {
		t.Errorf("bios frame:\n%s", fr)
	}
	m.layout.row = int(partSwap)
	m = press(m, "enter")
	if m.layout.edit {
		t.Error("bios: swap must not be editable")
	}

	uefiOff = false
	m = diskModel(t)
	m.space.disks[0].table = "dos"
	m = press(to(t, m, "free 49G"), "f")
	if m.space.linux.ok || !strings.Contains(m.space.msg, "whole disk") {
		t.Errorf("dos table: linux %v, msg %q", m.space.linux.ok, m.space.msg)
	}
}

// uefiOff — тест без UEFI: diskModel не включает его обратно.
var uefiOff bool

// Удалённый раздел до самого конца диска (размер диска не кратен МиБ): место
// под Linux не заходит в последний МиБ — там запасная таблица GPT, archinstall
// туда не пишет.
func TestRegionGPTTail(t *testing.T) {
	m := diskModel(t)
	d := &m.space.disks[1]           // sda, пустой
	d.size = 1000204886016 + 512*700 // не кратно МиБ
	last := d.size - 34*512          // раздел до последнего сектора, как у parted 100%
	d.segs = []segment{{kind: segPart, name: "sda1", path: "/dev/sda1", fs: "ext4", start: mib, end: last}}
	d.refree()
	m = press(press(to(t, m, "sda1"), "x"), "enter")
	m = press(press(to(t, m, "sda1"), "f"), "enter")
	m = press(m, "right")
	if m.space.linux.end > d.size-mib {
		t.Fatalf("region ends at %d, disk %d", m.space.linux.end, d.size)
	}
	cfg, _ := m.installConfig()
	_, create, _ := parts(t, cfg)
	p := create[len(create)-1]
	if end := uint64(mibOf(p, "start")+mibOf(p, "size")) * mib; end > d.size-mib {
		t.Errorf("last partition ends at %d, gpt end %d", end, d.size-mib)
	}
}
