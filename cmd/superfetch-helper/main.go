// superfetch-helper — помощник утилиты superfetch: сводка конфигурации
// машины (SMBIOS: тип 4 — сокёты процессоров, тип 17 — гнёзда и планки
// памяти). Без root они не читаются, поэтому помощник запускается через
// pkexec по своему polkit-правилу (org.magicos.superfetch.memory,
// auth_admin — пароль системы спрашивается каждый раз).
//
// Помощник делает минимум и ничему не верит:
//   - принимает только свой вызов без аргументов;
//   - читает SMBIOS через dmidecode и печатает сводку конфигурации первой
//     строкой: «summary\tсокёты\tслоты\tпланки»;
//   - ниже — планки: одна в строке, поля через табуляцию (производитель,
//     объём, тип, частота); пустые гнёзда («No Module Installed») в строки
//     не попадают, но в сводке считаются слотами;
//   - ничего не пишет и не меняет: только чтение и печать в свой вывод.
//
// Коды выхода: 0 — напечатано; 2 — неверный вызов; 3 — не удалось прочитать.
package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

const (
	exitUsage  = 2
	exitFailed = 3
)

func main() {
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: superfetch-helper")
		os.Exit(exitUsage)
	}
	out, err := exec.Command("dmidecode", "-t", "memory", "-t", "processor").Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "dmidecode:", err)
		os.Exit(exitFailed)
	}
	s, sticks := parse(out)
	var b strings.Builder
	fmt.Fprintf(&b, "summary\t%d\t%d\t%d\n", s.sockets, s.slots, s.sticks)
	for _, l := range sticks {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	os.Stdout.WriteString(b.String())
}

// summary — сводка конфигурации: сокёты процессоров (DMI type 4), всего
// гнёзд планок памяти и занятых планок (DMI type 17).
type summary struct{ sockets, slots, sticks int }

// parse достаёт из вывода dmidecode сводку и строки планок. Блоки делятся
// по «Handle », тип блока — из первой его строки («0x0040, DMI type 17,
// 92 bytes»): тип 4 — сокет процессора, тип 17 — гнездо памяти. Все гнёзда
// идут в счётчик слотов сводки; строка планки печатается только у занятых.
func parse(out []byte) (summary, []string) {
	var s summary
	var lines []string
	for _, block := range bytes.Split(out, []byte("Handle ")) {
		switch blockType(block) {
		case 4:
			s.sockets++
		case 17:
			s.slots++
			if line, ok := stickLine(block); ok {
				s.sticks++
				lines = append(lines, line)
			}
		}
	}
	return s, lines
}

// blockType — номер DMI-типа из первой строки блока. Нет строки или номера
// — 0 (преамбула вывода dmidecode).
func blockType(block []byte) int {
	line, _, _ := bytes.Cut(block, []byte("\n"))
	i := bytes.Index(line, []byte("DMI type "))
	if i < 0 {
		return 0
	}
	n := 0
	for _, c := range line[i+len("DMI type "):] {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// stickLine — строка планки из блока DMI type 17: «производитель\tобъём\t
// тип\tчастота». Пустое гнездо (объёма нет или «No Module Installed») —
// ok=false.
func stickLine(block []byte) (string, bool) {
	size, typ, speed, maker := "", "", "", ""
	for _, raw := range bytes.Split(block, []byte("\n")) {
		field, value, ok := cutField(string(raw))
		if !ok {
			continue
		}
		switch field {
		case "Size":
			size = value
		case "Type":
			typ = value
		case "Speed":
			speed = value
		case "Manufacturer":
			maker = value
		}
	}
	if size == "" || strings.Contains(size, "No Module Installed") {
		return "", false
	}
	return strings.Join([]string{maker, size, typ, speed}, "\t"), true
}

// cutField делит строку «  Ключ: значение» на ключ и значение.
func cutField(line string) (field, value string, ok bool) {
	t := strings.TrimSpace(line)
	if t == "" || t[0] == '#' || !strings.Contains(t, ":") {
		return "", "", false
	}
	field, value, _ = strings.Cut(t, ":")
	return strings.TrimSpace(field), strings.TrimSpace(value), true
}
