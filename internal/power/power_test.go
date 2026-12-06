package power

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

var local = time.FixedZone("EET", 2*3600)

func TestDeadline(t *testing.T) {
	now := time.Date(2026, 11, 26, 22, 15, 40, 500, local)
	at := func(h, m int) int { return h*60 + m }
	cases := []struct {
		d    Delay
		want time.Time
		err  error
	}{
		{Delay{Mode: Now}, time.Time{}, nil},
		{Delay{Mode: In, In: 30 * time.Minute}, time.Date(2026, 11, 26, 22, 45, 40, 0, local), nil},
		{Delay{Mode: In, In: MaxDelay}, time.Date(2026, 11, 27, 22, 15, 40, 0, local), nil},
		{Delay{Mode: In, In: 0}, time.Time{}, ErrBadDelay},
		{Delay{Mode: In, In: MaxDelay + time.Minute}, time.Time{}, ErrBadDelay},
		{Delay{Mode: At, At: at(23, 30)}, time.Date(2026, 11, 26, 23, 30, 0, 0, local), nil},
		{Delay{Mode: At, At: at(7, 0)}, time.Date(2026, 11, 27, 7, 0, 0, 0, local), nil},     // уже прошло — завтра
		{Delay{Mode: At, At: at(22, 15)}, time.Date(2026, 11, 27, 22, 15, 0, 0, local), nil}, // текущая минута — завтра
		{Delay{Mode: At, At: at(24, 0)}, time.Time{}, ErrBadTime},
		{Delay{Mode: At, At: -1}, time.Time{}, ErrBadTime},
	}
	for _, c := range cases {
		got, err := c.d.Deadline(now)
		if !errors.Is(err, c.err) || !got.Equal(c.want) {
			t.Errorf("%+v: got %v, %v; want %v, %v", c.d, got, err, c.want, c.err)
		}
	}
}

func TestCheck(t *testing.T) {
	cases := []struct {
		r   Request
		err error
	}{
		{Request{Action: Poweroff, Update: true}, nil},
		{Request{Action: Reboot, Update: true, OnError: GoOnError}, nil},
		{Request{Action: Suspend, Update: true}, ErrNoUpdate},
		{Request{Action: Logout, Update: true}, ErrNoUpdate},
		{Request{Action: Logout, Autosleep: AutosleepAlways}, nil},
		{Request{Action: Suspend, Autosleep: AutosleepOnce}, ErrNoAutoSlp},
	}
	for _, c := range cases {
		if err := c.r.Check(); !errors.Is(err, c.err) {
			t.Errorf("%+v: %v, want %v", c.r, err, c.err)
		}
	}
}

func TestUnitNameRoundTrip(t *testing.T) {
	cases := map[string]Request{
		"magicos-power-logout":                 {Action: Logout},
		"magicos-power-suspend":                {Action: Suspend},
		"magicos-power-reboot":                 {Action: Reboot},
		"magicos-power-poweroff-update":        {Action: Poweroff, Update: true},
		"magicos-power-reboot-update-anyway":   {Action: Reboot, Update: true, OnError: GoOnError},
		"magicos-power-poweroff-update-anyway": {Action: Poweroff, Update: true, OnError: GoOnError},
		"magicos-power-logout-locked":          {Action: Logout, Locked: true},
		"magicos-power-reboot-update-locked":   {Action: Reboot, Update: true, Locked: true},
	}
	for name, r := range cases {
		if got := r.UnitName(); got != name {
			t.Errorf("%+v: name %q, want %q", r, got, name)
		}
		for _, suffix := range []string{"", ".timer", ".service"} {
			got, ok := parseUnit(name + suffix)
			if !ok || got != r {
				t.Errorf("parse %q: %+v %v, want %+v", name+suffix, got, ok, r)
			}
		}
	}
	for _, bad := range []string{"magicos-clockd.service", "magicos-power-", "magicos-power-halt.timer",
		"magicos-power-suspend-update.timer", "magicos-power-reboot-anyway", "magicos-power-reboot-update-x",
		"magicos-power-locked", "magicos-power-logout-locked-locked"} {
		if r, ok := parseUnit(bad); ok {
			t.Errorf("parse %q: %+v, want not ours", bad, r)
		}
	}
}

func TestCommands(t *testing.T) {
	got := Request{Action: Logout}.Commands("25")
	want := []Command{{Argv: []string{loginctl, "terminate-session", "25"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("logout: %+v", got)
	}

	got = Request{Action: Suspend}.Commands("")
	if !reflect.DeepEqual(got, []Command{{Argv: []string{systemctl, "suspend"}}}) {
		t.Errorf("suspend: %+v", got)
	}

	for _, onErr := range []OnError{StopOnError, GoOnError} {
		got = Request{Action: Poweroff, Update: true, OnError: onErr}.Commands("")
		if len(got) != 2 {
			t.Fatalf("update: %+v", got)
		}
		up := got[0]
		if up.Argv[0] != inhibit || !reflect.DeepEqual(up.Argv[len(up.Argv)-3:], []string{pacman, "-Syu", "--noconfirm"}) {
			t.Errorf("update command: %v", up.Argv)
		}
		if up.IgnoreFailure != (onErr == GoOnError) {
			t.Errorf("onErr %v: IgnoreFailure %v", onErr, up.IgnoreFailure)
		}
		if !reflect.DeepEqual(got[1], Command{Argv: []string{systemctl, "poweroff"}}) {
			t.Errorf("after update: %+v", got[1])
		}
	}
}

func TestCalendar(t *testing.T) {
	when := time.Date(2026, 11, 27, 0, 30, 0, 0, local)
	if got := calendar(when); got != "2026-11-26 22:30:00 UTC" {
		t.Errorf("calendar: %q", got)
	}
}

func TestPendings(t *testing.T) {
	deadline := time.Date(2026, 11, 26, 23, 30, 0, 0, time.UTC)
	us := []unitStatus{
		{Name: "magicos-power-poweroff-update.service", ActiveState: "activating"},
		{Name: "magicos-power-poweroff-update.timer", ActiveState: "active", Path: "/t1"},
		{Name: "magicos-power-suspend.timer", ActiveState: "active", Path: "/t2"},
		{Name: "magicos-power-suspend.service", ActiveState: "inactive"},
		{Name: "magicos-power-reboot-update-anyway.service", ActiveState: "failed"},
		{Name: "magicos-power-logout.timer", ActiveState: "inactive"},
		{Name: "magicos-power-weird.timer", ActiveState: "active"},
	}
	since := deadline.Add(-time.Hour)
	next := func(p dbus.ObjectPath) (time.Time, time.Time, error) {
		if p == "/t2" {
			return deadline, since, nil
		}
		return time.Time{}, time.Time{}, nil
	}
	got, err := pendings(us, next)
	if err != nil {
		t.Fatal(err)
	}
	want := []Pending{
		{Request: Request{Action: Poweroff, Update: true}, Status: Running},
		{Request: Request{Action: Suspend}, When: deadline, Since: since, Status: Waiting},
		{Request: Request{Action: Reboot, Update: true, OnError: GoOnError}, Status: Failed},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestAutosleepState(t *testing.T) {
	cases := []struct {
		file string
		once bool
		want Autosleep
	}{
		{"enabled", false, AutosleepAlways},
		{"enabled", true, AutosleepAlways},
		{"disabled", true, AutosleepOnce},
		{"disabled", false, AutosleepOff},
		{"", false, AutosleepOff}, // служба не установлена
	}
	for _, c := range cases {
		if got := autosleepState(c.file, c.once); got != c.want {
			t.Errorf("%q %v: %v, want %v", c.file, c.once, got, c.want)
		}
	}
}

// Всегда: никого нет 30 с — сон; проснулся и никто не вошёл — снова
// через 30 с; пока кто-то в системе — нет.
func TestIdleWatchAlways(t *testing.T) {
	t0 := time.Now()
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }
	w := IdleWatch{After: 30 * time.Second}
	if v := w.Check(at(0), 1, false); v != Wait {
		t.Fatal("slept with a session")
	}
	if v := w.Check(at(1), 0, false); v != Wait {
		t.Fatal("slept at once after logout")
	}
	if v := w.Check(at(31), 0, true); v != Wait {
		t.Fatal("slept while inhibited")
	}
	if v := w.Check(at(32), 0, false); v != SleepNow {
		t.Fatal("no sleep after 30 s")
	}
	if v := w.Resumed(at(33)); v != Wait {
		t.Fatal("always must keep watching")
	}
	if v := w.Check(at(40), 0, false); v != Wait {
		t.Fatal("slept again too soon after resume")
	}
	if v := w.Check(at(63), 0, false); v != SleepNow {
		t.Fatal("no second sleep after resume")
	}
	w.Check(at(64), 1, false) // вошёл
	if v := w.Check(at(120), 1, false); v != Wait {
		t.Fatal("slept with a session")
	}
}

func TestIdleWatchOnce(t *testing.T) {
	t0 := time.Now()
	at := func(s int) time.Time { return t0.Add(time.Duration(s) * time.Second) }

	w := IdleWatch{Once: true, After: 30 * time.Second}
	w.Check(at(0), 1, false) // выбрали при выходе, человек ещё в системе
	w.Check(at(1), 0, false) // вышел
	if v := w.Check(at(31), 0, false); v != SleepNow {
		t.Fatal("no sleep")
	}
	if v := w.Resumed(at(40)); v != WatchDone {
		t.Fatal("once must end after resume")
	}

	w = IdleWatch{Once: true, After: 30 * time.Second}
	w.Check(at(0), 0, false)
	if v := w.Check(at(5), 1, false); v != WatchDone {
		t.Fatal("once must end when the person is back")
	}

	w = IdleWatch{Once: true, After: 30 * time.Second}
	w.Check(at(0), 0, false)
	w.Check(at(30), 0, false)
	w.Failed() // усыпить не вышло — пробуем снова
	if v := w.Check(at(60), 0, false); v != SleepNow {
		t.Fatal("no retry after failed suspend")
	}
}

func TestParseUpdates(t *testing.T) {
	out := []byte("7zip 26.04-1 -> 26.06-1\nlinux 7.2.9-1 -> 7.2.10-1\nlinux-headers 7.2.9-1 -> 7.2.10-1\n\n")
	u := parseUpdates(out, []string{"linux-lts", "linux"})
	if u.Count != 3 || len(u.Kernels) != 1 || u.Kernels[0] != "linux" {
		t.Fatalf("%+v", u)
	}
}

func TestParseProgress(t *testing.T) {
	// Как в журнале при VerbosePkgLists: таблица пакетов, установка без
	// счёта, номера хуков с пробелом, цвета и болтовня хуков.
	lines := []string{
		":: Synchronizing package databases...",
		":: Starting full system upgrade...",
		"resolving dependencies...",
		"Package (3)   Old Version   New Version   Net Change   Download Size",
		"extra/7zip    26.04-1       26.06-1       -0,03 MiB    1,98 MiB",
		"core/linux    7.3.5-1       7.3.6-1        0,10 MiB  150,00 MiB",
		"extra/mesa    26.0-1        26.1-1         0,00 MiB   30,00 MiB",
		"",
		"Total Download Size:    182,00 MiB",
		":: Proceed with installation? [Y/n]",
		":: Retrieving packages...",
		" 7zip-26.06-1-x86_64 downloading...",
		" linux-7.3.6-1-x86_64 downloading...",
	}
	p := ParseProgress(lines)
	if p.Stage != StageDownload || p.Packages != 3 || p.Size != "182,00 MiB" || p.Got != 2 {
		t.Fatalf("download: %+v", p)
	}
	if u := p.Updates([]string{"linux-lts", "linux"}); u.Count != 3 || len(u.Kernels) != 1 || u.Kernels[0] != "linux" {
		t.Fatalf("updates: %+v", u)
	}
	lines = append(lines, "checking keyring...", ":: Running pre-transaction hooks...", "(1/1) Removing initramfs...",
		":: Processing package changes...", "upgrading 7zip...", "upgrading linux...")
	if p = ParseProgress(lines); p.Stage != StageInstall || p.Done != 2 || p.Total != 3 || p.Doing != "linux" {
		t.Fatalf("install: %+v", p)
	}
	lines = append(lines, ":: Running post-transaction hooks...", "( 3/12) Arming ConditionNeedsUpdate...",
		"\x1b[0mparallel: Warning: $HOME not set. Using /tmp.")
	p = ParseProgress(lines)
	if p.Stage != StageHooks || p.Done != 3 || p.Total != 12 || p.Doing != "arming ConditionNeedsUpdate" {
		t.Fatalf("hooks: %+v", p)
	}
	if p.Last != "( 3/12) Arming ConditionNeedsUpdate..." {
		t.Fatalf("hook chatter in last: %q", p.Last)
	}
	// Без VerbosePkgLists — список строкой.
	p = ParseProgress([]string{"Packages (2) linux-7.3.6.arch1-1  mesa-1:26.1-1"})
	if p.Packages != 2 || len(p.Names) != 2 || p.Names[0] != "linux" || p.Names[1] != "mesa" {
		t.Fatalf("short list: %+v", p)
	}
	p = ParseProgress(append(lines, "error: failed to commit transaction (conflicting files)"))
	if p.Err != "failed to commit transaction (conflicting files)" {
		t.Fatalf("%+v", p)
	}
}

func TestAutosleepStatus(t *testing.T) {
	t0 := time.Unix(1000, 0)
	w := IdleWatch{After: 30 * time.Second}
	w.Check(t0, 1, false)
	if s := NewAutosleepStatus(t0, &w, false); s.SleepAt != 0 {
		t.Fatalf("someone is in: sleep_at %d", s.SleepAt)
	}
	w.Check(t0, 0, false)
	now := t0.Add(10 * time.Second)
	s := NewAutosleepStatus(now, &w, true)
	if want := t0.Add(30 * time.Second).UnixMilli(); s.SleepAt != want || !s.Held || s.After != 30000 {
		t.Fatalf("status %+v, want sleep_at %d", s, want)
	}
	path := filepath.Join(t.TempDir(), "status.json")
	if err := WriteAutosleepStatus(path, s); err != nil {
		t.Fatal(err)
	}
	if got, ok := ReadAutosleepStatus(path, now.Add(time.Second)); !ok || got != s {
		t.Fatalf("read %+v %v", got, ok)
	}
	if _, ok := ReadAutosleepStatus(path, now.Add(10*time.Second)); ok {
		t.Fatal("stale status must not count")
	}
	if _, ok := ReadAutosleepStatus(filepath.Join(t.TempDir(), "none"), now); ok {
		t.Fatal("missing file must not count")
	}
}
