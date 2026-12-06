package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"magicos/internal/power"
)

// Сторож автосна: раз в секунду считает сессии людей и, когда никого нет
// power.AutosleepAfter, усыпляет компьютер. Решает power.IdleWatch, здесь —
// только logind.

const (
	login1Name = "org.freedesktop.login1"
	login1Path = dbus.ObjectPath("/org/freedesktop/login1")
	ifLogin1   = login1Name + ".Manager"
	ifSession  = login1Name + ".Session"
)

// checkEvery — как часто проверять сессии.
const checkEvery = time.Second

func watch(once bool) error {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return err
	}
	defer conn.Close()
	// Пробуждение — сигнал PrepareForSleep(false).
	if err := conn.AddMatchSignal(dbus.WithMatchInterface(ifLogin1), dbus.WithMatchObjectPath(login1Path),
		dbus.WithMatchMember("PrepareForSleep")); err != nil {
		return err
	}
	sig := make(chan *dbus.Signal, 16)
	conn.Signal(sig)

	w := power.IdleWatch{Once: once, After: power.AutosleepAfter}
	warned := false // ошибку записи отсчёта — один раз
	tick := time.NewTicker(checkEvery)
	defer tick.Stop()
	for {
		v := power.Wait
		select {
		case s := <-sig:
			if len(s.Body) == 1 {
				if before, _ := s.Body[0].(bool); !before {
					v = w.Resumed(time.Now())
				}
			}
		case <-tick.C:
			n, err := people(conn)
			if err != nil {
				fmt.Fprintln(os.Stderr, "power-conf: sessions:", err)
				continue // logind перезапускается — проверим в следующий раз
			}
			now, held := time.Now(), inhibited(conn)
			v = w.Check(now, n, held)
			// Отсчёт для экрана входа; не вышло — автосон всё равно работает.
			if err := power.WriteAutosleepStatus(power.AutosleepStatusPath, power.NewAutosleepStatus(now, &w, held)); err != nil && !warned {
				fmt.Fprintln(os.Stderr, "power-conf: status:", err)
				warned = true
			}
		}
		switch v {
		case power.SleepNow:
			if err := suspend(conn); err != nil {
				fmt.Fprintln(os.Stderr, "power-conf: suspend:", err)
				w.Failed()
			}
		case power.WatchDone:
			return nil
		}
	}
}

// suspend — усыпить компьютер через logind.
func suspend(conn *dbus.Conn) error {
	return conn.Object(login1Name, login1Path).Call(ifLogin1+".Suspend", 0, false).Err
}

// inhibited — сон сейчас запрещён: кто-то держит блокировку сна или
// простоя (например, pacman во время обновления перед выключением). root
// logind пропустил бы мимо блокировок, поэтому проверяем сами.
func inhibited(conn *dbus.Conn) bool {
	v, err := conn.Object(login1Name, login1Path).GetProperty(ifLogin1 + ".BlockInhibited")
	if err != nil {
		return true // не знаем — не усыпляем
	}
	s, _ := v.Value().(string)
	return blocksSleep(s)
}

// blocksSleep — среди блокировок («shutdown:sleep:idle») есть сон или простой.
func blocksSleep(what string) bool {
	for _, w := range strings.Split(what, ":") {
		if w == "sleep" || w == "idle" {
			return true
		}
	}
	return false
}

// people — сколько открыто сессий людей: класс user, не закрывающихся.
func people(conn *dbus.Conn) (int, error) {
	var list []struct {
		ID   string
		UID  uint32
		User string
		Seat string
		Path dbus.ObjectPath
	}
	if err := conn.Object(login1Name, login1Path).Call(ifLogin1+".ListSessions", 0).Store(&list); err != nil {
		return 0, err
	}
	n := 0
	for _, s := range list {
		if ok, err := person(conn, s.Path); err == nil && ok {
			n++
		}
	}
	return n, nil
}

// person — сессия человека: класс user и не в состоянии closing.
func person(conn *dbus.Conn, path dbus.ObjectPath) (bool, error) {
	obj := conn.Object(login1Name, path)
	class, err := obj.GetProperty(ifSession + ".Class")
	if err != nil {
		return false, err
	}
	state, err := obj.GetProperty(ifSession + ".State")
	if err != nil {
		return false, err
	}
	return class.Value() == "user" && state.Value() != "closing", nil
}
