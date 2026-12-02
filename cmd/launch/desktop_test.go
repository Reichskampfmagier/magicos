package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func noLook(string) (string, error) { return "", errors.New("not found") }

func parse(t *testing.T, text string, e env) (app, bool) {
	t.Helper()
	if e.LookPath == nil {
		e.LookPath = noLook
	}
	return parseEntry(strings.NewReader(text), e, "/x/foo.desktop")
}

func TestParseEntry(t *testing.T) {
	a, ok := parse(t, `# comment
[Desktop Entry]
Type=Application
Name=Firefox
Name[ru]=Фаерфокс
Name[de]=Feuerfuchs
GenericName=Web Browser
GenericName[ru]=Веб-браузер
Keywords=Internet;WWW;
Keywords[ru]=интернет;сеть\;веб;
Exec=/usr/lib/firefox/firefox %u
Terminal=false
StartupWMClass=firefox
X-MagicOS-Mode=bogus

[Desktop Action new-window]
Name=New Window
Exec=/usr/lib/firefox/firefox --new-window %u
`, env{})
	if !ok {
		t.Fatal("not shown")
	}
	if a.Name != "Фаерфокс" {
		t.Errorf("Name = %q, want Name[ru]", a.Name)
	}
	if !slices.Equal(a.Exec, []string{"/usr/lib/firefox/firefox"}) {
		t.Errorf("Exec = %q", a.Exec)
	}
	if a.WMClass != "firefox" || a.Terminal || a.Mode != ModeApp {
		t.Errorf("WMClass %q Terminal %v Mode %q", a.WMClass, a.Terminal, a.Mode)
	}
	for _, w := range []string{"Firefox", "Фаерфокс", "Feuerfuchs", "Web Browser", "Веб-браузер", "Internet", "WWW", "интернет", "сеть;веб"} {
		if !slices.Contains(a.Search, w) {
			t.Errorf("Search %q lacks %q", a.Search, w)
		}
	}
	if slices.Contains(a.Search, "New Window") {
		t.Error("actions group must not leak into the entry")
	}
}

func TestParseEntryNameFallback(t *testing.T) {
	a, ok := parse(t, "[Desktop Entry]\nType=Application\nName=Foo\nExec=foo\nX-MagicOS-Mode=full\n", env{})
	if !ok || a.Name != "Foo" || a.Mode != ModeFull {
		t.Fatalf("%v %+v", ok, a)
	}
}

func TestParseEntrySkips(t *testing.T) {
	base := "[Desktop Entry]\nName=Foo\nExec=foo\n"
	cases := map[string]string{
		"no type":    base,
		"link":       base + "Type=Link\n",
		"nodisplay":  base + "Type=Application\nNoDisplay=true\n",
		"hidden":     base + "Type=Application\nHidden=true\n",
		"onlyshowin": base + "Type=Application\nOnlyShowIn=GNOME;KDE;\n",
		"notshowin":  base + "Type=Application\nNotShowIn=sway;\n",
		"tryexec":    base + "Type=Application\nTryExec=no-such-program\n",
		"tryexecabs": base + "Type=Application\nTryExec=/no/such/program\n",
		"no exec":    "[Desktop Entry]\nType=Application\nName=Foo\n",
		"bad quotes": "[Desktop Entry]\nType=Application\nName=Foo\nExec=\"foo\n",
		"no name":    "[Desktop Entry]\nType=Application\nExec=foo\n",
	}
	for name, text := range cases {
		if _, ok := parse(t, text, env{Desktops: []string{"sway"}}); ok {
			t.Errorf("%s: shown, want skipped", name)
		}
	}
	// В своей среде OnlyShowIn показывает; TryExec, который есть, — тоже.
	found := func(string) (string, error) { return "/usr/bin/foo", nil }
	if _, ok := parse(t, base+"Type=Application\nOnlyShowIn=GNOME;sway;\nTryExec=foo\n",
		env{Desktops: []string{"sway"}, LookPath: found}); !ok {
		t.Error("OnlyShowIn=sway in sway: skipped, want shown")
	}
}

func TestParseExec(t *testing.T) {
	keys := map[string]string{"Icon": "foo-icon"}
	cases := []struct {
		in   string
		want []string
	}{
		{`foo %F`, []string{"foo"}},
		{`foo  --a   %U`, []string{"foo", "--a"}},
		{`"/opt/My App/run" --x`, []string{"/opt/My App/run", "--x"}},
		{"sh -c \"echo \\\"hi\\\" \\$HOME \\\\ \\`x\\`\"", []string{"sh", "-c", "echo \"hi\" $HOME \\ `x`"}},
		{`foo %i --name=%c 100%%`, []string{"foo", "--icon", "foo-icon", "--name=Foo", "100%"}},
		{`foo --file=%k`, []string{"foo", "--file=/x/foo.desktop"}},
		{`foo --url=%u`, []string{"foo", "--url="}},
	}
	for _, c := range cases {
		got, err := parseExec(c.in, keys, "Foo", "/x/foo.desktop")
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("parseExec(%s) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
}

func TestUnescape(t *testing.T) {
	if got := unescape(`a\sb\\c\nd\q`); got != "a b\\c\nd\\q" {
		t.Errorf("unescape = %q", got)
	}
	// Экранирование значения — до разбора Exec: «\\"» в файле — это «\"».
	argv, _ := parseExec(unescape(`sh -c "say \\"hi\\""`), nil, "", "")
	if !slices.Equal(argv, []string{"sh", "-c", `say "hi"`}) {
		t.Errorf("argv = %q", argv)
	}
}

// Пользовательский файл перекрывает системный с тем же id, даже скрытый;
// id файла в подпапке — путь через «-».
func TestLoadApps(t *testing.T) {
	dir := t.TempDir()
	write := func(path, text string) {
		p := filepath.Join(dir, path)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entry := func(name string) string { return "[Desktop Entry]\nType=Application\nName=" + name + "\nExec=x\n" }
	write("home/applications/a.desktop", entry("User A"))
	write("home/applications/b.desktop", "[Desktop Entry]\nType=Application\nName=B\nExec=x\nHidden=true\n")
	write("sys/applications/a.desktop", entry("System A"))
	write("sys/applications/b.desktop", entry("System B"))
	write("sys/applications/c.desktop", entry("c"))
	write("sys/applications/kde/d.desktop", entry("D"))
	write("sys/applications/notes.txt", "not a desktop file")
	write("sys2/applications/c.desktop", entry("Other C"))

	apps := loadApps(env{
		DataHome: filepath.Join(dir, "home"),
		DataDirs: []string{filepath.Join(dir, "sys"), filepath.Join(dir, "sys2")},
		LookPath: noLook,
	})
	var got []string
	for _, a := range apps {
		got = append(got, a.ID+"="+a.Name)
	}
	want := []string{"c.desktop=c", "kde-d.desktop=D", "a.desktop=User A"}
	if !slices.Equal(got, want) {
		t.Errorf("apps = %q, want %q", got, want)
	}
}
