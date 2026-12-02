package main

import (
	"fmt"
	"os"
	"os/exec"
	"sync/atomic"

	"github.com/godbus/dbus/v5"
)

// Когда что-нибудь срабатывает, служба включает сигнал на RingFor и зовёт
// окно часов: magicos-clock --show — открыть его, достать из scratchpad sway,
// где его спрятал win+w, или перенести на рабочий стол, где фокус. Окно
// одно: оно открывается через systemd (WindowUnit) и само видит
// сработавшее по сигналу Changed. Не вышло вызвать — просим systemd
// открыть окно напрямую.

// WindowUnit — единица systemd с окном часов.
const WindowUnit = "magicos-clock.service"

// alerter следит, сколько сработало, и зовёт человека, когда стало больше.
type alerter struct {
	conn *dbus.Conn
	snd  *player
	last atomic.Int64 // сколько сработавшего было в прошлый раз
}

// Update — сейчас сработало n. Стало больше — сигнал и окно (даже если
// окно закрыли, новое сработавшее откроет его снова). Гасить нечего —
// сигнал смолкает.
func (a *alerter) Update(n int) {
	if int64(n) > a.last.Swap(int64(n)) {
		a.snd.Alarm()
		go a.show()
	}
	if n == 0 {
		a.snd.Silence()
	}
}

// ShowCmd — команда, которая зовёт окно часов.
var ShowCmd = []string{"magicos-clock", "--show"}

func (a *alerter) show() {
	if exec.Command(ShowCmd[0], ShowCmd[1:]...).Run() == nil {
		return
	}
	sd := a.conn.Object("org.freedesktop.systemd1", "/org/freedesktop/systemd1")
	// Если прошлые попытки исчерпали перезапуски (графическая сессия долго
	// не поднималась), systemd больше не запустит единицу, пока не сбросить.
	sd.Call("org.freedesktop.systemd1.Manager.ResetFailedUnit", 0, WindowUnit)
	if err := sd.Call("org.freedesktop.systemd1.Manager.StartUnit", 0, WindowUnit, "replace").Err; err != nil {
		fmt.Fprintln(os.Stderr, "clockd: clock window:", err)
	}
}
