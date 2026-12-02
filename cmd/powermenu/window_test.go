package main

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"magicos/internal/polkit"
	"magicos/internal/power"
)

// windowSize — размер окна в знаках из службы окна (initial_window_width
// и initial_window_height).
func windowSize(t *testing.T) (w, h int) {
	t.Helper()
	b, err := os.ReadFile("../../dist/systemd/user/" + WindowUnit)
	if err != nil {
		t.Fatal(err)
	}
	num := func(key string) int {
		m := regexp.MustCompile(key + `=(\d+)c`).FindSubmatch(b)
		if m == nil {
			t.Fatalf("%s not found in %s", key, WindowUnit)
		}
		n, _ := strconv.Atoi(string(m[1]))
		return n
	}
	return num("initial_window_width"), num("initial_window_height")
}

// windowModels — окно во всех положениях, какие бывают: выбор действия,
// блок выбранного со всеми параметрами и строкой под курсором, экран
// выполнения (таймер, обновление по этапам, упавшее), вопрос. Свободные
// тексты (имя пакета, строка лога, ошибка) — короткие: в окне они
// обрезаются, ширину задают сами блоки.
func windowModels() []model {
	now := time.Date(2026, 11, 27, 22, 10, 0, 0, time.Local)
	base := func(sys power.Autosleep) model {
		m := newModel(&fake{})
		m.host = "" // имя машины — только в заголовке строчной версии
		m.window, m.now, m.autosleep = true, now, sys
		m.boot = now.Add(-(99*24*time.Hour + 23*time.Hour))
		m.updates = &power.Updates{Count: 1234, Kernels: []string{"linux"}}
		return m
	}
	var ms []model
	for _, sys := range []power.Autosleep{power.AutosleepOff, power.AutosleepAlways} {
		for c := range power.Actions {
			m := base(sys)
			m.cursor = c
			ms = append(ms, m)
		}
		for _, a := range power.Actions {
			for _, when := range []power.DelayMode{power.Now, power.In, power.At} {
				for _, in := range []int{1, 2359, 9999} {
					for _, upd := range []bool{false, true} {
						for _, onErr := range []power.OnError{power.StopOnError, power.GoOnError} {
							for _, as := range []power.Autosleep{power.AutosleepOff, power.AutosleepOnce, power.AutosleepAlways} {
								o := newOptions(a, now, as)
								o.when, o.in, o.at, o.update, o.onErr = when, in, 2359, upd, onErr
								for row := -1; row < len(o.fields()); row++ {
									for _, busy := range []bool{false, true} {
										m := base(sys)
										oo := o
										oo.inside, oo.row = row >= 0, max(row, 0)
										m.opts, m.busy = &oo, busy
										ms = append(ms, m)
									}
								}
							}
						}
					}
				}
			}
		}
		log := []string{":: Synchronizing package databases...", ":: Starting full system upgrade...",
			"Package (1234)  Old Version  New Version", "core/linux  1  2", "",
			"Total Download Size:   1234.56 MiB", ":: Proceed with installation? [Y/n]",
			":: Retrieving packages...", "x downloading...",
			":: Processing package changes...", "(1234/1234) upgrading x"}
		for _, a := range power.Actions {
			for _, upd := range []bool{false, a.CanUpdate()} {
				for _, st := range []power.Status{power.Waiting, power.Running, power.Failed} {
					for cut := range len(log) + 1 {
						for _, asking := range []bool{false, true} {
							m := base(sys)
							m.pending = []power.Pending{{Request: power.Request{Action: a, Update: upd},
								Status: st, Since: now.Add(-time.Minute), When: now.Add(23*time.Hour + 58*time.Minute)}}
							m.log, m.asking = log[:cut], asking
							ms = append(ms, m)
						}
					}
				}
			}
		}
	}
	return ms
}

// Всё меню — верхний блок с цепочкой, список и блок выбранного или экран
// выполнения — влезает в окно при любом выборе: по ширине с полями по
// краям, по высоте — даже с полем пароля и строкой статуса под ним.
func TestWindowFits(t *testing.T) {
	ww, wh := windowSize(t)
	for _, m := range windowModels() {
		// Ширина — естественная, как у строчной версии: в окне блоки
		// тянутся до рамки и сами по себе не вылезают.
		m.window = false
		body := m.body(m.st.Pulse(m.now), 1000)
		m.window = true
		for _, l := range body {
			if w := lipgloss.Width(l) + WindowMargin; w > ww {
				t.Errorf("%d columns > %d: %q", w, ww, ansi.Strip(l))
			}
		}
		m.auth = &authField{req: polkit.Request{User: "user"}}
		m.status = "canceled"
		body = m.body(m.st.Pulse(m.now), ww-WindowMargin+2)
		if h := len(body) + WindowFrameRows; h > wh {
			t.Errorf("%d rows > %d:\n%s", h, wh, ansi.Strip(strings.Join(body, "\n")))
		}
	}
}

// Окно принудительного меню (kitty panel в SleepSaver.qml) — того же
// размера, что и обычное окно: меню в нём влезает (TestWindowFits).
func TestForcedPanelSize(t *testing.T) {
	ww, wh := windowSize(t)
	b, err := os.ReadFile("../../dist/quickshell/magicos/SleepSaver.qml")
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]int{"--columns": ww, "--lines": wh} {
		m := regexp.MustCompile(`"` + key + `", "(\d+)"`).FindSubmatch(b)
		if m == nil {
			t.Fatalf("%s not found in SleepSaver.qml", key)
		}
		if n, _ := strconv.Atoi(string(m[1])); n != want {
			t.Errorf("%s %d, the window is %d", key, n, want)
		}
	}
}
