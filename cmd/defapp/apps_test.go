package main

import (
	"os"
	"path/filepath"
	"testing"
)

func writeDesktop(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dir, name), content)
}

func TestAppList(t *testing.T) {
	app := filepath.Join(t.TempDir(), "applications")
	writeDesktop(t, app, "beta.desktop", "[Desktop Entry]\nType=Application\nName=Beta\n")
	writeDesktop(t, app, "alpha.desktop", "[Desktop Entry]\nType=Application\nName=Alpha\nName[ru]=Альфа\n")
	writeDesktop(t, app, "hidden.desktop", "[Desktop Entry]\nType=Application\nName=Hidden One\nNoDisplay=true\n")
	writeDesktop(t, app, "gone.desktop", "[Desktop Entry]\nType=Application\nName=Gone\nHidden=true\n")
	writeDesktop(t, app, "link.desktop", "[Desktop Entry]\nType=Link\nName=Link\n")
	writeDesktop(t, app, "noname.desktop", "[Desktop Entry]\nType=Application\n")

	l := loadAppListFrom([]string{filepath.Dir(app)})
	byID := map[string]string{}
	for _, a := range l.apps {
		byID[a.ID] = a.Name
	}
	if byID["alpha.desktop"] != "Альфа" {
		t.Errorf("Name[ru] must win: %q", byID["alpha.desktop"])
	}
	if byID["beta.desktop"] != "Beta" {
		t.Errorf("beta: %q", byID["beta.desktop"])
	}
	if byID["hidden.desktop"] != "Hidden One" {
		t.Errorf("NoDisplay must be in the pick list: %q", byID["hidden.desktop"])
	}
	if _, ok := byID["gone.desktop"]; ok {
		t.Error("Hidden must not be in the pick list")
	}
	if _, ok := byID["link.desktop"]; ok {
		t.Error("Type=Link must not be in the pick list")
	}
	if byID["noname.desktop"] != "noname.desktop" {
		t.Errorf("no name — id: %q", byID["noname.desktop"])
	}
	if _, ok := l.names["gone.desktop"]; ok {
		t.Error("Hidden must be nowhere")
	}
}

// Пользовательский каталог важнее системного: одно имя — одно приложение.
func TestAppListUserWins(t *testing.T) {
	user := filepath.Join(t.TempDir(), "applications")
	sys := filepath.Join(t.TempDir(), "applications")
	writeDesktop(t, user, "firefox.desktop", "[Desktop Entry]\nType=Application\nName=Firefox (user)\n")
	writeDesktop(t, sys, "firefox.desktop", "[Desktop Entry]\nType=Application\nName=Firefox (system)\n")
	l := loadAppListFrom([]string{filepath.Dir(user), filepath.Dir(sys)})
	if len(l.apps) != 1 || l.apps[0].Name != "Firefox (user)" {
		t.Fatalf("apps: %v", l.apps)
	}
}
