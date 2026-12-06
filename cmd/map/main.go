// map — карта MagicOS: карта OSM, спутниковые снимки по дате и
// облачности, рисование поверх карты с сохранением холстов. Полноэкранная
// утилита. План — claude/plans/map.md; сейчас — этап 1: каркас окна с
// заглушками и тестовая картинка на месте карты.
package main

import (
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/theme"
)

func main() {
	if len(os.Args) > 1 {
		fmt.Fprintln(os.Stderr, "usage: map")
		os.Exit(2)
	}
	m := newModel(loadSettings())
	k, kerr := loadKeys()
	m.im = newImagery(m.set, k, kerr)
	m.keys = k
	if n := m.set.Canvas; n != "" { // открытый в прошлый раз
		if c, err := loadCanvas(n); err == nil {
			m.cv = c
		} else {
			m.err = "canvas " + n + ": " + err.Error()
		}
	}
	ms, merr := loadMarks()
	m.marks = ms
	if merr != nil {
		m.err = "marks: " + merr.Error()
	}
	final, err := tea.NewProgram(m).Run()
	if m, ok := final.(model); ok {
		fmt.Print(m.gfx.forget()) // картинки не должны пережить окно
		fmt.Print(theme.DeleteImage(CloudBarID) + theme.DeleteImage(MarksBarID) + theme.DeleteImage(ViewID) + deleteButtons() + theme.DeleteImage(SatIndID) + theme.DeleteImage(SocketID))
		if m = m.flushCanvas(); m.err != "" { // правки последних полсекунды
			fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("map: "+m.err))
		}
		m.set.View = &m.view // в следующий раз — отсюда же
		if err := m.set.save(); err != nil {
			fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("map: settings: "+err.Error()))
		}
	}
	fmt.Print(ansi.ResetModeMouseExtSgrPixel) // пиксельную мышь включали сами — сами и выключаем
	if err != nil {
		fmt.Fprintln(os.Stderr, theme.New(true).Error.Render("map: "+err.Error()))
		os.Exit(1)
	}
}
