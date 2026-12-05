package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Пояс: первый сервис не ответил — спрашиваем второй; ответ годится, только
// если такой пояс есть в zoneinfo; никто не ответил — UTC.
func TestTimezone(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "Europe"), 0o755)
	os.WriteFile(filepath.Join(dir, "Europe", "Kyiv"), []byte("TZif"), 0o644)
	zoneDir = dir

	ubuntu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`<Response><Status>OK</Status><TimeZone>Europe/Kyiv</TimeZone></Response>`))
	}))
	defer ubuntu.Close()
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusServiceUnavailable)
	}))
	defer down.Close()
	fedora := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"country_code": "UA", "time_zone": "Europe/Kyiv"}`))
	}))
	defer fedora.Close()
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"time_zone": "../../etc/passwd"}`))
	}))
	defer bad.Close()

	cases := []struct {
		name string
		s    []tzService
		want tzMsg
	}{
		{"ubuntu", []tzService{{ubuntu.URL, ubuntuZone}, {down.URL, fedoraZone}}, "Europe/Kyiv"},
		{"fallback to fedora", []tzService{{down.URL, ubuntuZone}, {fedora.URL, fedoraZone}}, "Europe/Kyiv"},
		{"bad answer", []tzService{{bad.URL, fedoraZone}}, ""},
		{"nobody", []tzService{{down.URL, ubuntuZone}}, ""},
	}
	for _, c := range cases {
		tzServices = c.s
		if got := lookupZone(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}

	// В модели: сеть появилась — спрашивает один раз; ответ — в сводке install.
	m := newModel()
	m.width, m.height = 160, 50
	m.done[itemNetwork] = true
	if m.syncZone() == nil || m.tz != tzLooking || m.syncZone() != nil {
		t.Fatal("must ask once when the network is up")
	}
	m.cursor = itemInstall
	mm, _ := m.Update(tzMsg(""))
	m = mm.(model)
	if m.zone != "UTC" || !strings.Contains(frame(m), "UTC · not found") {
		t.Errorf("no answer: zone %q", m.zone)
	}
	mm, _ = m.Update(tzMsg("Europe/Kyiv"))
	m = mm.(model)
	if !strings.Contains(frame(m), "Europe/Kyiv") {
		t.Errorf("frame has no zone:\n%s", frame(m))
	}
}
