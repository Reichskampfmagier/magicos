package wl

import (
	"errors"

	"golang.org/x/sys/unix"
)

// InputMethod — метод ввода (input-method-unstable-v2), который ничего не
// вводит: он только ставит в поле предварительный текст (preedit) — так
// японская клавиатура показывает слово, которое ещё набирается. Текст
// стоит прямо на месте курсора, подчёркнутый, и в поле не вставляется;
// Preedit("") его убирает. Видно в программах с вводом Wayland
// (text-input-v3: kitty, GTK, Qt, Firefox). Своих окон нет.
//
// Метод ввода у sway один на всех: пока работает InputMethod, fcitx или
// ibus запустить нельзя (и наоборот — тогда придёт Unavailable).

// События InputMethod.
type (
	// Active — поле с вводом Wayland получило (On) или потеряло фокус.
	Active struct{ On bool }
	// Unavailable — место метода ввода уже занято (fcitx, ibus).
	Unavailable struct{}
	// Key — клавиша (код evdev) нажата или отпущена; приходит, пока
	// клавиатура захвачена (Grab).
	Key struct {
		Code    uint32
		Pressed bool
	}
	// Modifiers — какие модификаторы зажаты (маска xkb); пока захвачено.
	Modifiers struct{ Depressed uint32 }
)

// Коды клавиш evdev.
const (
	KeyEsc       = 1
	KeyEnter     = 28
	KeyUp        = 103
	KeyLeft      = 105
	KeyRight     = 106
	KeyDown      = 108
	KeyLeftMeta  = 125
	KeyRightMeta = 126
)

// InputMethod — подключение метода ввода.
type InputMethod struct {
	c      *conn
	im     uint32
	grab   uint32 // захват клавиатуры; 0 — нет
	events chan any
	errc   chan error

	// Пишет только поток чтения.
	serial    uint32 // сколько пришло done: его отдаём в commit
	pending   bool
	pendingOn bool
}

// OpenInputMethod подключается к композитору и занимает место метода ввода.
func OpenInputMethod() (*InputMethod, error) {
	c, err := dial()
	if err != nil {
		return nil, err
	}
	m := &InputMethod{c: c, events: make(chan any, 64), errc: make(chan error, 1)}
	var reg, seat, imm uint32
	reg = c.newID(func(op uint16, ms *msg) {
		if op != 0 { // global
			return
		}
		name, iface, ver := ms.uint(), ms.string(), ms.uint()
		bind := func(want uint32) uint32 {
			id := c.newID(nil)
			c.send(reg, 0, name, iface, min(ver, want), id)
			return id
		}
		switch iface {
		case "wl_seat":
			if seat == 0 {
				seat = bind(1)
			}
		case "zwp_input_method_manager_v2":
			imm = bind(1)
		}
	})
	c.send(1, 1, reg) // wl_display.get_registry
	if err := roundtrip(c); err != nil {
		return nil, err
	}
	if seat == 0 || imm == 0 {
		return nil, errors.New("wayland: no input method support (not sway?)")
	}
	m.im = c.newID(m.onIM)
	c.send(imm, 0, seat, m.im) // get_input_method
	if err := c.flush(); err != nil {
		return nil, err
	}
	go m.loop()
	return m, nil
}

// roundtrip — дождаться ответа композитора на всё отправленное.
func roundtrip(c *conn) error {
	done := false
	cb := c.newID(func(uint16, *msg) { done = true })
	c.send(1, 0, cb) // wl_display.sync
	if err := c.flush(); err != nil {
		return err
	}
	for !done {
		if err := c.read(); err != nil {
			return err
		}
	}
	return nil
}

func (m *InputMethod) onIM(op uint16, _ *msg) {
	switch op {
	case 0: // activate
		m.pending, m.pendingOn = true, true
	case 1: // deactivate
		m.pending, m.pendingOn = true, false
	case 5: // done: состояние применилось
		m.serial++
		if m.pending {
			m.pending = false
			m.events <- Active{m.pendingOn}
		}
		m.events <- doneSerial(m.serial)
	case 6: // unavailable
		m.events <- Unavailable{}
	}
}

// doneSerial — номер последнего done: нужен основному потоку для commit.
type doneSerial uint32

func (m *InputMethod) loop() {
	for {
		if err := m.c.read(); err != nil {
			m.errc <- err
			return
		}
	}
}

// Events — события метода ввода. Свои служебные (номер done) он
// перехватывает сам: номер done достаёт из события Serial.
func (m *InputMethod) Events() <-chan any { return m.events }

// Err — соединение с композитором оборвалось.
func (m *InputMethod) Err() <-chan error { return m.errc }

// Preedit ставит в поле предварительный текст s ("" — убрать). serial —
// номер последнего done (Serial). Имеет смысл, пока поле активно.
func (m *InputMethod) Preedit(s string, serial uint32) error {
	n := int32(len(s))         // курсор — в конце текста (в байтах, как требует протокол)
	m.c.send(m.im, 1, s, n, n) // set_preedit_string
	m.c.send(m.im, 3, serial)  // commit
	return m.c.flush()
}

// Grab забирает клавиатуру себе: клавиши, пока поле в фокусе, приходят
// не в поле, а сюда (Key, Modifiers). Сочетания sway при этом работают —
// заглушить их — дело того, кто захватывает (режим sway без сочетаний).
// Ungrab — отдать обратно.
func (m *InputMethod) Grab() error {
	if m.grab != 0 {
		return nil
	}
	m.grab = m.c.newID(func(op uint16, ms *msg) {
		switch op {
		case 0: // keymap: раскладка не нужна — клавиши различаем по кодам evdev
			ms.uint()
			if f := ms.fd(); f >= 0 {
				unix.Close(f)
			}
		case 1: // key
			ms.uint()
			ms.uint()
			k, st := ms.uint(), ms.uint()
			m.events <- Key{k, st == 1}
		case 2: // modifiers
			ms.uint()
			m.events <- Modifiers{ms.uint()}
		}
	})
	m.c.send(m.im, 5, m.grab) // grab_keyboard
	return m.c.flush()
}

// Ungrab отдаёт клавиатуру обратно полю.
func (m *InputMethod) Ungrab() error {
	if m.grab == 0 {
		return nil
	}
	m.c.send(m.grab, 0) // release
	m.grab = 0
	return m.c.flush()
}

// Serial — если ev служебное событие с номером done, вернуть его.
func Serial(ev any) (uint32, bool) {
	s, ok := ev.(doneSerial)
	return uint32(s), ok
}

// Close отдаёт место метода ввода и закрывает соединение.
func (m *InputMethod) Close() error { return m.c.c.Close() }
