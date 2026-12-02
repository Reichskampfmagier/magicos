package clock

import (
	"time"

	"github.com/godbus/dbus/v5"
)

// Client — подключение окна к службе clockd. Если служба не запущена,
// первый же вызов запустит её: D-Bus попросит systemd.
type Client struct {
	conn *dbus.Conn
	obj  dbus.BusObject
}

// Connect подключается к шине, на которой живёт служба (ConnectBus).
func Connect() (*Client, error) {
	conn, err := ConnectBus()
	if err != nil {
		return nil, err
	}
	return &Client{conn: conn, obj: conn.Object(BusName, ObjectPath)}, nil
}

// Close закрывает подключение.
func (c *Client) Close() error { return c.conn.Close() }

func (c *Client) call(method string, args ...any) *dbus.Call {
	return c.obj.Call(Interface+"."+method, 0, args...)
}

// List — все таймеры.
func (c *Client) List() ([]Timer, error) {
	var res []Timer
	err := c.call("List").Store(&res)
	return res, err
}

// Add — новый таймер; возвращает его номер.
func (c *Client) Add(total time.Duration) (uint32, error) {
	var id uint32
	err := c.call("Add", total.Milliseconds()).Store(&id)
	return id, err
}

// Set — новое исходное время таймера (он сбрасывается в wait).
func (c *Client) Set(id uint32, total time.Duration) error {
	return c.call("Set", id, total.Milliseconds()).Err
}

// Rename — новое имя таймера; пустое — убрать имя.
func (c *Client) Rename(id uint32, name string) error {
	return c.call("Rename", id, name).Err
}

// Start, Pause, Reset, Remove — действия с таймером.
func (c *Client) Start(id uint32) error  { return c.call("Start", id).Err }
func (c *Client) Pause(id uint32) error  { return c.call("Pause", id).Err }
func (c *Client) Reset(id uint32) error  { return c.call("Reset", id).Err }
func (c *Client) Remove(id uint32) error { return c.call("Remove", id).Err }

// ListAlarms — все будильники.
func (c *Client) ListAlarms() ([]Alarm, error) {
	var res []Alarm
	err := c.call("ListAlarms").Store(&res)
	return res, err
}

// AddAlarm — новый включённый будильник; возвращает его номер. days —
// дни повтора; пусто — одноразовый.
func (c *Client) AddAlarm(hour, minute int, days Days) (uint32, error) {
	var id uint32
	err := c.call("AddAlarm", int32(hour), int32(minute), days).Store(&id)
	return id, err
}

// SetAlarm — новое время и дни будильника (после правки он включён).
func (c *Client) SetAlarm(id uint32, hour, minute int, days Days) error {
	return c.call("SetAlarm", id, int32(hour), int32(minute), days).Err
}

// RenameAlarm — новое имя будильника; пустое — убрать имя.
func (c *Client) RenameAlarm(id uint32, name string) error {
	return c.call("RenameAlarm", id, name).Err
}

// AlarmOn, AlarmOff, AlarmStop, RemoveAlarm — действия с будильником.
// AlarmStop гасит сработавший: одноразовый выключается, с повтором —
// ждёт следующего своего дня.
func (c *Client) AlarmOn(id uint32) error     { return c.call("AlarmOn", id).Err }
func (c *Client) AlarmOff(id uint32) error    { return c.call("AlarmOff", id).Err }
func (c *Client) AlarmStop(id uint32) error   { return c.call("AlarmStop", id).Err }
func (c *Client) RemoveAlarm(id uint32) error { return c.call("RemoveAlarm", id).Err }

// ListStopwatches — все секундомеры.
func (c *Client) ListStopwatches() ([]Stopwatch, error) {
	var res []Stopwatch
	err := c.call("ListStopwatches").Store(&res)
	return res, err
}

// AddStopwatch — новый запущенный секундомер; возвращает его номер.
func (c *Client) AddStopwatch() (uint32, error) {
	var id uint32
	err := c.call("AddStopwatch").Store(&id)
	return id, err
}

// RenameStopwatch — новое имя секундомера; пустое — убрать имя.
func (c *Client) RenameStopwatch(id uint32, name string) error {
	return c.call("RenameStopwatch", id, name).Err
}

// StopwatchStart, StopwatchPause, StopwatchReset, RemoveStopwatch —
// действия с секундомером. Reset — в ноль и на паузу.
func (c *Client) StopwatchStart(id uint32) error { return c.call("StopwatchStart", id).Err }
func (c *Client) StopwatchPause(id uint32) error { return c.call("StopwatchPause", id).Err }
func (c *Client) StopwatchReset(id uint32) error { return c.call("StopwatchReset", id).Err }

// StopwatchLap — закончить круг у идущего секундомера.
func (c *Client) StopwatchLap(id uint32) error    { return c.call("StopwatchLap", id).Err }
func (c *Client) RemoveStopwatch(id uint32) error { return c.call("RemoveStopwatch", id).Err }

// MoveTimer, MoveAlarm, MoveStopwatch — сдвинуть строку списка на d мест
// (меньше нуля — вверх).
func (c *Client) MoveTimer(id uint32, d int) error {
	return c.call("MoveTimer", id, int32(d)).Err
}

func (c *Client) MoveAlarm(id uint32, d int) error {
	return c.call("MoveAlarm", id, int32(d)).Err
}

func (c *Client) MoveStopwatch(id uint32, d int) error {
	return c.call("MoveStopwatch", id, int32(d)).Err
}

// ListEvents — все события календаря, от ближайшего к дальнему.
func (c *Client) ListEvents() ([]Event, error) {
	var res []Event
	err := c.call("ListEvents").Store(&res)
	return res, err
}

// AddEvent — новое событие в момент at с именем name; возвращает номер.
func (c *Client) AddEvent(at time.Time, name string) (uint32, error) {
	var id uint32
	err := c.call("AddEvent", at.UnixMilli(), name).Store(&id)
	return id, err
}

// SetEvent — новый момент события.
func (c *Client) SetEvent(id uint32, at time.Time) error {
	return c.call("SetEvent", id, at.UnixMilli()).Err
}

// RenameEvent — новое имя события (пустое нельзя).
func (c *Client) RenameEvent(id uint32, name string) error {
	return c.call("RenameEvent", id, name).Err
}

// EventSeen, RemoveEvent — действия с событием. EventSeen — сработавшее
// заметили.
func (c *Client) EventSeen(id uint32) error   { return c.call("EventSeen", id).Err }
func (c *Client) RemoveEvent(id uint32) error { return c.call("RemoveEvent", id).Err }

// Volume — громкость сигнала, %.
func (c *Client) Volume() (int, error) {
	var p int32
	err := c.call("Volume").Store(&p)
	return int(p), err
}

// Sleep — время сна.
func (c *Client) Sleep() (Sleep, error) {
	var x Sleep
	err := c.call("Sleep").Store(&x.On, &x.Wake, &x.Bed)
	return x, err
}

// SetSleep — новое время сна.
func (c *Client) SetSleep(x Sleep) error { return c.call("SetSleep", x.On, x.Wake, x.Bed).Err }

// Daylight — показывать ли световой день.
func (c *Client) Daylight() (bool, error) {
	var on bool
	err := c.call("Daylight").Store(&on)
	return on, err
}

// SetDaylight — показывать ли световой день.
func (c *Client) SetDaylight(on bool) error { return c.call("SetDaylight", on).Err }

// Compact — открывать ли окно в компактном режиме.
func (c *Client) Compact() (bool, error) {
	var on bool
	err := c.call("Compact").Store(&on)
	return on, err
}

// SetCompact — открывать ли окно в компактном режиме.
func (c *Client) SetCompact(on bool) error { return c.call("SetCompact", on).Err }

// SetVolume — новая громкость сигнала, 0–100.
func (c *Client) SetVolume(p int) error { return c.call("SetVolume", int32(p)).Err }

// PreviewVolume — служба коротко играет сигнал с громкостью p, 0–100, не
// сохраняя её.
func (c *Client) PreviewVolume(p int) error { return c.call("PreviewVolume", int32(p)).Err }

// Changes — канал, в который приходит пустое значение каждый раз, когда
// служба сообщает об изменении списка.
func (c *Client) Changes() (<-chan struct{}, error) {
	err := c.conn.AddMatchSignal(
		dbus.WithMatchObjectPath(ObjectPath),
		dbus.WithMatchInterface(Interface),
		dbus.WithMatchMember(Changed),
	)
	if err != nil {
		return nil, err
	}
	sigs := make(chan *dbus.Signal, 16)
	c.conn.Signal(sigs)
	out := make(chan struct{}, 1)
	go func() {
		for s := range sigs {
			if s.Name != Interface+"."+Changed {
				continue
			}
			select {
			case out <- struct{}{}:
			default: // окно ещё не забрало прошлое — хватит и одного
			}
		}
		close(out)
	}()
	return out, nil
}
