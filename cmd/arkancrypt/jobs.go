package main

import (
	"context"
	"maps"
	"os"
	"os/signal"
	"slices"
	"sync"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/sys/unix"
)

// jobs — работа в фоне, которую нельзя бросить на полпути: открытие,
// закрытие, создание, бэкап. Окно закрыли, не дождавшись (остановили службу,
// закрыли терминал), — процесс живёт, пока она не кончится, а то, что можно
// отменить без следа (открытие, бэкап, восстановление), отменяет.
type jobs struct {
	ctx    context.Context // отменяется, когда окна больше нет
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu    sync.Mutex
	n     int
	ended map[int]tea.Msg // чем кончились работы, о которых окно ещё не знает
}

// jobMsg — работа с этим номером кончилась; чем — у jobs (take).
type jobMsg int

func newJobs() *jobs {
	j := &jobs{ended: map[int]tea.Msg{}}
	j.ctx, j.cancel = context.WithCancel(context.Background())
	return j
}

// context — от чего отменяется работа (nil — тесты: ни от чего).
func (j *jobs) context() context.Context {
	if j == nil {
		return context.Background()
	}
	return j.ctx
}

// do начинает работу f сразу; команда ждёт её конца. В тестах (nil) работа —
// сама команда.
func (j *jobs) do(f func() tea.Msg) tea.Cmd {
	if j == nil {
		return f
	}
	j.mu.Lock()
	j.n++
	id := j.n
	j.mu.Unlock()
	done := make(chan struct{})
	j.wg.Add(1)
	go func() {
		defer j.wg.Done()
		defer close(done)
		msg := f()
		j.mu.Lock()
		defer j.mu.Unlock()
		j.ended[id] = msg
	}()
	return func() tea.Msg { <-done; return jobMsg(id) }
}

// take — чем кончилась работа: окно о ней узнало.
func (j *jobs) take(id jobMsg) tea.Msg {
	j.mu.Lock()
	defer j.mu.Unlock()
	msg := j.ended[int(id)]
	delete(j.ended, int(id))
	return msg
}

// finish — окна больше нет: отменить, что можно, и дождаться остального.
// Возвращает, чем кончились работы, о которых окно узнать не успело.
func (j *jobs) finish() []tea.Msg {
	j.cancel()
	j.wg.Wait()
	j.mu.Lock()
	defer j.mu.Unlock()
	var late []tea.Msg
	for _, id := range slices.Sorted(maps.Keys(j.ended)) {
		late = append(late, j.ended[id])
	}
	return late
}

// quitOnSignals закрывает окно по SIGTERM (остановили службу), SIGHUP
// (закрыли терминал) и SIGINT. Свой обработчик, а не Bubble Tea: та не знает
// о SIGHUP, и процесс умер бы посреди работы.
func quitOnSignals(prog *tea.Program) {
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, unix.SIGTERM, unix.SIGHUP, unix.SIGINT)
	go func() {
		for range sigs {
			prog.Quit()
		}
	}()
}

// untilSignal — работа команды без окна (backup, restore): ctrl+c и
// остановка её отменяют, и она убирает за собой.
func untilSignal() (context.Context, func()) {
	return signal.NotifyContext(context.Background(), unix.SIGTERM, unix.SIGHUP, unix.SIGINT)
}
