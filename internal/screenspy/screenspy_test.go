package screenspy

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLoadMissingIsDefaults(t *testing.T) {
	s, err := load(filepath.Join(t.TempDir(), "none.json"))
	if err != nil {
		t.Fatal(err)
	}
	if s.Replay.Seconds != 60 || s.Replay.FPS != 60 || s.Replay.Bitrate != 10000 {
		t.Errorf("defaults = %+v", s.Replay)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", ConfFile)
	in := Defaults()
	in.Replay.Seconds = 120
	in.Replay.Audio = map[string]bool{"HDMI-A-2": true}
	in.Keys = map[Action]string{RecordKey: "Mod4+Shift+r"}
	if err := save(path, in); err != nil {
		t.Fatal(err)
	}
	out, err := load(path)
	if err != nil {
		t.Fatal(err)
	}
	if out.Replay.Seconds != 120 || !out.Replay.Audio["HDMI-A-2"] || out.Key(RecordKey) != "Mod4+Shift+r" {
		t.Errorf("round trip = %+v", out)
	}
}

func TestFixClampsAndDropsUnknownKeys(t *testing.T) {
	s := Settings{
		Replay: Replay{Seconds: 1, FPS: 1000, Bitrate: 0},
		Keys:   map[Action]string{"nope": "x", Full: "  "},
	}
	s.fix()
	if s.Replay.Seconds != MinSeconds || s.Replay.FPS != MaxFPS || s.Replay.Bitrate != 10000 {
		t.Errorf("fix = %+v", s.Replay)
	}
	if len(s.Keys) != 0 {
		t.Errorf("keys = %v", s.Keys)
	}
}

func TestReplayArgs(t *testing.T) {
	s := Defaults()
	s.Replay.Folder = "/v"
	s.Replay.Audio = map[string]bool{"HDMI-A-2": true}
	a := ReplayArgs(s, "HDMI-A-2", SavedHook)
	want := []string{"-w", "HDMI-A-2", "-c", "mp4", "-k", "h264", "-fallback-cpu-encoding", "yes",
		"-f", "60", "-bm", "cbr", "-q", "10000", "-sc", SavedHook, "-a", "default_output",
		"-r", "60", "-replay-storage", "ram", "-o", "/v/HDMI-A-2"}
	if !slices.Equal(a, want) {
		t.Errorf("args =\n%q\nwant\n%q", a, want)
	}
	if slices.Contains(ReplayArgs(s, "HDMI-A-1", ""), "-a") {
		t.Error("HDMI-A-1 has audio")
	}
}

func TestRecordArgs(t *testing.T) {
	s := Defaults()
	s.Record.Folder = "/r"
	now := time.Date(2026, 12, 6, 14, 3, 9, 0, time.Local)
	a := RecordArgs(s, "DP-1", "", now)
	if got := a[len(a)-1]; got != "/r/2026-12-06_14-03-09_DP-1.mp4" {
		t.Errorf("file = %q", got)
	}
	if slices.Contains(a, "-r") || slices.Contains(a, "-a") {
		t.Errorf("args = %q", a)
	}
}

func TestFolderTilde(t *testing.T) {
	t.Setenv("HOME", "/home/u")
	if got := folder("~/Clips", "VIDEOS", "x"); got != "/home/u/Clips" {
		t.Errorf("folder = %q", got)
	}
	if got := Short("/home/u/Clips/a.mp4"); got != "~/Clips/a.mp4" {
		t.Errorf("short = %q", got)
	}
	if got := Short("/home/user2/a"); got != "/home/user2/a" {
		t.Errorf("short other = %q", got)
	}
}

func TestKeysConf(t *testing.T) {
	if c := KeysConf(Defaults()); strings.Contains(c, "bindsym") {
		t.Errorf("defaults produce bindings:\n%s", c)
	}
	s := Defaults()
	s.Keys = map[Action]string{ReplaySave: "Mod4+Shift+Print", AreaClip: "Print"}
	c := KeysConf(s)
	want := "unbindsym --to-code Mod4+Print\nbindsym --to-code --no-warn Mod4+Shift+Print exec /usr/bin/screenspy save\n"
	if !strings.HasSuffix(c, want) {
		t.Errorf("conf =\n%s", c)
	}
}

func TestNormalizeKey(t *testing.T) {
	for in, want := range map[string]string{
		"print":            "print",
		"shift+ctrl+Print": "Ctrl+Shift+Print",
		"super+shift+S":    "Mod4+Shift+s",
		" win + F12 ":      "Mod4+F12",
		"control+mod1+r":   "Ctrl+Alt+r",
	} {
		if got, err := NormalizeKey(in); err != nil || got != want {
			t.Errorf("NormalizeKey(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "+", "Ctrl+", "Shift", "Hyper+a", "Ctrl+Ctrl+a", "a b", "Ctrl+a;exec x"} {
		if got, err := NormalizeKey(bad); err == nil {
			t.Errorf("NormalizeKey(%q) = %q, want error", bad, got)
		}
	}
}

func TestSetKey(t *testing.T) {
	s := Defaults()
	if err := s.SetKey(RecordKey, "Mod4+shift+r"); err != nil || s.Key(RecordKey) != "Mod4+Shift+r" {
		t.Fatalf("set = %v, key %q", err, s.Key(RecordKey))
	}
	if err := s.SetKey(Full, "Mod4+Shift+R"); err == nil {
		t.Error("duplicate accepted")
	}
	if err := s.SetKey(RecordKey, "ctrl+shift+Print"); err != nil || len(s.Keys) != 0 {
		t.Errorf("back to default: %v, keys %v", err, s.Keys)
	}
	if err := s.SetKey("nope", "a"); err == nil {
		t.Error("unknown action accepted")
	}
}

func TestParseOutputs(t *testing.T) {
	js := `[{"name":"HDMI-A-1","active":true,"focused":false},
		{"name":"HDMI-A-2","active":true,"focused":true},
		{"name":"DP-3","active":false},
		{"name":"bad name","active":true}]`
	outs, err := parseOutputs([]byte(js))
	if err != nil {
		t.Fatal(err)
	}
	if len(outs) != 2 || Focused(outs) != "HDMI-A-2" {
		t.Errorf("outputs = %+v", outs)
	}
	if Focused(nil) != "" || Focused(outs[:1]) != "HDMI-A-1" {
		t.Error("focused fallback")
	}
}

func TestInstance(t *testing.T) {
	if o, ok := instance("magicos-replay@HDMI-A-1.service", replayPrefix); !ok || o != "HDMI-A-1" {
		t.Errorf("instance = %q %v", o, ok)
	}
	if _, ok := instance("magicos-replay@.service", replayPrefix); ok {
		t.Error("empty instance accepted")
	}
	if ReplayUnit("DP-1") != "magicos-replay@DP-1.service" || RecordUnit("DP-1") != "magicos-record@DP-1.service" {
		t.Error("unit names")
	}
}
