package main

import (
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"magicos/internal/polkit"
)

// Wi-Fi ведёт iwd; утилита читает и меняет его состояние только по D-Bus.
// Описание API — doc/*-api.txt в исходниках iwd. Единицы сверены с iwd 3.12
// по документации и живым данным:
//   - RSSI в диагностике — dBm, Frequency — МГц;
//   - скорости — по 100 кбит/с. В документации ключи названы TxRate/RxRate,
//     а iwd 3.12 отдаёт TxBitrate/RxBitrate: читаем оба;
//   - SignalStrength в Station.GetOrderedNetworks — сотые доли dBm.
//
// Все вызовы к iwd — с FlagNoAutoStart: если iwd не запущен, D-Bus не должен
// запускать его ради утилиты (у iwd есть автозапуск по обращению, и рядом
// с другим демоном Wi-Fi это ломает сеть). Не запущен — так и показываем.

const (
	iwdName   = "net.connman.iwd"
	ifAdapter = iwdName + ".Adapter"
	ifDevice  = iwdName + ".Device"
	ifStation = iwdName + ".Station"
	ifDiag    = iwdName + ".StationDiagnostic"
	ifNetwork = iwdName + ".Network"
	ifKnown   = iwdName + ".KnownNetwork"
)

// adapter — радиомодуль (phy).
type adapter struct {
	Path    dbus.ObjectPath
	Name    string // phy0 — по нему ищем rfkill
	Powered bool
}

// device — сетевой интерфейс на модуле (wlan0).
type device struct {
	Path    dbus.ObjectPath
	Adapter dbus.ObjectPath
	Name    string
	Mode    string
	Powered bool
	Station *station // nil — интерфейс выключен или не в режиме станции
}

// station — подключение интерфейса к сети.
type station struct {
	State    string // connected, disconnected, connecting, disconnecting, roaming
	Network  dbus.ObjectPath
	Scanning bool
}

// network — сеть в зоне видимости.
type network struct {
	Path      dbus.ObjectPath
	Device    dbus.ObjectPath
	Name      string
	Type      string // open, wep, psk, 8021x
	Connected bool
	Known     dbus.ObjectPath
}

// snapshot — всё, что iwd знает сейчас.
type snapshot struct {
	Running  bool // iwd есть на шине
	Adapters map[dbus.ObjectPath]adapter
	Devices  []device // по пути: выбор устройства не прыгает
	Networks map[dbus.ObjectPath]network
	Ordered  []ordered // сети вокруг показанного интерфейса, в порядке iwd
	Known    map[dbus.ObjectPath]knownNet
	Rfkill   map[string]rfkill // имя модуля (phy0) → блокировка
}

// knownNet — известная сеть (KnownNetwork): её настройки iwd хранит в
// /var/lib/iwd.
type knownNet struct {
	Path        dbus.ObjectPath
	Name        string
	Type        string // open, psk, 8021x, hotspot
	Hidden      bool
	AutoConnect bool
	Last        time.Time // когда последний раз подключались; нулевое — ни разу
}

// ordered — сеть из Station.GetOrderedNetworks: порядок и сила сигнала.
type ordered struct {
	Path   dbus.ObjectPath
	Signal int16 // сотые доли dBm
}

// fetch читает всё дерево объектов iwd одним вызовом.
func fetch(conn *dbus.Conn) (snapshot, error) {
	s := snapshot{
		Adapters: map[dbus.ObjectPath]adapter{},
		Networks: map[dbus.ObjectPath]network{},
		Known:    map[dbus.ObjectPath]knownNet{},
		Rfkill:   readRfkill(),
	}
	var has bool
	if err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, iwdName).Store(&has); err != nil {
		return s, err
	}
	if !has {
		return s, nil
	}
	var objs map[dbus.ObjectPath]map[string]map[string]dbus.Variant
	err := conn.Object(iwdName, "/").Call("org.freedesktop.DBus.ObjectManager.GetManagedObjects", dbus.FlagNoAutoStart).Store(&objs)
	if err != nil {
		return s, err
	}
	s.Running = true
	for path, ifs := range objs {
		if p, ok := ifs[ifAdapter]; ok {
			s.Adapters[path] = adapter{Path: path, Name: str(p["Name"]), Powered: boolean(p["Powered"])}
		}
		if p, ok := ifs[ifDevice]; ok {
			d := device{
				Path:    path,
				Adapter: objPath(p["Adapter"]),
				Name:    str(p["Name"]),
				Mode:    str(p["Mode"]),
				Powered: boolean(p["Powered"]),
			}
			if st, ok := ifs[ifStation]; ok {
				d.Station = &station{
					State:    str(st["State"]),
					Network:  objPath(st["ConnectedNetwork"]),
					Scanning: boolean(st["Scanning"]),
				}
			}
			s.Devices = append(s.Devices, d)
		}
		if p, ok := ifs[ifKnown]; ok {
			k := knownNet{
				Path: path, Name: str(p["Name"]), Type: str(p["Type"]),
				Hidden: boolean(p["Hidden"]), AutoConnect: boolean(p["AutoConnect"]),
			}
			// Время — строкой ISO 8601; нет свойства — ни разу не подключались.
			k.Last, _ = time.Parse(time.RFC3339, str(p["LastConnectedTime"]))
			s.Known[path] = k
		}
		if p, ok := ifs[ifNetwork]; ok {
			s.Networks[path] = network{
				Path:      path,
				Device:    objPath(p["Device"]),
				Name:      str(p["Name"]),
				Type:      str(p["Type"]),
				Connected: boolean(p["Connected"]),
				Known:     objPath(p["KnownNetwork"]),
			}
		}
	}
	sort.Slice(s.Devices, func(i, j int) bool { return s.Devices[i].Path < s.Devices[j].Path })
	// Порядок сетей — как отдаёт iwd: подключённая, известные, остальные,
	// внутри — по силе сигнала. Своего порядка нет. Не вышло — список без
	// порядка и сигнала (orderedRows).
	if dev, ok := pickDevice(s.Devices); ok && dev.Station != nil {
		conn.Object(iwdName, dev.Path).Call(ifStation+".GetOrderedNetworks", dbus.FlagNoAutoStart).Store(&s.Ordered)
	}
	return s, nil
}

// diag — диагностика текущего подключения (StationDiagnostic). Чего iwd
// не сообщил — того нет (has*).
type diag struct {
	RSSI     int    // dBm
	Freq     int    // МГц
	Channel  int    //
	Security string // как пишет iwd: WPA3-Personal, WPA2-Personal, Open…
	Tx, Rx   int    // по 100 кбит/с

	HasRSSI, HasFreq, HasChannel, HasTx, HasRx bool
}

// getDiag спрашивает у iwd диагностику подключения интерфейса dev.
func getDiag(conn *dbus.Conn, dev dbus.ObjectPath) (diag, error) {
	var m map[string]dbus.Variant
	err := conn.Object(iwdName, dev).Call(ifDiag+".GetDiagnostics", dbus.FlagNoAutoStart).Store(&m)
	if err != nil {
		return diag{}, err
	}
	return parseDiag(m), nil
}

func parseDiag(m map[string]dbus.Variant) diag {
	var d diag
	// Среднее ровнее мгновенного: шкала не дёргается от каждого пакета.
	d.RSSI, d.HasRSSI = num(m["AverageRSSI"])
	if !d.HasRSSI {
		d.RSSI, d.HasRSSI = num(m["RSSI"])
	}
	d.Freq, d.HasFreq = num(m["Frequency"])
	d.Channel, d.HasChannel = num(m["Channel"])
	d.Security = str(m["Security"])
	d.Tx, d.HasTx = firstNum(m, "TxBitrate", "TxRate")
	d.Rx, d.HasRx = firstNum(m, "RxBitrate", "RxRate")
	return d
}

func firstNum(m map[string]dbus.Variant, keys ...string) (int, bool) {
	for _, k := range keys {
		if v, ok := num(m[k]); ok {
			return v, true
		}
	}
	return 0, false
}

// num — целое любого размера из D-Bus; ok — оно там есть.
func num(v dbus.Variant) (int, bool) {
	switch x := v.Value().(type) {
	case byte:
		return int(x), true
	case int16:
		return int(x), true
	case uint16:
		return int(x), true
	case int32:
		return int(x), true
	case uint32:
		return int(x), true
	case int64:
		return int(x), true
	case uint64:
		return int(x), true
	}
	return 0, false
}

func str(v dbus.Variant) string              { s, _ := v.Value().(string); return s }
func boolean(v dbus.Variant) bool            { b, _ := v.Value().(bool); return b }
func objPath(v dbus.Variant) dbus.ObjectPath { p, _ := v.Value().(dbus.ObjectPath); return p }

// watcher следит за iwd и rfkill и присылает свежий снимок после каждого
// изменения. Изменения приходят сигналами D-Bus (PropertiesChanged,
// появление и исчезновение объектов, запуск и остановка iwd) и событиями
// /dev/rfkill. На сигнал снимок перечитывается целиком: это один вызов,
// а данные всегда целые, без накопленных правок.
type watcher struct {
	conn   *dbus.Conn
	agent  *agent
	polkit *polkit.Agent
	out    chan stateMsg
	kick   chan struct{}
}

// stateMsg — свежий снимок или ошибка.
type stateMsg struct {
	snap snapshot
	err  error
}

// settle — сколько ждать после сигнала, прежде чем перечитать: при
// сканировании сигналы идут пачкой, перечитываем один раз.
const settle = 40 * time.Millisecond

func watch() (*watcher, error) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return nil, err
	}
	w := &watcher{conn: conn, out: make(chan stateMsg, 1), kick: make(chan struct{}, 1)}
	if w.agent, err = newAgent(conn); err != nil {
		conn.Close()
		return nil, err
	}
	if w.polkit, err = polkit.New(conn, "/org/magicos/wifi/polkit", showAction, vpnAddAction, vpnDeleteAction); err != nil {
		conn.Close()
		return nil, err
	}
	matches := [][]dbus.MatchOption{
		{dbus.WithMatchSender(iwdName)}, // всё, что шлёт iwd
		{
			dbus.WithMatchInterface("org.freedesktop.DBus"),
			dbus.WithMatchMember("NameOwnerChanged"),
			dbus.WithMatchArg(0, iwdName),
		},
	}
	for _, m := range matches {
		if err := conn.AddMatchSignal(m...); err != nil {
			conn.Close()
			return nil, err
		}
	}
	sig := make(chan *dbus.Signal, 64)
	conn.Signal(sig)
	go func() {
		for range sig {
			w.poke()
		}
	}()
	go watchRfkill(w.poke)
	go w.loop()
	w.poke()
	return w, nil
}

// poke просит перечитать снимок.
func (w *watcher) poke() {
	select {
	case w.kick <- struct{}{}:
	default: // уже попросили
	}
}

func (w *watcher) loop() {
	for range w.kick {
		time.Sleep(settle)
		select {
		case <-w.kick: // всё, что пришло за паузу, — в этот же раз
		default:
		}
		s, err := fetch(w.conn)
		w.out <- stateMsg{s, err}
	}
}

// diagMsg — ответ на запрос диагностики.
type diagMsg struct {
	dev dbus.ObjectPath
	d   diag
	err error
}

func (w *watcher) diag(dev dbus.ObjectPath) diagMsg {
	d, err := getDiag(w.conn, dev)
	return diagMsg{dev, d, err}
}

// next ждёт следующий снимок.
func (w *watcher) next() stateMsg { return <-w.out }

// Включение и выключение. В iwd 3.12 Adapter.Powered — это и есть
// программная блокировка rfkill: iwd ставит и снимает её сам, с правами
// root (src/wiphy.c). При аппаратной блокировке iwd отвечает NotAvailable.
// Device.Powered — поднят ли сам интерфейс: после снятия блокировки iwd
// поднимает его сам, если его не опустили отдельно.

// setPower включает (on) или выключает Wi-Fi.
func (w *watcher) setPower(on bool) error {
	snap, err := fetch(w.conn)
	if err != nil {
		return err
	}
	if !snap.Running {
		return errNotRunning
	}
	dev, ok := pickDevice(snap.Devices)
	if !ok {
		return errNoDevice
	}
	if !on {
		return setProp(w.conn, dev.Adapter, ifAdapter, "Powered", false)
	}
	if !snap.Adapters[dev.Adapter].Powered {
		if err := setProp(w.conn, dev.Adapter, ifAdapter, "Powered", true); err != nil {
			return err
		}
		// Ждём, пока iwd сам поднимет интерфейс.
		for deadline := time.Now().Add(powerWait); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if snap, err = fetch(w.conn); err != nil {
				return err
			}
			if d, ok := findDevice(snap.Devices, dev.Path); ok && d.Powered {
				return nil
			}
		}
	}
	return setProp(w.conn, dev.Path, ifDevice, "Powered", true)
}

// powerWait — сколько ждать, пока интерфейс поднимется сам после снятия
// блокировки, прежде чем поднять его явно.
const powerWait = 2 * time.Second

func findDevice(devs []device, path dbus.ObjectPath) (device, bool) {
	for _, d := range devs {
		if d.Path == path {
			return d, true
		}
	}
	return device{}, false
}

func setProp(conn *dbus.Conn, path dbus.ObjectPath, iface, name string, v any) error {
	return conn.Object(iwdName, path).Call("org.freedesktop.DBus.Properties.Set", dbus.FlagNoAutoStart,
		iface, name, dbus.MakeVariant(v)).Err
}

var (
	errNotRunning = errors.New("iwd is not running")
	errNoDevice   = errors.New("no wifi device found")
)

// describe — короткая причина ошибки для строки state.
func describe(err error) string {
	var de dbus.Error
	if !errors.As(err, &de) {
		return firstLine(err.Error())
	}
	switch de.Name {
	case "org.freedesktop.DBus.Error.AccessDenied":
		// Так у iwd по умолчанию (iwd-dbus.conf): говорить с ним могут
		// только root и группы wheel и network.
		return "no access to iwd · join group network"
	case "org.freedesktop.DBus.Error.ServiceUnknown", "org.freedesktop.DBus.Error.NameHasNoOwner":
		return errNotRunning.Error()
	case "org.freedesktop.DBus.Error.NoReply", "org.freedesktop.DBus.Error.Timeout":
		return "iwd is not responding"
	case iwdName + ".NotAvailable":
		return "blocked by hardware switch"
	case iwdName + ".Busy":
		return "iwd is busy"
	case iwdName + ".Failed":
		return "failed" // iwd пишет сюда «Operation failed» — ничего нового
	case iwdName + ".Timeout":
		return "timeout"
	case iwdName + ".Aborted":
		return "aborted"
	case iwdName + ".InProgress":
		return "already connecting"
	case iwdName + ".NotSupported":
		return "not supported"
	case iwdName + ".NoAgent":
		return "no password agent"
	case iwdName + ".NotConfigured":
		return "not configured"
	case iwdName + ".NotFound":
		return "network not found"
	case iwdName + ".ServiceSetOverlap":
		return "open and secured networks share this name"
	case iwdName + ".AlreadyProvisioned":
		return "already known"
	case iwdName + ".NotHidden":
		return "network is not hidden"
	case iwdName + ".NotConnected":
		return "not connected"
	case agentCanceled:
		return "canceled"
	}
	name := de.Name[strings.LastIndexByte(de.Name, '.')+1:]
	if msg := firstLine(de.Error()); msg != "" && msg != de.Name {
		return strings.ToLower(name) + " · " + msg
	}
	return strings.ToLower(name)
}

// Подключение. Network.Connect и Station.ConnectHiddenNetwork отвечают,
// когда подключение закончилось (с адресом по DHCP — до ~30 с), поэтому
// вызываются в фоне. Ход подключения виден по сигналам iwd.

// connect подключает к сети path. pass — пароль новой сети: его iwd
// спросит у нашего агента; "" — пароль не нужен (открытая или известная).
func (w *watcher) connect(path dbus.ObjectPath, name, pass string) error {
	call := func() error {
		return w.conn.Object(iwdName, path).Call(ifNetwork+".Connect", dbus.FlagNoAutoStart).Err
	}
	if pass == "" {
		return call()
	}
	return w.agent.with(name, pass, call)
}

// connectHidden ищет скрытую сеть ssid и подключается к ней.
func (w *watcher) connectHidden(dev dbus.ObjectPath, ssid, pass string) error {
	call := func() error {
		return w.conn.Object(iwdName, dev).Call(ifStation+".ConnectHiddenNetwork", dbus.FlagNoAutoStart, ssid).Err
	}
	if pass == "" {
		return call()
	}
	return w.agent.with(ssid, pass, call)
}

// disconnect отключает интерфейс dev от сети. iwd после этого сам не
// подключается снова, пока не попросят.
func (w *watcher) disconnect(dev dbus.ObjectPath) error {
	return w.conn.Object(iwdName, dev).Call(ifStation+".Disconnect", dbus.FlagNoAutoStart).Err
}

// scan просит iwd пересканировать эфир. Уже сканирует — не ошибка.
func (w *watcher) scan(dev dbus.ObjectPath) error {
	err := w.conn.Object(iwdName, dev).Call(ifStation+".Scan", dbus.FlagNoAutoStart).Err
	if de, ok := err.(dbus.Error); ok && de.Name == iwdName+".Busy" {
		return nil
	}
	return err
}

// setAutoConnect включает или выключает автоподключение известной сети.
func (w *watcher) setAutoConnect(known dbus.ObjectPath, on bool) error {
	return setProp(w.conn, known, ifKnown, "AutoConnect", on)
}

// forget забывает известную сеть: iwd удаляет её настройки и пароль
// (/var/lib/iwd), а если к ней подключены — отключается.
func (w *watcher) forget(known dbus.ObjectPath) error {
	return w.conn.Object(iwdName, known).Call(ifKnown+".Forget", dbus.FlagNoAutoStart).Err
}
