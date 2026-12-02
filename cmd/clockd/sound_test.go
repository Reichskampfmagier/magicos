package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakePlayer — player с подставным проигрывателем: «звук» длится 600 мс
// (короче 500 мс служба считает проигрыватель сломанным и ждёт).
func fakePlayer(t *testing.T, ringFor time.Duration) *player {
	t.Helper()
	prog := filepath.Join(t.TempDir(), "play")
	if err := os.WriteFile(prog, []byte("#!/bin/sh\nexec sleep 0.6\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &player{file: "x", volume: func() int { return 30 }, prog: prog, ringFor: ringFor}
}

func (p *player) playing() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cur != nil
}

// Сигнал звучит по кругу своё время и смолкает сам, даже если его не
// погасили.
func TestAlarmStopsByItself(t *testing.T) {
	p := fakePlayer(t, 1500*time.Millisecond)
	p.Alarm()
	time.Sleep(1000 * time.Millisecond) // уже второй круг «звука»
	if !p.playing() {
		t.Fatal("silent while ringing")
	}
	time.Sleep(700 * time.Millisecond) // время вышло посреди третьего круга
	if p.playing() {
		t.Fatal("still ringing after its time")
	}
}

// Новое срабатывание продлевает сигнал; Silence гасит сразу.
func TestAlarmExtendAndSilence(t *testing.T) {
	p := fakePlayer(t, time.Second)
	p.Alarm()
	time.Sleep(700 * time.Millisecond)
	p.Alarm()
	time.Sleep(600 * time.Millisecond) // первое время вышло, второе — нет
	if !p.playing() {
		t.Fatal("second alarm did not extend the sound")
	}
	p.Silence()
	time.Sleep(50 * time.Millisecond)
	if p.playing() {
		t.Fatal("still ringing after Silence")
	}
}
