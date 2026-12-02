package clock

import (
	"errors"
	"strings"
	"sync"
	"time"
)

// Ошибки действий с таймером или будильником.
var (
	ErrNotFound  = errors.New("not found")
	ErrBadTotal  = errors.New("bad duration")
	ErrBadTime   = errors.New("bad time")
	ErrState     = errors.New("not possible now")
	ErrNoName    = errors.New("name required")
	ErrPast      = errors.New("time passed")
	ErrBadVolume = errors.New("bad volume")
)

// CheckEvery — как часто, самое редкое, служба сверяет идущие таймеры
// и включённые будильники с часами. Всё считается по настенным часам,
// поэтому после сна компьютера то, что должно было сработать за это
// время, сработает не позже чем через CheckEvery.
const CheckEvery = time.Second

// entry — таймер внутри службы.
type entry struct {
	id       uint32
	status   string
	total    time.Duration
	left     time.Duration // для run не используется
	deadline time.Time     // только для run
	name     string
}

// Store — все таймеры, будильники, секундомеры и события календаря. Безопасен для вызова из
// разных горутин.
type Store struct {
	mu       sync.Mutex
	timers   []*entry
	lastID   uint32
	alarms   []*alarm
	alarmID  uint32 // у будильников свои номера
	watches  []*stopwatch
	watchID  uint32 // и у секундомеров
	events   []*event
	eventID  uint32      // и у событий
	volume   int         // громкость сигнала, %
	sleep    Sleep       // время сна
	daylight bool        // показывать ли световой день
	compact  bool        // открывать ли окно в компактном режиме
	stop     func() bool // отменить запланированную проверку
	changed  func()      // вызывается после любого изменения

	// Подставляются в тестах.
	now   func() time.Time
	after func(time.Duration, func()) func() bool
}

// NewStore — пустой список таймеров. changed вызывается после каждого
// изменения (служба шлёт по нему сигнал Changed).
func NewStore(changed func()) *Store {
	return &Store{
		changed:  changed,
		volume:   DefaultVolume,
		sleep:    DefaultSleep,
		daylight: DefaultDaylight,
		now:      time.Now,
		after: func(d time.Duration, f func()) func() bool {
			return time.AfterFunc(d, f).Stop
		},
	}
}

// wall — текущее время по настенным часам (без монотонной части, чтобы
// разница времён считалась по настоящим часам и после сна).
func (s *Store) wall() time.Time { return s.now().Round(0) }

// List — все таймеры в порядке создания.
func (s *Store) List() []Timer {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.wall()
	res := make([]Timer, 0, len(s.timers))
	for _, e := range s.timers {
		res = append(res, e.view(now))
	}
	return res
}

// view — таймер, как его видят окно и служба, в момент now.
func (e *entry) view(now time.Time) Timer {
	t := Timer{ID: e.id, Status: e.status, Total: e.total.Milliseconds(), Left: e.left.Milliseconds(), Name: e.name}
	if e.status == Run {
		t.Left = max(e.deadline.Sub(now), 0).Milliseconds()
		t.Deadline = e.deadline.UnixMilli()
	}
	return t
}

// Add — новый таймер в статусе wait.
func (s *Store) Add(total time.Duration) (uint32, error) {
	if total <= 0 || total > MaxTotal {
		return 0, ErrBadTotal
	}
	s.mu.Lock()
	s.lastID++
	id := s.lastID
	s.timers = append(s.timers, &entry{id: id, status: Wait, total: total, left: total})
	s.mu.Unlock()
	s.changed()
	return id, nil
}

// Set — новое исходное время; таймер сбрасывается в wait.
func (s *Store) Set(id uint32, total time.Duration) error {
	if total <= 0 || total > MaxTotal {
		return ErrBadTotal
	}
	return s.update(id, func(e *entry) error {
		e.total = total
		e.status, e.left = Wait, total
		return nil
	})
}

// Rename — новое имя таймера; пустое — убрать имя. Пробелы по краям
// отбрасываются, длинное имя обрезается до MaxName знаков.
func (s *Store) Rename(id uint32, name string) error {
	name = cleanName(name)
	return s.update(id, func(e *entry) error {
		e.name = name
		return nil
	})
}

// cleanName — имя без пробелов по краям и не длиннее MaxName знаков.
func cleanName(name string) string {
	name = strings.TrimSpace(name)
	if r := []rune(name); len(r) > MaxName {
		name = strings.TrimSpace(string(r[:MaxName]))
	}
	return name
}

// Start — запустить (из wait или pause).
func (s *Store) Start(id uint32) error {
	return s.update(id, func(e *entry) error {
		if e.status != Wait && e.status != Pause {
			return ErrState
		}
		e.status, e.deadline = Run, s.wall().Add(e.left)
		return nil
	})
}

// Pause — поставить идущий таймер на паузу.
func (s *Store) Pause(id uint32) error {
	return s.update(id, func(e *entry) error {
		if e.status != Run {
			return ErrState
		}
		e.status, e.left = Pause, max(e.deadline.Sub(s.wall()), time.Millisecond)
		return nil
	})
}

// Reset — вернуть исходное время, статус wait. Работает из любого статуса.
func (s *Store) Reset(id uint32) error {
	return s.update(id, func(e *entry) error {
		e.status, e.left = Wait, e.total
		return nil
	})
}

// Remove — удалить таймер.
func (s *Store) Remove(id uint32) error {
	s.mu.Lock()
	i := s.find(id)
	if i < 0 {
		s.mu.Unlock()
		return ErrNotFound
	}
	s.timers = append(s.timers[:i], s.timers[i+1:]...)
	s.schedule()
	s.mu.Unlock()
	s.changed()
	return nil
}

// update меняет один таймер и перепланирует проверку.
func (s *Store) update(id uint32, f func(*entry) error) error {
	s.mu.Lock()
	i := s.find(id)
	if i < 0 {
		s.mu.Unlock()
		return ErrNotFound
	}
	if err := f(s.timers[i]); err != nil {
		s.mu.Unlock()
		return err
	}
	s.schedule()
	s.mu.Unlock()
	s.changed()
	return nil
}

func (s *Store) find(id uint32) int {
	for i, e := range s.timers {
		if e.id == id {
			return i
		}
	}
	return -1
}

// schedule планирует следующую проверку: к ближайшему сроку, но не позже
// чем через CheckEvery. Вызывается под s.mu.
func (s *Store) schedule() {
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
	next := time.Duration(-1)
	now := s.wall()
	soon := func(at time.Time) {
		if d := max(at.Sub(now), 0); next < 0 || d < next {
			next = d
		}
	}
	for _, e := range s.timers {
		if e.status == Run {
			soon(e.deadline)
		}
	}
	for _, a := range s.alarms {
		if a.status == On {
			soon(a.at)
		}
	}
	for _, e := range s.events {
		if e.status == On {
			soon(e.at)
		}
	}
	if next < 0 {
		return // ничего не ждёт срока — и проверять нечего
	}
	s.stop = s.after(min(next, CheckEvery), s.check)
}

// check переводит в alert все таймеры, чей срок прошёл, и в ringing —
// все будильники и события, чьё время пришло.
func (s *Store) check() {
	s.mu.Lock()
	now := s.wall()
	fired := false
	for _, e := range s.timers {
		if e.status == Run && !now.Before(e.deadline) {
			e.status, e.left = Alert, 0
			fired = true
		}
	}
	for _, a := range s.alarms {
		if a.status == On && !now.Before(a.at) {
			a.status = Ringing
			fired = true
		}
	}
	for _, e := range s.events {
		if e.status == On && !now.Before(e.at) {
			e.status = Ringing
			fired = true
		}
	}
	s.schedule()
	s.mu.Unlock()
	if fired {
		s.changed()
	}
}
