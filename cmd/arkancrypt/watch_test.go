package main

import (
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Настроек нет — простой 15 минут, включён; выключенный — 0; запись и чтение.
func TestConf(t *testing.T) {
	p := testPaths(t)
	if c := loadConf(p); c.idle() != DefaultIdle*time.Minute {
		t.Fatalf("default idle %v", c.idle())
	}
	if err := saveConf(p, conf{IdleOff: true, IdleMin: 40}); err != nil {
		t.Fatal(err)
	}
	if c := loadConf(p); c.idle() != 0 || c.idleMinutes() != 40 {
		t.Fatalf("off: %v %d", c.idle(), c.idleMinutes())
	}
	if confStamp(p).IsZero() {
		t.Error("no stamp after save")
	}
	os.WriteFile(p.Conf(), []byte("{broken"), 0o644)
	if c := loadConf(p); c.idleMinutes() != DefaultIdle || !c.idleOn() {
		t.Errorf("broken file: %+v", c)
	}
}

// S — меню настроек, как в intrusive: Enter на idle close переключает и
// сохраняет; на idle time — правка: цифры как на табло, ←→ ячейка, Enter
// сохраняет, Esc отменяет. S и Esc закрывают меню, окно не закрывается.
func TestSettingsMenu(t *testing.T) {
	m := newModel(testPaths(t), udisks{}, nil)
	m.loaded = true
	m.snap = snapshot{exists: true, s: archState{Stage: stMounted, Mount: "/m"}}
	closed := m
	closed.snap = snapshot{exists: true}
	if key(closed, 's', "s").settings {
		t.Fatal("s opened settings on a closed archive")
	}
	m = key(m, 's', "s")
	if !m.settings {
		t.Fatal("s did not open settings")
	}
	m = key(m, tea.KeyEnter, "")
	if loadConf(m.p).idleOn() {
		t.Fatal("enter did not turn idle close off")
	}
	m = key(m, tea.KeyDown, "")
	m = key(m, tea.KeyEnter, "")
	if m.edit == nil {
		t.Fatal("enter on idle time did not start editing")
	}
	m = key(m, '4', "4")
	m = key(m, '0', "0") // часы: 40 → предел 23
	m = key(m, tea.KeyEscape, "")
	if m.edit != nil || !m.settings || loadConf(m.p).idleMinutes() != DefaultIdle {
		t.Fatal("esc must cancel the edit only")
	}
	m = key(m, tea.KeyEnter, "")
	m = key(m, '0', "0") // часы 00
	m = key(m, tea.KeyRight, "")
	m = key(m, '4', "4")
	m = key(m, '0', "0") // минуты 40
	if out := ansi.Strip(m.View().Content); !strings.Contains(out, "00h 40m") {
		t.Errorf("view: %q", out)
	}
	m = key(m, 'f', "f")
	if m.edit != nil || loadConf(m.p).idleMinutes() != 40 {
		t.Fatalf("f did not save: %d", loadConf(m.p).idleMinutes())
	}
	m = key(m, tea.KeyEnter, "")
	m = key(m, '0', "0")
	m = key(m, tea.KeyRight, "")
	m = key(m, '0', "0")
	if m = key(m, tea.KeyEnter, ""); m.edit == nil || m.status == "" {
		t.Fatal("zero must not save")
	}
	m = key(m, tea.KeyEscape, "")
	if m = key(m, tea.KeyEscape, ""); m.settings || m.quit {
		t.Fatal("esc must close settings only")
	}
	m = key(m, 's', "s")
	if m = key(m, 's', "s"); m.settings {
		t.Fatal("s must close settings")
	}
}

// Простой, а файлы заняты, — оранжевое предупреждение в окне и окошке.
func TestIdleWaitNote(t *testing.T) {
	sn := snapshot{exists: true, free: MinFree, idleWait: true, s: archState{Stage: stMounted, Mount: "/m"}}
	if _, warns := sn.notes(); len(warns) != 1 || !strings.Contains(warns[0], "idle close waits") {
		t.Errorf("warnings %q", warns)
	}
}
