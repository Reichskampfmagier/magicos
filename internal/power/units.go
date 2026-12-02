package power

import (
	"strings"
	"time"
)

// Отложенное действие — таймер systemd с одноимённой службой. Имя говорит,
// что будет: magicos-power-<действие>[-update[-anyway]][-locked]. Без обновления
// таймер живёт у systemd пользователя: пароль не нужен (logind разрешает
// своей активной сессии выключать, усыплять и выходить). С обновлением —
// у системного systemd: pacman работает от root, поэтому запуск такого
// таймера спрашивает пароль (polkit, org.freedesktop.systemd1.manage-units).
// «Сразу» — та же служба без таймера: всё действие живёт в systemd и не
// зависит от окна.

// UnitPrefix — начало имён таймеров и служб powermenu.
const UnitPrefix = "magicos-power-"

// Программы, которые запускают службы.
const (
	systemctl = "/usr/bin/systemctl"
	loginctl  = "/usr/bin/loginctl"
	inhibit   = "/usr/bin/systemd-inhibit"
	pacman    = "/usr/bin/pacman"

	journalctl = "/usr/bin/journalctl"
)

// UnitName — имя таймера и службы без суффикса.
func (r Request) UnitName() string {
	s := UnitPrefix + r.Action.Name()
	if r.Update {
		s += "-update"
		if r.OnError == GoOnError {
			s += "-anyway"
		}
	}
	if r.Locked {
		s += "-locked"
	}
	return s
}

// System — нужен ли системный systemd (и пароль): только для обновления.
func (r Request) System() bool { return r.Update }

// Command — одна команда службы. IgnoreFailure — служба идёт дальше,
// даже если команда не удалась (как «-» перед ExecStart).
type Command struct {
	Argv          []string
	IgnoreFailure bool
}

// Commands — что выполнит служба, по порядку. session — сессия, из
// которой выходим (только для Logout).
func (r Request) Commands(session string) []Command {
	var cmds []Command
	if r.Update {
		// Пока идёт обновление, компьютер не уснёт и не выключится ни от
		// крышки, ни от простоя.
		cmds = append(cmds, Command{
			Argv: []string{inhibit,
				"--what=shutdown:sleep:idle:handle-lid-switch",
				"--who=MagicOS powermenu",
				"--why=Updating before " + r.Action.Name(),
				pacman, "-Syu", "--noconfirm"},
			IgnoreFailure: r.OnError == GoOnError,
		})
	}
	switch r.Action {
	case Logout:
		cmds = append(cmds, Command{Argv: []string{loginctl, "terminate-session", session}})
	default:
		cmds = append(cmds, Command{Argv: []string{systemctl, r.Action.Name()}})
	}
	return cmds
}

// Description — подпись таймера и службы (видна в systemctl list-timers).
func (r Request) Description() string {
	s := "MagicOS powermenu: " + r.Action.Name()
	if r.Update {
		s += " after update"
	}
	return s
}

// calendar — момент для OnCalendar= таймера. В UTC, чтобы переход на
// летнее время не сдвинул и не сдвоил срабатывание.
func calendar(t time.Time) string {
	return t.UTC().Format("2006-01-02 15:04:05") + " UTC"
}

// Status — что сейчас с назначенным действием.
type Status int

const (
	Waiting Status = iota // таймер ждёт своего времени
	Running               // служба работает: идёт обновление
	Failed                // служба не удалась: обновление упало, действие не выполнено
)

// Pending — назначенное действие, как его видно в systemd.
type Pending struct {
	Request           // Delay и Autosleep не восстанавливаются
	When    time.Time // когда сработает; для Running и Failed — нулевое
	Since   time.Time // когда таймер запустили (для Waiting); нулевое — не узнали
	Status  Status
}

// parseUnit — запрос по имени таймера или службы (с суффиксом или без);
// false — имя не наше.
func parseUnit(name string) (Request, bool) {
	name = strings.TrimSuffix(strings.TrimSuffix(name, ".timer"), ".service")
	rest, ok := strings.CutPrefix(name, UnitPrefix)
	if !ok {
		return Request{}, false
	}
	rest, locked := strings.CutSuffix(rest, "-locked")
	parts := strings.Split(rest, "-")
	a, ok := actionByName(parts[0])
	if !ok {
		return Request{}, false
	}
	r := Request{Action: a, Locked: locked}
	switch {
	case len(parts) == 1:
	case len(parts) == 2 && parts[1] == "update":
		r.Update = true
	case len(parts) == 3 && parts[1] == "update" && parts[2] == "anyway":
		r.Update, r.OnError = true, GoOnError
	default:
		return Request{}, false
	}
	if r.Check() != nil {
		return Request{}, false
	}
	return r, true
}
