package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"magicos/internal/clock"
	"magicos/internal/wl"
)

// helper — один из трёх помощников. Порядок — порядок вкладок.
type helper int

const (
	eyeSaver helper = iota
	sleepSaver
	neugierGuard
	nHelpers
)

var helperNames = [nHelpers]string{"eye-saver", "sleep-saver", "neugier-guard"}

// priority — чьё действие показывать, если действия ждут несколько
// помощников: больше — важнее. Как в иерархии: сверху охрана, под ней
// перерывы, под ними сон.
var priority = [nHelpers]int{neugierGuard: 3, eyeSaver: 2, sleepSaver: 1}

// Файлы. Настройки пишет intrusive, читает графический слой (Intrusive.qml);
// состояние помощников он пишет раз в секунду. Время отхода
// ко сну хранит clock (служба clockd): оно общее.
const (
	ConfFile   = ".config/magicos/intrusive.json" // от домашней папки
	EyeState   = "magicos-eye-saver.json"         // в $XDG_RUNTIME_DIR
	SleepState = "magicos-sleep-saver.json"       // в $XDG_RUNTIME_DIR
	GuardState = "magicos-neugier-guard.json"     // в $XDG_RUNTIME_DIR
	Preview    = "magicos-night-preview.json"     // в $XDG_RUNTIME_DIR: предпросмотр температуры
	StaleTime  = 3 * time.Second                  // запись старше — помощник не работает
)

// settings — настройки из ConfFile. Время — в секундах.
type settings struct {
	Nextday      bool      `json:"nextday"` // nextday protection (заглушка)
	EyeSaver     eyeConf   `json:"eyeSaver"`
	SleepSaver   sleepConf `json:"sleepSaver"`
	NeugierGuard guardConf `json:"neugierGuard"`
}

type eyeConf struct {
	Enabled   bool `json:"enabled"`
	WarnAfter int  `json:"warnAfter"` // first warning: столько работы — рамка
	IdleReset int  `json:"idleReset"` // простой дольше — перерыв, отсчёт с нуля
	LockFor   int  `json:"lockFor"`   // lock time: на сколько win+q блокирует экран
}

type sleepConf struct {
	Enabled     bool      `json:"enabled"`
	WarnBefore  int       `json:"warnBefore"`  // first warning: за столько до отхода ко сну — рамка
	PowermenuAt int       `json:"powermenuAt"` // forced powermenu: от отхода ко сну; меньше нуля — до
	LockLogout  bool      `json:"lockLogout"`  // таймер выхода после закрытия меню нельзя отменить
	IdleLogout  idleConf  `json:"idleLogout"`  // автовыход: меню появилось, а за ПК никого
	Night       nightConf `json:"nightLight"`
}

// idleConf — автовыход по простою после появления forced powermenu.
type idleConf struct {
	Enabled bool `json:"enabled"`
	After   int  `json:"after"` // простой дольше — выход
}

// nightConf — ужелтение экрана (wlsunset).
type nightConf struct {
	Enabled bool `json:"enabled"`
	Temp    int  `json:"temp"`  // самая тёплая температура, K
	Start   int  `json:"start"` // от отхода ко сну: начинаем ужелтять
	Full    int  `json:"full"`  // от отхода ко сну: температура дошла до Temp
	Day     int  `json:"day"`   // минуты от полуночи: снова обычная
}

// guardConf — охрана: ПК оставили — взводится (красная рамка), за него
// сели — окно ожидания, за которое нужно нажать win+q (меню авторизации),
// иначе выход.
type guardConf struct {
	Enabled  bool `json:"enabled"`
	ArmAfter int  `json:"armAfter"` // простой дольше — охрана взведена
	Silent   bool `json:"silent"`   // тихий режим: без рамки
	Wait     int  `json:"wait"`     // окно ожидания: за ПК сели — успеть нажать win+q
}

// defaults — настройки, пока файла нет: все помощники выключены, а включённые внутри sleep-saver idle logout и
// night light заработают, как только его включат. Такие же — в EyeSaver.qml, SleepSaver.qml и NeugierGuard.qml.
func defaults() settings {
	return settings{
		EyeSaver: eyeConf{WarnAfter: 15 * 60, IdleReset: 5 * 60, LockFor: 20},
		SleepSaver: sleepConf{
			WarnBefore: 30 * 60, PowermenuAt: 5 * 60, IdleLogout: idleConf{Enabled: true, After: 10 * 60},
			Night: nightConf{Enabled: true, Temp: 3500, Start: -40 * 60, Full: -20 * 60, Day: 6 * 60},
		},
		NeugierGuard: guardConf{ArmAfter: 20 * 60, Wait: 10},
	}
}

// enabled — включён ли помощник h.
func (s settings) enabled(h helper) bool {
	switch h {
	case eyeSaver:
		return s.EyeSaver.Enabled
	case sleepSaver:
		return s.SleepSaver.Enabled
	}
	return s.NeugierGuard.Enabled
}

func (s *settings) setEnabled(h helper, on bool) {
	switch h {
	case eyeSaver:
		s.EyeSaver.Enabled = on
	case sleepSaver:
		s.SleepSaver.Enabled = on
	default:
		s.NeugierGuard.Enabled = on
	}
}

// eyeState — что пишет EyeSaver.qml.
type eyeState struct {
	At        int64 `json:"at"` // когда записано, мс от эпохи
	Work      int   `json:"work"`
	WarnAfter int   `json:"warnAfter"`
	Warning   bool  `json:"warning"`
	Locked    bool  `json:"locked"`
}

// sleepState — что пишет SleepSaver.qml.
type sleepState struct {
	At           int64 `json:"at"`
	Warning      bool  `json:"warning"`      // первое предупреждение: рамка под полноэкранными окнами
	Alarm        bool  `json:"alarm"`        // второе: настал bed time, рамка поверх всего
	Night        bool  `json:"night"`        // ужелтение включено
	NightRunning bool  `json:"nightRunning"` // wlsunset работает
}

// guardState — что пишет NeugierGuard.qml.
type guardState struct {
	At       int64 `json:"at"`
	Armed    bool  `json:"armed"`    // охрана взведена: красная рамка
	Waiting  bool  `json:"waiting"`  // за ПК сели: ждём win+q (меню авторизации)
	Auth     bool  `json:"auth"`     // открыто меню авторизации: ждём пароль
	Deadline int64 `json:"deadline"` // до какого момента, мс от эпохи
}

// action — что помощник требует сделать прямо сейчас.
type action struct {
	who      helper
	what     string    // коротко, по-английски: «take a break»
	deadline time.Time // до какого момента; нулевое — без срока
}

// snapshot — состояние помощников для экрана.
type snapshot struct {
	conf    settings
	running [nHelpers]bool // работает ли служба помощника
	actions []action       // чего ждут помощники; порядок любой
	work    int            // eye-saver: секунд работы с перерыва; -1 — неизвестно

	bed, wake  int  // время сна из clock, минуты от полуночи
	nightError bool // ужелтение включено, а wlsunset не работает
}

// backend — то, через что утилита узнаёт и меняет состояние.
type backend interface {
	load() (snapshot, error)
	save(settings) error
	setBed(min int) error   // время отхода ко сну — в clock
	preview(temp int) error // предпросмотр температуры; 0 — убрать
	openGamma() (gammaSetter, error)
}

// gammaSetter — гамма экранов (wl.Gamma; в тестах — подделка).
type gammaSetter interface {
	Set(temp int) error
	Close() error
}

// sleepClock — время сна в clock (служба clockd, по D-Bus).
type sleepClock interface {
	Sleep() (clock.Sleep, error)
	SetSleep(clock.Sleep) error
}

// busClock — clockd по D-Bus; подключается при первом обращении и заново
// после ошибки. Если clockd не запущен, D-Bus запустит его сам.
type busClock struct{ c *clock.Client }

func (b *busClock) client() (*clock.Client, error) {
	if b.c == nil {
		c, err := clock.Connect()
		if err != nil {
			return nil, err
		}
		b.c = c
	}
	return b.c, nil
}

func (b *busClock) Sleep() (clock.Sleep, error) {
	c, err := b.client()
	if err != nil {
		return clock.Sleep{}, err
	}
	x, err := c.Sleep()
	if err != nil {
		c.Close()
		b.c = nil
	}
	return x, err
}

func (b *busClock) SetSleep(x clock.Sleep) error {
	c, err := b.client()
	if err != nil {
		return err
	}
	return c.SetSleep(x)
}

// files — настоящий backend: настройки и состояние в файлах, время сна —
// в clock. demo — показать упавшую службу и требуемые действия.
type files struct {
	conf, state, sleepState, guardState, previewFile string
	clock                                            sleepClock
	now                                              func() time.Time
	demo                                             bool
	demoUntil                                        time.Time
}

func newFiles(demo bool) (*files, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	run := os.Getenv("XDG_RUNTIME_DIR")
	if run == "" {
		return nil, errors.New("XDG_RUNTIME_DIR is not set")
	}
	return &files{
		conf: filepath.Join(home, ConfFile), state: filepath.Join(run, EyeState),
		sleepState: filepath.Join(run, SleepState), guardState: filepath.Join(run, GuardState), previewFile: filepath.Join(run, Preview), clock: &busClock{},
		now: time.Now, demo: demo, demoUntil: time.Now().Add(30 * time.Second),
	}, nil
}

// readConf — настройки; файла нет — по умолчанию. Чего нет в файле —
// тоже по умолчанию.
func readConf(path string) (settings, error) {
	s := defaults()
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(b, &s)
}

func (f *files) load() (snapshot, error) {
	conf, err := readConf(f.conf)
	s := snapshot{conf: conf, work: -1}

	x, cerr := f.clock.Sleep()
	if cerr != nil {
		x = clock.DefaultSleep
		err = errors.Join(err, cerr)
	}
	s.bed, s.wake = int(x.Bed), int(x.Wake)

	// fresh читает состояние помощника в v; false — файла нет или он старый
	// (помощник не работает).
	fresh := func(path string, v any, at *int64) bool {
		b, rerr := os.ReadFile(path)
		return rerr == nil && json.Unmarshal(b, v) == nil && f.now().Sub(time.UnixMilli(*at)) < StaleTime
	}

	var ss sleepState
	if fresh(f.sleepState, &ss, &ss.At) {
		s.running[sleepSaver] = true
		if conf.SleepSaver.Enabled && ss.Alarm { // действия требует только второе предупреждение
			s.actions = append(s.actions, action{who: sleepSaver, what: "go to sleep"})
		}
		s.nightError = ss.Night && !ss.NightRunning
	}

	var gs guardState
	if fresh(f.guardState, &gs, &gs.At) {
		s.running[neugierGuard] = true
		if conf.NeugierGuard.Enabled && gs.Armed {
			a := action{who: neugierGuard, what: "press win+q"} // снять охрану
			if gs.Waiting {
				a.deadline = time.UnixMilli(gs.Deadline) // не успели — выход
			}
			if gs.Auth {
				a.what, a.deadline = "type the password", time.UnixMilli(gs.Deadline)
			}
			s.actions = append(s.actions, a)
		}
	}

	var es eyeState
	if fresh(f.state, &es, &es.At) {
		s.running[eyeSaver] = true
		if conf.EyeSaver.Enabled {
			s.work = es.Work
			if es.Warning && !es.Locked {
				s.actions = append(s.actions, action{who: eyeSaver, what: "take a break"})
			}
		}
	}

	if f.demo {
		s.running[sleepSaver] = false
		s.actions = append(s.actions,
			action{who: eyeSaver, what: "take a break"},
			action{who: neugierGuard, what: "press win+q", deadline: f.demoUntil})
	}
	return s, err
}

func (f *files) setBed(m int) error {
	x, err := f.clock.Sleep()
	if err != nil {
		return err
	}
	x.Bed = int32(m)
	if x.Bed == x.Wake {
		return errSameAsUp
	}
	return f.clock.SetSleep(x)
}

// preview пишет температуру для предпросмотра (SleepSaver.qml берёт её,
// пока запись свежая); 0 — убрать файл.
func (f *files) preview(temp int) error {
	if temp <= 0 {
		if err := os.Remove(f.previewFile); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	b, _ := json.Marshal(struct {
		Temp int   `json:"temp"`
		At   int64 `json:"at"`
	}{temp, f.now().UnixMilli()})
	return writeFile(f.previewFile, b)
}

// openGamma берёт гамму экранов для предпросмотра. Пока её держит
// wlsunset (графический слой останавливает его по файлу предпросмотра),
// ждёт до GammaWait.
func (f *files) openGamma() (gammaSetter, error) {
	deadline := time.Now().Add(GammaWait)
	for {
		g, err := wl.OpenGamma()
		if err == nil {
			return g, nil
		}
		if !errors.Is(err, wl.ErrGammaBusy) || time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// GammaWait — сколько ждать, пока wlsunset отпустит гамму.
const GammaWait = 3 * time.Second

func (f *files) save(s settings) error {
	b, err := json.MarshalIndent(s, "", "\t")
	if err != nil {
		return err
	}
	return writeFile(f.conf, append(b, '\n'))
}

// writeFile пишет файл целиком или не пишет вовсе: через временный файл
// рядом и переименование (так же, как layouttool).
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// failing — включённые помощники, чья служба не работает.
func (s snapshot) failing() []helper {
	var out []helper
	for h := range nHelpers {
		if s.conf.enabled(h) && !s.running[h] {
			out = append(out, h)
		}
	}
	return out
}

// anyEnabled — включён ли хоть один помощник.
func (s snapshot) anyEnabled() bool {
	for h := range nHelpers {
		if s.conf.enabled(h) {
			return true
		}
	}
	return false
}

// top — самое важное из требуемых действий; ok — есть ли хоть одно.
func (s snapshot) top() (a action, ok bool) {
	for _, x := range s.actions {
		if !ok || priority[x.who] > priority[a.who] {
			a, ok = x, true
		}
	}
	return a, ok
}

// wants — требует ли помощник h действия.
func (s snapshot) wants(h helper) bool {
	for _, a := range s.actions {
		if a.who == h {
			return true
		}
	}
	return false
}
