package main

import (
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Провод: сеть по кабелю живая среда настраивает сама (systemd-networkd),
// установщику остаётся только увидеть её. Смотрим в /sys/class/net:
// настоящая карта Ethernet (есть устройство, не Wi-Fi), кабель вставлен
// (carrier) и адрес уже выдан. Имена интерфейсов нигде не прописаны.

// WiredEvery — как часто проверять провод: кабель вставляют когда угодно.
const WiredEvery = 2 * time.Second

// sysNet — где ядро показывает сетевые интерфейсы (тесты подменяют).
var sysNet = "/sys/class/net"

// link — подключение, которым можно пользоваться.
type link struct {
	iface, addr string
}

type wiredMsg struct {
	l  link
	ok bool
}

// wiredAfter — проверить провод через WiredEvery.
func wiredAfter() tea.Cmd {
	return tea.Tick(WiredEvery, func(time.Time) tea.Msg { l, ok := wired(); return wiredMsg{l, ok} })
}

// wired — первый (по имени) интерфейс Ethernet с кабелем и адресом.
func wired() (link, bool) {
	ents, err := os.ReadDir(sysNet)
	if err != nil {
		return link{}, false
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, n := range names {
		if !isEthernet(n) || read(n, "carrier") != "1" {
			continue
		}
		if a := addrOf(n); a != "" {
			return link{n, a}, true
		}
	}
	return link{}, false
}

// isEthernet — настоящая карта Ethernet: тип 1 (ARPHRD_ETHER), есть
// устройство (не мост, не виртуальный), и это не Wi-Fi.
func isEthernet(n string) bool {
	dir := filepath.Join(sysNet, n)
	if read(n, "type") != "1" {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, "device")); err != nil {
		return false
	}
	for _, w := range []string{"wireless", "phy80211"} {
		if _, err := os.Stat(filepath.Join(dir, w)); err == nil {
			return false
		}
	}
	return true
}

// read — содержимое файла интерфейса без пробелов; "" — не прочитать.
func read(iface, file string) string {
	b, err := os.ReadFile(filepath.Join(sysNet, iface, file))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// addrOf — адрес IPv4 интерфейса, если его нет — глобальный IPv6; "" —
// ни того ни другого.
func addrOf(iface string) string {
	ifc, err := net.InterfaceByName(iface)
	if err != nil {
		return ""
	}
	addrs, err := ifc.Addrs()
	if err != nil {
		return ""
	}
	v6 := ""
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		if n.IP.To4() != nil {
			return n.IP.String()
		}
		if v6 == "" && n.IP.IsGlobalUnicast() {
			v6 = n.IP.String()
		}
	}
	return v6
}
