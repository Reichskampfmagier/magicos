package wifi

import (
	"fmt"
	"math"
	"strings"

	"github.com/godbus/dbus/v5"

	"magicos/internal/theme"
)

// kind — состояние Wi-Fi в верхнем блоке.
type kind int

const (
	kConnected     kind = iota // ● connected — зелёный
	kIdle                      // ○ not connected — оранжевый, ровно
	kConnecting                // ○ connecting… — оранжевый, мигает
	kDisconnecting             // ○ disconnecting… — так же
	kOff                       // × off — красный
	kHardOff                   // × off · blocked by hardware switch — красный
	kFailed                    // ! error · <причина> — коралловый
)

// status — всё, что показывает верхний блок.
type status struct {
	kind    kind
	reason  string // причина ошибки (kFailed)
	device  string // имя интерфейса (wlan0); "" — неизвестно
	devPath dbus.ObjectPath
	network string // сеть, к которой подключены или подключаемся
	netPath dbus.ObjectPath
	inRange int // сколько сетей видно
}

// on — модуль работает (переключатель radio в положении on).
func (s status) on() bool { return s.kind <= kDisconnecting }

// off — модуль осознанно выключен (переключатель в положении off).
func (s status) off() bool { return s.kind == kOff || s.kind == kHardOff }

// state — цвет состояния из темы.
func (s status) state() theme.State {
	switch s.kind {
	case kConnected:
		return theme.Active
	case kIdle:
		return theme.Paused
	case kConnecting, kDisconnecting:
		return theme.Progress
	case kOff, kHardOff:
		return theme.Off
	default:
		return theme.Error
	}
}

// glyph и word — глиф и слово в строке state.
func (s status) glyph() string {
	switch s.kind {
	case kConnected:
		return theme.GlyphActive
	case kOff, kHardOff:
		return theme.GlyphOff
	case kFailed:
		return theme.GlyphError
	default:
		return theme.GlyphInactive
	}
}

func (s status) word() string {
	return [...]string{"connected", "not connected", "connecting…", "disconnecting…", "off", "off", "error"}[s.kind]
}

// derive выводит состояние из снимка iwd. busErr — не удалось поговорить
// с D-Bus вообще.
func derive(snap snapshot, busErr error) status {
	fail := func(reason string) status { return status{kind: kFailed, reason: reason} }
	switch {
	case busErr != nil:
		return fail(describe(busErr))
	case !snap.Running:
		return fail(errNotRunning.Error())
	}
	dev, ok := pickDevice(snap.Devices)
	if !ok {
		return fail(errNoDevice.Error())
	}
	s := status{device: dev.Name, devPath: dev.Path}
	ad := snap.Adapters[dev.Adapter]
	rf := snap.Rfkill[ad.Name]
	switch {
	case rf.Hard:
		s.kind = kHardOff
		return s
	case rf.Soft || !ad.Powered || !dev.Powered:
		s.kind = kOff
		return s
	case dev.Station == nil:
		s.kind, s.reason = kFailed, "device is in "+dev.Mode+" mode"
		return s
	}
	for _, n := range snap.Networks {
		if n.Device == dev.Path {
			s.inRange++
		}
	}
	s.netPath = dev.Station.Network
	s.network = snap.Networks[s.netPath].Name
	switch dev.Station.State {
	case "connected", "roaming":
		s.kind = kConnected
	case "connecting":
		s.kind = kConnecting
	case "disconnecting":
		s.kind = kDisconnecting
	default:
		s.kind = kIdle
	}
	return s
}

// pickDevice — интерфейс, который показываем: первый в режиме станции,
// иначе просто первый.
func pickDevice(devs []device) (device, bool) {
	for _, d := range devs {
		if d.Mode == "station" {
			return d, true
		}
	}
	if len(devs) > 0 {
		return devs[0], true
	}
	return device{}, false
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// Пороги сигнала, dBm: excellent от −55, good от −67, fair от −75, ниже — weak.
const (
	dbmExcellent = -55
	dbmGood      = -67
	dbmFair      = -75

	// Шкала сигнала — линейная от dbmMin до dbmMax.
	dbmMin = -90
	dbmMax = -30
	barLen = 20
)

// level — уровень сигнала: 4 excellent, 3 good, 2 fair, 1 weak.
func level(dbm int) int {
	switch {
	case dbm >= dbmExcellent:
		return 4
	case dbm >= dbmGood:
		return 3
	case dbm >= dbmFair:
		return 2
	default:
		return 1
	}
}

func quality(dbm int) string {
	return [...]string{"", "weak", "fair", "good", "excellent"}[level(dbm)]
}

// filled — сколько делений шкалы из barLen горит при сигнале dbm.
func filled(dbm int) int {
	n := int(math.Round(float64(dbm-dbmMin) / float64(dbmMax-dbmMin) * barLen))
	return min(max(n, 0), barLen)
}

// dBm — «−54 dBm», с настоящим знаком минуса.
func dBm(v int) string { return strings.Replace(fmt.Sprintf("%d dBm", v), "-", "−", 1) }

// band — диапазон по частоте в МГц.
func band(mhz int) string {
	switch {
	case mhz >= 2400 && mhz < 2500:
		return "2.4 GHz"
	case mhz >= 4900 && mhz < 5925:
		return "5 GHz"
	case mhz >= 5925 && mhz < 7125:
		return "6 GHz"
	default:
		return fmt.Sprintf("%d MHz", mhz)
	}
}

// security — защита коротко: wpa3, wpa2, wpa, open, enterprise. iwd пишет
// «WPA3-Personal», «WPA2-Personal + FT», «WPA2-Enterprise» и т. п.; чего
// не знаем — показываем как есть, строчными.
func security(s string) string {
	l := strings.ToLower(s)
	switch {
	case l == "":
		return ""
	case strings.Contains(l, "enterprise"):
		return "enterprise"
	case strings.HasPrefix(l, "wpa3"):
		return "wpa3"
	case strings.HasPrefix(l, "wpa2"):
		return "wpa2"
	case strings.HasPrefix(l, "wpa"):
		return "wpa"
	case l == "open":
		return "open"
	}
	return l
}

// mbit — скорость iwd (по 100 кбит/с) в целых Мбит/с.
func mbit(v int) int { return int(math.Round(float64(v) / 10)) }
