package main

import (
	"fmt"
	"slices"
	"time"

	"magicos/internal/screenspy"
)

// tab — вкладка окна. Номер совпадает с разделом screenspy.Kind (папка,
// автоочистка).
type tab int

const (
	tabShots tab = iota
	tabRecord
	tabReplay
	nTabs
)

var tabNames = [nTabs]string{"screenshots", "recording", "instant replay"}

func (t tab) kind() screenspy.Kind { return screenspy.Kind(t) }

// rowKind — что за строка.
type rowKind int

const (
	rKey       rowKind = iota // горячая клавиша действия
	rFolder                   // папка
	rClean                    // автоочистка папки: off / on, дни
	rRecord                   // действие: начать или остановить запись (с вопросом)
	rRecOutput                // монитор записи: focused или имя
	rRecAudio                 // звук записи
	rFPS                      // кадры в секунду
	rBitrate                  // битрейт
	rReplayOn                 // повтор целиком: off / on
	rMonitor                  // повтор монитора: off / on
	rSound                    // звук повтора
	rBuffer                   // длина буфера повтора
)

// row — строка вкладки: что это, на какой вкладке (у кадров, битрейта,
// папки и очистки — своё значение на каждой), какое действие (у клавиш) и
// какой монитор (у строк повтора мониторов).
type row struct {
	kind   rowKind
	tab    tab
	action screenspy.Action
	output string
	line   bool // после строки — линия
}

// name — подпись строки.
func (r row) name() string {
	switch r.kind {
	case rKey:
		return actionNames[r.action]
	case rFolder:
		return "folder"
	case rClean:
		return "auto-clean"
	case rRecord:
		return "recording"
	case rRecOutput:
		return "monitor"
	case rRecAudio, rSound:
		return "audio"
	case rFPS:
		return "fps"
	case rBitrate:
		return "bitrate"
	case rReplayOn:
		return "enabled"
	case rMonitor:
		return r.output
	case rBuffer:
		return "buffer"
	}
	return ""
}

var actionNames = map[screenspy.Action]string{
	screenspy.AreaClip:   "area → clipboard",
	screenspy.AreaEdit:   "area → editor",
	screenspy.Full:       "full screen",
	screenspy.RecordOne:  "focused key",
	screenspy.RecordAll:  "all monitors key",
	screenspy.ReplaySave: "save key",
}

// toggle — строка из одного переключателя: Enter переключает сразу (ничего
// не теряется, поэтому без вопроса).
func (r row) toggle() bool {
	return r.kind == rRecAudio || r.kind == rReplayOn || r.kind == rMonitor || r.kind == rSound
}

// tabRows — строки вкладки t; у повтора — по строке на монитор.
func tabRows(t tab, s snapshot) []row {
	folder := []row{{kind: rFolder, tab: t}, {kind: rClean, tab: t, line: true}}
	switch t {
	case tabShots:
		rows := []row{
			{kind: rKey, tab: t, action: screenspy.AreaClip},
			{kind: rKey, tab: t, action: screenspy.AreaEdit},
			{kind: rKey, tab: t, action: screenspy.Full, line: true},
		}
		folder[1].line = false
		return append(rows, folder...)
	case tabRecord:
		rows := []row{
			{kind: rRecord, tab: t},
			{kind: rRecOutput, tab: t},
			{kind: rRecAudio, tab: t, line: true},
			{kind: rFPS, tab: t},
			{kind: rBitrate, tab: t},
		}
		rows = append(rows, folder...)
		return append(rows,
			row{kind: rKey, tab: t, action: screenspy.RecordOne},
			row{kind: rKey, tab: t, action: screenspy.RecordAll},
		)
	}
	rows := []row{{kind: rReplayOn, tab: t}}
	for _, o := range s.replayOutputs() {
		rows = append(rows, row{kind: rMonitor, tab: t, output: o})
	}
	rows = append(rows,
		row{kind: rSound, tab: t, line: true},
		row{kind: rBuffer, tab: t},
		row{kind: rFPS, tab: t},
		row{kind: rBitrate, tab: t},
	)
	rows = append(rows, folder...)
	return append(rows, row{kind: rKey, tab: t, action: screenspy.ReplaySave})
}

// cellKind — ячейка правки.
type cellKind int

const (
	cNum    cellKind = iota // число
	cToggle                 // off / on
	cChoice                 // один из вариантов (Button-ряд)
)

// cell — ячейка строки, которую правят.
type cell struct {
	kind     cellKind
	digits   int // cNum: сколько разрядов
	min, max int
	step     int      // cNum: шаг ↑↓
	pre      string   // тусклое перед ячейкой
	post     string   // тусклое после (единица)
	options  []string // cChoice
	name     string   // что это — в линии вкладок, пока правится
}

// layout — ячейки строки r (у строк, которые правятся в строке).
func layout(r row, s snapshot) []cell {
	switch r.kind {
	case rFPS:
		return []cell{{kind: cNum, digits: 3, min: screenspy.MinFPS, max: screenspy.MaxFPS, step: 1, name: "frames per second"}}
	case rBitrate:
		return []cell{{kind: cNum, digits: 5, min: screenspy.MinBitrate, max: screenspy.MaxBitrate, step: 1000,
			post: " kbit/s", name: "video bitrate"}}
	case rBuffer:
		n := "how much is kept for saving"
		return []cell{
			{kind: cNum, digits: 2, max: screenspy.MaxSeconds / 60, step: 1, post: "m", name: n},
			{kind: cNum, digits: 2, max: 59, step: 1, pre: " ", post: "s", name: n},
		}
	case rClean:
		return []cell{
			{kind: cToggle, name: "auto-clean: old files go to trash"},
			{kind: cNum, digits: 3, min: 1, max: screenspy.MaxCleanDays, step: 1, pre: "  ", post: " days",
				name: "files older than this go to trash"},
		}
	case rRecOutput:
		return []cell{{kind: cChoice, options: recOptions(s), name: "monitor to record from this window"}}
	}
	return nil
}

// focusedOption — вариант «монитор с фокусом» у записи.
const focusedOption = "focused"

// recOptions — варианты монитора записи из окна: с фокусом, подключённые,
// выбранный раньше (если он сейчас отключён) и все.
func recOptions(s snapshot) []string {
	opts := []string{focusedOption}
	for _, o := range s.outputs {
		opts = append(opts, o.Name)
	}
	if o := s.conf.Record.Output; o != "" && o != screenspy.AllOutputs && !slices.Contains(opts, o) {
		opts = append(opts, o)
	}
	return append(opts, screenspy.AllOutputs)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// cleanOf — автоочистка вкладки в настройках c (для правки).
func cleanOf(t tab, c *screenspy.Settings) *screenspy.Clean {
	switch t {
	case tabRecord:
		return &c.Record.Clean
	case tabReplay:
		return &c.Replay.Clean
	}
	return &c.Shots.Clean
}

// values — значения ячеек строки r сейчас.
func values(r row, s snapshot) []int {
	c := s.conf
	switch r.kind {
	case rFPS:
		if r.tab == tabRecord {
			return []int{c.Record.FPS}
		}
		return []int{c.Replay.FPS}
	case rBitrate:
		if r.tab == tabRecord {
			return []int{c.Record.Bitrate}
		}
		return []int{c.Replay.Bitrate}
	case rBuffer:
		return []int{c.Replay.Seconds / 60, c.Replay.Seconds % 60}
	case rClean:
		cl := cleanOf(r.tab, &c)
		return []int{b2i(!cl.Off), cl.Days}
	case rRecOutput:
		return []int{max(slices.Index(recOptions(s), c.Record.Output), 0)}
	}
	return nil
}

// errBuffer — буфер вне пределов.
var errBuffer = fmt.Errorf("buffer: %d s to %d min", screenspy.MinSeconds, screenspy.MaxSeconds/60)

// apply кладёт значения v строки r в настройки c.
func apply(r row, v []int, c *screenspy.Settings, s snapshot) error {
	switch r.kind {
	case rFPS:
		if r.tab == tabRecord {
			c.Record.FPS = clamp(v[0], screenspy.MinFPS, screenspy.MaxFPS)
		} else {
			c.Replay.FPS = clamp(v[0], screenspy.MinFPS, screenspy.MaxFPS)
		}
	case rBitrate:
		if r.tab == tabRecord {
			c.Record.Bitrate = clamp(v[0], screenspy.MinBitrate, screenspy.MaxBitrate)
		} else {
			c.Replay.Bitrate = clamp(v[0], screenspy.MinBitrate, screenspy.MaxBitrate)
		}
	case rBuffer:
		sec := v[0]*60 + v[1]
		if sec < screenspy.MinSeconds || sec > screenspy.MaxSeconds {
			return errBuffer
		}
		c.Replay.Seconds = sec
	case rClean:
		cl := cleanOf(r.tab, c)
		cl.Off, cl.Days = v[0] == 0, clamp(v[1], 1, screenspy.MaxCleanDays)
	case rRecOutput:
		o := recOptions(s)[v[0]]
		if o == focusedOption {
			o = ""
		}
		c.Record.Output = o
	}
	return nil
}

func clamp(v, lo, hi int) int { return min(max(v, lo), hi) }

// field — строка, которую правят: ←→ — ячейка, ↑↓ — значение, цифры —
// как на табло в clock (первая встаёт в правый разряд, следующие сдвигают
// влево). У варианта и ←→ (если ячейка одна), и ↑↓ меняют выбор. Enter —
// сохранить, Esc — отменить.
type field struct {
	row    row
	cells  []cell
	v      []int
	cell   int
	typed  bool
	picked time.Time // когда выбрали ячейку: она коротко гаснет (theme.Blink)
}

func newField(r row, s snapshot) *field {
	return &field{row: r, cells: layout(r, s), v: values(r, s), picked: time.Now()}
}

func (f *field) cur() cell { return f.cells[f.cell] }

func (f *field) move(d int) {
	if len(f.cells) == 1 && f.cur().kind == cChoice {
		f.step(d)
		return
	}
	c := clamp(f.cell+d, 0, len(f.cells)-1)
	if c != f.cell {
		f.picked = time.Now()
	}
	f.cell, f.typed = c, false
}

func (f *field) step(d int) {
	f.typed = false
	c := f.cur()
	switch c.kind {
	case cToggle:
		f.v[f.cell] = 1 - f.v[f.cell]
	case cChoice:
		n := len(c.options)
		f.v[f.cell] = ((f.v[f.cell]+d)%n + n) % n
	default:
		f.v[f.cell] = clamp(f.v[f.cell]+d*max(c.step, 1), c.min, c.max)
	}
}

func (f *field) digit(d int) {
	c := f.cur()
	if c.kind != cNum {
		return
	}
	v := d
	if f.typed {
		p := 1
		for range c.digits {
			p *= 10
		}
		v = (f.v[f.cell]*10 + d) % p
	}
	f.v[f.cell] = min(v, c.max)
	f.typed = true
}
