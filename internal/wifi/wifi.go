// Package wifi — окно Wi-Fi MagicOS: верхний блок с антенной, список сетей,
// VPN. Wi-Fi ведёт iwd, окно показывает и меняет его состояние по D-Bus.
// Своих служб нет.
//
// Окно живёт в двух программах: в утилите wifi (cmd/wifi) — целиком, и в
// установщике (cmd/install) — мини-версией: только вкладка available и
// антенна, внутри чужого окна.
package wifi

import tea "charm.land/bubbletea/v2"

// WindowUnit — служба systemd пользователя с окном wifi: через неё окно
// всегда одно.
const WindowUnit = "magicos-wifi.service"

// Options — где и как показывается окно.
type Options struct {
	// Window — в своём окне (wifi --window): рамка, на весь экран окна.
	Window bool
	// Mini — только вкладка available и антенна, без known и vpn; строка
	// vpn в показаниях — адрес интерфейса.
	Mini bool
	// Embedded — внутри другой программы: выход (q, Esc) не закрывает
	// программу, а присылает DoneMsg; кадр берут из View().Content.
	Embedded bool
}

// DoneMsg — встроенное окно закрыли (q или Esc): программе-хозяину пора
// убрать его и вернуться к себе.
type DoneMsg struct{}

// New подключается к iwd и возвращает окно.
func New(o Options) (tea.Model, error) {
	w, err := watch()
	if err != nil {
		return nil, err
	}
	m := newModel(w)
	m.window, m.mini, m.embedded = o.Window, o.Mini, o.Embedded
	return m, nil
}
