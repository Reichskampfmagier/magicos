package main

import (
	"testing"
)

// Пример вывода dmidecode -t memory -t processor: сокет процессора, две
// планки и пустое гнездо. Пустое гнездо («No Module Installed») не даёт
// строки планки, но считается слотом в сводке. У планки — производитель,
// объём, тип и частота через табуляцию. Порядок полей в блоке не важен,
// «Configured Speed» — не «Speed».
const dmidecodeOut = `# dmidecode 3.7
SMBIOS 3.7.0 present.

Handle 0x0004, DMI type 4, 115 bytes
Processor
	Socket Designation: U3E1
	Type: Central Processor
	Manufacturer: Intel
	Version: Intel(R) Core(TM) i7-12700K CPU @ 3.60GHz
	Current Speed: 4900 MHz

Handle 0x0040, DMI type 17, 92 bytes
Memory Device
	Array Locator: J20
	Bank Locator: P0 CHANNEL A
	Type: DDR5
	Type Detail: Synchronous Unified DIMM
	Speed: 4800 MT/s
	Configured Speed: 4400 MT/s
	Manufacturer: Samsung
	Serial: 12345678
	Part Number: ABC
	Size: 16384 MiB

Handle 0x0041, DMI type 17, 92 bytes
Memory Device
	Array Locator: J21
	Bank Locator: P0 CHANNEL B
	Type: Unknown
	Size: No Module Installed
	Locator: J21

Handle 0x0042, DMI type 17, 92 bytes
Memory Device
	Array Locator: J22
	Type: DDR5
	Speed: 4800 MT/s
	Manufacturer: 859B
	Size: 8192 MiB
`

func TestParse(t *testing.T) {
	s, got := parse([]byte(dmidecodeOut))
	want := summary{sockets: 1, slots: 3, sticks: 2}
	if s != want {
		t.Errorf("сводка %+v, нужно %+v", s, want)
	}
	wantLines := []string{
		"Samsung\t16384 MiB\tDDR5\t4800 MT/s",
		"859B\t8192 MiB\tDDR5\t4800 MT/s",
	}
	if len(got) != len(wantLines) {
		t.Fatalf("строк %d, а нужно %d: %q", len(got), len(wantLines), got)
	}
	for i := range wantLines {
		if got[i] != wantLines[i] {
			t.Errorf("строка %d: %q, нужно %q", i, got[i], wantLines[i])
		}
	}
}

// Пустой вывод, только преамбула и только пустое гнездо: строк планок нет,
// сводка считает гнёзда.
func TestParseEmpty(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want summary
	}{
		{"", summary{}},
		{"# dmidecode 3.7\nSMBIOS 3.7.0 present.\n", summary{}},
		{"Handle 0x0041, DMI type 17, 92 bytes\nMemory Device\n\tSize: No Module Installed\n", summary{slots: 1}},
	} {
		s, got := parse([]byte(tc.in))
		if s != tc.want || len(got) != 0 {
			t.Errorf("%q: сводка %+v (нужно %+v), строк %d", tc.in, s, tc.want, len(got))
		}
	}
}

// Два сокета процессора и ни одного гнезда памяти: сводка считает сокёты.
func TestParseSocketsOnly(t *testing.T) {
	in := "Handle 0x0004, DMI type 4, 115 bytes\nProcessor\n\tSocket Designation: U3E1\n\n" +
		"Handle 0x0005, DMI type 4, 115 bytes\nProcessor\n\tSocket Designation: U3E2\n"
	s, got := parse([]byte(in))
	if s != (summary{sockets: 2}) || len(got) != 0 {
		t.Errorf("сводка %+v, строк %d, нужно {2 0 0} и пусто", s, len(got))
	}
}

// Файл с Windows-переводами строк и без части полей: табы и пробелы
// вокруг значений не мешают.
func TestParseCRLF(t *testing.T) {
	s, got := parse([]byte("Handle 0x0040, DMI type 17, 92 bytes\r\nMemory Device\r\n\tType: DDR4\r\n\tSize: 4096 MiB\r\n"))
	if s != (summary{slots: 1, sticks: 1}) {
		t.Errorf("сводка %+v, нужно {0 1 1}", s)
	}
	want := "\t4096 MiB\tDDR4\t" // производителя и частоты нет — поля пустые
	if len(got) != 1 || got[0] != want {
		t.Errorf("%q, нужно %q", got, want)
	}
}
