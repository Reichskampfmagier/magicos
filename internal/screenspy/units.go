package screenspy

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// Службы screenspy в systemd пользователя (dist/systemd/user).
const (
	ReplayTarget = "magicos-replay.target" // запускает правило sway при входе
	replayPrefix = "magicos-replay@"
	recordPrefix = "magicos-record@"
	unitSuffix   = ".service"
)

// ReplayUnit, RecordUnit — служба повтора и записи монитора.
func ReplayUnit(output string) string { return replayPrefix + output + unitSuffix }
func RecordUnit(output string) string { return recordPrefix + output + unitSuffix }

// Unit — состояние службы монитора.
type Unit struct {
	Output  string
	Active  string    // ActiveState: active, activating, deactivating, failed, inactive
	Since   time.Time // когда стала active (для времени записи)
	Enabled bool      // включена: запускается при входе (только у повтора)
	Memory  uint64    // сколько памяти занимает служба (MemoryCurrent); 0 — неизвестно
}

// Running — служба работает.
func (u Unit) Running() bool { return u.Active == "active" || u.Active == "activating" }

// State — службы повтора и записи на шине пользователя.
type State struct {
	Replay map[string]Unit // монитор → служба повтора (включённые и загруженные)
	Record map[string]Unit // монитор → служба записи (загруженные)
}

const (
	systemdName = "org.freedesktop.systemd1"
	systemdPath = dbus.ObjectPath("/org/freedesktop/systemd1")
	ifManager   = systemdName + ".Manager"
	ifUnit      = systemdName + ".Unit"
)

// unitStatus — строка ListUnitsByPatterns.
type unitStatus struct {
	Name, Description, LoadState, ActiveState, SubState, Following string
	Path                                                           dbus.ObjectPath
	JobID                                                          uint32
	JobType                                                        string
	JobPath                                                        dbus.ObjectPath
}

// ReadState — состояние служб screenspy. Включённый повтор — это ссылка
// magicos-replay@<монитор>.service в magicos-replay.target.wants (её ставит
// systemctl --user enable). Список файлов юнитов systemd показывает только
// сам шаблон, поэтому имена берутся из папок .wants и загруженных служб, а
// включена ли служба, отвечает systemd (GetUnitFileState).
func ReadState(conn *dbus.Conn) (State, error) {
	st := State{Replay: map[string]Unit{}, Record: map[string]Unit{}}
	sd := conn.Object(systemdName, systemdPath)

	var us []unitStatus
	if err := sd.Call(ifManager+".ListUnitsByPatterns", 0, []string{},
		[]string{replayPrefix + "*" + unitSuffix, recordPrefix + "*" + unitSuffix}).Store(&us); err != nil {
		return st, err
	}

	names := wantsReplays()
	for _, u := range us {
		if out, ok := instance(u.Name, replayPrefix); ok && !slices.Contains(names, out) {
			names = append(names, out)
		}
	}
	for _, out := range names {
		var state string
		if err := sd.Call(ifManager+".GetUnitFileState", 0, ReplayUnit(out)).Store(&state); err != nil {
			return st, err
		}
		if state == "enabled" || state == "enabled-runtime" {
			st.Replay[out] = Unit{Output: out, Active: "inactive", Enabled: true}
		}
	}

	for _, u := range us {
		into, prefix := st.Replay, replayPrefix
		if strings.HasPrefix(u.Name, recordPrefix) {
			into, prefix = st.Record, recordPrefix
		}
		out, ok := instance(u.Name, prefix)
		if !ok {
			continue
		}
		unit := into[out]
		unit.Output, unit.Active = out, u.ActiveState
		if unit.Running() {
			unit.Since = activeSince(conn, u.Path)
			unit.Memory = memory(conn, u.Path)
		}
		if u.ActiveState == "inactive" && !unit.Enabled {
			continue // загружена, но не работает и не включена — её нет
		}
		into[out] = unit
	}
	return st, nil
}

// wantsReplays — мониторы, у которых есть ссылка в magicos-replay.target.wants
// (свои службы пользователя и общие из /etc).
func wantsReplays() []string {
	conf := os.Getenv("XDG_CONFIG_HOME")
	if conf == "" {
		home, _ := os.UserHomeDir()
		conf = filepath.Join(home, ".config")
	}
	var outs []string
	for _, dir := range []string{filepath.Join(conf, "systemd", "user"), "/etc/systemd/user"} {
		es, _ := os.ReadDir(filepath.Join(dir, ReplayTarget+".wants"))
		for _, e := range es {
			if out, ok := instance(e.Name(), replayPrefix); ok && !slices.Contains(outs, out) {
				outs = append(outs, out)
			}
		}
	}
	return outs
}

// instance — монитор из имени службы шаблона (magicos-replay@HDMI-A-1.service).
func instance(name, prefix string) (string, bool) {
	rest, ok := strings.CutPrefix(name, prefix)
	if !ok {
		return "", false
	}
	out, ok := strings.CutSuffix(rest, unitSuffix)
	return out, ok && ValidOutput(out)
}

// activeSince — когда служба стала active; неизвестно — нулевое время.
func activeSince(conn *dbus.Conn, p dbus.ObjectPath) time.Time {
	v, err := conn.Object(systemdName, p).GetProperty(ifUnit + ".ActiveEnterTimestamp")
	if err != nil {
		return time.Time{}
	}
	us, ok := v.Value().(uint64)
	if !ok || us == 0 {
		return time.Time{}
	}
	return time.UnixMicro(int64(us))
}

// memory — сколько памяти занимает служба (cgroup); неизвестно — 0.
func memory(conn *dbus.Conn, p dbus.ObjectPath) uint64 {
	v, err := conn.Object(systemdName, p).GetProperty(systemdName + ".Service.MemoryCurrent")
	if err != nil {
		return 0
	}
	n, ok := v.Value().(uint64)
	if !ok || n == ^uint64(0) { // «не считается»
		return 0
	}
	return n
}
