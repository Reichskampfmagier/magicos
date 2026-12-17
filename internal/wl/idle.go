package wl

import (
	"errors"
	"sync"
	"time"
)

// Idle — простой пользователя (ext-idle-notify-v1): сколько времени не было
// ввода. Считается настоящее отсутствие ввода: запреты на простой (видео в
// браузере, окна, которые не дают гаснуть экрану) не учитываются — как
// respectInhibitors: false в quickshell. Нужна версия 2 протокола; у
// композитора её нет — простой с запретами, Input сообщает false.
//
// Events получает true — простой начался, false — ввод снова есть. Done
// закрывается, когда соединение с композитором пропало (сеанс кончился или
// композитор упал); Err после этого — причина.
type Idle struct {
	c      *conn
	mu     sync.Mutex // запросы: Set из другого потока, чем чтение
	mgr    uint32
	seat   uint32
	ver    uint32 // версия ext_idle_notifier_v1
	note   uint32 // текущая подписка; 0 — нет
	events chan bool
	done   chan struct{}
	err    error
}

// ErrNoIdle — композитор не сообщает о простое.
var ErrNoIdle = errors.New("wayland: no idle notifier")

// OpenIdle подключается к композитору. Пока Set не вызван, событий нет.
func OpenIdle() (*Idle, error) {
	c, err := dial()
	if err != nil {
		return nil, err
	}
	d := &Idle{c: c, events: make(chan bool, 4), done: make(chan struct{})}
	var reg uint32
	reg = c.newID(func(op uint16, ms *msg) {
		if op != 0 { // global
			return
		}
		name, iface, ver := ms.uint(), ms.string(), ms.uint()
		bind := func(max uint32) uint32 {
			id := c.newID(nil) // события места ввода не нужны
			c.send(reg, 0, name, iface, min(ver, max), id)
			return id
		}
		switch iface {
		case "wl_seat":
			if d.seat == 0 {
				d.seat = bind(1) // первое место ввода: у sway оно одно
			}
		case "ext_idle_notifier_v1":
			d.ver = min(ver, 2)
			d.mgr = bind(2)
		}
	})
	c.send(1, 1, reg) // wl_display.get_registry
	if err := roundtrip(c); err != nil {
		c.c.Close()
		return nil, err
	}
	if d.mgr == 0 || d.seat == 0 {
		c.c.Close()
		return nil, ErrNoIdle
	}
	go d.loop()
	return d, nil
}

// Set — простой после timeout без ввода; 0 — не следить. Новое значение
// заменяет старое: подписка создаётся заново, отсчёт — с этого момента.
func (d *Idle) Set(timeout time.Duration) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.note != 0 {
		d.c.send(d.note, 0) // destroy
		d.c.mu.Lock()
		delete(d.c.handlers, d.note)
		d.c.mu.Unlock()
		d.note = 0
	}
	if timeout > 0 {
		ms := uint32(min(timeout.Milliseconds(), 1<<31))
		d.note = d.c.newID(func(op uint16, _ *msg) {
			switch op {
			case 0: // idled
				d.events <- true
			case 1: // resumed
				d.events <- false
			}
		})
		op := uint16(1) // get_idle_notification: с запретами
		if d.Input() {
			op = 2 // get_input_idle_notification: только ввод
		}
		d.c.send(d.mgr, op, d.note, ms, d.seat)
	}
	return d.c.flush()
}

// Input — простой считается только по вводу, без запретов (версия 2).
func (d *Idle) Input() bool { return d.ver >= 2 }

// Events — начало (true) и конец (false) простоя.
func (d *Idle) Events() <-chan bool { return d.events }

// Done закрывается, когда соединение с композитором пропало.
func (d *Idle) Done() <-chan struct{} { return d.done }

// Err — почему пропало соединение (после Done).
func (d *Idle) Err() error { return d.err }

// Close отключается от композитора.
func (d *Idle) Close() error { return d.c.c.Close() }

func (d *Idle) loop() {
	for {
		if err := d.c.read(); err != nil {
			d.err = err
			close(d.done)
			return
		}
	}
}
