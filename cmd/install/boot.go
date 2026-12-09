package main

// Загрузчик и dual boot: как MagicOS загружается рядом с другими системами.
// Решается по дискам (шаг space) и месту под Linux:
//
// UEFI — загрузчики лежат файлами в разделе EFI (ESP).
//   - На диске MagicOS есть ESP (от Windows или другой системы) — общий:
//     он подключается в /efi без форматирования, рядом с Windows ложится
//     systemd-boot, а ядра — в свой раздел /boot (XBOOTLDR, fat32): в ESP
//     Windows (часто 100M) они не влезут. systemd-boot сам находит Windows на
//     своём ESP: в меню обе системы.
//   - ESP есть только на другом диске — свой ESP и GRUB: systemd-boot видит
//     системы только своего диска, а GRUB с os-prober находит Windows и там.
//   - ESP нет нигде — свой ESP и systemd-boot, как на чистом компьютере.
//
// BIOS — загрузочный код один, в первом секторе диска (MBR): туда пишется
// GRUB, его меню находит другие системы (os-prober).
//   - Диск GPT: GRUB нужен служебный раздел bios_grub (1M). Нет его —
//     создаётся перед archinstall в начале места под Linux (prep.go).
//   - Диск со старой таблицей MBR рядом с другими разделами: не больше
//     четырёх разделов, логические archinstall не умеет. Разметка
//     компактная: / один на всё (/home внутри, swap — zram). Свободных мест
//     в таблице два — ещё свой /boot (и можно шифровать), одно — /boot внутри
//     / и без шифрования (GRUB не открывает такое шифрование).
//
// os-prober включает плагин своим файлом в /etc/grub.d (чужой
// /etc/default/grub не трогаем) — если на компьютере есть другие разделы.

const (
	loaderSystemd = "Systemd-boot"
	loaderGrub    = "Grub"
)

// mbrSlots — разделов в старой таблице MBR.
const mbrSlots = 4

// bootPlan — как MagicOS будет загружаться.
type bootPlan struct {
	loader   string
	esp      int  // общий ESP: номер куска на диске MagicOS; -1 — свой
	osProber bool // GRUB ищет другие системы
	biosGrub bool // создать раздел bios_grub в начале места под Linux
	compact  bool // MBR рядом с другими: / один на всё
	bootless bool // MBR, одно свободное место: /boot внутри /
}

// wiped — все разделы диска di к удалению: он размечается заново.
func (f *spaceForm) wiped(di int) bool {
	for _, s := range f.disks[di].segs {
		if s.kind == segPart && !f.deleted[s.path] {
			return false
		}
	}
	return true
}

// kept — разделы, которые останутся после установки (на всех дисках),
// кроме служебных bios_grub.
func (f *spaceForm) kept(di int) int {
	n := 0
	for _, s := range f.disks[di].segs {
		if s.kind == segPart && !f.deleted[s.path] && !s.biosBoot {
			n++
		}
	}
	return n
}

// others — на компьютере останутся чужие разделы: есть кого искать os-prober.
func (f *spaceForm) others() bool {
	for di := range f.disks {
		if f.kept(di) > 0 {
			return true
		}
	}
	return false
}

// mbrFree — свободных мест в таблице MBR диска di (сколько разделов ещё
// можно создать).
func (f *spaceForm) mbrFree(di int) int {
	n := 0
	for _, s := range f.disks[di].segs {
		if s.kind == segPart && !f.deleted[s.path] {
			n++
		}
	}
	return mbrSlots - n
}

// bootPlan — загрузчик для места под Linux (оно выбрано).
func (f *spaceForm) bootPlan() bootPlan {
	di := f.linux.disk
	d := f.disks[di]
	p := bootPlan{loader: loaderSystemd, esp: -1}
	if uefi() {
		if !f.wiped(di) {
			for i, s := range d.segs {
				if s.kind == segPart && s.esp && !f.deleted[s.path] {
					p.esp = i
					return p
				}
			}
		}
		for _, r := range espRows(f.disks) {
			if r.disk != di && !f.deleted[f.disks[r.disk].segs[r.seg].path] {
				p.loader, p.osProber = loaderGrub, true
				return p
			}
		}
		return p
	}
	p.loader, p.osProber = loaderGrub, f.others()
	if f.wiped(di) {
		return p
	}
	switch d.table {
	case "gpt":
		p.biosGrub = true
		for _, s := range d.segs {
			if s.kind == segPart && s.biosBoot && !f.deleted[s.path] {
				p.biosGrub = false
			}
		}
	case "dos":
		p.compact = true
		p.bootless = f.mbrFree(di) < 2
	}
	return p
}

// bootNote — подсказка после установки: без UEFI GRUB стоит на диске
// MagicOS, а другие системы — на другом диске; BIOS загружает свой первый
// диск, и меню GRUB видно, только если первый — этот.
func (m model) bootNote() string {
	f := &m.space
	if uefi() || !f.linux.ok {
		return ""
	}
	for di := range f.disks {
		if di != f.linux.disk && f.kept(di) > 0 {
			return "to see both systems, boot from " + f.disks[f.linux.disk].name + " (bios boot order)"
		}
	}
	return ""
}

// how — подпись строки /boot на шаге layout.
func (p bootPlan) how(f *spaceForm) string {
	switch {
	case p.esp >= 0:
		return "systemd-boot · shares efi " + f.disks[f.linux.disk].segs[p.esp].name + " · dual boot"
	case p.loader == loaderGrub && uefi():
		return "efi · grub · finds other systems"
	case p.loader == loaderGrub && p.osProber:
		return "bios · grub · finds other systems"
	case p.loader == loaderGrub:
		return "bios · grub"
	}
	return "efi · systemd-boot"
}
