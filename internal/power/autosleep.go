package power

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// Автосон — служба-сторож (помощник power-conf autosleep-watch): пока в
// системе нет ни одной сессии человека, через AutosleepAfter она усыпляет
// компьютер, а после пробуждения считает заново. Штатный IdleAction
// logind для этого не годится: он срабатывает один раз за простой, и
// разбуженный компьютер, в который так никто и не вошёл, больше не засыпал.
//
//   - always — служба magicos-autosleep включена (systemctl enable):
//     положение живёт в systemd и переживает перезагрузку;
//   - once — запущена служба magicos-autosleep-once: усыпляет один раз после
//     выхода и завершается, когда человек вернулся (проснулся компьютер или
//     открылась сессия);
//   - off — обе выключены.
//
// Включает и выключает службы помощник power-conf через pkexec (polkit:
// org.magicos.power.autosleep). Узнать положение может кто угодно.

const (
	AutosleepUnit     = "magicos-autosleep.service"
	AutosleepOnceUnit = "magicos-autosleep-once.service"
	ConfHelper        = "/usr/lib/magicos/power-conf"
)

// LegacyAutosleepConf — файлы настройки logind, которыми автосон был
// устроен раньше. Помощник их убирает.
var LegacyAutosleepConf = []string{
	"/etc/systemd/logind.conf.d/50-magicos-autosleep.conf",
	"/run/systemd/logind.conf.d/50-magicos-autosleep-once.conf",
}

// autosleepState — положение по состоянию служб: включена ли основная
// (UnitFileState) и работает ли разовая.
func autosleepState(fileState string, onceActive bool) Autosleep {
	switch {
	case fileState == "enabled":
		return AutosleepAlways
	case onceActive:
		return AutosleepOnce
	}
	return AutosleepOff
}

// Autosleep — текущее положение автосна (системный systemd, без пароля).
func (m *Manager) Autosleep() (Autosleep, error) {
	obj := m.system.Object(systemdName, systemdPath)
	var fileState string
	if err := obj.Call(ifManager+".GetUnitFileState", 0, AutosleepUnit).Store(&fileState); err != nil {
		var de dbus.Error
		if !errors.As(err, &de) || de.Name != "org.freedesktop.DBus.Error.FileNotFound" {
			return AutosleepOff, err
		}
		// Служба не установлена — автосна нет.
	}
	us, err := units(m.system, AutosleepOnceUnit)
	if err != nil {
		return AutosleepOff, err
	}
	once := false
	for _, u := range us {
		once = once || u.ActiveState == "active" || u.ActiveState == "activating"
	}
	return autosleepState(fileState, once), nil
}

// Коды выхода pkexec.
const (
	pkexecDismissed = 126 // окно пароля закрыли
	pkexecDenied    = 127 // не разрешено или пароль неверный
)

var (
	ErrNoHelper = errors.New("helper is not installed")
	ErrCanceled = errors.New("canceled")
	ErrDenied   = errors.New("not allowed")
)

// SetAutosleep — новое положение автосна через помощника.
func SetAutosleep(s Autosleep) error {
	if _, err := os.Stat(ConfHelper); err != nil {
		return ErrNoHelper
	}
	out, err := exec.Command("pkexec", "--disable-internal-agent", ConfHelper, "autosleep", s.Name()).CombinedOutput()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		switch ee.ExitCode() {
		case pkexecDismissed:
			return ErrCanceled
		case pkexecDenied:
			return ErrDenied
		}
		if len(out) > 0 {
			return fmt.Errorf("autosleep: %s", firstLine(out))
		}
	}
	return err
}

// firstLine — первая строка вывода, без перевода строки.
func firstLine(b []byte) string {
	s, _, _ := strings.Cut(string(b), "\n")
	return s
}

// Verdict — что делать сторожу автосна после очередной проверки.
type Verdict int

const (
	Wait      Verdict = iota // ничего, проверить позже
	SleepNow                 // усыпить компьютер
	WatchDone                // разовый сторож отработал: человек вернулся
)

// IdleWatch — решения сторожа автосна. Время — монотонное (time.Now в
// Go): пока компьютер спит, оно не идёт, поэтому сон не засчитывается в
// простой.
type IdleWatch struct {
	Once  bool          // только в этот раз
	After time.Duration // сколько ждать без сессий

	away    time.Time // с какого момента никого нет; нулевое — кто-то есть
	wasAway bool      // человек уже выходил (для Once)
	slept   bool      // уже усыпили (для Once)
}

// Check — проверка в момент now: people — открытых сессий людей,
// inhibited — сон сейчас запрещён (идёт обновление и т. п.).
func (w *IdleWatch) Check(now time.Time, people int, inhibited bool) Verdict {
	if people > 0 {
		w.away = time.Time{}
		if w.Once && w.wasAway {
			return WatchDone // вышел и вернулся, не дождавшись сна
		}
		return Wait
	}
	if w.away.IsZero() {
		w.away, w.wasAway = now, true
	}
	if inhibited || now.Sub(w.away) < w.After || (w.Once && w.slept) {
		return Wait
	}
	w.away = now // если сон не случится, следующая попытка — снова через After
	w.slept = true
	return SleepNow
}

// Failed — усыпить не вышло: разовый сторож попробует снова.
func (w *IdleWatch) Failed() { w.slept = false }

// Resumed — компьютер проснулся в момент now: простой считается заново.
// Для Once после нашего сна — конец.
func (w *IdleWatch) Resumed(now time.Time) Verdict {
	if w.Once && w.slept {
		return WatchDone
	}
	if !w.away.IsZero() {
		w.away = now
	}
	return Wait
}

// Left — сколько осталось до сна в момент now. counting — отсчёт идёт:
// никого нет и разовый сторож ещё не усыплял.
func (w *IdleWatch) Left(now time.Time) (left time.Duration, counting bool) {
	if w.away.IsZero() || (w.Once && w.slept) {
		return 0, false
	}
	return max(w.After-now.Sub(w.away), 0), true
}
