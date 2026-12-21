package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Без правок файл, изменённый снаружи, перечитывается сам; конфликта нет.
func TestChangedOnDiskClean(t *testing.T) {
	lv := newLive(t, "старое\n", 100, 14)
	p := filepath.Join(lv.m.base, "n.md")
	lv.pump("текст", screenHas("старое"))
	time.Sleep(10 * time.Millisecond)
	os.WriteFile(p, []byte("новое снаружи\n"), 0o600)
	lv.pump("перечитан", screenHas("новое снаружи"))
	if lv.m.inConflict() {
		t.Fatal("конфликт без правок")
	}
}

// С правками: changed on disk и меню; автосохранение чужую версию не
// затирает; reload — версия с диска; keep mine — своя поверх.
func TestChangedOnDiskConflict(t *testing.T) {
	for _, c := range []struct {
		key  tea.KeyPressMsg
		want string
	}{
		{tea.KeyPressMsg{Code: 'r', Text: "r"}, "снаружи\n"},
		{tea.KeyPressMsg{Code: 'k', Text: "k"}, "моё старое\n"},
		{enterKey, "снаружи\n"}, // Enter — пункт под курсором, первый — reload
	} {
		lv := newLive(t, "старое\n", 100, 14)
		p := filepath.Join(lv.m.base, "n.md")
		lv.pump("текст", screenHas("старое"))
		lv.typ(ctrlI)
		lv.typ(txt("моё ")...)
		lv.pump("набрано", screenHas("моё старое"))
		os.WriteFile(p, []byte("снаружи\n"), 0o600) // раньше автосохранения
		lv.pump("конфликт", func(m model) bool { return m.inConflict() })
		bottom := ansi.Strip(lv.m.render())
		if !strings.Contains(bottom, "changed on disk") || !strings.Contains(bottom, "reload") || !strings.Contains(bottom, "keep mine") {
			t.Fatalf("нет подписи или меню:\n%s", bottom)
		}
		lv.typ(txt("x")...) // буквы не в текст
		lv.wait(AutosaveDelay + 1500*time.Millisecond)
		if data, _ := os.ReadFile(p); string(data) != "снаружи\n" {
			t.Fatalf("автосохранение затёрло чужую версию: %q", data)
		}
		lv.typ(c.key)
		lv.pump("решено", func(m model) bool {
			data, _ := os.ReadFile(p)
			return !m.inConflict() && string(data) == c.want && screenHas(strings.TrimSpace(c.want))(m)
		})
		// После решения — снова как обычно: правка сохраняется.
		lv.typ(txt("ещё ")...)
		lv.pump("правка после", func(m model) bool {
			data, _ := os.ReadFile(p)
			return strings.Contains(string(data), "ещё ") && strings.ContainsFunc(string(data), func(r rune) bool { return r == '\uFFFD' }) == false
		})
	}
}

// Правки уже записаны, и файл перезаписали снаружи (nano открыл его
// раньше) — тоже конфликт: keep mine возвращает набранное здесь.
func TestChangedOnDiskAfterSave(t *testing.T) {
	lv := newLive(t, "старое\n", 100, 14)
	p := filepath.Join(lv.m.base, "n.md")
	lv.pump("текст", screenHas("старое"))
	lv.typ(ctrlI)
	lv.typ(txt("моё ")...)
	lv.pump("сохранено", func(m model) bool {
		data, _ := os.ReadFile(p)
		return string(data) == "моё старое\n"
	})
	lv.wait(200 * time.Millisecond)
	os.WriteFile(p, []byte("из nano\n"), 0o600)
	lv.pump("конфликт", func(m model) bool { return m.inConflict() })
	if !screenHas("моё старое")(lv.m) {
		t.Fatal("набранное пропало с экрана")
	}
	lv.typ(tea.KeyPressMsg{Code: 'k', Text: "k"})
	lv.pump("своё вернулось", func(m model) bool {
		data, _ := os.ReadFile(p)
		return !m.inConflict() && string(data) == "моё старое\n"
	})
}
