package main

import (
	"sync"

	"github.com/godbus/dbus/v5"
)

// Агент паролей — объект net.connman.iwd.Agent на нашем подключении к
// D-Bus. Когда утилита просит iwd подключиться к новой сети с паролем,
// iwd спрашивает пароль у агента того, кто попросил (src/agent.c), и
// агент отдаёт то, что ввели в строке. Пароль:
//   - живёт в памяти только пока идёт это подключение (with);
//   - отдаётся только самому iwd — вызов от кого-то другого отклоняется,
//     иначе любой процесс на шине мог бы его выспросить;
//   - никогда не передаётся аргументом команды и не пишется в лог.

const (
	agentPath     = dbus.ObjectPath("/org/magicos/wifi/agent")
	ifAgent       = iwdName + ".Agent"
	agentCanceled = iwdName + ".Agent.Error.Canceled"
)

type agent struct {
	mu      sync.Mutex
	pending map[string]string // имя сети → пароль, пока к ней подключаемся

	// Обращения к шине (тесты подменяют).
	register func() error                                  // назвать себя агентом у iwd
	owner    func() string                                 // кто сейчас iwd на шине
	nameOf   func(network dbus.ObjectPath) (string, error) // имя сети
}

func newAgent(conn *dbus.Conn) (*agent, error) {
	a := &agent{
		pending: map[string]string{},
		// iwd забывает агентов, когда перезапускается, поэтому
		// регистрируемся перед каждым подключением с паролем; «уже
		// зарегистрирован» — не ошибка.
		register: func() error {
			err := conn.Object(iwdName, "/net/connman/iwd").Call(iwdName+".AgentManager.RegisterAgent",
				dbus.FlagNoAutoStart, agentPath).Err
			if de, ok := err.(dbus.Error); ok && de.Name == iwdName+".AlreadyExists" {
				return nil
			}
			return err
		},
		owner: func() string {
			var o string
			conn.BusObject().Call("org.freedesktop.DBus.GetNameOwner", 0, iwdName).Store(&o)
			return o
		},
		nameOf: func(network dbus.ObjectPath) (string, error) {
			var v dbus.Variant
			err := conn.Object(iwdName, network).Call("org.freedesktop.DBus.Properties.Get", dbus.FlagNoAutoStart,
				ifNetwork, "Name").Store(&v)
			return str(v), err
		},
	}
	return a, conn.Export(a, agentPath, ifAgent)
}

// with держит пароль для сети name, пока выполняется connect.
func (a *agent) with(name, pass string, connect func() error) error {
	if err := a.register(); err != nil {
		return err
	}
	a.mu.Lock()
	a.pending[name] = pass
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.pending, name)
		a.mu.Unlock()
	}()
	return connect()
}

var canceled = &dbus.Error{Name: agentCanceled, Body: []any{"canceled"}}

// fromIwd — вызов пришёл от iwd, а не от кого-то другого на шине.
func (a *agent) fromIwd(sender dbus.Sender) bool {
	o := a.owner()
	return o != "" && o == string(sender)
}

// RequestPassphrase — iwd просит пароль сети network.
func (a *agent) RequestPassphrase(sender dbus.Sender, network dbus.ObjectPath) (string, *dbus.Error) {
	if !a.fromIwd(sender) {
		return "", canceled
	}
	name, err := a.nameOf(network)
	if err != nil {
		return "", canceled
	}
	a.mu.Lock()
	pass, ok := a.pending[name]
	a.mu.Unlock()
	if !ok {
		return "", canceled // эту сеть мы не подключаем — пароля нет
	}
	return pass, nil
}

// Остальное агенту не нужно: корпоративные сети не поддерживаются.

func (a *agent) RequestPrivateKeyPassphrase(dbus.ObjectPath) (string, *dbus.Error) {
	return "", canceled
}

func (a *agent) RequestUserNameAndPassword(dbus.ObjectPath) (string, string, *dbus.Error) {
	return "", "", canceled
}

func (a *agent) RequestUserPassword(dbus.ObjectPath, string) (string, *dbus.Error) {
	return "", canceled
}

func (a *agent) Release() *dbus.Error      { return nil }
func (a *agent) Cancel(string) *dbus.Error { return nil }
