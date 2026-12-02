// wifi-pass — помощник утилиты wifi: печатает сохранённый пароль известной
// сети Wi-Fi. Пароли лежат в /var/lib/iwd, их читает только root, поэтому
// помощник запускается через pkexec по своему polkit-правилу
// (org.magicos.wifi.show-password, auth_admin — пароль системы
// спрашивается каждый раз).
//
// Помощник делает минимум:
//   - принимает только имя сети, больше ничего;
//   - сам находит файл сети так, как его называет iwd (man iwd.network,
//     NAMING): простое имя — как есть, иное — «=» и hex; поэтому путь
//     всегда внутри /var/lib/iwd;
//   - не идёт по символическим ссылкам и читает только обычный файл;
//   - печатает только значение Passphrase, без перевода строки, — и только
//     в свой вывод (утилита читает его через канал, не аргументом и не
//     из лога).
//
// Коды выхода: 0 — пароль напечатан; 2 — такой сети нет; 3 — в файле только
// PreSharedKey (ключ, из которого исходный пароль не восстановить);
// 4 — неверный вызов; 5 — не удалось прочитать.
package main

import (
	"bytes"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const (
	iwdDir = "/var/lib/iwd"

	exitNotFound     = 2
	exitNoPassphrase = 3
	exitUsage        = 4
	exitFailed       = 5

	ssidMax  = 32       // имя сети Wi-Fi — до 32 байт
	fileMax  = 64 << 10 // файл сети больше не бывает
	safeName = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789 _-"
)

func main() {
	if len(os.Args) != 2 || len(os.Args[1]) == 0 || len(os.Args[1]) > ssidMax {
		os.Exit(exitUsage)
	}
	data, err := read(filepath.Join(iwdDir, fileName(os.Args[1])+".psk"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		os.Exit(exitNotFound)
	case err != nil:
		os.Exit(exitFailed)
	}
	pass, psk := parse(data)
	switch {
	case pass != "":
		os.Stdout.WriteString(pass)
	case psk:
		os.Exit(exitNoPassphrase)
	default:
		os.Exit(exitNotFound)
	}
}

// fileName — имя файла сети без расширения, как его пишет iwd.
func fileName(ssid string) string {
	for _, r := range ssid {
		if !strings.ContainsRune(safeName, r) {
			return "=" + hex.EncodeToString([]byte(ssid))
		}
	}
	return ssid
}

// read читает обычный файл, не переходя по символической ссылке.
func read(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	return io.ReadAll(io.LimitReader(f, fileMax))
}

// parse достаёт из файла сети [Security] Passphrase; psk — есть ли
// PreSharedKey.
func parse(data []byte) (pass string, psk bool) {
	section := ""
	for _, line := range bytes.Split(data, []byte("\n")) {
		l := strings.TrimRight(string(line), "\r")
		t := strings.TrimSpace(l)
		switch {
		case t == "" || t[0] == '#':
			continue
		case t[0] == '[':
			section = strings.Trim(t, "[]")
			continue
		case section != "Security":
			continue
		}
		key, value, ok := strings.Cut(l, "=")
		if !ok {
			continue
		}
		// Как в ell (на нём iwd): пробелы вокруг ключа и перед значением
		// не в счёт, а в значении — экранирование (\s \n \t \r \\).
		value = unescape(strings.TrimLeft(value, " \t"))
		switch strings.TrimSpace(key) {
		case "Passphrase":
			pass = value
		case "PreSharedKey":
			psk = value != ""
		}
	}
	return pass, psk
}

func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 's':
			b.WriteByte(' ')
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '\\':
			b.WriteByte('\\')
		default:
			b.WriteByte('\\')
			b.WriteByte(s[i])
		}
	}
	return b.String()
}
