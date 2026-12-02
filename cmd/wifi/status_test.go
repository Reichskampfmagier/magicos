package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/godbus/dbus/v5"

	"magicos/internal/theme"
)

// snap — снимок iwd: один модуль phy0, интерфейс wlan0, три сети вокруг.
func snap(state string) snapshot {
	const dev = "/net/connman/iwd/0/29"
	s := snapshot{
		Running:  true,
		Adapters: map[dbus.ObjectPath]adapter{"/net/connman/iwd/0": {Path: "/net/connman/iwd/0", Name: "phy0", Powered: true}},
		Devices: []device{{
			Path: dev, Adapter: "/net/connman/iwd/0", Name: "wlan0", Mode: "station", Powered: true,
			Station: &station{State: state},
		}},
		Networks: map[dbus.ObjectPath]network{
			dev + "/a_psk":  {Device: dev, Name: "home-5g", Type: "psk"},
			dev + "/b_psk":  {Device: dev, Name: "cafe", Type: "psk"},
			dev + "/c_open": {Device: dev, Name: "free", Type: "open"},
		},
		Rfkill: map[string]rfkill{"phy0": {}},
	}
	if state != "disconnected" {
		s.Devices[0].Station.Network = dev + "/a_psk"
	}
	return s
}

func TestDerive(t *testing.T) {
	hard, soft, down := snap("disconnected"), snap("disconnected"), snap("disconnected")
	hard.Rfkill["phy0"] = rfkill{Hard: true, Soft: true}
	soft.Rfkill["phy0"] = rfkill{Soft: true}
	down.Adapters["/net/connman/iwd/0"] = adapter{Name: "phy0", Powered: false}
	down.Devices[0].Station = nil
	ap := snap("disconnected")
	ap.Devices[0].Mode, ap.Devices[0].Station = "ap", nil
	none := snap("disconnected")
	none.Devices = nil

	for _, c := range []struct {
		name   string
		snap   snapshot
		err    error
		kind   kind
		reason string
	}{
		{"connected", snap("connected"), nil, kConnected, ""},
		{"roaming — всё ещё подключено", snap("roaming"), nil, kConnected, ""},
		{"connecting", snap("connecting"), nil, kConnecting, ""},
		{"disconnecting", snap("disconnecting"), nil, kDisconnecting, ""},
		{"idle", snap("disconnected"), nil, kIdle, ""},
		{"hardware switch", hard, nil, kHardOff, ""},
		{"rfkill soft", soft, nil, kOff, ""},
		{"powered off", down, nil, kOff, ""},
		{"ap mode", ap, nil, kFailed, "device is in ap mode"},
		{"no device", none, nil, kFailed, "no wifi device found"},
		{"iwd stopped", snapshot{}, nil, kFailed, "iwd is not running"},
		{"no bus", snapshot{}, errors.New("no socket\nmore"), kFailed, "no socket"},
	} {
		s := derive(c.snap, c.err)
		if s.kind != c.kind || s.reason != c.reason {
			t.Errorf("%s: kind %v reason %q, want %v %q", c.name, s.kind, s.reason, c.kind, c.reason)
		}
	}

	s := derive(snap("connected"), nil)
	if s.device != "wlan0" || s.network != "home-5g" || s.inRange != 3 {
		t.Errorf("connected: %+v", s)
	}
}

// Пороги из спецификации: excellent от −55, good от −67, fair от −75.
func TestSignal(t *testing.T) {
	for _, c := range []struct {
		dbm, n int
		word   string
	}{
		{-30, 20, "excellent"},
		{-20, 20, "excellent"}, // выше шкалы — полная
		{-54, 12, "excellent"},
		{-55, 12, "excellent"},
		{-56, 11, "good"},
		{-67, 8, "good"},
		{-68, 7, "fair"},
		{-75, 5, "fair"},
		{-76, 5, "weak"},
		{-90, 0, "weak"},
		{-95, 0, "weak"}, // ниже шкалы — пустая
	} {
		if n, w := filled(c.dbm), quality(c.dbm); n != c.n || w != c.word {
			t.Errorf("%d dBm: %d %q, want %d %q", c.dbm, n, w, c.n, c.word)
		}
	}
	if got := dBm(-54); got != "−54 dBm" {
		t.Errorf("dBm: %q", got)
	}
}

// Значения — как их на самом деле отдаёт iwd 3.12 (сняты с живой системы).
func TestParseDiag(t *testing.T) {
	d := parseDiag(map[string]dbus.Variant{
		"Frequency":   dbus.MakeVariant(uint32(5320)),
		"Channel":     dbus.MakeVariant(uint16(64)),
		"Security":    dbus.MakeVariant("WPA3-Personal"),
		"RSSI":        dbus.MakeVariant(int16(-50)),
		"AverageRSSI": dbus.MakeVariant(int16(-53)),
		"TxBitrate":   dbus.MakeVariant(uint32(18148)),
		"RxBitrate":   dbus.MakeVariant(uint32(17296)),
	})
	if d.RSSI != -53 || band(d.Freq) != "5 GHz" || d.Channel != 64 || security(d.Security) != "wpa3" ||
		mbit(d.Tx) != 1815 || mbit(d.Rx) != 1730 {
		t.Errorf("%+v", d)
	}
	// Имена из документации тоже понимаем.
	if d := parseDiag(map[string]dbus.Variant{"TxRate": dbus.MakeVariant(uint32(8660))}); !d.HasTx || mbit(d.Tx) != 866 || d.HasRx || d.HasRSSI {
		t.Errorf("doc names: %+v", d)
	}
	for in, want := range map[string]string{
		"WPA2-Personal + FT": "wpa2", "WPA2-Enterprise": "enterprise", "Open": "open", "OWE": "owe", "": "",
	} {
		if got := security(in); got != want {
			t.Errorf("security(%q) = %q, want %q", in, got, want)
		}
	}
	for mhz, want := range map[int]string{2437: "2.4 GHz", 5180: "5 GHz", 5955: "6 GHz", 60480: "60480 MHz"} {
		if got := band(mhz); got != want {
			t.Errorf("band(%d) = %q", mhz, got)
		}
	}
}

// lines — кадр без цвета, по строкам.
func lines(s string) []string { return strings.Split(ansi.Strip(s), "\n") }

func TestRender(t *testing.T) {
	st := theme.New(true)
	now := time.UnixMilli(0)
	d := parseDiag(map[string]dbus.Variant{
		"Frequency": dbus.MakeVariant(uint32(5220)), "Channel": dbus.MakeVariant(uint16(44)),
		"Security": dbus.MakeVariant("WPA3-Personal"), "RSSI": dbus.MakeVariant(int16(-54)),
		"TxBitrate": dbus.MakeVariant(uint32(8660)), "RxBitrate": dbus.MakeVariant(uint32(7800)),
	})

	out := lines(renderBlock(st, now, derive(snap("connected"), nil), d, true, 120))
	want := []string{
		"  wifi · wlan0",
		"› radio         off │ on                                                  ",
		"  state:       ● connected                                       ▄███▄    ",
		"  network:     home-5g  wpa3 · 5 GHz · ch 44                     █████    ",
		"  vpn:         —                                                 ▀███▀    ",
		"  signal:      🬋🬋🬋🬋🬋🬋🬋🬋🬋🬋🬋🬋🬋🬋🬋🬋🬋🬋🬋🬋 −54 dBm excellent                     ",
		"  link speed:  tx 866 · rx 780 Mbit/s                                     ",
		"─ available ─ known ─ vpn ────────────────────────────────────────────────",
		"  no networks found                                                       ",
		"  enter turn off · q quit",
	}
	for range theme.BottomGap - 1 { // отступ снизу
		want = append(want, "")
	}
	want = append(want, " ") // последняя строка отступа — невидимый пробел (theme.Gap)
	if strings.Join(out, "\n") != strings.Join(want, "\n") {
		t.Errorf("connected:\n%s\nwant:\n%s", strings.Join(out, "\n"), strings.Join(want, "\n"))
	}

	// Не подключено: прочерки и сколько сетей вокруг.
	out = lines(renderBlock(st, now, derive(snap("disconnected"), nil), diag{}, false, 120))
	if !strings.Contains(out[2], "○ not connected") || !strings.Contains(out[3], "— · 3 networks in range") ||
		!strings.Contains(out[5], "signal:      —") || !strings.Contains(out[6], "link speed:  —") {
		t.Errorf("idle:\n%s", strings.Join(out, "\n"))
	}

	// Аппаратная блокировка.
	hard := snap("disconnected")
	hard.Rfkill["phy0"] = rfkill{Hard: true}
	out = lines(renderBlock(st, now, derive(hard, nil), diag{}, false, 120))
	if !strings.Contains(out[1], "locked") || !strings.Contains(out[2], "× off · blocked by hardware switch") {
		t.Errorf("hardware off:\n%s", strings.Join(out, "\n"))
	}

	// Ошибка: заголовок без устройства, причина в строке state.
	out = lines(renderBlock(st, now, derive(snapshot{}, nil), diag{}, false, 120))
	if out[0] != "  wifi" || !strings.Contains(out[1], "unavailable") ||
		!strings.Contains(out[2], "! error · iwd is not running") {
		t.Errorf("error:\n%s", strings.Join(out, "\n"))
	}

	// Узкий терминал: антенны нет, строки не шире терминала.
	out = lines(renderBlock(st, now, derive(snap("connected"), nil), d, true, 60))
	for i, l := range out {
		if w := ansi.StringWidth(l); w > 60 {
			t.Errorf("narrow line %d is %d wide: %q", i, w, l)
		}
	}
	if strings.Contains(strings.Join(out, ""), "███") || ansi.StringWidth(out[1]) != 60 {
		t.Errorf("narrow:\n%s", strings.Join(out, "\n"))
	}
}

// renderBlock — кадр без списка: только то, что проверяют тесты верхнего блока.
func renderBlock(st theme.Styles, now time.Time, s status, d diag, hasDiag bool, width int) string {
	return render(screen{st: st, now: now, s: s, d: d, hasDiag: hasDiag, width: width, radio: true,
		hints: radioHints(s), list: listInput{s: s}})
}
