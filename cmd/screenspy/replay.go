package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"

	"magicos/internal/screenspy"
	"magicos/internal/userbus"
)

// hookEnv — путь к скрипту после сохранения вместо SavedHook: для проверки
// из репозитория, пока пакет не установлен.
const hookEnv = "SCREENSPY_HOOK"

// hook — скрипт после сохранения; его нет — без уведомления, но повтор пишется.
func hook() string {
	h := screenspy.SavedHook
	if e := os.Getenv(hookEnv); e != "" {
		h = e
	}
	if _, err := os.Stat(h); err != nil {
		return ""
	}
	return h
}

// runReplay — повтор монитора: настройки из файла и gpu-screen-recorder
// дочерним процессом (runRecorder): сигналы службы (SIGUSR1 — сохранить)
// screenspy передаёт ему, а при сбое кодировщика видеокарты перезапускает
// его с кодированием процессором. Звук — только у первого из мониторов с
// включённым повтором.
func runReplay(output string) error {
	if !screenspy.ValidOutput(output) {
		return fmt.Errorf("bad monitor name %q", output)
	}
	s, err := screenspy.Load()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(screenspy.ReplayOutDir(s, output), 0o755); err != nil {
		return err
	}
	bin, err := exec.LookPath(screenspy.Recorder)
	if err != nil {
		return err
	}
	return runRecorder(bin, screenspy.ReplayArgs(s, output, hook(), s.Replay.Sound && replayAudio(output)))
}

// replayAudio — у этого ли монитора звук повтора: он первый по порядку sway
// из мониторов с включённым повтором. Не узнать — звук у него (лучше лишний
// звук, чем никакого).
func replayAudio(output string) bool {
	conn, err := userbus.Connect()
	if err != nil {
		return true
	}
	defer conn.Close()
	st, err := screenspy.ReadState(conn)
	if err != nil {
		return true
	}
	var on []string
	for o, u := range st.Replay {
		if u.Enabled {
			on = append(on, o)
		}
	}
	if !slices.Contains(on, output) {
		on = append(on, output)
	}
	outs, _ := screenspy.Outputs()
	return screenspy.AudioOutput(on, outs) == output
}

// replaySwitch — включить или выключить повтор монитора: служба включается
// (переживает вход) и сразу запускается, или наоборот.
func replaySwitch(output string, on bool) error {
	if !screenspy.ValidOutput(output) {
		return fmt.Errorf("bad monitor name %q", output)
	}
	verb := "disable"
	if on {
		verb = "enable"
	}
	return systemctl(verb, "--now", screenspy.ReplayUnit(output))
}

// errReplayOff — сохранять нечего: ни один повтор не работает.
var errReplayOff = errors.New("instant replay is off")

// save — сохранить повтор всех работающих мониторов: SIGUSR1 главному
// процессу службы (gpu-screen-recorder). Файл и уведомление — в saved.
func save() error {
	conn, err := userbus.Connect()
	if err != nil {
		return err
	}
	defer conn.Close()
	st, err := screenspy.ReadState(conn)
	if err != nil {
		return err
	}
	n := 0
	for out, u := range st.Replay {
		if !u.Running() {
			continue
		}
		if err := killUnit(conn, screenspy.ReplayUnit(out), syscall.SIGUSR1); err != nil {
			return err
		}
		n++
	}
	if n == 0 {
		notify("instant replay is off", "")
		return errReplayOff
	}
	return nil
}

// killUnit — сигнал главному процессу службы (systemctl kill --kill-whom=main).
func killUnit(conn *dbus.Conn, unit string, sig syscall.Signal) error {
	return conn.Object("org.freedesktop.systemd1", "/org/freedesktop/systemd1").
		Call("org.freedesktop.systemd1.Manager.KillUnit", 0, unit, "main", int32(sig)).Err
}

// saved — gpu-screen-recorder сохранил файл: запомнить для сводки и
// показать уведомление.
func saved(path, gsrType string) error {
	last := screenspy.Saved{Kind: screenspy.KindOf(gsrType), Path: path, Time: time.Now()}
	err := screenspy.SaveLast(last)
	notify(last.Kind+" saved", screenspy.Short(path))
	return err
}

// notify — уведомление рабочего стола; не вышло — не страшно.
func notify(summary, body string) {
	args := []string{"-a", "screenspy", summary}
	if body != "" {
		args = append(args, body)
	}
	_ = exec.Command("notify-send", args...).Run()
}

func systemctl(args ...string) error {
	cmd := exec.Command("systemctl", append([]string{"--user"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		if len(out) > 0 {
			return fmt.Errorf("systemctl %v: %s", args, out)
		}
		return err
	}
	return nil
}
