package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"magicos/internal/power"
)

// Принудительное меню (--forced) открывает sleep-saver (SleepSaver.qml) в
// своё время после отхода ко сну: поверх всех окон, в левом верхнем углу
// экрана. В нём только logout, reboot и poweroff, сразу, без отложения;
// перезагрузка — всегда с обновлением, при сбое обновления — только
// продолжить.
//
// Закрыть его можно (q, Esc), но тогда ставится выход через
// ForcedLogoutIn, и sleep-saver открывает меню снова — уже с отсчётом.
// После второго закрытия sleep-saver его больше не открывает, а таймер
// идёт дальше. Что меню закрыли сами, а не упало, sleep-saver узнаёт по
// отметке ForcedMark: код выхода kitty не передаёт.
//
// Отменить таймер выхода можно (X, как любое назначенное действие), если
// в intrusive не выбрано иное: тогда sleep-saver запускает меню с
// --locked, и таймер ставится неотменяемым (power.Request.Locked) — его не
// отменить ни здесь, ни в обычном powermenu, ни systemctl stop.

// ForcedLogoutIn — через сколько выход, если принудительное меню закрыли.
const ForcedLogoutIn = 5 * time.Minute

// ForcedMark — отметка «меню закрыли» в $XDG_RUNTIME_DIR: {"closed": мс}.
const ForcedMark = "magicos-forced-powermenu.json"

// forcedClose — принудительное меню закрывают в момент now: ставит выход
// через ForcedLogoutIn, если раньше ничего не случится, и оставляет
// отметку. Уже идущее действие и то, что сработает раньше, не трогает.
// locked — таймер выхода нельзя отменить.
func forcedClose(b backend, now time.Time, locked bool) error {
	ps, err := b.List()
	if err != nil {
		return err
	}
	sooner := false
	for _, p := range ps {
		if p.Status == power.Running || p.Status == power.Waiting && !p.When.After(now.Add(ForcedLogoutIn)) {
			sooner = true
		}
	}
	if !sooner {
		r := power.Request{Action: power.Logout, Delay: power.Delay{Mode: power.In, In: ForcedLogoutIn}, Autosleep: b.Autosleep(), Locked: locked}
		if err := b.Schedule(r); err != nil {
			return err
		}
	}
	return b.Closed(now)
}

// writeMark пишет отметку ForcedMark: момент закрытия.
func writeMark(now time.Time) error {
	run := os.Getenv("XDG_RUNTIME_DIR")
	if run == "" {
		return errors.New("XDG_RUNTIME_DIR is not set")
	}
	b, _ := json.Marshal(struct {
		Closed int64 `json:"closed"`
	}{now.UnixMilli()})
	return os.WriteFile(filepath.Join(run, ForcedMark), b, 0o644)
}
