package main

import (
	"errors"
	"time"

	"github.com/godbus/dbus/v5"

	"magicos/internal/polkit"
	"magicos/internal/power"
	"magicos/internal/userbus"
)

// backend — всё, что модель просит у системы. Тесты подставляют своё.
type backend interface {
	List() ([]power.Pending, error)        // назначенные действия
	Schedule(r power.Request) error        // назначить (пароль спросит polkit)
	Cancel(p power.Pending) error          // отменить назначенное или убрать упавшее
	Autosleep() power.Autosleep            // текущее положение автосна
	NextAuth() polkit.Request              // ждать запрос пароля системы
	Updates() (power.Updates, error)       // что ждёт обновления
	Log(p power.Pending) ([]string, error) // вывод службы назначенного действия
	Closed(now time.Time) error            // отметка: принудительное меню закрыли (ForcedMark)
}

// Действия polkit, на которые отвечает наш агент: запуск таймера с
// обновлением (systemd) и автосон (помощник power-conf).
const (
	manageUnits     = "org.freedesktop.systemd1.manage-units"
	autosleepAction = "org.magicos.power.autosleep"
)

// system — настоящая система: systemd пользователя и системный, logind.
type system struct {
	mgr   *power.Manager
	agent *polkit.Agent
}

func connect() (*system, error) {
	user, err := userbus.Connect()
	if err != nil {
		return nil, err
	}
	sys, err := dbus.ConnectSystemBus()
	if err != nil {
		user.Close()
		return nil, err
	}
	agent, err := polkit.New(sys, "/org/magicos/powermenu/polkit", manageUnits, autosleepAction)
	if err != nil {
		user.Close()
		sys.Close()
		return nil, err
	}
	return &system{mgr: power.NewManager(user, sys), agent: agent}, nil
}

func (s *system) List() ([]power.Pending, error) { return s.mgr.List() }

func (s *system) Schedule(r power.Request) error {
	return s.agent.With(func() error { return s.mgr.Schedule(r, time.Now()) })
}

func (s *system) Cancel(p power.Pending) error {
	return s.agent.With(func() error { return s.mgr.Cancel(p) })
}

// Autosleep — текущее положение автосна; не узнали — off.
func (s *system) Autosleep() power.Autosleep {
	a, _ := s.mgr.Autosleep()
	return a
}

func (s *system) NextAuth() polkit.Request { return s.agent.Next() }

func (s *system) Updates() (power.Updates, error) { return power.CheckUpdates() }

func (s *system) Log(p power.Pending) ([]string, error) { return s.mgr.Log(p) }

func (s *system) Closed(now time.Time) error { return writeMark(now) }

// describe — коротко, почему не вышло.
func describe(err error) string {
	var de dbus.Error
	if errors.As(err, &de) {
		switch de.Name {
		case "org.freedesktop.PolicyKit1.Error.Cancelled", "org.freedesktop.DBus.Error.InteractiveAuthorizationRequired":
			return "canceled"
		case "org.freedesktop.DBus.Error.AccessDenied":
			return "not allowed"
		}
	}
	if errors.Is(err, power.ErrBusy) {
		return "update in progress"
	}
	return err.Error()
}
