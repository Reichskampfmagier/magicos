package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"magicos/internal/theme"
)

// Что показывать о звуке: имена, состояние, громкость — из снимка
// (pulse.go). И команды, которые его меняют.

// ── громкость ─────────────────────────────────────────────────────────

// peakVol — громкость по самому громкому каналу: её и показывают, и меняют
// (тише каналы — это баланс).
func peakVol(vol []uint32) uint32 {
	var m uint32
	for _, v := range vol {
		m = max(m, v)
	}
	return m
}

// percent — громкость в процентах, округлённо.
func percent(vol []uint32) int {
	return int(math.Round(float64(peakVol(vol)) * 100 / Norm))
}

// decibels — громкость в децибелах: «−12.4 dB». Шкала PulseAudio кубическая:
// громкость v — это (v/100 %)³ от полной амплитуды.
func decibels(vol []uint32) string {
	v := peakVol(vol)
	if v == 0 {
		return "−∞ dB"
	}
	db := 60 * math.Log10(float64(v)/Norm)
	s := strconv.FormatFloat(math.Abs(db), 'f', 1, 64)
	if s == "0.0" {
		return "0.0 dB"
	}
	if db < 0 {
		return "−" + s + " dB"
	}
	return "+" + s + " dB"
}

// withPercent — громкость p % с тем же балансом: каналы меняются в одной
// пропорции. Из тишины — все каналы поровну.
func withPercent(vol []uint32, p int) []uint32 {
	p = min(max(p, 0), MaxPercent)
	target := uint32(math.Round(float64(p) * Norm / 100))
	m := peakVol(vol)
	out := make([]uint32, len(vol))
	for i, v := range vol {
		if m == 0 {
			out[i] = target
		} else {
			out[i] = uint32(math.Round(float64(v) * float64(target) / float64(m)))
		}
	}
	return out
}

// step — следующая громкость на шаг d процентов вверх или вниз: с
// неровной громкости (63 %) — сначала до ровной по шагу (65 % или 60 %).
func step(cur, d int) int {
	if d > 0 {
		return min((cur/d+1)*d, MaxPercent)
	}
	return max(((cur+(-d)-1)/(-d)-1)*(-d), 0)
}

// VolumeStep — шаг громкости клавишами + и −, в процентах.
const VolumeStep = 5

// BalanceStep — шаг баланса клавишами, доля от −1 до 1.
const BalanceStep = 0.1

func isLeft(c string) bool  { return strings.Contains(c, "left") }
func isRight(c string) bool { return strings.Contains(c, "right") }

// hasBalance — есть ли что балансировать: и левые, и правые каналы.
func hasBalance(chans []string) bool {
	l, r := false, false
	for _, c := range chans {
		l, r = l || isLeft(c), r || isRight(c)
	}
	return l && r
}

// balance — баланс от −1 (только слева) до 1 (только справа), как его
// считает PulseAudio: тише сторона — доля громче.
func balance(vol []uint32, chans []string) float64 {
	var l, r uint32
	for i, c := range chans {
		switch {
		case isLeft(c):
			l = max(l, vol[i])
		case isRight(c):
			r = max(r, vol[i])
		}
	}
	switch {
	case l == r:
		return 0
	case l > r:
		return float64(r)/float64(l) - 1
	default:
		return 1 - float64(l)/float64(r)
	}
}

// withBalance — та же громкость с балансом b: громкая сторона — как
// громче всего сейчас, тихая — тише на долю |b|.
func withBalance(vol []uint32, chans []string, b float64) []uint32 {
	b = min(max(b, -1), 1)
	m := float64(peakVol(vol))
	out := make([]uint32, len(vol))
	for i, c := range chans {
		v := m
		switch {
		case isLeft(c) && b > 0:
			v = m * (1 - b)
		case isRight(c) && b < 0:
			v = m * (1 + b)
		}
		out[i] = uint32(math.Round(v))
	}
	return out
}

// balanceWord — баланс словами: «center», «L 30 %», «R 100 %».
func balanceWord(b float64) string {
	p := int(math.Round(math.Abs(b) * 100))
	switch {
	case p == 0:
		return "center"
	case b < 0:
		return "L " + strconv.Itoa(p) + " %"
	default:
		return "R " + strconv.Itoa(p) + " %"
	}
}

// ── устройства ────────────────────────────────────────────────────────

// devName — короткое имя устройства. У встроенной карты — имя кодека
// («Realtek ALC897»): «Built-in Audio» ничего не говорит.
func devName(d device) string {
	p := d.props
	if p["device.form_factor"] == "internal" || p["device.description"] == "Built-in Audio" {
		if n := p["alsa.mixer_name"]; n != "" {
			return n
		}
	}
	if n := p["device.description"]; n != "" {
		return n
	}
	if d.desc != "" {
		return d.desc
	}
	return d.name
}

// devKind — что это за выход на карте и как подключена: «analog stereo · usb».
func devKind(d device) string {
	var parts []string
	if p := strings.ToLower(d.props["device.profile.description"]); p != "" {
		parts = append(parts, p)
	}
	if b := d.props["device.bus"]; b != "" {
		parts = append(parts, b)
	}
	return strings.Join(parts, " · ")
}

func (d device) activePort() (port, bool) {
	for _, p := range d.ports {
		if p.name == d.port {
			return p, true
		}
	}
	return port{}, false
}

// portName — активный порт маленькими буквами: «speakers».
func portName(d device) string {
	if p, ok := d.activePort(); ok {
		return strings.ToLower(p.desc)
	}
	return ""
}

// unplugged — активный порт есть, но в него ничего не воткнуто.
func (d device) unplugged() bool {
	p, ok := d.activePort()
	return ok && p.avail == availNo
}

// fullName — имя с портом: «Realtek ALC897 · speakers».
func fullName(d device) string {
	if p := portName(d); p != "" {
		return devName(d) + " · " + p
	}
	return devName(d)
}

// format — формат словами: «48 kHz · 16 bit · 2 ch». Из «s16le 2ch 48000Hz».
func format(spec string) string {
	var rate, bits, ch string
	for _, f := range strings.Fields(spec) {
		switch {
		case strings.HasSuffix(f, "Hz"):
			if n, err := strconv.Atoi(strings.TrimSuffix(f, "Hz")); err == nil {
				rate = strconv.FormatFloat(float64(n)/1000, 'f', -1, 64) + " kHz"
			}
		case strings.HasSuffix(f, "ch"):
			ch = strings.TrimSuffix(f, "ch") + " ch"
		case strings.HasPrefix(f, "float32"):
			bits = "float 32"
		case strings.HasPrefix(f, "s32"), strings.HasPrefix(f, "s24"), strings.HasPrefix(f, "s16"):
			bits = f[1:3] + " bit"
		case strings.HasPrefix(f, "u8"):
			bits = "8 bit"
		}
	}
	var parts []string
	for _, p := range []string{rate, bits, ch} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " · ")
}

// shortFormat — частота и каналы, для таблицы: «48 kHz · 2 ch».
func shortFormat(spec string) string {
	var parts []string
	for _, p := range strings.Split(format(spec), " · ") {
		if strings.HasSuffix(p, "kHz") || strings.HasSuffix(p, " ch") {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " · ")
}

// activity — что сейчас с устройством.
type activity int

const (
	actSuspended activity = iota // заснуло: никто не открывал давно
	actIdle                      // открыто, но звука нет
	actBusy                      // играет или пишет
	actUnplugged                 // порт пуст: наушники вынуты
)

// streamsOn — потоки приложений на устройстве d, которые сейчас идут
// (не на паузе).
func (s snapshot) streamsOn(d device) []stream {
	list := s.playback
	if !d.out {
		list = s.record
	}
	var out []stream
	for _, st := range list {
		if st.dev == d.index && !st.corked {
			out = append(out, st)
		}
	}
	return out
}

// activity — состояние устройства. Своё (индикатор уровня) не в счёт:
// поэтому «играет» — по потокам приложений, а не по состоянию узла.
func (s snapshot) activity(d device) activity {
	switch {
	case d.unplugged():
		return actUnplugged
	case len(s.streamsOn(d)) > 0:
		return actBusy
	case d.state == "SUSPENDED":
		return actSuspended
	}
	return actIdle
}

func (s snapshot) isDefault(d device) bool {
	if d.out {
		return d.name == s.defSink
	}
	return d.name == s.defSrc
}

// devState — цвет и глиф устройства: выключено (×), играет (◉), открыто (●),
// спит или пусто (○).
func (s snapshot) devState(d device) theme.State {
	switch a := s.activity(d); {
	case d.mute:
		return theme.Off
	case a == actBusy:
		return theme.Busy
	case a == actIdle:
		return theme.Active
	}
	return theme.Inactive
}

// busyWord — «playing» у выхода, «recording» у входа.
func busyWord(out bool) string {
	if out {
		return "playing"
	}
	return "recording"
}

// activityWord — состояние устройства словом.
func activityWord(a activity, out bool) string {
	switch a {
	case actBusy:
		return busyWord(out)
	case actIdle:
		return "idle"
	case actUnplugged:
		return "unplugged"
	}
	return "suspended"
}

// stateWord — подпись в колонке state: «default», «idle», «default · muted».
func (s snapshot) stateWord(d device) string {
	w := activityWord(s.activity(d), d.out)
	if s.isDefault(d) {
		w = "default"
	}
	if d.mute {
		w += " · muted"
	}
	return w
}

func (s snapshot) device(out bool, name string) (device, bool) {
	list := s.sources
	if out {
		list = s.sinks
	}
	for _, d := range list {
		if d.name == name {
			return d, true
		}
	}
	return device{}, false
}

func (s snapshot) deviceAt(out bool, index int) (device, bool) {
	list := s.sources
	if out {
		list = s.sinks
	}
	for _, d := range list {
		if d.index == index {
			return d, true
		}
	}
	return device{}, false
}

// defaultDevice — выход или вход по умолчанию.
func (s snapshot) defaultDevice(out bool) (device, bool) {
	if out {
		return s.device(true, s.defSink)
	}
	return s.device(false, s.defSrc)
}

// inputs — входы без мониторов выходов (их показывают по V).
func (s snapshot) inputs(monitors bool) []device {
	var out []device
	for _, d := range s.sources {
		if monitors || !d.isMonitor() {
			out = append(out, d)
		}
	}
	return out
}

func (s snapshot) monitors() int {
	n := 0
	for _, d := range s.sources {
		if d.isMonitor() {
			n++
		}
	}
	return n
}

func (s snapshot) card(name string) (card, bool) {
	for _, c := range s.cards {
		if c.name == name {
			return c, true
		}
	}
	return card{}, false
}

func (c card) activeProfile() profile {
	for _, p := range c.profiles {
		if p.name == c.active {
			return p
		}
	}
	return profile{name: c.active, desc: c.active}
}

// ── приложения ────────────────────────────────────────────────────────

// appName — имя приложения: программа («firefox»), иначе имя потока.
func appName(st stream) string {
	if b := st.props["application.process.binary"]; b != "" {
		return b
	}
	if n := st.props["application.name"]; n != "" {
		return strings.ToLower(n)
	}
	if n := st.props["node.name"]; n != "" {
		return n
	}
	return "stream " + strconv.Itoa(st.index)
}

// media — что играет: заголовок вкладки, имя файла. «» — ничего полезного.
func media(st stream) string {
	m := strings.TrimSpace(st.props["media.name"])
	if m == "" || strings.EqualFold(m, st.props["application.name"]) || strings.EqualFold(m, appName(st)) {
		return ""
	}
	return m
}

func (s snapshot) pinnedStream(st stream) bool { return s.pinned[st.node()] }

// streamState — поток: выключен (×), на паузе (○), идёт (◉).
func streamState(st stream) theme.State {
	switch {
	case st.mute:
		return theme.Off
	case st.corked:
		return theme.Inactive
	}
	return theme.Busy
}

func streamWord(st stream) string {
	switch {
	case st.mute:
		return "muted"
	case st.corked:
		return "paused"
	}
	return busyWord(st.out)
}

// summary — приложения, что сейчас звучат или пишут, одним списком имён без
// повторов: «firefox · mpv».
func summary(list []stream) string {
	seen := map[string]bool{}
	var names []string
	for _, st := range list {
		if st.corked {
			continue
		}
		if n := appName(st); !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	return strings.Join(names, " · ")
}

// ── команды ───────────────────────────────────────────────────────────

func devKindWord(out bool) string {
	if out {
		return "sink"
	}
	return "source"
}

func streamKindWord(out bool) string {
	if out {
		return "sink-input"
	}
	return "source-output"
}

// volArgs — громкость по каналам для pactl: «52399 52399».
func volArgs(vol []uint32) []string {
	out := make([]string, len(vol))
	for i, v := range vol {
		out[i] = strconv.FormatUint(uint64(v), 10)
	}
	return out
}

func boolArg(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func setDevVolume(d device, vol []uint32) action {
	return pactl(append([]string{"set-" + devKindWord(d.out) + "-volume", d.name}, volArgs(vol)...)...)
}

func setDevMute(d device, mute bool) action {
	return pactl("set-"+devKindWord(d.out)+"-mute", d.name, boolArg(mute))
}

func setDefault(d device) action { return pactl("set-default-"+devKindWord(d.out), d.name) }

func setPort(d device, p string) action { return pactl("set-"+devKindWord(d.out)+"-port", d.name, p) }

func setProfile(c card, p string) action { return pactl("set-card-profile", c.name, p) }

func setStreamVolume(st stream, vol []uint32) action {
	return pactl(append([]string{"set-" + streamKindWord(st.out) + "-volume", strconv.Itoa(st.index)}, volArgs(vol)...)...)
}

func setStreamMute(st stream, mute bool) action {
	return pactl("set-"+streamKindWord(st.out)+"-mute", strconv.Itoa(st.index), boolArg(mute))
}

// moveStream — перевести поток на устройство d. WirePlumber запоминает
// это как привязку: поток больше не уходит за устройством по умолчанию.
func moveStream(st stream, d device) action {
	return pactl("move-"+streamKindWord(st.out), strconv.Itoa(st.index), d.name)
}

// unpin — снять привязку потока: снова за устройством по умолчанию.
func unpin(st stream, key string) action {
	return action{"pw-metadata", []string{"-n", "default", "-d", strconv.Itoa(st.node()), key}}
}

// setRestore — помнить ли громкость (props) или выход (target) приложений.
func setRestore(key string, on bool) action {
	return action{"wpctl", []string{"settings", "--save", "node.stream.restore-" + key, strconv.FormatBool(on)}}
}

// pct — «62 %».
func pct(p int) string { return fmt.Sprintf("%d %%", p) }
