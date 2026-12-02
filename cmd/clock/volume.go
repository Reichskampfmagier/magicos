package main

import (
	"magicos/internal/clock"
)

// Громкость сигнала меняется в настройках (settings.go): ←/→ — на
// VolumeStep тише или громче, Enter — сохранить и сразу послушать.

// VolumeStep — шаг громкости, %.
const VolumeStep = 5

// VolumeSteps — сколько шагов на шкале.
const VolumeSteps = 100 / VolumeStep

// volSetMsg — служба сохранила громкость и сыграла пробу.
type volSetMsg struct{ err error }

// volumeDone — служба ответила: громкость сохранена (свежая придёт со
// списками по сигналу Changed).
func (m model) volumeDone(msg volSetMsg) (model, error) {
	if msg.err != nil {
		return m, msg.err
	}
	m.volume = m.set.vol
	return m, nil
}

// fetchSettings — громкость, время сна, световой день и компактный режим
// к свежим спискам.
func fetchSettings(c *clock.Client, msg *listsMsg) {
	if msg.err != nil {
		return
	}
	if msg.volume, msg.err = c.Volume(); msg.err != nil {
		return
	}
	if msg.sleep, msg.err = c.Sleep(); msg.err != nil {
		return
	}
	if msg.daylight, msg.err = c.Daylight(); msg.err != nil {
		return
	}
	msg.compact, msg.err = c.Compact()
}
