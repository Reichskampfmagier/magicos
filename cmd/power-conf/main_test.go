package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"magicos/internal/power"
)

func TestUnitCommands(t *testing.T) {
	cases := map[power.Autosleep][][]string{
		power.AutosleepAlways: {{"enable", "--now", power.AutosleepUnit}, {"stop", "--no-block", power.AutosleepOnceUnit}},
		power.AutosleepOnce:   {{"disable", "--now", power.AutosleepUnit}, {"start", "--no-block", power.AutosleepOnceUnit}},
		power.AutosleepOff:    {{"disable", "--now", power.AutosleepUnit}, {"stop", "--no-block", power.AutosleepOnceUnit}},
	}
	for s, want := range cases {
		if got := unitCommands(s); !reflect.DeepEqual(got, want) {
			t.Errorf("%v: %v, want %v", s.Name(), got, want)
		}
	}
}

func TestRemoveLegacy(t *testing.T) {
	root := t.TempDir()
	for _, p := range power.LegacyAutosleepConf {
		p = filepath.Join(root, p)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("[Login]\n"), 0o644)
	}
	if err := removeLegacy(root); err != nil {
		t.Fatal(err)
	}
	for _, p := range power.LegacyAutosleepConf {
		if _, err := os.Stat(filepath.Join(root, p)); !os.IsNotExist(err) {
			t.Errorf("%s left", p)
		}
	}
	if err := removeLegacy(root); err != nil {
		t.Errorf("nothing to remove: %v", err)
	}
}

func TestBlocksSleep(t *testing.T) {
	for what, want := range map[string]bool{
		"": false, "shutdown": false, "shutdown:sleep:idle:handle-lid-switch": true, "idle": true, "handle-lid-switch": false,
	} {
		if got := blocksSleep(what); got != want {
			t.Errorf("%q: %v", what, got)
		}
	}
}

func TestParseAutosleep(t *testing.T) {
	for _, s := range []string{"off", "once", "always"} {
		if a, err := parseAutosleep(s); err != nil || a.Name() != s {
			t.Errorf("%q: %v %v", s, a, err)
		}
	}
	if _, err := parseAutosleep("sometimes"); err == nil {
		t.Error("accepted unknown mode")
	}
}
