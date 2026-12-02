package main

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"math"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"magicos/internal/theme"
)

// Шкала облачности в блоке image (Sentinel) — как громкость в clock:
// невысокие продолговатые ячейки в тонкой рамке, картинкой kitty в одну
// строку. Облачность выбранного снимка — зелёные ячейки, дальше до порога
// (допустимо) — оранжевые, выше порога — тусклые. Без графики — те же
// ячейки знаками.
//
//	▕▬▬▬▬▬▬▬▬▬▬▏ ≤30%  12% scene

// CloudBarW — ячеек в шкале, по 100/CloudBarW % каждая.
const CloudBarW = 10

// CloudBarID — номер картинки шкалы (цвет её заполнителей).
const CloudBarID = 0x4D0E00

// Шкала: место — CloudBarW+2 знака; высота ячейки — доля строки, рамка и
// поля — в пикселях.
const (
	cloudBarCols = CloudBarW + 6 // ячейка — полтора знака: продолговатая
	cloudCellH   = 0.42          // рамка с ячейками — почти в высоту текста
	cloudPad     = 2
	cloudLine    = 1
)

// cloudCells — сколько ячеек у облачности снимка (начатая — уже его) и
// сколько до порога.
func cloudCells(max int, cloud float64) (cur, ok int) {
	step := 100 / CloudBarW
	if cloud > 0 {
		cur = min((int(math.Ceil(cloud))+step-1)/step, CloudBarW)
	}
	return cur, min(max/step, CloudBarW)
}

// cloudCellColor — цвет ячейки i.
func cloudCellColor(st theme.Styles, i, cur, ok int) (c lipgloss.Style, lit bool) {
	switch {
	case i < cur:
		return lipgloss.NewStyle().Foreground(st.Color(theme.Active)), true
	case i < ok:
		return lipgloss.NewStyle().Foreground(st.Color(theme.Paused)), true
	}
	return st.Dim, false
}

// cloudBar — шкала строкой: заполнители картинки (графика есть) или
// ячейки знаками; справа — порог числом.
func (m model) cloudBar(st theme.Styles, max int, cloud float64) string {
	tail := st.Row.Render(fmt.Sprintf(" ≤%d%%", max))
	if cloud >= 0 { // облачность снимка — на всю сцену, а не на кадр
		tail += st.Dim.Render(fmt.Sprintf("  %.0f%% scene", cloud))
	}
	if m.gfx.state == gfxOK && m.gfx.cw > 0 && m.gfx.ch > 0 {
		return theme.PlaceholderCells(CloudBarID, 0, 0, cloudBarCols) + tail
	}
	cur, ok := cloudCells(max, cloud)
	line := lipgloss.NewStyle().Foreground(st.Line)
	var b strings.Builder
	b.WriteString(line.Render("▕"))
	for i := range CloudBarW {
		c, _ := cloudCellColor(st, i, cur, ok)
		b.WriteString(c.Render("▬"))
	}
	b.WriteString(line.Render("▏"))
	return b.String() + tail
}

// cloudBarImage — картинка шкалы: ячейки с зазором в пятую часть шага, рамка в
// пиксель вокруг, всё посередине (cloudBarCols знаков × строка).
func cloudBarImage(st theme.Styles, cur, ok, cw, ch int) *image.NRGBA {
	w, h := cloudBarCols*cw, ch
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	step := max((w-cw-2*(cloudLine+cloudPad))/CloudBarW, 2)
	gap := max(step/5, 1)
	cellH := max(int(float64(h)*cloudCellH), 2)
	boxW := CloudBarW*step - gap + 2*(cloudPad+cloudLine)
	boxH := cellH + 2*(cloudPad+cloudLine)
	x0, y0 := (w-boxW)/2, (h-boxH)/2
	x1, y1 := x0+boxW, y0+boxH
	fill(img, x0, y0, x1, y0+cloudLine, st.Line)
	fill(img, x0, y1-cloudLine, x1, y1, st.Line)
	fill(img, x0, y0, x0+cloudLine, y1, st.Line)
	fill(img, x1-cloudLine, y0, x1, y1, st.Line)
	bx, by := x0+cloudLine+cloudPad, y0+cloudLine+cloudPad
	for i := range CloudBarW {
		c := st.Gray[0]
		switch {
		case i < cur:
			c = st.Color(theme.Active)
		case i < ok:
			c = st.Color(theme.Paused)
		}
		a := bx + i*step
		fill(img, a, by, a+step-gap, by+cellH, c)
	}
	return img
}

// cloudBarSent — какая картинка шкалы уже в терминале. Общая для копий
// модели — указатель.
type cloudBarSent struct{ key string }

// syncCloudBar — шкала видна и изменилась: отдать терминалу новую
// картинку (заполнители в тексте уже на месте).
func (m model) syncCloudBar() tea.Cmd {
	if m.bar == nil || !m.sentinelOn() || m.gfx.state != gfxOK || m.gfx.cw <= 0 || m.gfx.ch <= 0 {
		return nil
	}
	cloud := -1.0
	if s, ok := m.s2Scene(); ok {
		cloud = s.cloud
	}
	cur, ok := cloudCells(m.cloudMax(), cloud)
	st, cw, ch := m.st, m.gfx.cw, m.gfx.ch
	key := fmt.Sprint(cur, ok, cw, ch, st.Line, st.Gray[0], st.Color(theme.Active), st.Color(theme.Paused))
	if key == m.bar.key {
		return nil
	}
	m.bar.key = key
	var b bytes.Buffer
	if png.Encode(&b, cloudBarImage(st, cur, ok, cw, ch)) != nil {
		return nil
	}
	return tea.Raw(theme.ImageVirtual(CloudBarID, cloudBarCols, 1, b.Bytes()))
}
