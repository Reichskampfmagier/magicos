package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

// startWindow — сколько рекордер должен проработать, чтобы считать, что
// кодировщик видеокарты запустился. Сбой кодировщика (например, NVENC
// «out of memory», когда видеопамять занята нейросетью) виден за доли
// секунды.
const startWindow = 5 * time.Second

// forwarded — сигналы, которые screenspy передаёт рекордеру: SIGUSR1 —
// сохранить повтор, SIGINT — дописать запись и выйти, SIGTERM — остановка
// службы. Служба шлёт их главному процессу (KillMode=mixed), то есть сюда.
var forwarded = []os.Signal{syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP}

// cpuArgs — переход на кодирование процессором (только h264, он и стоит).
var cpuArgs = []string{"-encoder", "cpu"}

// runRecorder запускает рекордер с кодировщиком видеокарты. Если тот сразу
// упал, а остановку никто не просил, — запускает ещё раз с кодированием
// процессором: медленнее, но запись идёт. -fallback-cpu-encoding этого не
// делает: он помогает, только когда кодировщика у видеокарты нет вовсе.
func runRecorder(bin string, args []string) error {
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, forwarded...)
	defer signal.Stop(sigs)

	stopping := false
	start := time.Now()
	err := runChild(bin, args, sigs, &stopping)
	if err == nil || stopping || time.Since(start) > startWindow {
		return err
	}
	fmt.Fprintln(os.Stderr, "screenspy: gpu encoder failed, switching to cpu encoding")
	return runChild(bin, append(append([]string{}, args...), cpuArgs...), sigs, &stopping)
}

// runChild — рекордер дочерним процессом: вывод — в журнал службы, сигналы
// — ему. stopping — пришёл ли сигнал остановки (тогда сбой не повод
// переходить на процессор).
func runChild(bin string, args []string, sigs <-chan os.Signal, stopping *bool) error {
	cmd := exec.Command(bin, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	for {
		select {
		case s := <-sigs:
			if s == syscall.SIGINT || s == syscall.SIGTERM || s == syscall.SIGHUP {
				*stopping = true
			}
			_ = cmd.Process.Signal(s)
		case err := <-done:
			var exit *exec.ExitError
			if errors.As(err, &exit) && *stopping {
				return nil // остановили сами — не ошибка
			}
			return err
		}
	}
}
