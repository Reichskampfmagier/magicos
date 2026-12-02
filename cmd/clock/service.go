package main

import (
	"errors"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/godbus/dbus/v5"

	"magicos/internal/clock"
)

// Таймеры, будильники, секундомеры и события календаря живут в службе
// clockd, окно только рисует их и передаёт ей нажатия.

// Сообщения от службы.
type (
	connMsg struct {
		c   *clock.Client
		ch  <-chan struct{}
		err error
	}
	// listsMsg — свежие списки. sel — что выбрать после действия на
	// экране scr (0 — оставить как есть).
	listsMsg struct {
		timers   []clock.Timer
		alarms   []clock.Alarm
		watches  []clock.Stopwatch
		events   []clock.Event
		volume   int         // громкость сигнала, %
		sleep    clock.Sleep // время сна
		daylight bool        // показывать ли световой день
		compact  bool        // открывать ли окно в компактном режиме
		err      error       // не удалось получить списки
		actErr   error       // не удалось действие
		scr      screen
		sel      uint32
	}
	changedMsg struct{}
	retryMsg   struct{}
)

// RetryEvery — как часто пробовать снова, если служба не отвечает
// (например, clockd ещё не запущен).
const RetryEvery = 2 * time.Second

func connect() tea.Msg {
	c, err := clock.Connect()
	if err != nil {
		return connMsg{err: err}
	}
	ch, err := c.Changes()
	return connMsg{c: c, ch: ch, err: err}
}

// waitChange ждёт сигнала от службы, что списки изменились.
func waitChange(ch <-chan struct{}) tea.Cmd {
	return func() tea.Msg {
		if _, ok := <-ch; !ok {
			return nil
		}
		return changedMsg{}
	}
}

// fetch — все списки разом.
func fetch(c *clock.Client) listsMsg {
	t, err := c.List()
	if err != nil {
		return listsMsg{err: err}
	}
	a, err := c.ListAlarms()
	if err != nil {
		return listsMsg{err: err}
	}
	w, err := c.ListStopwatches()
	if err != nil {
		return listsMsg{err: err}
	}
	e, err := c.ListEvents()
	msg := listsMsg{timers: t, alarms: a, watches: w, events: e, err: err}
	fetchSettings(c, &msg)
	return msg
}

// list — перечитать списки.
func (m model) list() tea.Cmd {
	c := m.client
	return func() tea.Msg { return fetch(c) }
}

// act — действие на текущем экране, потом свежие списки. f возвращает,
// что выбрать после (0 — оставить как есть).
func (m model) act(f func(*clock.Client) (uint32, error)) tea.Cmd {
	c, scr := m.client, m.scr
	if c == nil {
		return nil
	}
	return func() tea.Msg {
		sel, aerr := f(c)
		msg := fetch(c)
		msg.actErr, msg.scr, msg.sel = aerr, scr, sel
		return msg
	}
}

// setLists подставляет свежие списки, оставляя выбор на тех же строках.
func (m *model) setLists(msg listsMsg) {
	want := func(s screen) uint32 {
		if msg.scr == s {
			return msg.sel
		}
		return 0
	}
	old := m.selected()
	m.timers = msg.timers
	m.sel = pickSel(timerIDs(m.timers), m.sel, want(scrTimer), old)

	old = m.selectedAlarm()
	m.alarms = msg.alarms
	m.alarmSel = pickSel(alarmIDs(m.alarms), m.alarmSel, want(scrAlarm), old)

	old = m.selectedWatch()
	m.watches = msg.watches
	m.watchSel = pickSel(watchIDs(m.watches), m.watchSel, want(scrStopwatch), old)

	m.events = msg.events
	m.volume = msg.volume
	m.sleep = msg.sleep
	m.daylight = msg.daylight
	m.compactDef = msg.compact
	if msg.scr == scrCalendar && msg.sel != 0 {
		m.eventSel = msg.sel // только что созданное или перенесённое
	}
}

// pickSel — что выбрать в свежем списке ids: want, если задан; иначе
// прежний cur, если он ещё есть; если его удалили — соседний с его
// прежним местом old.
func pickSel(ids []uint32, cur, want uint32, old int) uint32 {
	if want != 0 {
		cur = want
	}
	if slices.Contains(ids, cur) {
		return cur
	}
	if len(ids) == 0 {
		return 0
	}
	return ids[min(max(old, 0), len(ids)-1)]
}

// busError — понятная подпись ошибки службы.
func busError(err error) string {
	const unknown = "org.freedesktop.DBus.Error.ServiceUnknown"
	var v dbus.Error
	var p *dbus.Error
	if (errors.As(err, &v) && v.Name == unknown) || (errors.As(err, &p) && p.Name == unknown) {
		return "clockd not running"
	}
	return err.Error()
}
