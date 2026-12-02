// Package power — логика powermenu: выход, сон, перезагрузка и выключение,
// сразу или отложенно, с обновлением перед выключением и автосном после
// выхода.
//
// Своего состояния у powermenu нет: отложенное действие — таймер systemd
// (magicos-power-*.timer), автосон — служба-сторож magicos-autosleep
// (включена или нет). Утилита их показывает и меняет.
package power

import (
	"errors"
	"time"
)

// Action — что делаем с компьютером.
type Action int

const (
	Logout Action = iota
	Suspend
	Reboot
	Poweroff
)

// Actions — действия в порядке меню.
var Actions = []Action{Logout, Suspend, Reboot, Poweroff}

// Name — короткое имя действия: оно же в имени таймера и в подписях.
func (a Action) Name() string {
	switch a {
	case Logout:
		return "logout"
	case Suspend:
		return "suspend"
	case Reboot:
		return "reboot"
	case Poweroff:
		return "poweroff"
	}
	return ""
}

// actionByName — действие по имени; false — такого нет.
func actionByName(s string) (Action, bool) {
	for _, a := range Actions {
		if a.Name() == s {
			return a, true
		}
	}
	return 0, false
}

// CanUpdate — можно ли обновить систему перед действием: только перед
// перезагрузкой и выключением.
func (a Action) CanUpdate() bool { return a == Reboot || a == Poweroff }

// CanAutosleep — есть ли у действия настройка автосна: только у выхода.
func (a Action) CanAutosleep() bool { return a == Logout }

// DelayMode — когда выполнить действие.
type DelayMode int

const (
	Now DelayMode = iota // сразу
	In                   // через время: «in 1h 30m»
	At                   // к моменту: «at 23:30»
)

// MaxDelay — дальше всего, на сколько можно отложить «через время».
// «К моменту» — всегда в ближайшие сутки.
const MaxDelay = 24 * time.Hour

// Delay — когда выполнить действие.
type Delay struct {
	Mode DelayMode
	In   time.Duration // для In: через сколько
	At   int           // для At: минуты от полуночи, 0–1439
}

// Ошибки параметров.
var (
	ErrBadDelay  = errors.New("bad delay")
	ErrBadTime   = errors.New("bad time")
	ErrNoUpdate  = errors.New("update only before reboot or poweroff")
	ErrNoAutoSlp = errors.New("autosleep only for logout")
	ErrLocked    = errors.New("can't be canceled")
)

// Deadline — когда сработает действие, если выбрать его в момент now.
// Для Now — нулевое время. «К моменту» — сегодня, а если это время уже
// прошло или наступает прямо сейчас — завтра. Секунды отбрасываются:
// «at 23:30» — ровно 23:30:00.
func (d Delay) Deadline(now time.Time) (time.Time, error) {
	switch d.Mode {
	case Now:
		return time.Time{}, nil
	case In:
		if d.In < time.Minute || d.In > MaxDelay {
			return time.Time{}, ErrBadDelay
		}
		return now.Add(d.In).Truncate(time.Second), nil
	case At:
		if d.At < 0 || d.At >= 24*60 {
			return time.Time{}, ErrBadTime
		}
		y, mo, day := now.Date()
		t := time.Date(y, mo, day, d.At/60, d.At%60, 0, 0, now.Location())
		if !t.After(now) {
			t = time.Date(y, mo, day+1, d.At/60, d.At%60, 0, 0, now.Location())
		}
		return t, nil
	}
	return time.Time{}, ErrBadDelay
}

// OnError — что делать, если обновление перед действием не удалось.
type OnError int

const (
	StopOnError OnError = iota // не выключать: ошибка ждёт человека
	GoOnError                  // всё равно выключить или перезагрузить
)

// Autosleep — засыпать ли компьютеру, когда из системы вышли.
type Autosleep int

const (
	AutosleepOff    Autosleep = iota // не засыпать
	AutosleepOnce                    // только после этого выхода
	AutosleepAlways                  // всегда
)

// Name — имя положения: оно же аргумент помощника power-conf.
func (s Autosleep) Name() string {
	switch s {
	case AutosleepOnce:
		return "once"
	case AutosleepAlways:
		return "always"
	}
	return "off"
}

// AutosleepAfter — через сколько после выхода компьютер засыпает.
const AutosleepAfter = 30 * time.Second

// Request — выбранное действие со всеми параметрами второго меню.
type Request struct {
	Action    Action
	Delay     Delay
	Update    bool      // обновить систему через pacman перед действием
	OnError   OnError   // только при Update
	Autosleep Autosleep // только для Logout

	// Locked — таймер нельзя отменить: ни из powermenu, ни systemctl stop
	// (RefuseManualStop). Его ставит принудительное меню sleep-saver, если
	// так выбрано в intrusive. Сработает — и пропадёт сам.
	Locked bool
}

// Check — параметры подходят действию. Delay проверяет Deadline.
func (r Request) Check() error {
	if r.Update && !r.Action.CanUpdate() {
		return ErrNoUpdate
	}
	if r.Autosleep != AutosleepOff && !r.Action.CanAutosleep() {
		return ErrNoAutoSlp
	}
	return nil
}
