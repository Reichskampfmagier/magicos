// superfetch-helper — помощник утилиты superfetch: данные планок памяти
// (SMBIOS, тип 17). Без root они не читаются, поэтому помощник запускается
// через pkexec по своему polkit-правилу (org.magicos.superfetch.memory,
// auth_admin — пароль системы спрашивается каждый раз).
//
// Помощник делает минимум и ничему не верит:
//   - принимает только свой вызов без аргументов;
//   - читает SMBIOS через dmidecode и печатает только планки: одна в строке,
//     поля через табуляцию (производитель, объём, тип, частота);
//   - пустые слоты («No Module Installed») пропускает;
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
	out, err := exec.Command("dmidecode", "-t", "memory").Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "dmidecode:", err)
		os.Exit(exitFailed)
	}
	lines := parse(out)
	for _, l := range lines {
		os.Stdout.WriteString(l + "\n")
	}
}

// parse достаёт из вывода dmidecode планки памяти (DMI type 17): одна
// планка — одна строка «производитель\tобъём\tтип\tчастота». Пустые слоты
// (Size: No Module Installed) пропускает.
func parse(out []byte) []string {
	var lines []string
	for _, block := range bytes.Split(out, []byte("Handle ")) {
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
		// Пустой слот: объёма нет или его нет вовсе.
		if size == "" || strings.Contains(size, "No Module Installed") {
			continue
		}
		parts := make([]string, 4)
		parts[0], parts[1], parts[2], parts[3] = maker, size, typ, speed
		lines = append(lines, strings.Join(parts, "\t"))
	}
	return lines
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
