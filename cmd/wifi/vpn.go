package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"magicos/internal/wg"
)

// VPN — подключения WireGuard. Состояние живёт в системе: конфиг —
// /etc/wireguard/<имя>.conf, подключение держит служба systemd
// wg-quick@<имя>. Утилита только показывает и меняет его:
//   - список — помощник vpn-conf list через pkexec, без пароля (конфиги
//     читает только root); показывает только подключения MagicOS;
//   - включить и выключить — StartUnit и StopUnit у systemd по D-Bus,
//     без пароля по правилу dist/polkit-1/rules.d/50-magicos-vpn.rules;
//     включённым может быть только одно: перед включением остальные
//     выключаются;
//   - при загрузке поднимается то, что было включено: включили — оно
//     становится автозапуском (systemctl enable), выключили — автозапуска
//     нет. Это делает помощник vpn-conf autostart через pkexec, без пароля
//     для wheel: право systemd на enable не сузить до одной службы;
//   - добавить и удалить — помощник через pkexec, пароль системы — в поле
//     под строкой (наш агент polkit, polkit.go).
// Ключи передаются помощнику JSON-ом на вход, никогда аргументом.

// vpnHelper — помощник (cmd/vpn-conf, ставится пакетом).
const vpnHelper = "/usr/lib/magicos/vpn-conf"

// VPNEvery — как часто перечитывать состояние подключений.
const VPNEvery = 2 * time.Second

// vpnWait — сколько ждать, пока systemd включит или выключит подключение.
const vpnWait = 30 * time.Second

const (
	systemdName = "org.freedesktop.systemd1"
	systemdPath = dbus.ObjectPath("/org/freedesktop/systemd1")
	ifManager   = systemdName + ".Manager"
	ifUnit      = systemdName + ".Unit"
	ifJob       = systemdName + ".Job"
)

// Коды выхода помощника vpn-conf.
const (
	vpnExitUsage    = 2
	vpnExitNotFound = 3
	vpnExitExists   = 4
	vpnExitActive   = 5
)

var (
	errNoVPNHelper = errors.New("vpn helper is not installed")
	errVPNTimeout  = errors.New("timeout")
)

// vpnUnit — служба подключения: ActiveState и запускается ли при загрузке.
type vpnUnit struct {
	state string
	boot  bool
}

// vpnConf — подключение из списка помощника.
type vpnConf struct{ name, endpoint string }

// parseVPNList — вывод vpn-conf list: «имя<TAB>сервер» по строке.
func parseVPNList(out string) []vpnConf {
	var cs []vpnConf
	for _, l := range strings.Split(out, "\n") {
		name, endpoint, _ := strings.Cut(l, "\t")
		if wg.CheckName(name) == nil {
			cs = append(cs, vpnConf{name, endpoint})
		}
	}
	return cs
}

// vpnHelperErr — коротко, почему помощник не справился.
func vpnHelperErr(err error, stderr *bytes.Buffer) error {
	var ee *exec.ExitError
	if err == nil || !errors.As(err, &ee) {
		return err
	}
	switch ee.ExitCode() {
	case pkexecDismissed:
		return errors.New("canceled")
	case pkexecDenied:
		return errors.New("not allowed")
	case vpnExitUsage:
		if msg := firstLine(strings.TrimSpace(stderr.String())); msg != "" {
			return errors.New(msg)
		}
		return errors.New("bad data")
	case vpnExitNotFound:
		return errors.New("not found")
	case vpnExitExists:
		return errors.New("already exists")
	case vpnExitActive:
		return errors.New("turn it off first")
	}
	return fmt.Errorf("helper failed (exit %d)", ee.ExitCode())
}

// vpnList — подключения MagicOS.
func (w *watcher) vpnList() ([]vpnConf, error) {
	if _, err := os.Stat(vpnHelper); err != nil {
		return nil, errNoVPNHelper
	}
	var out, stderr bytes.Buffer
	c := exec.Command("pkexec", "--disable-internal-agent", vpnHelper, "list")
	c.Stdout, c.Stderr = &out, &stderr
	if err := c.Run(); err != nil {
		return nil, vpnHelperErr(err, &stderr)
	}
	return parseVPNList(out.String()), nil
}

// vpnAdd записывает новое подключение (пароль системы спросит polkit).
func (w *watcher) vpnAdd(c wg.Config) error {
	if _, err := os.Stat(vpnHelper); err != nil {
		return errNoVPNHelper
	}
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	defer clear(data)
	return w.polkit.With(func() error {
		var stderr bytes.Buffer
		cmd := exec.Command("pkexec", "--disable-internal-agent", vpnHelper, "add", c.Name)
		cmd.Stdin, cmd.Stderr = bytes.NewReader(data), &stderr
		return vpnHelperErr(cmd.Run(), &stderr)
	})
}

// vpnDelete удаляет подключение: включённое — сначала выключает.
// Автозапуск снимает сам помощник — только с этого подключения.
func (w *watcher) vpnDelete(name string) error {
	if _, err := os.Stat(vpnHelper); err != nil {
		return errNoVPNHelper
	}
	if err := w.stopUnit(name); err != nil {
		return err
	}
	return w.polkit.With(func() error {
		var stderr bytes.Buffer
		cmd := exec.Command("pkexec", "--disable-internal-agent", vpnHelper, "delete", name)
		cmd.Stderr = &stderr
		return vpnHelperErr(cmd.Run(), &stderr)
	})
}

// vpnStates — состояние служб подключений: ActiveState systemd (active,
// activating, deactivating, failed, inactive) и автозапуск (UnitFileState
// enabled). Чего не узнали — нет в ответе.
func (w *watcher) vpnStates(names []string) map[string]vpnUnit {
	out := map[string]vpnUnit{}
	for _, n := range names {
		s, err := unitState(w.conn, wg.Unit(n))
		if err != nil {
			continue
		}
		u := vpnUnit{state: s}
		if v, err := w.unitProp(wg.Unit(n), "UnitFileState"); err == nil {
			u.boot = v == "enabled"
		}
		out[n] = u
	}
	return out
}

// unitProp — строковое свойство службы.
func (w *watcher) unitProp(unit, prop string) (string, error) {
	var p dbus.ObjectPath
	if err := w.conn.Object(systemdName, systemdPath).Call(ifManager+".LoadUnit", 0, unit).Store(&p); err != nil {
		return "", err
	}
	v, err := w.conn.Object(systemdName, p).GetProperty(ifUnit + "." + prop)
	if err != nil {
		return "", err
	}
	s, _ := v.Value().(string)
	return s, nil
}

// autostart — при загрузке поднимать подключение name и никакое другое;
// "-" — никакое.
func (w *watcher) autostart(name string) error {
	var stderr bytes.Buffer
	c := exec.Command("pkexec", "--disable-internal-agent", vpnHelper, "autostart", name)
	c.Stderr = &stderr
	if err := vpnHelperErr(c.Run(), &stderr); err != nil {
		return fmt.Errorf("boot: %w", err)
	}
	return nil
}

func unitState(conn *dbus.Conn, unit string) (string, error) {
	var p dbus.ObjectPath
	if err := conn.Object(systemdName, systemdPath).Call(ifManager+".LoadUnit", 0, unit).Store(&p); err != nil {
		return "", err
	}
	v, err := conn.Object(systemdName, p).GetProperty(ifUnit + ".ActiveState")
	if err != nil {
		return "", err
	}
	s, _ := v.Value().(string)
	return s, nil
}

// up — служба включена или включается.
func up(state string) bool { return state == "active" || state == "activating" || state == "reloading" }

// vpnStart включает подключение name. Включённым может быть только одно:
// сначала выключаются остальные из others, потом включается name и
// становится автозапуском (вместо прежнего).
func (w *watcher) vpnStart(name string, others []string) error {
	for _, o := range others {
		if s, err := unitState(w.conn, wg.Unit(o)); err == nil && up(s) {
			if err := w.stopUnit(o); err != nil {
				return fmt.Errorf("%s: %w", o, err)
			}
		}
	}
	if err := w.unitJob("StartUnit", name, "active"); err != nil {
		return err
	}
	return w.autostart(name)
}

// vpnStop выключает подключение name и снимает автозапуск.
func (w *watcher) vpnStop(name string) error {
	if err := w.stopUnit(name); err != nil {
		return err
	}
	return w.autostart("-")
}

// stopUnit выключает службу подключения (уже выключенную — не трогает).
func (w *watcher) stopUnit(name string) error {
	if s, err := unitState(w.conn, wg.Unit(name)); err == nil && !up(s) && s != "deactivating" {
		return nil
	}
	return w.unitJob("StopUnit", name, "")
}

// unitJob — StartUnit или StopUnit и ожидание, пока задание systemd
// закончится (его объект исчезает). want — каким должно стать состояние;
// "" — любым, кроме включённого.
func (w *watcher) unitJob(method, name, want string) error {
	unit := wg.Unit(name)
	var job dbus.ObjectPath
	if err := w.conn.Object(systemdName, systemdPath).Call(ifManager+"."+method, 0, unit, "replace").Store(&job); err != nil {
		return err
	}
	deadline := time.Now().Add(vpnWait)
	for {
		if _, err := w.conn.Object(systemdName, job).GetProperty(ifJob + ".State"); err != nil {
			break // задания больше нет — закончилось
		}
		if time.Now().After(deadline) {
			return errVPNTimeout
		}
		time.Sleep(100 * time.Millisecond)
	}
	s, err := unitState(w.conn, unit)
	switch {
	case err != nil:
		return err
	case want != "" && s != want, want == "" && up(s):
		return errors.New("failed · journalctl -u " + unit)
	}
	return nil
}

// vpnDescribe — коротко, почему не вышло действие с подключением.
func vpnDescribe(err error) string {
	var de dbus.Error
	if !errors.As(err, &de) {
		return firstLine(err.Error())
	}
	switch de.Name {
	case "org.freedesktop.DBus.Error.InteractiveAuthorizationRequired", "org.freedesktop.DBus.Error.AccessDenied":
		return "not allowed · polkit rule is not installed"
	case "org.freedesktop.systemd1.NoSuchUnit":
		return "no such connection"
	}
	return describe(err)
}
