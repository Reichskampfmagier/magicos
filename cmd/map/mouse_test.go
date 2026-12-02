package main

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func clickAt(x, y int) tea.MouseClickMsg {
	return tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}
}

// Пиксельный режим включается после первого кадра (ответ о клавиатуре
// или таймер) и один раз.
func TestPixelsAsked(t *testing.T) {
	m := kittyModel(120, 35)
	mm, cmd := m.Update(tea.KeyboardEnhancementsMsg{})
	m = mm.(model)
	if !m.mouse.asked || cmd == nil {
		t.Fatalf("not asked after the first frame")
	}
	if raw := fmt.Sprint(findRaw(cmd)); !strings.Contains(raw, ansi.SetModeMouseExtSgrPixel) ||
		!strings.Contains(raw, ansi.RequestModeMouseExtSgrPixel) {
		t.Errorf("sent %q", raw)
	}
	if _, again := m.askPixels(); again != nil {
		t.Errorf("asked twice")
	}
}

// findRaw — что из команды cmd уйдёт в терминал через tea.Raw.
func findRaw(cmd tea.Cmd) string {
	switch msg := cmd().(type) {
	case tea.RawMsg:
		return fmt.Sprint(msg.Msg)
	case tea.BatchMsg:
		var s string
		for _, c := range msg {
			if c != nil {
				s += findRaw(c)
			}
		}
		return s
	}
	return ""
}

func TestClickCells(t *testing.T) {
	m := kittyModel(120, 35)
	m = upd(m, tea.ModeReportMsg{Mode: ansi.ModeMouseExtSgrPixel, Value: ansi.ModeNotRecognized})
	// Карта — от клетки (1, 1+TopH+1): рамка и верхний блок.
	if c, ok := m.mapClick(35, 10); !ok || c.col != 34 || c.row != 10-1-TopH-1 || c.pixel {
		t.Fatalf("click: %+v %v", c, ok)
	}
	// Мимо карты: рамка, верхний блок, objects.
	for _, p := range [][2]int{{0, 10}, {35, 2}, {119, 10}, {35, 34}} {
		if c, ok := m.mapClick(p[0], p[1]); ok {
			t.Errorf("click at %v counted: %+v", p, c)
		}
	}
}

func TestClickPixels(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // V сохраняет настройки — не в настоящий дом
	m := kittyModel(120, 35)      // клетка 10×20
	m.mouse.asked = true
	if _, ok := m.mapClick(355, 201); ok { // ответа ещё нет — не знаем, в чём координаты
		t.Fatalf("click before the answer")
	}
	m = upd(m, tea.ModeReportMsg{Mode: ansi.ModeMouseExtSgrPixel, Value: ansi.ModeSet})
	// Карта начинается с пикселя (10, 100): рамка и верхний блок (4 строки).
	c, ok := m.mapClick(355, 201)
	if !ok || !c.pixel || c.x != 345 || c.y != 101 || c.col != 34 || c.row != 5 {
		t.Fatalf("click: %+v", c)
	}
	// Без верхнего блока карта выше на 4 строки.
	m = press(t, m, key('v'), key('t'))
	if c, _ := m.mapClick(355, 21); c.y != 1 || c.row != 0 {
		t.Errorf("no top: %+v", c)
	}
}
