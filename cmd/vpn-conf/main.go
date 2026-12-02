// vpn-conf — помощник утилиты wifi для подключений VPN (WireGuard).
// Конфиги лежат в /etc/wireguard, их читает и пишет только root, поэтому
// помощник запускается через pkexec по своим polkit-правилам
// (dist/polkit-1/actions/org.magicos.vpn.policy; правило выбирается по
// первому аргументу):
//
//	vpn-conf list         — подключения MagicOS: «имя<TAB>сервер» по строке
//	                        (org.magicos.vpn.list, без пароля);
//	vpn-conf add ИМЯ      — записать новое (org.magicos.vpn.add, пароль системы);
//	vpn-conf delete ИМЯ   — удалить (org.magicos.vpn.delete, пароль системы);
//	vpn-conf autostart ИМЯ|-
//	                      — запускать при загрузке это подключение и никакое
//	                        другое, «-» — никакое (org.magicos.vpn.autostart,
//	                        без пароля для wheel: правило в rules.d).
//
// Автозапуск — обычный systemctl enable службы wg-quick@<имя>. Сама
// утилита его не делает: право systemd на enable не сузить до одной службы,
// а помощник трогает только службы подключений MagicOS.
//
// Помощник делает минимум и ничему не верит:
//   - add принимает данные подключения JSON-ом на входе (ключи — никогда
//     не аргументом), сам проверяет каждое поле (internal/wg) и сам
//     собирает конфиг: команд из чужого конфига в нём нет, только
//     килл-свич MagicOS;
//   - имя — строгое (буквы, цифры, - _ .), путь всегда внутри
//     /etc/wireguard; существующий файл не перезаписывается;
//   - list и delete видят только конфиги MagicOS (первая строка —
//     wg.Marker): чужие не показывает и не трогает;
//   - delete не удаляет поднятое подключение — его сначала выключают;
//     автозапуск снимает только с удаляемого;
//   - по символическим ссылкам не ходит.
//
// Коды выхода: 0 — готово; 2 — неверный вызов или данные (причина —
// в stderr одной строкой); 3 — такого подключения нет; 4 — уже есть;
// 5 — подключение включено; 6 — не удалось.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"magicos/internal/wg"
)

const (
	exitUsage    = 2
	exitNotFound = 3
	exitExists   = 4
	exitActive   = 5
	exitFailed   = 6
)

// dir, sysNet и systemctl — подменяют тесты.
var (
	dir       = wg.Dir
	sysNet    = "/sys/class/net"
	systemctl = "/usr/bin/systemctl"
)

// exitErr — код выхода и причина.
type exitErr struct {
	code int
	msg  string
}

func (e *exitErr) Error() string { return e.msg }

func fail(code int, format string, a ...any) error {
	return &exitErr{code, fmt.Sprintf(format, a...)}
}

func main() {
	err := run(os.Args[1:], os.Stdin, os.Stdout)
	if err == nil {
		return
	}
	var e *exitErr
	if !errors.As(err, &e) {
		e = &exitErr{exitFailed, err.Error()}
	}
	fmt.Fprintln(os.Stderr, e.msg)
	os.Exit(e.code)
}

func run(args []string, in io.Reader, out io.Writer) error {
	switch {
	case len(args) == 1 && args[0] == "list":
		return list(out)
	case len(args) == 2 && args[0] == "add":
		return add(args[1], in)
	case len(args) == 2 && args[0] == "delete":
		return remove(args[1])
	case len(args) == 2 && args[0] == "autostart":
		return autostart(args[1])
	}
	return fail(exitUsage, "usage: vpn-conf list | add NAME | delete NAME | autostart NAME|-")
}

func path(name string) string { return filepath.Join(dir, name+".conf") }

// list печатает подключения MagicOS по имени: «имя<TAB>сервер».
func list(out io.Writer) error {
	confs, err := ours()
	if err != nil {
		return err
	}
	for _, c := range confs {
		fmt.Fprintln(out, c.Name+"\t"+c.Endpoint)
	}
	return nil
}

// ours — подключения MagicOS по имени (без ключей).
func ours() ([]wg.Config, error) {
	ents, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil // ни одного подключения ещё нет
	}
	if err != nil {
		return nil, err
	}
	var confs []wg.Config
	for _, e := range ents {
		name, ok := strings.CutSuffix(e.Name(), ".conf")
		if !ok || wg.CheckName(name) != nil {
			continue
		}
		text, err := read(path(name))
		if err != nil || !wg.Ours(text) {
			continue
		}
		c, err := wg.Parse(text)
		if err != nil {
			continue
		}
		confs = append(confs, wg.Config{Name: name, Endpoint: c.Endpoint})
	}
	sort.Slice(confs, func(i, j int) bool { return confs[i].Name < confs[j].Name })
	return confs, nil
}

// autostart — при загрузке запускать подключение name (своё, MagicOS)
// и никакое другое; «-» — никакое.
func autostart(name string) error {
	if name != "-" {
		if err := wg.CheckName(name); err != nil {
			return fail(exitUsage, "%v", err)
		}
		if text, err := read(path(name)); err != nil || !wg.Ours(text) {
			return fail(exitNotFound, "not found")
		}
	}
	confs, err := ours()
	if err != nil {
		return err
	}
	for _, c := range confs {
		if c.Name != name {
			if err := sysctl("disable", c.Name); err != nil {
				return err
			}
		}
	}
	if name == "-" {
		return nil
	}
	return sysctl("enable", name)
}

// sysctl — systemctl enable или disable службы подключения.
func sysctl(verb, name string) error {
	out, err := exec.Command(systemctl, verb, "--quiet", wg.Unit(name)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s: %s", verb, strings.TrimSpace(string(out)))
	}
	return nil
}

// add записывает новое подключение из JSON на входе.
func add(name string, in io.Reader) error {
	if err := wg.CheckName(name); err != nil {
		return fail(exitUsage, "%v", err)
	}
	var c wg.Config
	dec := json.NewDecoder(io.LimitReader(in, wg.MaxFile))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return fail(exitUsage, "bad input")
	}
	defer c.Wipe()
	if c.Name != name {
		return fail(exitUsage, "name mismatch")
	}
	text, err := wg.Render(c)
	if err != nil {
		return fail(exitUsage, "%v", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Сначала — во временный файл (0600), потом ссылкой на настоящее имя:
	// link не перезаписывает существующий файл, а читатель никогда не
	// увидит недописанный конфиг.
	tmp, err := os.CreateTemp(dir, ".magicos-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(text); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Link(tmp.Name(), path(name)); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fail(exitExists, "already exists")
		}
		return err
	}
	return nil
}

// remove удаляет выключенное подключение MagicOS.
func remove(name string) error {
	if err := wg.CheckName(name); err != nil {
		return fail(exitUsage, "%v", err)
	}
	text, err := read(path(name))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fail(exitNotFound, "not found")
	case err != nil:
		return err
	case !wg.Ours(text):
		return fail(exitNotFound, "not found") // чужой конфиг — не наш, не трогаем
	}
	if _, err := os.Lstat(filepath.Join(sysNet, name)); err == nil {
		return fail(exitActive, "turn it off first")
	}
	// Автозапуск — только этого подключения: иначе при загрузке осталась
	// бы служба без конфига.
	if err := sysctl("disable", name); err != nil {
		return err
	}
	return os.Remove(path(name))
}

// read читает обычный файл, не переходя по символической ссылке.
func read(p string) (string, error) {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return "", errors.New("not a regular file")
	}
	b, err := io.ReadAll(io.LimitReader(f, wg.MaxFile))
	return string(b), err
}
