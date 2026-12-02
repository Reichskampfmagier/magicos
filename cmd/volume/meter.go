package main

import (
	"bufio"
	"encoding/binary"
	"io"
	"math"
	"os/exec"
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Индикатор уровня в окне: parec читает звук с источника (у выхода — с
// его монитора) и утилита считает пики по каналам. Поток помечен MeterApp,
// поэтому в списке приложений его нет. Работает, только пока окно на
// вкладке output (и что-то играет — иначе будить устройство незачем) или
// input (и вход не выключен).

const (
	MeterRate  = 12000 // кадров в секунду: для пиков хватает
	MeterBlock = 480   // кадров на одно показание: 40 мс, 25 раз в секунду

	// MeterFloor — низ шкалы, dBFS: тише — пусто.
	MeterFloor = -60.0
	// MeterFall — как быстро опускается столбик, dB в секунду: он не
	// прыгает вниз, а стекает.
	MeterFall = 24.0
	// PeakHold — сколько держится отметка пика.
	PeakHold = 1500 * time.Millisecond
)

// peaks — пики каналов за одно показание, доли полной амплитуды (L, R).
type peaks [2]float64

type (
	// meterMsg — новое показание индикатора номер gen.
	meterMsg struct {
		gen int
		p   peaks
	}
	// meterDoneMsg — индикатор номер gen остановлен (или не запустился).
	meterDoneMsg struct{ gen int }
)

// meter — запущенный parec. Общий для копий модели — указатель.
type meter struct {
	src string
	gen int
	cmd *exec.Cmd
	ch  chan peaks
}

// startMeter — parec с источника src. Ошибка запуска — нет индикатора,
// только и всего.
func startMeter(src string, gen int) *meter {
	m := &meter{src: src, gen: gen, ch: make(chan peaks, 1)}
	cmd := exec.Command("parec", "-d", src, "--raw", "--format=float32le", "--channels=2",
		"--rate="+strconv.Itoa(MeterRate), "--latency-msec=20",
		"--client-name=volume", "--stream-name=meter", "--property=application.id="+MeterApp)
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		close(m.ch)
		return m
	}
	m.cmd = cmd
	go m.read(out)
	return m
}

// read — пики блоками по MeterBlock кадров. Окно не успевает — старое
// показание заменяется новым.
func (m *meter) read(r io.Reader) {
	defer close(m.ch)
	br := bufio.NewReaderSize(r, MeterBlock*8)
	buf := make([]byte, MeterBlock*8)
	for {
		if _, err := io.ReadFull(br, buf); err != nil {
			return
		}
		var p peaks
		for i := 0; i < MeterBlock; i++ {
			for c := range 2 {
				v := math.Float32frombits(binary.LittleEndian.Uint32(buf[(i*2+c)*4:]))
				p[c] = math.Max(p[c], math.Abs(float64(v)))
			}
		}
		select {
		case m.ch <- p:
		default:
			select {
			case <-m.ch:
			default:
			}
			m.ch <- p
		}
	}
}

// wait — ждать следующее показание.
func (m *meter) wait() tea.Cmd {
	ch, gen := m.ch, m.gen
	return func() tea.Msg {
		p, ok := <-ch
		if !ok {
			return meterDoneMsg{gen}
		}
		return meterMsg{gen, p}
	}
}

func (m *meter) stop() {
	if m != nil && m.cmd != nil {
		m.cmd.Process.Kill()
		go m.cmd.Wait()
		m.cmd = nil
	}
}

// level — что показывает индикатор: столбики (dBFS) и отметки пиков.
type level struct {
	db, peak [2]float64
	peakAt   [2]time.Time // когда отметка пика встала
	at       time.Time    // время последнего показания
}

// silent — пустой индикатор.
func silent() level {
	return level{db: [2]float64{MeterFloor, MeterFloor}, peak: [2]float64{MeterFloor, MeterFloor}}
}

// dbfs — доля амплитуды в dBFS, не ниже MeterFloor.
func dbfs(a float64) float64 {
	if a <= 0 {
		return MeterFloor
	}
	return max(20*math.Log10(a), MeterFloor)
}

// add — новое показание в момент now: столбик встаёт на пик или стекает
// к нему; отметка пика держится PeakHold, потом стекает со столбиком.
func (l level) add(p peaks, now time.Time) level {
	dt := 0.0
	if !l.at.IsZero() {
		dt = now.Sub(l.at).Seconds()
	}
	for c := range 2 {
		v := dbfs(p[c])
		l.db[c] = max(v, l.db[c]-MeterFall*dt)
		if v >= l.peak[c] || now.Sub(l.peakAt[c]) > PeakHold {
			if v >= l.peak[c] {
				l.peak[c], l.peakAt[c] = v, now
			} else {
				l.peak[c] = max(l.db[c], l.peak[c]-MeterFall*dt)
			}
		}
	}
	l.at = now
	return l
}

// deflection — где на шкале уровень db: доля высоты 0…1. Шкала как у
// студийных индикаторов (IEC 60268-18): громкое — крупнее, тихое — мельче.
func deflection(db float64) float64 {
	var d float64
	switch {
	case db < -70:
		d = 0
	case db < -60:
		d = (db + 70) * 0.25
	case db < -50:
		d = (db+60)*0.5 + 2.5
	case db < -40:
		d = (db+50)*0.75 + 7.5
	case db < -30:
		d = (db+40)*1.5 + 15
	case db < -20:
		d = (db+30)*2 + 30
	case db < 0:
		d = (db+20)*2.5 + 50
	default:
		d = 100
	}
	// Низ шкалы — MeterFloor, а не −70: растянуть, чтобы −60 было на нуле.
	low := 2.5
	return min(max((d-low)/(100-low), 0), 1)
}
