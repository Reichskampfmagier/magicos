package wifi

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/theme"
)

// miniModel — мини-версия во встроенном окне, со снимком s.
func miniModel(s snapshot) model {
	m := newModel(&fake{})
	m.mini, m.embedded = true, true
	mm, _ := m.Update(stateMsg{snap: s})
	return mm.(model)
}

// Мини-версия: одна вкладка, ←/→ ничего не меняют, вместо vpn — address.
func TestMiniOneTab(t *testing.T) {
	m := miniModel(around())
	m, _ = press(m, tea.KeyRight)
	if m.tab != tabAvailable {
		t.Fatalf("tab = %d after →, want available", m.tab)
	}
	f := strings.Join(frame(m), "\n")
	for _, no := range []string{"known", "vpn", "tabs"} {
		if strings.Contains(f, no) {
			t.Errorf("mini frame has %q:\n%s", no, f)
		}
	}
	if !strings.Contains(f, "address:") {
		t.Errorf("mini frame has no address row:\n%s", f)
	}
}

// Встроенное окно: q не закрывает программу и само окно, а присылает
// DoneMsg; его можно открыть снова.
func TestEmbeddedDone(t *testing.T) {
	m := miniModel(around())
	m, cmd := key(m, 'q')
	if m.quit || cmd == nil {
		t.Fatal("q quit the embedded window or did nothing")
	}
	if _, ok := cmd().(DoneMsg); !ok {
		t.Fatal("no DoneMsg after q")
	}
	if strings.TrimSpace(strings.Join(frame(m), "")) == "" {
		t.Fatal("embedded window is blank after q")
	}
}

// Встроенное окно — без заголовка, подсказок и отступа снизу: подсказки
// берёт хозяин (Hints).
func TestEmbeddedFrame(t *testing.T) {
	m := miniModel(around())
	m.width, m.height = Width, 12
	f := frame(m)
	if strings.Contains(f[0], "wifi") {
		t.Errorf("embedded frame has a title: %q", f[0])
	}
	if last := f[len(f)-1]; strings.Contains(last, "back") || strings.TrimSpace(last) == "" {
		t.Errorf("last line %q, want a list row", last)
	}
	if len(f) > 12 {
		t.Errorf("frame %d rows, height 12", len(f))
	}
	if !strings.Contains(theme.HintLine(Model(m).Hints()), "q back") {
		t.Errorf("hints %v, want q back", Model(m).Hints())
	}
}

// Без фокуса (Blur) курсора в окне нет: ни у radio, ни в списке.
func TestBlur(t *testing.T) {
	m := miniModel(around())
	m.width, m.height = Width, 12
	if !strings.Contains(strings.Join(frame(m), "\n"), "›") {
		t.Fatal("focused window has no cursor")
	}
	if f := strings.Join(frame(Model(m).Blur(true)), "\n"); strings.Contains(f, "›") {
		t.Errorf("blurred window has a cursor:\n%s", f)
	}
}
