package main

import (
	"fmt"
	"os"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// PREVIEW=1 go test ./cmd/launch -run Preview -v — кадры лаунчера с
// приложениями этой системы.
func TestPreview(t *testing.T) {
	if os.Getenv("PREVIEW") == "" {
		t.Skip()
	}
	apps := loadApps(systemEnv())
	var st state
	st.pin("firefox.desktop", 0)
	st.pin("org.telegram.desktop.desktop", 1)
	st.pin("kitty.desktop", 5)
	var mm tea.Model = newModel(apps, st, nil)
	show := func(keys ...tea.KeyPressMsg) {
		for _, k := range keys {
			mm, _ = mm.Update(k)
		}
		fmt.Println(ansi.Strip(mm.View().Content))
	}
	mm, _ = mm.Update(tea.WindowSizeMsg{Width: 64, Height: 18})
	mm, _ = mm.Update(loadWindows()()) // окна настоящего sway: только чтение
	show()
	show(tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeyRight})
	show(tea.KeyPressMsg{Code: tea.KeyLeft}, tea.KeyPressMsg{Code: 'a', Mod: tea.ModAlt}, tea.KeyPressMsg{Code: '6', Text: "6"})
	show(tea.KeyPressMsg{Code: tea.KeyEscape}, tea.KeyPressMsg{Code: tea.KeyEscape}, tea.KeyPressMsg{Code: 'f', Text: "f"})
}
