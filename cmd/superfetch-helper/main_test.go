package main

import (
	"testing"
)

// Пример вывода dmidecode -t memory: две планки и пустой слот. Пустой
// слот («No Module Installed») отсекается, у планки — производитель,
// объём, тип и частота через табуляцию. Порядок полей в блоке не важен,
// «Configured Speed» — не «Speed».
const dmidecodeOut = `# dmidecode 3.7
SMBIOS 3.7.0 present.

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
	got := parse([]byte(dmidecodeOut))
	want := []string{
		"Samsung\t16384 MiB\tDDR5\t4800 MT/s",
		"859B\t8192 MiB\tDDR5\t4800 MT/s",
	}
	if len(got) != len(want) {
		t.Fatalf("строк %d, а нужно %d: %q", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("строка %d: %q, нужно %q", i, got[i], want[i])
		}
	}
}

// Пустой вывод и вывод только с пустыми слотами — ни одной строки.
func TestParseEmpty(t *testing.T) {
	for _, in := range []string{
		"",
		"# dmidecode 3.7\nSMBIOS 3.7.0 present.\n",
		"Handle 0x0041, DMI type 17, 92 bytes\nMemory Device\n\tSize: No Module Installed\n",
	} {
		if got := parse([]byte(in)); len(got) != 0 {
			t.Errorf("%q: %q, нужно пусто", in, got)
		}
	}
}

// Файл с Windows-переводами строк и без части полей: табы и пробелы
// вокруг значений не мешают.
func TestParseCRLF(t *testing.T) {
	got := parse([]byte("Handle 0x0040, DMI type 17, 92 bytes\r\nMemory Device\r\n\tType: DDR4\r\n\tSize: 4096 MiB\r\n"))
	want := "\t4096 MiB\tDDR4\t" // производителя и частоты нет — поля пустые
	if len(got) != 1 || got[0] != want {
		t.Errorf("%q, нужно %q", got, want)
	}
}
