package main

import (
	"testing"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/clock"
)

func press(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: string(r)} }

// keys — нажать клавиши в настройках по очереди; последняя команда.
func keys(t *testing.T, m model, ks ...string) (model, tea.Cmd) {
	t.Helper()
	var cmd tea.Cmd
	for _, k := range ks {
		var mm tea.Model
		mm, cmd = m.settingsKey(k)
		m = mm.(model)
	}
	return m, cmd
}

// F на экране времени открывает настройки; на громкости стрелки только
// двигают её на экране, Enter — сохранить и послушать, F — сохранить и
// закрыть, Esc — закрыть.
func TestSettingsVolume(t *testing.T) {
	m := newModel()
	m.client = &clock.Client{} // команды не выполняются: смотрим только, есть ли они
	m.volume = 30
	mm, _ := m.update(press('f'))
	m = mm.(model)
	if !m.set.on || m.set.vol != 30 {
		t.Fatalf("after f: %+v", m.set)
	}
	m, _ = keys(t, m, "down", "down", "down", "down", "down", "down", "right", "right", "right")
	if m.set.sel != setVolume || m.set.vol != 45 || m.volume != 30 {
		t.Fatalf("arrows: sel %d, screen %d, saved %d", m.set.sel, m.set.vol, m.volume)
	}
	if m2, cmd := keys(t, m, "enter"); cmd == nil || !m2.set.on {
		t.Fatal("enter did not save or closed")
	}
	if m2, _ := keys(t, m, "right", "right", "right", "right", "right", "right", "right", "right", "right", "right", "right", "right"); m2.set.vol != 100 {
		t.Fatalf("above 100: %d", m2.set.vol)
	}
	if m2, _ := keys(t, m, "esc"); m2.set.on {
		t.Fatal("esc did not close")
	}
	if m2, cmd := keys(t, m, "f"); m2.set.on || cmd == nil {
		t.Fatal("f did not save and close")
	}
}

// Подъём правится на табло: Enter, цифры, Enter — сохранить. Сон
// включается и выключается сразу.
func TestSettingsSleep(t *testing.T) {
	m := newModel()
	m.client = &clock.Client{}
	m.sleep = clock.DefaultSleep
	m.set = settings{on: true}
	m, _ = keys(t, m, "enter", "0", "6")
	if !m.set.ed.on || m.set.ed.v[0] != 6 || m.set.ed.v[1] != 0 {
		t.Fatalf("editor %+v", m.set.ed)
	}
	m2, cmd := keys(t, m, "enter")
	if m2.set.ed.on || cmd == nil {
		t.Fatal("enter did not save")
	}
	if m2, _ := keys(t, m, "esc"); m2.set.ed.on || !m2.set.on {
		t.Fatal("esc must close the editor, not settings")
	}
	if _, cmd := keys(t, m2, "down", "down", "enter"); cmd == nil {
		t.Fatal("sleep did not toggle")
	}
}

// Сон через полночь закрашивает конец и начало шкалы; выключенный — ничего.
func TestSleepCells(t *testing.T) {
	x := clock.Sleep{On: true, Bed: 23 * 60, Wake: 7 * 60}
	c := sleepCells(x, 2, 1) // 2 знака на час, шкала с первого знака
	for _, p := range []int{1, 1 + 13, 1 + 46, 1 + 48} {
		if !c[p] {
			t.Fatalf("%d not night", p)
		}
	}
	for _, p := range []int{1 + 14, 1 + 45} {
		if c[p] {
			t.Fatalf("%d is night", p)
		}
	}
	x.On = false
	if len(sleepCells(x, 2, 1)) != 0 {
		t.Fatal("off still painted")
	}
}
