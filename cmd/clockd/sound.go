package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// Звук сигнала. Когда что-нибудь срабатывает, служба RingFor играет по
// кругу звук будильника из системной темы звуков (sound-theme-freedesktop)
// через pw-play из PipeWire. Своего проигрывателя нет.

// SoundName — звук сигнала в теме звуков freedesktop.
const SoundName = "sounds/freedesktop/stereo/alarm-clock-elapsed.oga"

// PreviewFor — сколько звучит проба громкости.
const PreviewFor = 1500 * time.Millisecond

// soundFile ищет звук в папках данных XDG ($XDG_DATA_HOME, потом
// $XDG_DATA_DIRS): так звук можно подменить своим, не трогая системный.
func soundFile() (string, error) {
	var dirs []string
	if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
		dirs = append(dirs, d)
	} else if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".local", "share"))
	}
	sys := os.Getenv("XDG_DATA_DIRS")
	if sys == "" {
		sys = "/usr/local/share:/usr/share"
	}
	dirs = append(dirs, filepath.SplitList(sys)...)
	for _, d := range dirs {
		f := filepath.Join(d, SoundName)
		if _, err := os.Stat(f); err == nil {
			return f, nil
		}
	}
	return "", errors.New(SoundName + " not found (package sound-theme-freedesktop)")
}

// gain — громкость потока для pw-play из процентов. Слух воспринимает
// громкость не линейно, поэтому проценты — по кубу, как у pactl.
func gain(percent int) string {
	g := math.Pow(float64(percent)/100, 3)
	return strconv.FormatFloat(g, 'f', 4, 64)
}

// RingFor — сколько звучит сигнал после срабатывания. Дальше сработавшее
// ждёт молча: окно часов показывает его, пока его не погасят.
const RingFor = 15 * time.Second

// player играет сигнал по кругу и пробы громкости. Звучит что-то одно:
// сигнал обрывает пробу, а пока звучит сигнал, пробы молчат.
type player struct {
	file    string
	volume  func() int    // текущая громкость, %
	prog    string        // проигрыватель; пусто — pw-play (в тестах — подставной)
	ringFor time.Duration // сколько звучит сигнал; 0 — RingFor

	mu      sync.Mutex
	until   time.Time // до какого момента звучит сигнал
	looping bool      // горутина сигнала работает
	cur     *exec.Cmd // что звучит сейчас
}

// ringingLocked — должен ли сейчас звучать сигнал. Вызывается под p.mu.
func (p *player) ringingLocked() bool { return time.Now().Before(p.until) }

// Alarm — что-то сработало: сигнал звучит RingFor от этого момента (если
// уже звучит — столько же от этого момента).
func (p *player) Alarm() {
	if p.file == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.ringingLocked() {
		p.killLocked() // проба уступает сигналу
	}
	d := p.ringFor
	if d == 0 {
		d = RingFor
	}
	p.until = time.Now().Add(d)
	if !p.looping {
		p.looping = true
		go p.loop()
	}
}

// Silence — гасить нечего: сигнал смолкает сразу.
func (p *player) Silence() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ringingLocked() {
		p.killLocked()
	}
	p.until = time.Time{}
}

// Preview — коротко сыграть сигнал с громкостью percent (её ещё не
// сохранили: человек только выбирает). Пока звучит сам сигнал, проба
// молчит — его и так слышно.
func (p *player) Preview(percent int) {
	if p.file == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ringingLocked() {
		return
	}
	p.killLocked()
	cmd := p.startLocked(percent)
	if cmd == nil {
		return
	}
	stop := time.AfterFunc(PreviewFor, func() { cmd.Process.Kill() })
	go func() {
		cmd.Wait()
		stop.Stop()
		p.forget(cmd)
	}()
}

// Restart — громкость сменилась: звучащий сигнал начинается заново уже с
// ней (горутина сигнала сама запустит его снова).
func (p *player) Restart() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ringingLocked() {
		p.killLocked()
	}
}

// Stop — замолчать совсем (служба останавливается).
func (p *player) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.until = time.Time{}
	p.killLocked()
}

// loop играет сигнал раз за разом, пока не выйдет его время. Звук,
// который ещё играет в этот момент, обрывается.
func (p *player) loop() {
	for {
		p.mu.Lock()
		if !p.ringingLocked() {
			p.looping = false
			p.mu.Unlock()
			return
		}
		cmd := p.startLocked(p.volume())
		left := time.Until(p.until)
		p.mu.Unlock()
		began := time.Now()
		if cmd != nil {
			cut := time.AfterFunc(left, func() {
				p.mu.Lock()
				if p.cur == cmd && !p.ringingLocked() {
					p.killLocked()
				}
				p.mu.Unlock()
			})
			cmd.Wait()
			cut.Stop()
			p.forget(cmd)
		}
		// pw-play не запустился или сразу упал (нет PipeWire) — не долбим
		// его без передышки.
		if time.Since(began) < 500*time.Millisecond {
			time.Sleep(time.Second)
		}
	}
}

// startLocked запускает pw-play. Вызывается под p.mu.
func (p *player) startLocked(percent int) *exec.Cmd {
	prog := p.prog
	if prog == "" {
		prog = "pw-play"
	}
	cmd := exec.Command(prog, "--volume", gain(percent), p.file)
	cmd.Stderr = os.Stderr // в журнал службы
	// Служба упала — звук замолкает вместе с ней.
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "clockd: sound:", err)
		return nil
	}
	p.cur = cmd
	return cmd
}

// killLocked обрывает то, что звучит. Вызывается под p.mu.
func (p *player) killLocked() {
	if p.cur != nil {
		p.cur.Process.Kill()
		p.cur = nil
	}
}

// forget — cmd доиграл: если он всё ещё текущий, текущего больше нет.
func (p *player) forget(cmd *exec.Cmd) {
	p.mu.Lock()
	if p.cur == cmd {
		p.cur = nil
	}
	p.mu.Unlock()
}
