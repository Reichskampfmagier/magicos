package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/godbus/dbus/v5"

	"magicos/internal/wg"
)

// fake — подделка iwd: запоминает, что у неё просили.
type fake struct {
	powers []bool // вызовы setPower
	err    error  // что setPower вернёт
	pokes  int

	connects    []string // путь|имя|пароль
	disconnects int
	scans       int
	autos       []string // путь=on
	forgets     []string

	// VPN.
	vpns     []vpnConf
	vpnState map[string]string
	vpnBoot  map[string]bool
	vpnCalls []string // start name [others] | stop name | add name | delete name
	added    []wg.Config
	vpnErr   error
}

func (f *fake) next() stateMsg                   { select {} }
func (f *fake) poke()                            { f.pokes++ }
func (f *fake) diag(dev dbus.ObjectPath) diagMsg { return diagMsg{dev: dev} }
func (f *fake) setPower(on bool) error           { f.powers = append(f.powers, on); return f.err }
func (f *fake) connect(p dbus.ObjectPath, name, pass string) error {
	f.connects = append(f.connects, string(p)+"|"+name+"|"+pass)
	return f.err
}
func (f *fake) connectHidden(dev dbus.ObjectPath, ssid, pass string) error {
	f.connects = append(f.connects, "hidden|"+ssid+"|"+pass)
	return f.err
}
func (f *fake) disconnect(dev dbus.ObjectPath) error { f.disconnects++; return f.err }
func (f *fake) scan(dev dbus.ObjectPath) error       { f.scans++; return nil }
func (f *fake) setAutoConnect(k dbus.ObjectPath, on bool) error {
	f.autos = append(f.autos, fmt.Sprintf("%s=%v", k, on))
	return f.err
}
func (f *fake) readSecret(string) ([]byte, error) { return nil, errNoHelper }
func (f *fake) nextAuth() authRequest             { select {} }
func (f *fake) vpnList() ([]vpnConf, error)       { return f.vpns, f.vpnErr }
func (f *fake) vpnStates(names []string) map[string]vpnUnit {
	out := map[string]vpnUnit{}
	for _, n := range names {
		if s, ok := f.vpnState[n]; ok {
			out[n] = vpnUnit{state: s, boot: f.vpnBoot[n]}
		}
	}
	return out
}

// vpnStart и vpnStop меняют состояние служб, как systemd.
func (f *fake) vpnStart(name string, others []string) error {
	f.vpnCalls = append(f.vpnCalls, fmt.Sprintf("start %s %v", name, others))
	if f.vpnErr == nil && f.vpnState != nil {
		for _, o := range others {
			f.vpnState[o] = "inactive"
		}
		f.vpnState[name] = "active"
	}
	return f.vpnErr
}
func (f *fake) vpnStop(name string) error {
	f.vpnCalls = append(f.vpnCalls, "stop "+name)
	if f.vpnErr == nil && f.vpnState != nil {
		f.vpnState[name] = "inactive"
	}
	return f.vpnErr
}
func (f *fake) vpnAdd(c wg.Config) error {
	f.vpnCalls = append(f.vpnCalls, "add "+c.Name)
	f.added = append(f.added, c)
	return f.vpnErr
}
func (f *fake) vpnDelete(name string) error {
	f.vpnCalls = append(f.vpnCalls, "delete "+name)
	return f.vpnErr
}
func (f *fake) forget(k dbus.ObjectPath) error {
	f.forgets = append(f.forgets, string(k))
	return f.err
}

// loaded — модель, которой пришёл снимок s.
func loaded(f *fake, s snapshot) model {
	m, _ := newModel(f).Update(stateMsg{snap: s})
	return m.(model)
}

func key(m model, k rune) (model, tea.Cmd) {
	code := k
	if k == '\r' {
		code = tea.KeyEnter
	}
	mm, cmd := m.Update(tea.KeyPressMsg{Code: code, Text: strings.TrimSpace(string(k))})
	return mm.(model), cmd
}

// run выполняет команду и отдаёт результат модели.
func run(m model, cmd tea.Cmd) model {
	mm, _ := m.Update(cmd())
	return mm.(model)
}

func offSnap() snapshot {
	s := snap("disconnected")
	s.Rfkill["phy0"] = rfkill{Soft: true}
	s.Adapters["/net/connman/iwd/0"] = adapter{Path: "/net/connman/iwd/0", Name: "phy0"}
	s.Devices[0].Powered, s.Devices[0].Station = false, nil
	return s
}

// Enter переключает сразу, без вопроса.
func TestEnterToggles(t *testing.T) {
	f := &fake{}
	m, cmd := key(loaded(f, snap("connected")), '\r')
	if cmd == nil || !m.busy {
		t.Fatal("enter on connected did nothing")
	}
	m = run(m, cmd)
	if len(f.powers) != 1 || f.powers[0] || m.busy {
		t.Fatalf("turn off: %v busy %v", f.powers, m.busy)
	}

	f = &fake{}
	m, cmd = key(loaded(f, offSnap()), '\r')
	run(m, cmd)
	if len(f.powers) != 1 || !f.powers[0] {
		t.Fatalf("turn on: %v", f.powers)
	}
}

// Пока действие идёт, Enter ничего не делает.
func TestBusyIgnoresEnter(t *testing.T) {
	m, _ := key(loaded(&fake{}, snap("connected")), '\r')
	if _, cmd := key(m, '\r'); cmd != nil {
		t.Fatal("second enter while busy started another action")
	}
}

// Аппаратную блокировку программно не снять: Enter ничего не делает.
func TestHardwareLocked(t *testing.T) {
	s := offSnap()
	s.Rfkill["phy0"] = rfkill{Soft: true, Hard: true}
	f := &fake{}
	if _, cmd := key(loaded(f, s), '\r'); cmd != nil {
		t.Fatal("enter under hardware block")
	}
	if _, cmd := key(loaded(f, s), 'r'); cmd != nil || f.pokes != 0 {
		t.Fatal("r under hardware block")
	}
}

// Ошибка: причина в строке state, Enter не действует, R повторяет то же.
func TestErrorAndRetry(t *testing.T) {
	f := &fake{err: dbus.Error{Name: "org.freedesktop.DBus.Error.AccessDenied"}}
	m, cmd := key(loaded(f, offSnap()), '\r')
	m = run(m, cmd)
	s := m.status()
	if s.kind != kFailed || s.reason != "no access to iwd · join group network" {
		t.Fatalf("after failure: %v %q", s.kind, s.reason)
	}
	frame := ansi.Strip(m.View().Content)
	if !strings.Contains(frame, "! error · no access to iwd") || !strings.Contains(frame, "unavailable") ||
		!strings.Contains(frame, "r retry") {
		t.Fatalf("frame:\n%s", frame)
	}
	if _, cmd := key(m, '\r'); cmd != nil {
		t.Fatal("enter in error state")
	}

	f.err = nil
	m, cmd = key(m, 'r')
	if cmd == nil || m.status().kind == kFailed {
		t.Fatal("r did not retry")
	}
	m = run(m, cmd)
	if len(f.powers) != 2 || !f.powers[1] || m.status().kind == kFailed {
		t.Fatalf("retry: %v %v", f.powers, m.status().kind)
	}
}

// Не вышло у нас, но система пришла туда сама — ошибка снимается.
func TestErrorClearsWhenReached(t *testing.T) {
	f := &fake{err: errors.New("boom")}
	m, cmd := key(loaded(f, offSnap()), '\r')
	m = run(m, cmd)
	if m.status().kind != kFailed {
		t.Fatal("no error shown")
	}
	mm, _ := m.Update(stateMsg{snap: snap("disconnected")})
	if k := mm.(model).status().kind; k != kIdle {
		t.Fatalf("error stayed: %v", k)
	}
}

// Ошибка не от действия (iwd не запущен): R только проверяет снова и
// ничего не включает — и iwd не запускает.
func TestRetryRechecks(t *testing.T) {
	f := &fake{}
	m, cmd := key(loaded(f, snapshot{}), 'r')
	if cmd != nil || f.pokes != 1 || len(f.powers) != 0 {
		t.Fatalf("pokes %d powers %v", f.pokes, f.powers)
	}
	_ = m
}

func TestDescribe(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{dbus.Error{Name: "net.connman.iwd.NotAvailable"}, "blocked by hardware switch"},
		{dbus.Error{Name: "net.connman.iwd.Busy"}, "iwd is busy"},
		{dbus.Error{Name: "org.freedesktop.DBus.Error.ServiceUnknown"}, "iwd is not running"},
		{dbus.Error{Name: "net.connman.iwd.Failed", Body: []any{"Operation failed"}}, "failed"},
		{dbus.Error{Name: "net.connman.iwd.Timeout"}, "timeout"},
		{dbus.Error{Name: "net.connman.iwd.Something", Body: []any{"New thing"}}, "something · New thing"},
		{dbus.Error{Name: "net.connman.iwd.Failed"}, "failed"},
		{errors.New("plain\nsecond"), "plain"},
	} {
		if got := describe(c.err); got != c.want {
			t.Errorf("%v: %q, want %q", c.err, got, c.want)
		}
	}
}
