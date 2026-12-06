package screenspy

import (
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

// unitFile — строка ListUnitFilesByPatterns: путь файла и его состояние.
type unitFile struct {
	Path, State string
}

// ReadState — состояние служб screenspy. Включённые повторы systemd знает
// по ссылкам в magicos-replay.target.wants, даже если служба сейчас не
// загружена, — поэтому они берутся из списка файлов юнитов.
func ReadState(conn *dbus.Conn) (State, error) {
	st := State{Replay: map[string]Unit{}, Record: map[string]Unit{}}
	sd := conn.Object(systemdName, systemdPath)

	var files []unitFile
	if err := sd.Call(ifManager+".ListUnitFilesByPatterns", 0,
		[]string{"enabled"}, []string{replayPrefix + "*" + unitSuffix}).Store(&files); err != nil {
		return st, err
	}
	for _, f := range files {
		name := f.Path[strings.LastIndexByte(f.Path, '/')+1:]
		if out, ok := instance(name, replayPrefix); ok {
			st.Replay[out] = Unit{Output: out, Active: "inactive", Enabled: true}
		}
	}

	var us []unitStatus
	if err := sd.Call(ifManager+".ListUnitsByPatterns", 0, []string{},
		[]string{replayPrefix + "*" + unitSuffix, recordPrefix + "*" + unitSuffix}).Store(&us); err != nil {
		return st, err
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
