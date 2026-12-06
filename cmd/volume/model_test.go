package main

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// fake — связь со звуком без системы: снимок готов, команды копятся.
type fake struct {
	snap snapshot
	sent []action
	rs   restoreSetting
}

func (f *fake) load() (snapshot, error)          { return f.snap, nil }
func (f *fake) changed() bool                    { return false }
func (f *fake) send(a action)                    { f.sent = append(f.sent, a) }
func (f *fake) failed() error                    { select {} }
func (f *fake) restore() (restoreSetting, error) { return f.rs, nil }
func (f *fake) last() string                     { return f.cmd(len(f.sent) - 1) }
func (f *fake) cmd(i int) string {
	if i < 0 || i >= len(f.sent) {
		return ""
	}
	return f.sent[i].prog + " " + strings.Join(f.sent[i].args, " ")
}

func stereo(p int) []uint32 { return withPercent([]uint32{0, 0}, p) }

var lr = []string{"front-left", "front-right"}

// testSnap — два выхода, два входа и монитор, три потока.
func testSnap() snapshot {
	return snapshot{
		sinks: []device{
			{out: true, index: 1, name: "speakers", state: "RUNNING", vol: stereo(62), channels: lr, spec: "s32le 2ch 48000Hz",
				props: map[string]string{"device.description": "Built-in Audio", "alsa.mixer_name": "Realtek ALC897",
					"device.profile.description": "Analog Stereo", "device.bus": "pci"},
				ports: []port{{name: "spk", desc: "Speakers", avail: availUnknown}, {name: "hp", desc: "Headphones", avail: availNo}},
				port:  "spk", monitor: "speakers.monitor", card: "card-pci"},
			{out: true, index: 2, name: "dac", state: "SUSPENDED", vol: stereo(40), channels: lr, spec: "s16le 2ch 48000Hz",
				props: map[string]string{"device.description": "USB DAC", "device.bus": "usb"}, card: "card-usb"},
		},
		sources: []device{
			{index: 1, name: "speakers.monitor", vol: stereo(100), channels: lr, props: map[string]string{"device.class": "monitor"}},
			{index: 3, name: "yeti", state: "SUSPENDED", mute: true, vol: []uint32{52429}, channels: []string{"mono"},
				spec: "s16le 1ch 48000Hz", props: map[string]string{"device.description": "Blue Yeti", "device.class": "sound"}},
			{index: 4, name: "front-mic", state: "SUSPENDED", vol: []uint32{32768}, channels: []string{"mono"},
				props: map[string]string{"device.description": "Front Mic", "device.class": "sound"}},
		},
		playback: []stream{
			{out: true, index: 10, dev: 1, vol: stereo(100), channels: lr, spec: "float32le 2ch 48000Hz",
				props: map[string]string{"application.process.binary": "firefox", "media.name": "Lecture 4 — YouTube", "object.id": "70"}},
			{out: true, index: 11, dev: 1, vol: stereo(70), channels: lr, corked: true,
				props: map[string]string{"application.process.binary": "mpv", "object.id": "71"}},
		},
		record: []stream{
			{index: 20, dev: 3, vol: []uint32{Norm}, channels: []string{"mono"},
				props: map[string]string{"application.process.binary": "telegram-desktop", "object.id": "80"}},
		},
		cards: []card{{name: "card-pci", desc: "Built-in Audio", active: "output:analog-stereo",
			profiles: []profile{{name: "output:analog-stereo", desc: "Analog Stereo Output", avail: true},
				{name: "output:hdmi", desc: "Digital Stereo (HDMI)", avail: true}, {name: "off", desc: "Off", avail: true}}}},
		defSink: "speakers", defSrc: "yeti",
		pinned: map[int]bool{70: true},
	}
}

func loadedModel(f *fake, window bool, w, h int) model {
	m := newModel(f)
	m.window = window
	mm, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	mm, _ = mm.Update(snapMsg{s: f.snap})
	mm, _ = mm.Update(restoreMsg{r: f.rs})
	return mm.(model)
}

// press — клавиша по имени: «enter», «tab», «up» или знак.
func press(k string) tea.KeyPressMsg {
	codes := map[string]rune{"enter": tea.KeyEnter, "tab": tea.KeyTab, "esc": tea.KeyEscape, "backspace": tea.KeyBackspace,
		"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight}
	if c, ok := codes[k]; ok {
		return tea.KeyPressMsg{Code: c}
	}
	r := []rune(k)[0]
	return tea.KeyPressMsg{Code: r, Text: k}
}

func keys(m model, ks ...string) model {
	for _, k := range ks {
		mm, _ := m.Update(press(k))
		m = mm.(model)
	}
	return m
}

func TestStep(t *testing.T) {
	for _, c := range []struct{ cur, d, want int }{
		{62, 5, 65}, {62, -5, 60}, {60, 5, 65}, {60, -5, 55}, {148, 5, 150}, {150, 5, 150}, {3, -5, 0}, {0, -5, 0},
	} {
		if got := step(c.cur, c.d); got != c.want {
			t.Errorf("step(%d, %d) = %d, want %d", c.cur, c.d, got, c.want)
		}
	}
}

func TestBalance(t *testing.T) {
	v := withBalance(stereo(80), lr, -0.3) // левее: правый тише
	if percent(v) != 80 {
		t.Errorf("volume changed: %d", percent(v))
	}
	if b := balance(v, lr); b > -0.29 || b < -0.31 {
		t.Errorf("balance = %v, want −0.3", b)
	}
	// Громкость меняется — баланс остаётся.
	if b := balance(withPercent(v, 50), lr); b > -0.29 || b < -0.31 {
		t.Errorf("balance after volume = %v", b)
	}
	if hasBalance([]string{"mono"}) {
		t.Error("mono has balance")
	}
	if got := balanceWord(0.3); got != "R 30 %" {
		t.Errorf("balanceWord = %q", got)
	}
}

func TestDecibels(t *testing.T) {
	for _, c := range []struct {
		p    int
		want string
	}{{100, "0.0 dB"}, {80, "−5.8 dB"}, {0, "−∞ dB"}, {150, "+10.6 dB"}} {
		if got := decibels(stereo(c.p)); got != c.want {
			t.Errorf("decibels(%d %%) = %q, want %q", c.p, got, c.want)
		}
	}
}

func TestFormat(t *testing.T) {
	for _, c := range []struct{ spec, want string }{
		{"s16le 2ch 48000Hz", "48 kHz · 16 bit · 2 ch"},
		{"float32le 2ch 44100Hz", "44.1 kHz · float 32 · 2 ch"},
		{"s32le 1ch 96000Hz", "96 kHz · 32 bit · 1 ch"},
	} {
		if got := format(c.spec); got != c.want {
			t.Errorf("format(%q) = %q, want %q", c.spec, got, c.want)
		}
	}
}

func TestParse(t *testing.T) {
	sinks := `[{"index":4236,"state":"RUNNING","name":"usb","description":"USB Audio Device Analog Stereo",
		"sample_specification":"s16le 2ch 48000Hz","channel_map":"front-left,front-right","mute":false,
		"volume":{"front-right":{"value":26214,"value_percent":"40%","db":"-23.88 dB"},"front-left":{"value":52428,"value_percent":"80%","db":"-5.81 dB"}},
		"balance":0.5,"monitor_source":"usb.monitor","latency":{"actual":21333.0,"configured":0.0},
		"properties":{"device.description":"USB Audio Device","device.bus":"usb","device.name":"alsa_card.usb"},
		"ports":[{"name":"analog-output-speaker","description":"Speakers","availability":"availability unknown"},
		{"name":"analog-output-headphones","description":"Headphones","availability":"not available"}],
		"active_port":"analog-output-speaker"}]`
	d, err := parseDevices([]byte(sinks), true)
	if err != nil || len(d) != 1 {
		t.Fatal(d, err)
	}
	if !slices.Equal(d[0].vol, []uint32{52428, 26214}) || d[0].channels[0] != "front-left" {
		t.Errorf("volume by channel map: %v %v", d[0].vol, d[0].channels)
	}
	if d[0].monitor != "usb.monitor" || d[0].card != "alsa_card.usb" || d[0].ports[1].avail != availNo {
		t.Errorf("device: %+v", d[0])
	}
	if got := fullName(d[0]); got != "USB Audio Device · speakers" {
		t.Errorf("fullName = %q", got)
	}

	inputs := `[{"index":5,"sink":4236,"corked":false,"mute":false,"channel_map":"mono","volume":{"mono":{"value":65536}},
		"properties":{"application.name":"Firefox","object.id":"93"}},
		{"index":6,"sink":4236,"corked":false,"mute":false,"properties":{"application.id":"` + MeterApp + `"}}]`
	ss, err := parseStreams([]byte(inputs), true)
	if err != nil || len(ss) != 1 {
		t.Fatalf("own meter stream must be hidden: %v %v", ss, err)
	}
	if ss[0].dev != 4236 || ss[0].node() != 93 || appName(ss[0]) != "firefox" {
		t.Errorf("stream: %+v", ss[0])
	}

	meta := `Found "default" metadata 41
update: id:0 key:'default.audio.sink' value:'{"name":"usb"}' type:'Spa:String:JSON'
update: id:93 key:'target.object' value:'4236' type:'Spa:Id'
update: id:94 key:'target.object' value:'-1' type:'Spa:Id'`
	if p := parsePinned([]byte(meta)); !p[93] || p[94] || p[0] {
		t.Errorf("pinned = %v", p)
	}

	if on, err := parseSetting([]byte("Value: false\n")); err != nil || on {
		t.Errorf("parseSetting = %v, %v", on, err)
	}
}

func TestInlineKeys(t *testing.T) {
	f := &fake{snap: testSnap()}
	m := loadedModel(f, false, 100, 40)

	m = keys(m, "+")
	if got := f.last(); got != "pactl set-sink-volume speakers 42598 42598" {
		t.Errorf("+ on out: %q", got)
	}
	if d, _ := m.snap.defaultDevice(true); percent(d.vol) != 65 {
		t.Errorf("snapshot not patched: %d %%", percent(d.vol))
	}
	m = keys(m, "ь") // m на русской раскладке
	if got := f.last(); got != "pactl set-sink-mute speakers 1" {
		t.Errorf("m: %q", got)
	}

	m = keys(m, "down", "-")
	if got := f.last(); got != "pactl set-source-volume yeti 49152" {
		t.Errorf("− on in: %q", got)
	}

	// Enter — меню выходов; цифра — сразу по умолчанию, меню закрыто.
	m = keys(m, "up", "enter")
	if m.menu == nil || m.menu.kind != menuDevice || !m.menu.out {
		t.Fatalf("menu: %+v", m.menu)
	}
	n := len(f.sent)
	m = keys(m, "2")
	if f.last() != "pactl set-default-sink dac" || m.menu != nil || len(f.sent) != n+1 {
		t.Errorf("pick 2: %q, menu %v", f.last(), m.menu)
	}
	// Выбор текущего — ничего не делает.
	m = keys(m, "enter", "2")
	if len(f.sent) != n+1 {
		t.Errorf("picking the default again sent %q", f.last())
	}
	// Мониторы в меню входов не показываются.
	m = keys(m, "down", "enter")
	if items := m.menuItems(); len(items) != 2 {
		t.Errorf("input menu: %d items", len(items))
	}
	m = keys(m, "backspace")
	if m.menu != nil || m.quit {
		t.Error("backspace closes the menu only")
	}
}

func TestWindowKeys(t *testing.T) {
	f := &fake{snap: testSnap()}
	m := loadedModel(f, true, WindowCols, WindowRows)

	// Курсор — на устройстве по умолчанию; ↓ и Enter — другое по умолчанию.
	m = keys(m, "down", "enter")
	if f.last() != "pactl set-default-sink dac" {
		t.Errorf("enter: %q", f.last())
	}
	// Баланс: b, → дважды, Enter.
	m = keys(m, "up", "b", "right", "right", "enter")
	if m.balance {
		t.Error("enter leaves balance")
	}
	if got := f.last(); got != "pactl set-sink-volume speakers 32506 40632" {
		t.Errorf("balance: %q", got)
	}
	// F — меню портов, Esc — закрыть.
	m = keys(m, "f")
	if m.menu == nil || m.menu.kind != menuPort {
		t.Fatalf("f: %+v", m.menu)
	}
	m = keys(m, "esc")
	if m.menu != nil || m.quit {
		t.Error("esc closes the menu only")
	}

	// Вкладка input: мониторы скрыты, V показывает.
	m = keys(m, "2")
	if n := len(m.keysOf(tabIn, subDevices)); n != 2 {
		t.Errorf("inputs: %d", n)
	}
	m = keys(m, "v")
	if n := len(m.keysOf(tabIn, subDevices)); n != 3 {
		t.Errorf("inputs with monitors: %d", n)
	}

	// На output Tab ничего не переключает: список один.
	m = keys(m, "1", "tab")
	if m.sub[tabOut] != subDevices {
		t.Errorf("tab on output: sub %d", m.sub[tabOut])
	}
}

func TestCardTab(t *testing.T) {
	f := &fake{snap: testSnap()}
	f.snap.cards = append(f.snap.cards, card{name: "card-usb", desc: "USB DAC", active: "off",
		profiles: []profile{{name: "output:analog-stereo", desc: "Analog Stereo Output", avail: true, sinks: 1},
			{name: "off", desc: "Off", avail: true}}})
	m := loadedModel(f, true, WindowCols, WindowRows)
	m = keys(m, "4")
	if m.tab != tabCard {
		t.Fatalf("tab %d", m.tab)
	}
	// Громкость и звук на вкладке card ничего не делают.
	n := len(f.sent)
	m = keys(m, "+", "m", "f", "b")
	if len(f.sent) != n || m.menu != nil || m.balance {
		t.Errorf("card tab reacted: %q, menu %v", f.last(), m.menu)
	}

	// Cards: Enter — меню профилей, 2 — сразу.
	m = keys(m, "enter")
	if m.menu == nil || m.menu.kind != menuProfile {
		t.Fatalf("cards enter: %+v", m.menu)
	}
	m = keys(m, "2")
	if f.last() != "pactl set-card-profile card-pci output:hdmi" {
		t.Errorf("profile: %q", f.last())
	}

	// Profiles: курсор — на включённом, Enter включает выбранный.
	m = keys(m, "tab")
	if c, p, ok := m.shownProfile(); !ok || p.name != c.active {
		t.Errorf("profiles cursor: %q", p.name)
	}
	n = len(f.sent)
	m = keys(m, "enter")
	if len(f.sent) != n {
		t.Errorf("enter on active profile sent %q", f.last())
	}
	m = keys(m, "up", "enter")
	if f.last() != "pactl set-card-profile card-pci output:analog-stereo" {
		t.Errorf("profile list: %q", f.last())
	}

	// Другая карта — её профили, курсор на её включённом.
	m = keys(m, "tab", "down", "tab")
	if c, p, ok := m.shownProfile(); !ok || c.name != "card-usb" || p.name != "off" {
		t.Errorf("second card: %q %q", c.name, p.name)
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "Analog Stereo Output") {
		t.Error("second card profiles not shown")
	}
}

func TestAppsReset(t *testing.T) {
	f := &fake{snap: testSnap(), rs: restoreSetting{props: true, target: true}}
	f.snap.playback[0].vol, f.snap.playback[0].mute = stereo(30), true
	m := loadedModel(f, true, WindowCols, WindowRows)
	m = keys(m, "3")

	// Вопрос снимает любая клавиша, кроме Enter, — и больше ничего.
	n := len(f.sent)
	m = keys(m, "r", "m")
	if m.ask != "" || len(f.sent) != n {
		t.Errorf("other key after reset?: ask %q, sent %q", m.ask, f.last())
	}
	m = keys(m, "r", "r")
	if m.ask != "" || len(f.sent) != n {
		t.Error("pressing r twice must not reset")
	}
	m = keys(m, "r", "enter")
	want := []string{
		"pactl set-sink-input-volume 10 65536 65536",
		"pactl set-sink-input-mute 10 0",
		"pw-metadata -n default -d 70 target.object",
		"pw-metadata -n default -d 70 target.node",
	}
	for i, w := range want {
		if got := f.cmd(n + i); got != w {
			t.Errorf("reset %d: %q, want %q", i, got, w)
		}
	}

	// Enter — меню «куда»; 2 — перевести.
	m = keys(m, "enter", "2")
	if f.last() != "pactl move-sink-input 10 dac" {
		t.Errorf("move: %q", f.last())
	}

	// F — что помнить: меню не закрывается после выбора.
	m = keys(m, "f", "v")
	if m.menu == nil || f.last() != "wpctl settings --save node.stream.restore-props false" {
		t.Errorf("restore: menu %v, %q", m.menu, f.last())
	}
}

// Окно ровно заполнено рамкой на всех вкладках и в меню; строчный вид —
// не шире InlineW.
func TestWindowFits(t *testing.T) {
	f := &fake{snap: testSnap()}
	for _, ks := range [][]string{{}, {"2"}, {"3"}, {"3", "tab"}, {"4"}, {"4", "enter"}, {"4", "tab"}, {"f"}, {"3", "enter"}} {
		m := keys(loadedModel(f, true, WindowCols, WindowRows), ks...)
		lines := strings.Split(m.View().Content, "\n")
		if len(lines) != WindowRows {
			t.Errorf("%v: %d rows, want %d", ks, len(lines), WindowRows)
		}
		for i, l := range lines {
			if w := ansi.StringWidth(l); w != WindowCols {
				t.Errorf("%v: line %d is %d wide: %q", ks, i, w, ansi.Strip(l))
			}
		}
	}
	m := loadedModel(f, false, 200, 40)
	for _, l := range strings.Split(m.View().Content, "\n") {
		if w := ansi.StringWidth(l); w > InlineW {
			t.Errorf("inline line is %d wide", w)
		}
	}
	// Узкий терминал — блок уже, но не ломается.
	m = loadedModel(f, false, 50, 40)
	for _, l := range strings.Split(m.View().Content, "\n") {
		if w := ansi.StringWidth(l); w > 50 {
			t.Errorf("narrow inline line is %d wide", w)
		}
	}
}

// Размер окна в службе — тот, под который рисуется окно.
func TestWindowUnitSize(t *testing.T) {
	b, err := os.ReadFile("../../dist/systemd/user/" + WindowUnit)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]int{"initial_window_width": WindowCols, "initial_window_height": WindowRows} {
		m := regexp.MustCompile(key + `=(\d+)c`).FindSubmatch(b)
		if m == nil || string(m[1]) != strconv.Itoa(want) {
			t.Errorf("%s in %s: %q, want %d", key, WindowUnit, m, want)
		}
	}
	if !strings.Contains(string(b), "--class "+AppID) {
		t.Errorf("%s: window class is not %s", WindowUnit, AppID)
	}
}
