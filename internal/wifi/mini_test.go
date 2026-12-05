package wifi

import (
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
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

// Встроенное окно: q не закрывает программу, а присылает DoneMsg.
func TestEmbeddedDone(t *testing.T) {
	m := miniModel(around())
	m, cmd := key(m, 'q')
	if !m.quit || cmd == nil {
		t.Fatal("q did not close the embedded window")
	}
	var msgs []tea.Msg
	msg := cmd()
	if v := reflect.ValueOf(msg); v.Kind() == reflect.Slice { // tea.Sequence: команды по порядку
		for i := range v.Len() {
			if c, ok := v.Index(i).Interface().(tea.Cmd); ok && c != nil {
				msgs = append(msgs, c())
			}
		}
	} else {
		msgs = append(msgs, msg)
	}
	done := false
	for _, x := range msgs {
		if _, ok := x.(tea.QuitMsg); ok {
			t.Fatal("embedded window quit the whole program")
		}
		if _, ok := x.(DoneMsg); ok {
			done = true
		}
	}
	if !done {
		t.Fatalf("no DoneMsg in %#v", msgs)
	}
}

// Встроенное окно — без отступа снизу: последняя строка — подсказки.
func TestEmbeddedNoGap(t *testing.T) {
	f := frame(miniModel(around()))
	if last := f[len(f)-1]; !strings.Contains(last, "q back") {
		t.Fatalf("last line %q, want hints", last)
	}
}
