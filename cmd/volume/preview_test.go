package main

import (
	"fmt"
	"os"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// PREVIEW=1 go test ./cmd/volume -run Preview -v — кадры по настоящему
// звуку этой системы. Только читает: команды не уходят никуда.
func TestPreview(t *testing.T) {
	if os.Getenv("PREVIEW") == "" {
		t.Skip()
	}
	s, err := (&pulse{}).load()
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{snap: s, rs: restoreSetting{props: true, target: true}}
	show := func(window bool, w, h int, keys ...string) {
		var mm tea.Model = loadedModel(f, window, w, h)
		for _, k := range keys {
			mm, _ = mm.Update(press(k))
		}
		fmt.Println(ansi.Strip(mm.View().Content))
		fmt.Println()
	}
	show(false, 120, 40)
	show(false, 120, 40, "enter")
	show(true, WindowCols, WindowRows)
	show(true, WindowCols, WindowRows, "2")
	show(true, WindowCols, WindowRows, "2", "v")
	show(true, WindowCols, WindowRows, "tab")
	show(true, WindowCols, WindowRows, "tab", "enter")
	show(true, WindowCols, WindowRows, "tab", "down", "enter", "up")
	show(true, WindowCols, WindowRows, "3")
	show(true, WindowCols, WindowRows, "3", "enter")
	show(true, WindowCols, WindowRows, "f")
}
