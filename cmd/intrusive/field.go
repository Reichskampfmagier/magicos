package main

import (
	"errors"
	"fmt"
	"time"
)

// Строки настроек на вкладке. Строка — одна или несколько ячеек: числа
// (как блоки табло в clock), знак ± и переключатель off/on.
type rowID int

const (
	rEnabled rowID = iota

	// eye-saver.
	rWarn // first warning: столько работы — синяя рамка
	rIdle // idle reset: простой дольше — перерыв
	rLock // lock time: на сколько win+q блокирует экран

	// sleep-saver.
	rBed       // bed time: время отхода ко сну, общее с clock
	rSleepWarn // first warning: за сколько до отхода ко сну — фиолетовая рамка
	rPowermenu // forced powermenu: через сколько после отхода ко сну (может быть до)
	rCancel    // cancel quit autologout: можно ли отменить выход, который ставит закрытие меню
	rIdleOut   // idle logout: off/on, простой после появления меню — выход

	// neugier-guard.
	rArm    // arm after: простой дольше — охрана взведена
	rSilent // silent mode: без рамки
	rWait   // wait window: сколько ждать win+q
	rNight  // night light: off/on, температура, start, full, day
)

var rowNames = map[rowID]string{
	rEnabled: "enabled", rWarn: "first warning", rIdle: "idle reset", rLock: "lock time",
	rBed: "bed time", rSleepWarn: "first warning", rPowermenu: "forced powermenu", rNight: "night light",
	rCancel: "cancel quit autologout", rIdleOut: "idle logout",
	rArm: "arm after", rSilent: "silent mode", rWait: "wait window",
}

// groupsEnd — после каких строк вкладки h (номера в tabRows) линия: у
// sleep-saver — сам сон, forced powermenu с выходами, ужелтение.
func groupsEnd(h helper) []int {
	if h == sleepSaver {
		return []int{2, 5}
	}
	return nil
}

// toggleOnly — строка из одного переключателя: Enter переключает сразу.
func toggleOnly(r rowID) bool { return r == rEnabled || r == rCancel || r == rSilent }

// tabRows — строки вкладки h сверху вниз.
func tabRows(h helper) []rowID {
	switch h {
	case eyeSaver:
		return []rowID{rEnabled, rWarn, rIdle, rLock}
	case sleepSaver:
		return []rowID{rEnabled, rBed, rSleepWarn, rPowermenu, rCancel, rIdleOut, rNight}
	}
	return []rowID{rEnabled, rArm, rSilent, rWait}
}

type cellKind int

const (
	cNum    cellKind = iota // число
	cSign                   // + или −
	cToggle                 // off или on
)

// cell — ячейка строки.
type cell struct {
	kind     cellKind
	digits   int // cNum: сколько разрядов показывать
	min, max int // cNum: пределы; меньше min поднимается при сохранении
	step     int // cNum: шаг ↑/↓; 0 — 1
	wrap     bool
	pre      string // тусклое перед ячейкой
	post     string // тусклое после (единица)
	name     string // что это — в линии вкладок, пока правится
}

// tempCellName — ячейка температуры night light: пока она выбрана, экран
// показывает температуру (предпросмотр).
const tempCellName = "warmest temperature · preview on screen"

// Ячейки-кирпичики.
func hours(pre, name string) cell {
	return cell{kind: cNum, digits: 2, max: 23, wrap: true, pre: pre, post: "h", name: name}
}
func mins(name string) cell {
	return cell{kind: cNum, digits: 2, max: 59, wrap: true, pre: " ", post: "m", name: name}
}
func secs(name string) cell {
	return cell{kind: cNum, digits: 2, max: 59, wrap: true, pre: " ", post: "s", name: name}
}
func sign(pre, name string) cell { return cell{kind: cSign, pre: pre, name: name} }

// clockCells — время суток «23:30».
func clockCells(pre, name string) []cell {
	return []cell{
		{kind: cNum, digits: 2, max: 23, wrap: true, pre: pre, name: name},
		{kind: cNum, digits: 2, max: 59, wrap: true, pre: ":", name: name},
	}
}

// layout — ячейки строки r и тусклая подпись после них.
func layout(r rowID) (cells []cell, tail string) {
	switch r {
	case rWarn:
		return []cell{hours("", "work time before the blue frame"), mins("work time before the blue frame")}, ""
	case rIdle:
		n := "idle time that counts as a break"
		return []cell{{kind: cNum, digits: 2, max: 59, wrap: true, post: "m", name: n}, secs(n)}, ""
	case rLock:
		n := "how long win+q locks the screen"
		return []cell{{kind: cNum, digits: 2, max: 59, wrap: true, post: "m", name: n}, secs(n)}, ""
	case rBed:
		return clockCells("", "bed time, shared with clock"), "  shared with clock"
	case rSleepWarn:
		n := "purple frame this long before bed"
		return []cell{hours("", n), mins(n)}, " before bed"
	case rPowermenu:
		n := "forced powermenu, from bed time"
		return []cell{sign("", n), hours("", n), mins(n)}, " from bed"
	case rArm:
		n := "idle this long — the guard is armed"
		return []cell{hours("", n), mins(n)}, " idle"
	case rWait:
		n := "this long to press win+q, then logout"
		return []cell{{kind: cNum, digits: 2, max: 59, wrap: true, post: "m", name: n}, secs(n)}, " to press win+q"
	case rIdleOut:
		n := "idle this long after the menu — logout"
		return []cell{{kind: cToggle, name: "idle logout"}, hours("  ", n), mins(n)}, " idle"
	case rNight:
		c := []cell{
			{kind: cToggle, name: "night light"},
			{kind: cNum, digits: 4, min: 1000, max: 6500, step: 100, pre: "  ", post: "K", name: tempCellName},
			sign("  ", "start warming, from bed time"), hours("", "start warming, from bed time"), mins("start warming, from bed time"),
			sign(" → ", "fully warm, from bed time"), hours("", "fully warm, from bed time"), mins("fully warm, from bed time"),
		}
		return append(c, clockCells("  day ", "normal temperature again at")...), ""
	}
	return nil, ""
}

// signedHM — секунды со знаком как ячейки «знак, часы, минуты».
func signedHM(sec int) []int {
	s := 0
	if sec < 0 {
		s, sec = 1, -sec
	}
	h, m := hm(sec)
	return []int{s, h, m}
}

func hm(sec int) (int, int) { return min(sec/3600, 23), sec % 3600 / 60 }

func fromSigned(v []int) int {
	sec := v[1]*3600 + v[2]*60
	if v[0] == 1 {
		return -sec
	}
	return sec
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// values — значения ячеек строки r сейчас.
func values(r rowID, s snapshot) []int {
	c := s.conf
	switch r {
	case rWarn:
		h, m := hm(c.EyeSaver.WarnAfter)
		return []int{h, m}
	case rIdle:
		return []int{min(c.EyeSaver.IdleReset/60, 59), c.EyeSaver.IdleReset % 60}
	case rLock:
		return []int{min(c.EyeSaver.LockFor/60, 59), c.EyeSaver.LockFor % 60}
	case rBed:
		return []int{s.bed / 60, s.bed % 60}
	case rSleepWarn:
		h, m := hm(c.SleepSaver.WarnBefore)
		return []int{h, m}
	case rPowermenu:
		return signedHM(c.SleepSaver.PowermenuAt)
	case rArm:
		h, m := hm(c.NeugierGuard.ArmAfter)
		return []int{h, m}
	case rWait:
		return []int{min(c.NeugierGuard.Wait/60, 59), c.NeugierGuard.Wait % 60}
	case rIdleOut:
		h, m := hm(c.SleepSaver.IdleLogout.After)
		return []int{b2i(c.SleepSaver.IdleLogout.Enabled), h, m}
	case rNight:
		n := c.SleepSaver.Night
		v := append([]int{b2i(n.Enabled), n.Temp}, signedHM(n.Start)...)
		v = append(v, signedHM(n.Full)...)
		return append(v, n.Day/60, n.Day%60)
	}
	return nil
}

var (
	errZero      = errors.New("can't be zero")
	errSameAsUp  = errors.New("same as wake up")
	errStartFull = errors.New("start must be before full")
)

// apply кладёт значения v строки r в настройки c; для bed time —
// возвращает новое время отхода ко сну (минуты), его хранит clock.
func apply(r rowID, v []int, c *settings) (bed int, err error) {
	bed = -1
	pos := func(sec int, p *int) error {
		if sec <= 0 {
			return errZero
		}
		*p = sec
		return nil
	}
	switch r {
	case rWarn:
		err = pos(v[0]*3600+v[1]*60, &c.EyeSaver.WarnAfter)
	case rIdle:
		err = pos(v[0]*60+v[1], &c.EyeSaver.IdleReset)
	case rLock:
		err = pos(v[0]*60+v[1], &c.EyeSaver.LockFor)
	case rBed:
		bed = v[0]*60 + v[1]
	case rSleepWarn:
		err = pos(v[0]*3600+v[1]*60, &c.SleepSaver.WarnBefore)
	case rPowermenu:
		c.SleepSaver.PowermenuAt = fromSigned(v)
	case rArm:
		err = pos(v[0]*3600+v[1]*60, &c.NeugierGuard.ArmAfter)
	case rWait:
		err = pos(v[0]*60+v[1], &c.NeugierGuard.Wait)
	case rIdleOut:
		c.SleepSaver.IdleLogout.Enabled = v[0] == 1
		err = pos(v[1]*3600+v[2]*60, &c.SleepSaver.IdleLogout.After)
	case rNight:
		cells, _ := layout(r)
		n := nightConf{
			Enabled: v[0] == 1, Temp: max(v[1], cells[1].min),
			Start: fromSigned(v[2:5]), Full: fromSigned(v[5:8]), Day: v[8]*60 + v[9],
		}
		if n.Start >= n.Full {
			return bed, errStartFull
		}
		c.SleepSaver.Night = n
	}
	return bed, err
}

// field — строка, которую правят. ←/→ — ячейка, ↑/↓ — значение (по кругу,
// у температуры — до предела), цифры — как на табло в clock: первая встаёт
// в правый разряд, следующая сдвигает её влево; больше предела — предел.
// Знак и переключатель — ↑/↓, у знака ещё «-» и «+». Enter — сохранить,
// Esc — отменить.
type field struct {
	row    rowID
	v      []int
	cell   int
	typed  bool
	picked time.Time // когда выбрали ячейку: она коротко гаснет (theme.Blink)
}

func newField(r rowID, v []int) *field {
	return &field{row: r, v: append([]int(nil), v...), picked: time.Now()}
}

func (f *field) cur() cell {
	cells, _ := layout(f.row)
	return cells[f.cell]
}

func (f *field) move(d int) {
	cells, _ := layout(f.row)
	c := min(max(f.cell+d, 0), len(cells)-1)
	if c != f.cell {
		f.picked = time.Now()
	}
	f.cell, f.typed = c, false
}

func (f *field) step(d int) {
	f.typed = false
	c := f.cur()
	if c.kind != cNum {
		f.v[f.cell] = 1 - f.v[f.cell]
		return
	}
	st := max(c.step, 1)
	v := f.v[f.cell] + d*st
	if c.wrap {
		n := c.max + 1
		v = (v%n + n) % n
	} else {
		v = min(max(v, c.min), c.max)
	}
	f.v[f.cell] = v
}

func (f *field) digit(d int) {
	c := f.cur()
	if c.kind != cNum {
		return
	}
	v := d
	if f.typed {
		p := 1
		for range c.digits {
			p *= 10
		}
		v = (f.v[f.cell]*10 + d) % p
	}
	f.v[f.cell] = min(v, c.max)
	f.typed = true
}

// setSign — «-» или «+» на ячейке знака.
func (f *field) setSign(minus bool) {
	if f.cur().kind == cSign {
		f.v[f.cell] = b2i(minus)
	}
}

// cellText — значение ячейки текстом (без переключателя).
func cellText(c cell, v int) string {
	if c.kind == cSign {
		if v == 1 {
			return "−"
		}
		return "+"
	}
	return fmt.Sprintf("%0*d", c.digits, v)
}
