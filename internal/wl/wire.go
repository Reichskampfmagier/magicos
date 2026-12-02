// Package wl — маленький клиент Wayland для того, чего не умеет quickshell
// (графический слой MagicOS): метод ввода, который пишет подсказку прямо
// в поле (InputMethod). Только то, что нужно, без сторонних библиотек:
// протокол Wayland — это сообщения по сокету.
package wl

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/unix"
)

// fd — дескриптор файла в аргументах запроса: уходит отдельно (SCM_RIGHTS).
type fd int

// conn — соединение с композитором. Номера объектов раздаёт клиент;
// события приходят на объект с номером, обработчик — по номеру.
type conn struct {
	mu       sync.Mutex // handlers: события читаются в своём потоке
	c        *net.UnixConn
	next     uint32
	handlers map[uint32]func(op uint16, m *msg)
	in       []byte
	fds      []int
	out      []byte
	outFds   []int
}

func dial() (*conn, error) {
	name := os.Getenv("WAYLAND_DISPLAY")
	if name == "" {
		name = "wayland-0"
	}
	if !filepath.IsAbs(name) {
		dir := os.Getenv("XDG_RUNTIME_DIR")
		if dir == "" {
			return nil, errors.New("XDG_RUNTIME_DIR is not set")
		}
		name = filepath.Join(dir, name)
	}
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: name, Net: "unix"})
	if err != nil {
		return nil, err
	}
	return &conn{c: c, next: 2, handlers: map[uint32]func(uint16, *msg){}}, nil // 1 — wl_display
}

// newID — номер для нового объекта с обработчиком его событий (может быть nil).
func (c *conn) newID(h func(op uint16, m *msg)) uint32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	id := c.next
	c.next++
	if h != nil {
		c.handlers[id] = h
	}
	return id
}

// send — запрос op к объекту id. Аргументы: uint32, int32, string, fd.
// Копится в буфере, уходит в flush.
func (c *conn) send(id uint32, op uint16, args ...any) {
	var body []byte
	for _, a := range args {
		switch v := a.(type) {
		case uint32:
			body = binary.LittleEndian.AppendUint32(body, v)
		case int32:
			body = binary.LittleEndian.AppendUint32(body, uint32(v))
		case int:
			body = binary.LittleEndian.AppendUint32(body, uint32(int32(v)))
		case string:
			n := len(v) + 1
			body = binary.LittleEndian.AppendUint32(body, uint32(n))
			body = append(body, v...)
			body = append(body, make([]byte, (4-len(v)%4))...) // NUL и выравнивание до 4
		case fd:
			c.outFds = append(c.outFds, int(v))
		default:
			panic(fmt.Sprintf("wl: argument %T", a))
		}
	}
	h := binary.LittleEndian.AppendUint32(nil, id)
	h = binary.LittleEndian.AppendUint32(h, uint32(8+len(body))<<16|uint32(op))
	c.out = append(append(c.out, h...), body...)
}

func (c *conn) flush() error {
	if len(c.out) == 0 {
		return nil
	}
	var oob []byte
	if len(c.outFds) > 0 {
		oob = unix.UnixRights(c.outFds...)
	}
	_, _, err := c.c.WriteMsgUnix(c.out, oob, nil)
	c.out, c.outFds = c.out[:0], nil
	return err
}

// read читает из сокета всё, что пришло, и раздаёт события обработчикам.
func (c *conn) read() error {
	buf := make([]byte, 64*1024)
	oob := make([]byte, unix.CmsgSpace(28*4))
	n, oobn, _, _, err := c.c.ReadMsgUnix(buf, oob)
	if err != nil {
		return err
	}
	if n == 0 {
		return errors.New("wayland: connection closed")
	}
	if oobn > 0 {
		cmsgs, _ := unix.ParseSocketControlMessage(oob[:oobn])
		for _, cm := range cmsgs {
			if fds, err := unix.ParseUnixRights(&cm); err == nil {
				c.fds = append(c.fds, fds...)
			}
		}
	}
	c.in = append(c.in, buf[:n]...)
	for len(c.in) >= 8 {
		id := binary.LittleEndian.Uint32(c.in)
		w := binary.LittleEndian.Uint32(c.in[4:])
		size, op := int(w>>16), uint16(w)
		if size < 8 || len(c.in) < size {
			break
		}
		m := &msg{b: c.in[8:size], c: c}
		c.mu.Lock()
		h := c.handlers[id]
		c.mu.Unlock()
		if h != nil {
			h(op, m)
		} else if id == 1 && op == 0 {
			// wl_display.error: объект, код, текст.
			obj, code, text := m.uint(), m.uint(), m.string()
			return fmt.Errorf("wayland error on object %d (code %d): %s", obj, code, text)
		}
		c.in = c.in[size:]
	}
	return nil
}

// msg — аргументы события, читаются по порядку.
type msg struct {
	b []byte
	c *conn
}

func (m *msg) uint() uint32 {
	if len(m.b) < 4 {
		return 0
	}
	v := binary.LittleEndian.Uint32(m.b)
	m.b = m.b[4:]
	return v
}

func (m *msg) int() int32 { return int32(m.uint()) }

func (m *msg) array() []byte {
	n := int(m.uint())
	if n > len(m.b) {
		n = len(m.b)
	}
	v := m.b[:n]
	m.b = m.b[min((n+3)&^3, len(m.b)):]
	return v
}

func (m *msg) string() string {
	a := m.array()
	if len(a) > 0 && a[len(a)-1] == 0 {
		a = a[:len(a)-1]
	}
	return string(a)
}

// fd — дескриптор из события (keymap): первый из пришедших.
func (m *msg) fd() int {
	if len(m.c.fds) == 0 {
		return -1
	}
	f := m.c.fds[0]
	m.c.fds = m.c.fds[1:]
	return f
}
