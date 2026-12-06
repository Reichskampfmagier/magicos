package main

import (
	"fmt"
	"os"
	"os/exec"
	"time"

	"magicos/internal/screenspy"
	"magicos/internal/userbus"
)

// runRecord — запись монитора в файл: настройки из файла и gpu-screen-recorder
// через runRecorder (сигналы службы — ему, сбой кодировщика видеокарты —
// запись процессором). Файл называется по времени начала.
func runRecord(output string) error {
	if !screenspy.ValidOutput(output) {
		return fmt.Errorf("bad monitor name %q", output)
	}
	s, err := screenspy.Load()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.RecordDir(), 0o755); err != nil {
		return err
	}
	bin, err := exec.LookPath(screenspy.Recorder)
	if err != nil {
		return err
	}
	return runRecorder(bin, screenspy.RecordArgs(s, output, hook(), time.Now()))
}

// recordToggle — идёт запись (на любом мониторе) — остановить её, нет —
// начать на мониторе из настроек или, если он не выбран, на мониторе с
// фокусом.
func recordToggle() error {
	conn, err := userbus.Connect()
	if err != nil {
		return err
	}
	st, err := screenspy.ReadState(conn)
	conn.Close()
	if err != nil {
		return err
	}
	if running := recording(st); len(running) > 0 {
		for _, out := range running {
			if err := recordStop(out); err != nil {
				return err
			}
		}
		return nil
	}
	s, err := screenspy.Load()
	if err != nil {
		return err
	}
	out := s.Record.Output
	if out == "" {
		outs, err := screenspy.Outputs()
		if err != nil {
			return err
		}
		out = screenspy.Focused(outs)
	}
	if out == "" {
		return fmt.Errorf("no monitor to record")
	}
	return recordStart(out)
}

// recording — мониторы, на которых сейчас идёт запись.
func recording(st screenspy.State) []string {
	var outs []string
	for out, u := range st.Record {
		if u.Running() {
			outs = append(outs, out)
		}
	}
	return outs
}

// recordStart, recordStop — запустить и остановить службу записи монитора.
// Остановка ждёт, пока файл дописан; «recording saved» покажет saved.
func recordStart(out string) error {
	if !screenspy.ValidOutput(out) {
		return fmt.Errorf("bad monitor name %q", out)
	}
	if err := systemctl("start", screenspy.RecordUnit(out)); err != nil {
		return err
	}
	notify("recording started", out)
	return nil
}

func recordStop(out string) error {
	if !screenspy.ValidOutput(out) {
		return fmt.Errorf("bad monitor name %q", out)
	}
	return systemctl("stop", screenspy.RecordUnit(out))
}
