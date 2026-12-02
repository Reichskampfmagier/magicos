// Package clock — таймеры, будильники и секундомеры MagicOS: логика (Store), которой
// пользуется служба clockd, и клиент, через который окно clock с ней говорит.
// Окно и служба связаны сессионной шиной D-Bus.
package clock

import (
	"time"

	"github.com/godbus/dbus/v5"

	"magicos/internal/userbus"
)

// ConnectBus подключается к шине пользователя, на которой живёт служба
// clockd (userbus.Connect).
func ConnectBus() (*dbus.Conn, error) { return userbus.Connect() }

// Имена на шине.
const (
	BusName    = "org.magicos.Clock"
	ObjectPath = dbus.ObjectPath("/org/magicos/Clock")
	Interface  = "org.magicos.Clock1"

	// Changed — сигнал «таймеры, будильники или секундомеры изменились»:
	// окно перечитывает списки.
	Changed = "Changed"
)

// Статусы таймера (у секундомера — только Run и Pause).
const (
	Wait  = "wait"  // создан или сброшен, не идёт
	Run   = "run"   // идёт отсчёт
	Pause = "pause" // на паузе
	Alert = "alert" // сработал и ждёт, пока его заметят
)

// Статусы будильника.
const (
	On      = "on"      // включён: сработает в своё ближайшее время
	Off     = "off"     // выключен
	Ringing = "ringing" // сработал и ждёт, пока его погасят (тогда — off)
	Seen    = "seen"    // событие сработало, и его заметили
)

// MaxTotal — самое длинное время таймера: на табло два разряда часов.
const MaxTotal = 99*time.Hour + 59*time.Minute + 59*time.Second

// Timer — таймер, как его видят окно и служба. Времена — в миллисекундах,
// чтобы легко передавать по шине.
type Timer struct {
	ID       uint32
	Status   string
	Total    int64  // исходное время
	Left     int64  // остаток на момент запроса
	Deadline int64  // у идущего: когда сработает (Unix, мс); у остальных 0
	Name     string // имя; пустое — без имени
}

// MaxName — самое длинное имя таймера, в знаках.
const MaxName = 24

// Remaining — сколько осталось в момент now. Идущий таймер окно считает
// само по моменту окончания, без лишних запросов к службе.
func (t Timer) Remaining(now time.Time) time.Duration {
	if t.Status == Run {
		return max(time.UnixMilli(t.Deadline).Sub(now), 0)
	}
	return time.Duration(t.Left) * time.Millisecond
}

// TotalDuration — исходное время.
func (t Timer) TotalDuration() time.Duration {
	return time.Duration(t.Total) * time.Millisecond
}

// Alarm — будильник, как его видят окно и служба.
type Alarm struct {
	ID     uint32
	Status string
	Hour   int32  // 0–23
	Minute int32  // 0–59
	Days   Days   // дни повтора; пусто — одноразовый
	At     int64  // у включённого: когда сработает (Unix, мс); у остальных 0
	Name   string // имя; пустое — без имени
}

// Days — дни недели будильника: бит 0 — понедельник, … бит 6 — воскресенье.
type Days uint8

// AllDays — все семь дней.
const AllDays Days = 1<<7 - 1

// DayIndex — номер дня недели с понедельника: понедельник 0, воскресенье 6.
func DayIndex(w time.Weekday) int { return (int(w) + 6) % 7 }

// Has — входит ли день недели w.
func (d Days) Has(w time.Weekday) bool { return d&(1<<DayIndex(w)) != 0 }

// Stopwatch — секундомер, как его видят окно и служба.
type Stopwatch struct {
	ID      uint32
	Status  string  // Run или Pause
	Acc     int64   // накоплено до последнего запуска, мс
	Started int64   // у идущего: когда запустили (Unix, мс); у остальных 0
	Name    string  // имя; пустое — без имени
	Laps    []int64 // круги по порядку: длительность каждого, мс
}

// Elapsed — сколько намерено в момент now. Идущий секундомер окно считает
// само от момента запуска, без лишних запросов к службе.
func (w Stopwatch) Elapsed(now time.Time) time.Duration {
	d := time.Duration(w.Acc) * time.Millisecond
	if w.Status == Run {
		d += max(now.Sub(time.UnixMilli(w.Started)), 0)
	}
	return d
}

// Event — событие календаря, как его видят окно и служба. Статус: On
// (ждёт), Ringing (сработало), Seen (сработало и замечено).
type Event struct {
	ID     uint32
	At     int64 // когда (Unix, мс)
	Name   string
	Status string
}

// Time — момент события.
func (e Event) Time() time.Time { return time.UnixMilli(e.At) }
