package main

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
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
	audio := s.Record.Audio && recordAudio(output)
	return runRecorder(bin, screenspy.RecordArgs(s, output, hook(), audio, time.Now()))
}

// recordAudio — у этого ли монитора звук записи: он первый по порядку sway
// из записываемых. Записи всех мониторов запускаются по порядку sway
// (recordAll), поэтому первый всегда видит себя первым, а остальные уже
// видят его. Не узнать — звук у него.
func recordAudio(output string) bool {
	st, err := readState()
	if err != nil {
		return true
	}
	on := recording(st)
	if !slices.Contains(on, output) {
		on = append(on, output)
	}
	outs, _ := screenspy.Outputs()
	return screenspy.AudioOutput(on, outs) == output
}

func readState() (screenspy.State, error) {
	conn, err := userbus.Connect()
	if err != nil {
		return screenspy.State{}, err
	}
	defer conn.Close()
	return screenspy.ReadState(conn)
}

// recordToggle — идёт запись (на любом мониторе) — остановить её всю, нет —
// начать: all — на всех мониторах, иначе на мониторе с фокусом. Это клавиши
// sway; выбор монитора в окне действует только на запись из окна.
func recordToggle(all bool) error {
	st, err := readState()
	if err != nil {
		return err
	}
	if running := recording(st); len(running) > 0 {
		return recordStopAll(running)
	}
	outs, err := screenspy.Outputs()
	if err != nil {
		return err
	}
	choice := ""
	if all {
		choice = screenspy.AllOutputs
	}
	targets := recordTargets(choice, outs)
	if len(targets) == 0 {
		return fmt.Errorf("no monitor to record")
	}
	return recordStartAll(targets)
}

// recordTargets — какие мониторы записывать по выбору choice: все по
// порядку sway (AllOutputs), монитор с фокусом ("") или названный.
func recordTargets(choice string, outs []screenspy.Output) []string {
	if choice == screenspy.AllOutputs {
		var names []string
		for _, o := range outs {
			names = append(names, o.Name)
		}
		return names
	}
	o := choice
	if o == "" {
		o = screenspy.Focused(outs)
	}
	if o == "" {
		return nil
	}
	return []string{o}
}

// recording — мониторы, на которых сейчас идёт запись.
func recording(st screenspy.State) []string {
	var outs []string
	for out, u := range st.Record {
		if u.Running() {
			outs = append(outs, out)
		}
	}
	slices.Sort(outs)
	return outs
}

// recordStartAll — запустить записи по порядку (первый — со звуком).
func recordStartAll(outs []string) error {
	for _, o := range outs {
		if !screenspy.ValidOutput(o) {
			return fmt.Errorf("bad monitor name %q", o)
		}
		if err := systemctl("start", screenspy.RecordUnit(o)); err != nil {
			return err
		}
	}
	notify("recording started", joinOutputs(outs))
	return nil
}

// recordStopAll — остановить записи. Остановка ждёт, пока файл дописан;
// «recording saved» покажет saved.
func recordStopAll(outs []string) error {
	units := make([]string, 0, len(outs))
	for _, o := range outs {
		if !screenspy.ValidOutput(o) {
			return fmt.Errorf("bad monitor name %q", o)
		}
		units = append(units, screenspy.RecordUnit(o))
	}
	return systemctl(append([]string{"stop"}, units...)...)
}

func joinOutputs(outs []string) string {
	s := ""
	for i, o := range outs {
		if i > 0 {
			s += " · "
		}
		s += o
	}
	return s
}
