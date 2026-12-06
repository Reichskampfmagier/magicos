package main

import (
	"maps"
	"slices"
	"time"

	"github.com/godbus/dbus/v5"

	"magicos/internal/screenspy"
	"magicos/internal/userbus"
)

// snapshot — всё, что показывает окно: настройки, службы в systemd,
// мониторы из sway и сколько места занимают папки.
type snapshot struct {
	conf    screenspy.Settings
	state   screenspy.State
	outputs []screenspy.Output
	sizes   [3]int64 // по screenspy.Kind: сколько занимает папка
}

// replayOn — пишется ли повтор хоть одного монитора (включена служба).
func (s snapshot) replayOn() bool { return len(s.replayEnabled()) > 0 }

// replayEnabled — мониторы с включённым повтором в порядке строк окна.
func (s snapshot) replayEnabled() []string {
	var outs []string
	for _, o := range s.replayOutputs() {
		if s.state.Replay[o].Enabled {
			outs = append(outs, o)
		}
	}
	return outs
}

// replayOutputs — строки мониторов на вкладке повтора: подключённые по
// порядку sway и те, у которых служба повтора есть (даже если монитор
// сейчас отключён).
func (s snapshot) replayOutputs() []string {
	var outs []string
	for _, o := range s.outputs {
		outs = append(outs, o.Name)
	}
	var extra []string
	for o := range s.state.Replay {
		if !slices.Contains(outs, o) {
			extra = append(extra, o)
		}
	}
	slices.Sort(extra)
	return append(outs, extra...)
}

// soundOutput — у какого монитора звук повтора; "" — звук выключен или
// повтор не пишется.
func (s snapshot) soundOutput() string {
	if !s.conf.Replay.Sound {
		return ""
	}
	return screenspy.AudioOutput(s.replayEnabled(), s.outputs)
}

// replayRAM — сколько памяти сейчас занимают работающие повторы.
func (s snapshot) replayRAM() uint64 {
	var n uint64
	for _, u := range s.state.Replay {
		if u.Running() {
			n += u.Memory
		}
	}
	return n
}

// recording — мониторы, на которых идёт запись (по имени), и с какого
// момента (самое раннее начало).
func (s snapshot) recording() (outs []string, since time.Time) {
	for _, o := range slices.Sorted(maps.Keys(s.state.Record)) {
		u := s.state.Record[o]
		if !u.Running() {
			continue
		}
		outs = append(outs, o)
		if since.IsZero() || (!u.Since.IsZero() && u.Since.Before(since)) {
			since = u.Since
		}
	}
	return outs, since
}

// backend — что окно делает с системой (в тестах — подделка).
type backend interface {
	load() (snapshot, error)
	save(screenspy.Settings) error
	replaySwitch(output string, on bool) error
	replayRestart(outputs []string) error
	recordStart(outputs []string) error
	recordStop(outputs []string) error
	setKey(s *screenspy.Settings, a screenspy.Action, combo string) error
}

// sizeEvery — как часто пересчитывать размер папок: обход папки с видео
// быстрый, но раз в секунду незачем.
const sizeEvery = 5 * time.Second

// system — настоящий backend.
type system struct {
	conn    *dbus.Conn // шина пользователя: systemd; nil — не подключились
	sizes   [3]int64
	sizedAt time.Time
	sizedOf screenspy.Settings // для каких папок посчитано
}

func newSystem() *system {
	conn, _ := userbus.Connect() // нет шины — load вернёт ошибку
	return &system{conn: conn}
}

func (b *system) load() (snapshot, error) {
	var s snapshot
	var first error
	keep := func(err error) {
		if first == nil {
			first = err
		}
	}
	var err error
	s.conf, err = screenspy.Load()
	keep(err)
	if b.conn == nil {
		if b.conn, err = userbus.Connect(); err != nil {
			keep(err)
		}
	}
	if b.conn != nil {
		s.state, err = screenspy.ReadState(b.conn)
		keep(err)
	}
	if s.state.Replay == nil {
		s.state = screenspy.State{Replay: map[string]screenspy.Unit{}, Record: map[string]screenspy.Unit{}}
	}
	s.outputs, err = screenspy.Outputs()
	keep(err)

	dirs := func(c screenspy.Settings) [3]string {
		return [3]string{c.ShotsDir(), c.RecordDir(), c.ReplayDir()}
	}
	if time.Since(b.sizedAt) > sizeEvery || dirs(b.sizedOf) != dirs(s.conf) {
		for k := range b.sizes {
			b.sizes[k] = screenspy.DirSize(s.conf.Dir(screenspy.Kind(k)))
		}
		b.sizedAt, b.sizedOf = time.Now(), s.conf
	}
	s.sizes = b.sizes
	return s, first
}

func (b *system) save(c screenspy.Settings) error { return screenspy.Save(c) }

func (b *system) replaySwitch(output string, on bool) error { return replaySwitch(output, on) }

// replayRestart — перезапустить работающие повторы, чтобы они взяли новые
// параметры. Буфер при этом начинается заново.
func (b *system) replayRestart(outputs []string) error {
	for _, o := range outputs {
		if err := systemctl("try-restart", screenspy.ReplayUnit(o)); err != nil {
			return err
		}
	}
	return nil
}

func (b *system) recordStart(outs []string) error { return recordStartAll(outs) }
func (b *system) recordStop(outs []string) error  { return recordStopAll(outs) }

func (b *system) setKey(s *screenspy.Settings, a screenspy.Action, combo string) error {
	return changeKey(s, a, combo)
}
