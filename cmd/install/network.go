package main

import (
	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
	"magicos/internal/wifi"
)

// Пункт network. Провод живая среда поднимает сама — если кабель есть и
// адрес выдан, пункт уже настроен. Wi-Fi — мини-версия утилиты wifi
// (internal/wifi: вкладка available и антенна) в правой части меню: она
// видна, как только курсор на network, а Enter (или →) переводит курсор в
// неё; q или Esc в ней — обратно к пунктам. Пункт настроен, когда есть
// провод или Wi-Fi с адресом.

// toWifi передаёт сообщение окну Wi-Fi. Размер окна — правая часть меню,
// а не весь экран.
func (m model) toWifi(msg tea.Msg) (model, tea.Cmd) {
	if !m.wifiOK {
		return m, nil
	}
	if s, ok := msg.(tea.WindowSizeMsg); ok {
		_, rw := m.widths(s.Width)
		msg = tea.WindowSizeMsg{Width: rw, Height: panelIn - m.cableRows()}
	}
	mm, cmd := m.wifi.Update(msg)
	m.wifi = mm.(wifi.Model)
	return m, cmd
}

// syncNetwork — пункт network по проводу и Wi-Fi: настроен, когда есть
// чем пользоваться.
func (m *model) syncNetwork() {
	name, _, wifiUp := "", "", false
	if m.wifiOK {
		name, _, wifiUp = m.wifi.Connected()
	}
	switch {
	case m.cableOK:
		m.done[itemNetwork], m.value[itemNetwork] = true, "cable · "+m.cable.iface
	case wifiUp:
		m.done[itemNetwork], m.value[itemNetwork] = true, "wi-fi · "+name
	default:
		m.done[itemNetwork], m.value[itemNetwork] = false, ""
	}
}

// leaveNetwork — окно Wi-Fi закрыли: обратно к пунктам; если сеть есть —
// сразу к следующему.
func (m model) leaveNetwork() model {
	m.inside = false
	if m.cursor == itemNetwork && m.done[itemNetwork] {
		m.move(min(m.cursor+1, m.last()))
	}
	return m
}

// networkLines — правая часть у network шириной w: окно Wi-Fi (с курсором
// в нём, только когда в него вошли) или, если его нет, что с сетью.
func (m model) networkLines(w int) []string {
	st := m.st
	if m.wifiOK {
		out := splitLines(m.wifi.Blur(!m.inside).View().Content)
		if m.cableOK { // провод — строкой над окном Wi-Fi
			out = append([]string{m.cableLine(w)}, out...)
		}
		return out
	}
	out := m.itemHead(itemNetwork, w)
	if m.cableOK {
		out = append(out, "", m.cableLine(w))
	}
	// Окна Wi-Fi нет: iwd не отвечает.
	return append(out, "", " "+st.Error.Render(trunc("wi-fi unavailable: "+m.wifiErr, w-2)))
}

// cableLine — провод: «● cable  enp3s0 · 192.0.2.7».
func (m model) cableLine(w int) string {
	st := m.st
	return "  " + st.Glyph(theme.Active) + " " + st.Row.Render("cable") + "  " +
		st.Header.Render(trunc(m.cable.iface+" · "+m.cable.addr, w-12))
}

// cableRows — сколько строк правой части занимает провод над окном Wi-Fi.
func (m model) cableRows() int {
	if m.cableOK {
		return 1
	}
	return 0
}
