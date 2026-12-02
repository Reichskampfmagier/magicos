package main

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"magicos/internal/power"
	"magicos/internal/theme"
)

// chainText — цепочка без цветов.
func chainText(m model) string {
	return strings.TrimSpace(strings.ReplaceAll(strings.TrimPrefix(ansi.Strip(m.chainLine()), theme.GlyphActive+" "), theme.GlyphArrow, "→"))
}

// Цепочка подстраивается под выбранное в меню.
func TestChainFollowsOptions(t *testing.T) {
	m := newModel(&fake{})
	if got := chainText(m); got != "session ──→ logout" { // действие под курсором
		t.Fatalf("idle: %q", got)
	}
	m, _ = press(t, m, "down")
	if got := chainText(m); got != "session ──→ suspend" {
		t.Fatalf("cursor on suspend: %q", got)
	}
	m, _ = press(t, m, "p")
	if got, want := chainText(m), "session ──→ poweroff ──│ off"; got != want {
		t.Fatalf("poweroff: %q, want %q", got, want)
	}
	m, _ = press(t, m, "4", "5", "down", "right") // in 00:45, update on
	if got, want := chainText(m), "session ──→ wait 45m ──→ update ──→ poweroff ──│ off"; got != want {
		t.Fatalf("poweroff later with update: %q, want %q", got, want)
	}
	m, _ = press(t, m, "esc", "s")
	if got, want := chainText(m), "session ──→ suspend"; got != want {
		t.Fatalf("suspend: %q, want %q", got, want)
	}
}

func TestChainAutosleep(t *testing.T) {
	m := newModel(&fake{autosleep: power.AutosleepOnce})
	m, _ = press(t, m, "l")
	if got, want := chainText(m), "session ──→ logout ┄┄┄ idle 30s ──→ sleep"; got != want {
		t.Fatalf("logout: %q, want %q", got, want)
	}
	m, _ = press(t, m, "down", "left", "left") // autosleep off
	if got, want := chainText(m), "session ──→ logout"; got != want {
		t.Fatalf("logout without autosleep: %q, want %q", got, want)
	}
	// Перезагрузка своей строки автосна не имеет: хвост — по системе.
	m = newModel(&fake{})
	m.autosleep = power.AutosleepAlways
	m, _ = press(t, m, "r")
	if got, want := chainText(m), "session ──→ reboot ┄┄┄ idle 30s ──→ sleep"; got != want {
		t.Fatalf("reboot: %q, want %q", got, want)
	}
}

func TestChainPending(t *testing.T) {
	now := time.Date(2026, 11, 27, 22, 15, 0, 0, time.Local)
	p := power.Pending{Request: power.Request{Action: power.Reboot, Update: true}, When: now.Add(44*time.Minute + 12*time.Second)}
	s := pendingChain(p, now, power.AutosleepOff)
	if s[0].at != past || s[1].label != "wait 45m" || s[1].at != current || s[2].at != ahead {
		t.Fatalf("waiting: %+v", s)
	}
	p.Status = power.Running
	s = pendingChain(p, now, power.AutosleepOff)
	if len(s) != 3 || s[1].label != "update" || s[1].at != current || s[2].at != ahead {
		t.Fatalf("updating: %+v", s)
	}
	p.Status = power.Failed
	if s = pendingChain(p, now, power.AutosleepOff); !s[1].failed {
		t.Fatalf("failed: %+v", s)
	}
}

func TestStatusLine(t *testing.T) {
	m := newModel(&fake{})
	if got := ansi.Strip(m.statusLine(0)); got != "  status:   waiting for input" {
		t.Fatalf("%q", got)
	}
	m.pending = []power.Pending{{Request: power.Request{Action: power.Suspend}, When: time.Now().Add(time.Hour)}}
	if got := ansi.Strip(m.statusLine(0)); got != "  status:   execution" {
		t.Fatalf("%q", got)
	}
	m.pending = nil // отменили — снова ждём ввода
	if got := ansi.Strip(m.statusLine(0)); got != "  status:   waiting for input" {
		t.Fatalf("%q", got)
	}
}

func TestSpan(t *testing.T) {
	for d, want := range map[time.Duration]string{
		30 * time.Second: "30s", 45 * time.Minute: "45m", 90 * time.Minute: "1h 30m", 2 * time.Hour: "2h",
	} {
		if got := span(d); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
}

// Пройденные линии — до текущего шага, следующая — от него; пока
// выбирают, все линии обычные.
func TestLines(t *testing.T) {
	now := time.Now()
	p := power.Pending{Request: power.Request{Action: power.Poweroff, Update: true}, When: now.Add(time.Hour)}
	s := pendingChain(p, now, power.AutosleepOff) // session wait update poweroff off
	want := []lineAt{lineDone, lineNext, lineAhead, lineAhead}
	for i, w := range want {
		if got := lineOf(s, i+1); got != w {
			t.Errorf("line to %s: %v, want %v", s[i+1].label, got, w)
		}
	}
	o := newOptions(power.Poweroff, now, power.AutosleepOff)
	if s := o.chain(power.AutosleepOff); lineOf(s, 1) != lineAhead {
		t.Error("choosing: plain lines")
	}
}
