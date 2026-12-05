package main

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Часовой пояс — без своего пункта: как только появилась сеть, установщик
// один раз спрашивает его по IP у сервисов, которые сделаны для
// установщиков: сначала у Ubuntu, не ответил — у Fedora. Никто не ответил
// — UTC (поменять потом можно в clock или timedatectl). Сервис видит IP
// компьютера, больше ему ничего не передаётся.

const tzFallback = "UTC"

// tzServices — у кого спрашивать пояс, по очереди; в тестах подменяются.
var tzServices = []tzService{
	{"https://geoip.ubuntu.com/lookup", ubuntuZone},
	{"https://geoip.fedoraproject.org/city", fedoraZone},
}

// zoneDir — где лежат пояса: ответ сервиса годится, только если такой есть.
var zoneDir = "/usr/share/zoneinfo"

type tzService struct {
	url   string
	parse func([]byte) string
}

// tzState — как дела с поясом.
type tzState int

const (
	tzNone    tzState = iota // сети ещё не было
	tzLooking                // спросили, ждём
	tzFound                  // узнали
	tzFailed                 // не узнали — UTC
)

// tzMsg — ответ: пояс или "" (не узнали).
type tzMsg string

// ubuntuZone — пояс из ответа Ubuntu: XML с <TimeZone>.
func ubuntuZone(b []byte) string {
	var r struct {
		TimeZone string `xml:"TimeZone"`
	}
	if xml.Unmarshal(b, &r) != nil {
		return ""
	}
	return r.TimeZone
}

// fedoraZone — пояс из ответа Fedora: JSON с time_zone.
func fedoraZone(b []byte) string {
	var r struct {
		TimeZone string `json:"time_zone"`
	}
	if json.Unmarshal(b, &r) != nil {
		return ""
	}
	return r.TimeZone
}

// validZone — есть ли такой пояс («Europe/Kyiv») в системе. Чужой ответ —
// только имя из zoneinfo, без «..» и прочего.
func validZone(z string) bool {
	if z == "" || len(z) > 64 || strings.Contains(z, "..") || strings.HasPrefix(z, "/") {
		return false
	}
	for _, r := range z {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/_-+", r)) {
			return false
		}
	}
	st, err := os.Stat(filepath.Join(zoneDir, z))
	return err == nil && st.Mode().IsRegular()
}

// lookupZone — спросить пояс у сервисов по очереди.
func lookupZone() tea.Msg {
	client := &http.Client{Timeout: 5 * time.Second}
	for _, s := range tzServices {
		if z := askZone(client, s); z != "" {
			return tzMsg(z)
		}
	}
	return tzMsg("")
}

// askZone — пояс от одного сервиса; "" — не узнали.
func askZone(client *http.Client, s tzService) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url, nil)
	if err != nil {
		return ""
	}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return ""
	}
	if z := strings.TrimSpace(s.parse(b)); validZone(z) {
		return z
	}
	return ""
}

// syncZone — сеть появилась, а пояс ещё не спрашивали: спросить.
func (m *model) syncZone() tea.Cmd {
	if m.tz != tzNone || !m.done[itemNetwork] {
		return nil
	}
	m.tz = tzLooking
	return lookupZone
}

// setZone — пришёл ответ.
func (m *model) setZone(z tzMsg) {
	if z == "" {
		m.tz, m.zone = tzFailed, tzFallback
		return
	}
	m.tz, m.zone = tzFound, string(z)
}
