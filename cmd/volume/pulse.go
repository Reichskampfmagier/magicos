package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Звук ведёт PipeWire; утилита говорит с ним через pactl (сервер
// pipewire-pulse понимает протокол PulseAudio): читает устройства и потоки
// (pactl -f json list …), ждёт изменений (pactl subscribe) и меняет
// громкость, устройство по умолчанию, порт и профиль. Привязку потока к
// устройству («pinned») WirePlumber хранит в метаданных default — их читает
// и снимает pw-metadata. Своих служб и файлов состояния нет.

// Norm — громкость 100 % в единицах PulseAudio.
const Norm = 65536

// MaxPercent — выше этого громкость не поднимаем: дальше — только искажения.
const MaxPercent = 150

// MeterApp — метка потока индикатора уровня (meter.go): по ней свой поток
// не попадает в список приложений и не считается записью.
const MeterApp = "magicos.volume.meter"

// port — вход или выход устройства (динамики, наушники, HDMI).
type port struct {
	name, desc string
	avail      avail
}

type avail int

const (
	availUnknown avail = iota
	availYes
	availNo
)

// device — выход (sink) или вход (source).
type device struct {
	out      bool
	index    int
	name     string // имя узла: им устройство называют в командах
	desc     string // описание PulseAudio («USB Audio Device Analog Stereo»)
	props    map[string]string
	state    string // RUNNING, IDLE, SUSPENDED
	mute     bool
	vol      []uint32 // по каналам, в единицах PulseAudio
	channels []string // имена каналов в том же порядке (front-left…)
	spec     string   // «s16le 2ch 48000Hz»
	ports    []port
	port     string  // активный порт
	monitor  string  // у выхода — его монитор (источник, откуда слышно, что играет)
	latency  float64 // мкс, 0 — не известна
	card     string  // имя карты: у неё профили
}

// isMonitor — вход, который на самом деле монитор выхода.
func (d device) isMonitor() bool { return !d.out && d.props["device.class"] == "monitor" }

// stream — поток приложения: воспроизведение (sink-input) или запись
// (source-output).
type stream struct {
	out      bool
	index    int
	dev      int // номер устройства
	corked   bool
	mute     bool
	vol      []uint32
	channels []string
	spec     string
	props    map[string]string
}

// node — номер узла PipeWire: по нему WirePlumber хранит привязку.
func (s stream) node() int {
	n, err := strconv.Atoi(s.props["object.id"])
	if err != nil {
		return -1
	}
	return n
}

type profile struct {
	name, desc     string
	avail          bool
	prio           int
	sinks, sources int // сколько выходов и входов даёт профиль
}

// card — звуковая карта: её профиль решает, какие выходы и входы есть.
type card struct {
	name, desc string
	props      map[string]string
	active     string
	profiles   []profile // по убыванию приоритета
}

// snapshot — всё, что известно о звуке в один момент.
type snapshot struct {
	sinks, sources   []device
	playback, record []stream
	cards            []card
	defSink, defSrc  string
	pinned           map[int]bool // узел потока → привязан к устройству
}

// ── разбор pactl -f json ──────────────────────────────────────────────

// num — число, которое pactl иногда пишет строкой или null.
type num float64

func (n *num) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "null" || s == "" {
		*n = 0
		return nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil // не число — не важно для нас
	}
	*n = num(f)
	return nil
}

type jsonVol struct {
	Value num `json:"value"`
}

type jsonDevice struct {
	Index       num                `json:"index"`
	State       string             `json:"state"`
	Name        string             `json:"name"`
	Description string             `json:"description"`
	Spec        string             `json:"sample_specification"`
	ChannelMap  string             `json:"channel_map"`
	Mute        bool               `json:"mute"`
	Volume      map[string]jsonVol `json:"volume"`
	Monitor     string             `json:"monitor_source"`
	Latency     struct {
		Actual num `json:"actual"`
	} `json:"latency"`
	Properties map[string]string `json:"properties"`
	Ports      []struct {
		Name         string `json:"name"`
		Description  string `json:"description"`
		Availability string `json:"availability"`
	} `json:"ports"`
	ActivePort string `json:"active_port"`
}

type jsonStream struct {
	Index      num                `json:"index"`
	Sink       num                `json:"sink"`
	Source     num                `json:"source"`
	Corked     bool               `json:"corked"`
	Mute       bool               `json:"mute"`
	Volume     map[string]jsonVol `json:"volume"`
	ChannelMap string             `json:"channel_map"`
	Spec       string             `json:"sample_specification"`
	Properties map[string]string  `json:"properties"`
}

type jsonCard struct {
	Name       string            `json:"name"`
	Properties map[string]string `json:"properties"`
	Active     string            `json:"active_profile"`
	Profiles   map[string]struct {
		Description string `json:"description"`
		Priority    num    `json:"priority"`
		Available   bool   `json:"available"`
		Sinks       num    `json:"sinks"`
		Sources     num    `json:"sources"`
	} `json:"profiles"`
}

// volumes — громкость по каналам в порядке channel_map.
func volumes(cm string, v map[string]jsonVol) ([]uint32, []string) {
	var chans []string
	for _, c := range strings.Split(cm, ",") {
		if c = strings.TrimSpace(c); c != "" {
			chans = append(chans, c)
		}
	}
	if len(chans) == 0 { // без карты каналов — как есть, по имени
		for c := range v {
			chans = append(chans, c)
		}
		sort.Strings(chans)
	}
	vol := make([]uint32, 0, len(chans))
	names := make([]string, 0, len(chans))
	for _, c := range chans {
		if x, ok := v[c]; ok {
			vol = append(vol, uint32(x.Value))
			names = append(names, c)
		}
	}
	return vol, names
}

func parseAvail(s string) avail {
	switch s {
	case "available":
		return availYes
	case "not available":
		return availNo
	}
	return availUnknown
}

func parseDevices(b []byte, out bool) ([]device, error) {
	var raw []jsonDevice
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	devs := make([]device, 0, len(raw))
	for _, r := range raw {
		d := device{
			out: out, index: int(r.Index), name: r.Name, desc: r.Description, props: r.Properties,
			state: r.State, mute: r.Mute, spec: r.Spec, port: r.ActivePort, latency: float64(r.Latency.Actual),
		}
		if d.props == nil {
			d.props = map[string]string{}
		}
		d.card = d.props["device.name"]
		if out {
			d.monitor = r.Monitor
		}
		d.vol, d.channels = volumes(r.ChannelMap, r.Volume)
		for _, p := range r.Ports {
			d.ports = append(d.ports, port{name: p.Name, desc: p.Description, avail: parseAvail(p.Availability)})
		}
		devs = append(devs, d)
	}
	return devs, nil
}

func parseStreams(b []byte, out bool) ([]stream, error) {
	var raw []jsonStream
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	ss := make([]stream, 0, len(raw))
	for _, r := range raw {
		s := stream{out: out, index: int(r.Index), corked: r.Corked, mute: r.Mute, spec: r.Spec, props: r.Properties}
		if s.props == nil {
			s.props = map[string]string{}
		}
		if s.props["application.id"] == MeterApp {
			continue // свой индикатор уровня
		}
		if s.props["stream.monitor"] == "true" || s.props["pulse.peak-detect"] == "true" {
			continue // индикаторы уровня других программ (pavucontrol): это не звук приложения
		}
		s.dev = int(r.Sink)
		if !out {
			s.dev = int(r.Source)
		}
		s.vol, s.channels = volumes(r.ChannelMap, r.Volume)
		ss = append(ss, s)
	}
	return ss, nil
}

func parseCards(b []byte) ([]card, error) {
	var raw []jsonCard
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	cards := make([]card, 0, len(raw))
	for _, r := range raw {
		c := card{name: r.Name, desc: r.Properties["device.description"], props: r.Properties, active: r.Active}
		if c.desc == "" {
			c.desc = r.Name
		}
		for name, p := range r.Profiles {
			c.profiles = append(c.profiles, profile{name: name, desc: p.Description, avail: p.Available, prio: int(p.Priority),
				sinks: int(p.Sinks), sources: int(p.Sources)})
		}
		sort.Slice(c.profiles, func(i, j int) bool {
			a, b := c.profiles[i], c.profiles[j]
			if (a.name == "off") != (b.name == "off") {
				return b.name == "off" // off — в конце
			}
			if a.prio != b.prio {
				return a.prio > b.prio
			}
			return a.name < b.name
		})
		cards = append(cards, c)
	}
	return cards, nil
}

// metaLine — строка pw-metadata: «update: id:93 key:'target.object' value:'…' type:'…'».
var metaLine = regexp.MustCompile(`id:(\d+) key:'([^']*)' value:'([^']*)'`)

// parsePinned — узлы, у которых в метаданных default задано устройство
// (target.object или target.node): такие потоки не уходят за устройством
// по умолчанию.
func parsePinned(b []byte) map[int]bool {
	pinned := map[int]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		m := metaLine.FindStringSubmatch(l)
		if m == nil || (m[2] != "target.object" && m[2] != "target.node") {
			continue
		}
		id, _ := strconv.Atoi(m[1])
		if id != 0 && m[3] != "" && m[3] != "-1" {
			pinned[id] = true
		}
	}
	return pinned
}

type jsonInfo struct {
	Sink   string `json:"default_sink_name"`
	Source string `json:"default_source_name"`
}

// ── связь с системой ──────────────────────────────────────────────────

// action — одна команда системе: программа и её аргументы.
type action struct {
	prog string
	args []string
}

func pactl(args ...string) action { return action{"pactl", args} }

// backend — через что утилита говорит со звуком (pulse; в тестах — подделка).
type backend interface {
	load() (snapshot, error) // прочитать всё
	changed() bool           // ждать изменения; false — ждать больше нечего
	send(a action)           // выполнить команду (по очереди, в фоне)
	failed() error           // ждать ошибку команды
	restore() (restoreSetting, error)
}

// restoreSetting — помнит ли WirePlumber громкость и выход каждого
// приложения (wpctl settings node.stream.restore-*).
type restoreSetting struct{ props, target bool }

// pulse — настоящая связь: процессы pactl, pw-metadata, wpctl.
type pulse struct {
	events chan struct{}
	queue  chan action
	errs   chan error
}

func newPulse() *pulse {
	p := &pulse{events: make(chan struct{}, 1), queue: make(chan action, 256), errs: make(chan error, 16)}
	go p.subscribe()
	go p.work()
	return p
}

// run — программа с аргументами; вывод — stdout, ошибка — с текстом stderr.
func run(prog string, args ...string) ([]byte, error) {
	cmd := exec.Command(prog, args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			// «Failure: No such entity» → «no such entity»
			msg = strings.TrimPrefix(msg, "Failure: ")
			return out, errors.New(strings.ToLower(msg[:1]) + msg[1:])
		}
		return out, fmt.Errorf("%s: %w", prog, err)
	}
	return out, nil
}

func (p *pulse) load() (snapshot, error) {
	var s snapshot
	var sinks, sources, inputs, outputs, cards, info, meta []byte
	lists := map[string]*[]byte{"sinks": &sinks, "sources": &sources, "sink-inputs": &inputs,
		"source-outputs": &outputs, "cards": &cards}
	// Всё сразу, параллельно: так снимок ближе к одному моменту.
	var wg sync.WaitGroup
	var mu sync.Mutex
	var errs []error
	fetch := func(dst *[]byte, must bool, prog string, args ...string) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := run(prog, args...)
			mu.Lock()
			defer mu.Unlock()
			*dst = out
			if err != nil && must {
				errs = append(errs, err)
			}
		}()
	}
	for what, dst := range lists {
		fetch(dst, true, "pactl", "-f", "json", "list", what)
	}
	fetch(&info, true, "pactl", "-f", "json", "info")
	fetch(&meta, false, "pw-metadata", "-n", "default") // нет — значит, привязок не видно
	wg.Wait()
	if len(errs) > 0 {
		return s, errs[0]
	}
	var err error
	if s.sinks, err = parseDevices(sinks, true); err != nil {
		return s, err
	}
	if s.sources, err = parseDevices(sources, false); err != nil {
		return s, err
	}
	if s.playback, err = parseStreams(inputs, true); err != nil {
		return s, err
	}
	if s.record, err = parseStreams(outputs, false); err != nil {
		return s, err
	}
	if s.cards, err = parseCards(cards); err != nil {
		return s, err
	}
	var in jsonInfo
	if err := json.Unmarshal(info, &in); err != nil {
		return s, err
	}
	s.defSink, s.defSrc = in.Sink, in.Source
	s.pinned = parsePinned(meta)
	return s, nil
}

// subscribe — pactl subscribe: каждое событие — знак перечитать. Если
// pactl завершился (перезапустили PipeWire), — заново через секунду.
func (p *pulse) subscribe() {
	for {
		cmd := exec.Command("pactl", "subscribe")
		out, err := cmd.StdoutPipe()
		if err == nil && cmd.Start() == nil {
			sc := bufio.NewScanner(out)
			for sc.Scan() {
				if strings.Contains(sc.Text(), "client") {
					continue // клиенты приходят и уходят (и наши pactl тоже) — это не звук
				}
				p.poke()
			}
			cmd.Wait()
		}
		p.poke() // сервер мог смениться — перечитать
		time.Sleep(time.Second)
	}
}

func (p *pulse) poke() {
	select {
	case p.events <- struct{}{}:
	default: // уже ждёт перечитывания
	}
}

func (p *pulse) changed() bool { <-p.events; return true }

// work — команды по очереди: громкость при зажатой клавише меняется
// много раз подряд, и порядок важен.
func (p *pulse) work() {
	for a := range p.queue {
		if _, err := run(a.prog, a.args...); err != nil {
			select {
			case p.errs <- err:
			default:
			}
		}
	}
}

func (p *pulse) send(a action) {
	select {
	case p.queue <- a:
	default: // очередь полна — клавишу держат слишком долго; пропустить
	}
}

func (p *pulse) failed() error { return <-p.errs }

func (p *pulse) restore() (restoreSetting, error) {
	get := func(key string) (bool, error) {
		out, err := run("wpctl", "settings", key)
		if err != nil {
			return false, err
		}
		return parseSetting(out)
	}
	var r restoreSetting
	var err error
	if r.props, err = get("node.stream.restore-props"); err != nil {
		return r, err
	}
	r.target, err = get("node.stream.restore-target")
	return r, err
}

// parseSetting — значение из вывода wpctl settings <ключ>: «Value: true».
func parseSetting(out []byte) (bool, error) {
	for _, l := range strings.Split(string(out), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "Value:"); ok {
			return strconv.ParseBool(strings.TrimSpace(v))
		}
	}
	return false, errors.New("no value")
}
