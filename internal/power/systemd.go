package power

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	systemdName = "org.freedesktop.systemd1"
	systemdPath = dbus.ObjectPath("/org/freedesktop/systemd1")
	ifManager   = systemdName + ".Manager"
	ifTimer     = systemdName + ".Timer"
	ifUnit      = systemdName + ".Unit"

	login1Name = "org.freedesktop.login1"
	login1Path = dbus.ObjectPath("/org/freedesktop/login1")
	ifLogin1   = login1Name + ".Manager"
	ifUser     = login1Name + ".User"
	ifSession  = login1Name + ".Session"
)

// Ошибки действий.
var (
	// ErrBusy — идёт обновление: пока pacman работает, ни отменить, ни
	// назначить другое действие нельзя.
	ErrBusy = errors.New("update in progress")
	// ErrNoSession — не нашлось графической сессии, из которой выходить.
	ErrNoSession = errors.New("no session to log out of")
)

// Manager — назначенные действия у systemd пользователя и системного.
// Пароль для системного (обновление) спрашивает агент polkit, которого
// регистрирует окно на подключении system.
type Manager struct {
	user   *dbus.Conn // systemd пользователя
	system *dbus.Conn // системный systemd и logind
}

// NewManager — над готовыми подключениями к шинам пользователя и системы.
func NewManager(user, system *dbus.Conn) *Manager {
	return &Manager{user: user, system: system}
}

// unitStatus — строка ListUnitsByPatterns.
type unitStatus struct {
	Name, Description, LoadState, ActiveState, SubState, Following string
	Path                                                           dbus.ObjectPath
	JobID                                                          uint32
	JobType                                                        string
	JobPath                                                        dbus.ObjectPath
}

// units — загруженные юниты на одной шине по шаблонам имён (по умолчанию —
// таймеры и службы powermenu).
func units(conn *dbus.Conn, patterns ...string) ([]unitStatus, error) {
	if len(patterns) == 0 {
		patterns = []string{UnitPrefix + "*"}
	}
	var res []unitStatus
	err := conn.Object(systemdName, systemdPath).Call(ifManager+".ListUnitsByPatterns", 0,
		[]string{}, patterns).Store(&res)
	return res, err
}

// pendings собирает назначенные действия из таймеров и служб одной шины.
// next — когда сработает таймер по его пути и когда его запустили.
// Работающая или упавшая служба важнее таймера с тем же именем.
func pendings(us []unitStatus, next func(dbus.ObjectPath) (when, since time.Time, err error)) ([]Pending, error) {
	byName := map[string]*Pending{}
	var order []string
	add := func(name string, p Pending) {
		if _, ok := byName[name]; !ok {
			order = append(order, name)
		}
		byName[name] = &p
	}
	// Сначала таймеры, потом службы: служба перекрывает свой таймер.
	sort.SliceStable(us, func(i, j int) bool {
		return strings.HasSuffix(us[i].Name, ".timer") && !strings.HasSuffix(us[j].Name, ".timer")
	})
	for _, u := range us {
		r, ok := parseUnit(u.Name)
		if !ok {
			continue
		}
		base := r.UnitName()
		switch {
		case strings.HasSuffix(u.Name, ".timer") && u.ActiveState == "active":
			when, since, err := next(u.Path)
			if err != nil {
				return nil, err
			}
			add(base, Pending{Request: r, When: when, Since: since, Status: Waiting})
		case strings.HasSuffix(u.Name, ".service") && (u.ActiveState == "active" || u.ActiveState == "activating"):
			add(base, Pending{Request: r, Status: Running})
		case strings.HasSuffix(u.Name, ".service") && u.ActiveState == "failed":
			add(base, Pending{Request: r, Status: Failed})
		}
	}
	res := make([]Pending, 0, len(order))
	for _, n := range order {
		res = append(res, *byName[n])
	}
	return res, nil
}

// nextElapse — когда сработает таймер (по настенным часам) и когда его
// запустили.
func nextElapse(conn *dbus.Conn) func(dbus.ObjectPath) (time.Time, time.Time, error) {
	return func(path dbus.ObjectPath) (time.Time, time.Time, error) {
		obj := conn.Object(systemdName, path)
		when, err := usecProp(obj, ifTimer+".NextElapseUSecRealtime")
		if err != nil {
			return time.Time{}, time.Time{}, err
		}
		since, err := usecProp(obj, ifUnit+".ActiveEnterTimestamp")
		return when, since, err
	}
}

// usecProp — свойство-момент systemd (микросекунды от эпохи); 0 — нулевое.
func usecProp(obj dbus.BusObject, name string) (time.Time, error) {
	v, err := obj.GetProperty(name)
	if err != nil {
		return time.Time{}, err
	}
	us, ok := v.Value().(uint64)
	if !ok {
		return time.Time{}, fmt.Errorf("%s: %T", name, v.Value())
	}
	if us == 0 {
		return time.Time{}, nil
	}
	return time.UnixMicro(int64(us)), nil
}

// Log — вывод службы назначенного действия p за её последний запуск
// (из журнала systemd; системный журнал читают группы wheel и adm).
// Для идущего или упавшего обновления: по нему видно, что делает pacman.
func (m *Manager) Log(p Pending) ([]string, error) {
	conn := m.conn(p.Request)
	var path dbus.ObjectPath
	err := conn.Object(systemdName, systemdPath).Call(ifManager+".GetUnit", 0, p.UnitName()+".service").Store(&path)
	if err != nil {
		return nil, err
	}
	v, err := conn.Object(systemdName, path).GetProperty(ifUnit + ".InvocationID")
	if err != nil {
		return nil, err
	}
	id, ok := v.Value().([]byte)
	if !ok || len(id) == 0 {
		return nil, nil
	}
	out, err := exec.Command(journalctl, "--no-pager", "-q", "-o", "cat", "-n", "500",
		fmt.Sprintf("_SYSTEMD_INVOCATION_ID=%x", id)).Output()
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimRight(string(out), "\n"), "\n"), nil
}

// List — назначенные действия: сначала у systemd пользователя, потом у
// системного. Обычно одно: новое заменяет старое.
func (m *Manager) List() ([]Pending, error) {
	var res []Pending
	for _, conn := range []*dbus.Conn{m.user, m.system} {
		us, err := units(conn)
		if err != nil {
			return nil, err
		}
		ps, err := pendings(us, nextElapse(conn))
		if err != nil {
			return nil, err
		}
		res = append(res, ps...)
	}
	return res, nil
}

// conn — шина, на которой живёт действие.
func (m *Manager) conn(r Request) *dbus.Conn {
	if r.System() {
		return m.system
	}
	return m.user
}

// call — вызов systemd; на системной шине — с разрешением спросить пароль.
func (m *Manager) call(r Request, method string, args ...any) error {
	if r.System() {
		return interactiveCall(m.system, systemdName, systemdPath, ifManager+"."+method, args...)
	}
	return m.user.Object(systemdName, systemdPath).Call(ifManager+"."+method, 0, args...).Err
}

// interactiveCall — вызов D-Bus с флагом «можно спросить пароль»
// (ALLOW_INTERACTIVE_AUTHORIZATION): без него systemd не просит polkit
// спросить пароль, а сразу отказывает (InteractiveAuthorizationRequired).
// Object.Call в godbus этот флаг молча отбрасывает (v5.2.4, createCall
// оставляет только NoAutoStart и NoReplyExpected), поэтому сообщение
// собирается здесь.
func interactiveCall(conn *dbus.Conn, dest string, path dbus.ObjectPath, method string, args ...any) error {
	i := strings.LastIndex(method, ".")
	msg := &dbus.Message{
		Type:  dbus.TypeMethodCall,
		Flags: dbus.FlagAllowInteractiveAuthorization,
		Headers: map[dbus.HeaderField]dbus.Variant{
			dbus.FieldPath:        dbus.MakeVariant(path),
			dbus.FieldDestination: dbus.MakeVariant(dest),
			dbus.FieldInterface:   dbus.MakeVariant(method[:i]),
			dbus.FieldMember:      dbus.MakeVariant(method[i+1:]),
		},
		Body: args,
	}
	if len(args) > 0 {
		msg.Headers[dbus.FieldSignature] = dbus.MakeVariant(dbus.SignatureOf(args...))
	}
	call := conn.Send(msg, nil)
	if call.Err != nil {
		return call.Err
	}
	return (<-call.Done).Err
}

// Cancel — отменить назначенное действие или убрать упавшее. Идущее
// обновление не прерывается: ErrBusy.
func (m *Manager) Cancel(p Pending) error {
	if p.Locked && p.Status == Waiting {
		return ErrLocked // systemd и сам откажет (RefuseManualStop)
	}
	name := p.UnitName()
	switch p.Status {
	case Running:
		if p.System() {
			return ErrBusy
		}
		return m.call(p.Request, "StopUnit", name+".service", "replace")
	case Failed:
		return m.call(p.Request, "ResetFailedUnit", name+".service")
	}
	return m.call(p.Request, "StopUnit", name+".timer", "replace")
}

// Schedule — назначить действие: сразу или к сроку. Прежние назначенные
// действия отменяются, кроме неотменяемых (Locked): при них действие
// «сразу» выполняется, а их таймер остаётся, отложенное же назначить
// нельзя (ErrLocked). now — момент выбора (от него считается срок).
func (m *Manager) Schedule(r Request, now time.Time) error {
	if err := r.Check(); err != nil {
		return err
	}
	when, err := r.Delay.Deadline(now)
	if err != nil {
		return err
	}
	var session string
	if r.Action == Logout {
		if session, err = m.Session(); err != nil {
			return err
		}
	}
	old, err := m.List()
	if err != nil {
		return err
	}
	for _, p := range old {
		if p.Status == Running && p.System() {
			return ErrBusy
		}
		if p.Status == Waiting && p.Locked && !when.IsZero() {
			return ErrLocked // прежнее не отменить — второго таймера не будет
		}
	}
	// Автосон — до выхода: после него окна уже не будет. Пока сессия
	// открыта, сторож не усыпляет, так что отложенному выходу он не мешает.
	if r.Action == Logout {
		cur, err := m.Autosleep()
		if err != nil {
			return err
		}
		if r.Autosleep != cur {
			if err := SetAutosleep(r.Autosleep); err != nil {
				return err
			}
		}
	}
	for _, p := range old {
		if p.Status == Waiting && p.Locked {
			continue
		}
		if err := m.Cancel(p); err != nil {
			return err
		}
	}
	name := r.UnitName()
	svc := serviceProps(r, session)
	if when.IsZero() {
		// Служба «сразу» работает, пока идёт действие (обновление может
		// идти долго), поэтому её не ждём: окно увидит её как Running.
		return m.call(r, "StartTransientUnit", name+".service", "fail", svc, []auxUnit{})
	}
	err = m.call(r, "StartTransientUnit", name+".timer", "fail", timerProps(r, when),
		[]auxUnit{{Name: name + ".service", Props: svc}})
	if err != nil {
		return err
	}
	return m.waitActive(m.conn(r), name+".timer")
}

// Сколько ждать, пока systemd запустит только что созданный таймер.
const (
	startWait  = 2 * time.Second
	startCheck = 20 * time.Millisecond
)

// waitActive ждёт, пока юнит станет active: systemd создаёт таймер сразу,
// а запускает чуть позже, и до этого List его не видит.
func (m *Manager) waitActive(conn *dbus.Conn, unit string) error {
	for deadline := time.Now().Add(startWait); ; {
		us, err := units(conn)
		if err != nil {
			return err
		}
		for _, u := range us {
			if u.Name == unit && u.ActiveState == "active" {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s did not start", unit)
		}
		time.Sleep(startCheck)
	}
}

// property и auxUnit — свойства переходной службы и таймера для
// StartTransientUnit (a(sv) и a(sa(sv))).
type property struct {
	Name  string
	Value dbus.Variant
}

type auxUnit struct {
	Name  string
	Props []property
}

// execCommand — одна команда ExecStart: (путь, argv, игнорировать сбой).
type execCommand struct {
	Path   string
	Argv   []string
	Ignore bool
}

func prop(name string, v any) property { return property{name, dbus.MakeVariant(v)} }

// serviceProps — служба, которая выполняет действие.
func serviceProps(r Request, session string) []property {
	var exec []execCommand
	for _, c := range r.Commands(session) {
		exec = append(exec, execCommand{Path: c.Argv[0], Argv: c.Argv, Ignore: c.IgnoreFailure})
	}
	ps := []property{
		prop("Description", r.Description()),
		prop("Type", "oneshot"),
		prop("ExecStart", exec),
	}
	if r.System() {
		// Обновление идёт от root, а у системных служб нет HOME: хуки pacman,
		// которым он нужен (например, ранжирование зеркал через parallel),
		// иначе ругаются в журнал.
		ps = append(ps, prop("Environment", []string{"HOME=/root"}))
	}
	return ps
}

// timerProps — таймер, который запустит службу в момент when.
func timerProps(r Request, when time.Time) []property {
	ps := []property{
		prop("Description", r.Description()),
		prop("OnCalendar", calendar(when)),
		prop("AccuracyUSec", uint64(time.Second/time.Microsecond)),
		prop("RemainAfterElapse", false),
	}
	if r.Locked {
		ps = append(ps, prop("RefuseManualStop", true)) // systemctl stop откажет
	}
	return ps
}

// Session — графическая сессия, из которой выходит Logout: та, что logind
// считает основной у пользователя (User.Display).
func (m *Manager) Session() (string, error) {
	obj := m.system.Object(login1Name, login1Path)
	var user dbus.ObjectPath
	if err := obj.Call(ifLogin1+".GetUser", 0, uint32(os.Getuid())).Store(&user); err != nil {
		return "", err
	}
	v, err := m.system.Object(login1Name, user).GetProperty(ifUser + ".Display")
	if err != nil {
		return "", err
	}
	var display struct {
		ID   string
		Path dbus.ObjectPath
	}
	if err := dbus.Store([]any{v.Value()}, &display); err != nil {
		return "", err
	}
	if display.ID == "" {
		return "", ErrNoSession
	}
	return display.ID, nil
}
