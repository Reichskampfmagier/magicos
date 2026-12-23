package main

import (
	"errors"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Тесты не трогают настоящий сеанс: службы, sway, уведомления и системную
// шину им подменяют. Что просили — в said.

type recorder struct {
	mu  sync.Mutex
	all []string
}

func (r *recorder) add(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.all = append(r.all, s)
}

func (r *recorder) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.all = nil
}

func (r *recorder) has(part string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.all {
		if strings.Contains(s, part) {
			return true
		}
	}
	return false
}

var (
	said     recorder // notify и swaymsg
	services recorder // systemctl
)

// hideEnv — запустить тест ещё раз не ради тестов, а программой, которая
// прячет, что у неё открыто, как KeePassXC (hide).
const hideEnv = "ARKANCRYPT_TEST_HIDE"

// listenEnv — …или программой, которая ждёт соединений в файле с этим именем.
const listenEnv = "ARKANCRYPT_TEST_LISTEN"

func TestMain(m *testing.M) {
	if os.Getenv(hideEnv) != "" {
		unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0)
		os.Stdout.WriteString("ready\n")
		time.Sleep(time.Minute)
		return
	}
	if path := os.Getenv(listenEnv); path != "" {
		if l, err := net.Listen("unix", path); err == nil {
			defer l.Close()
			os.Stdout.WriteString("ready\n")
			time.Sleep(time.Minute)
		}
		return
	}
	for k, v := range map[string]string{
		"WAYLAND_DISPLAY": "", "WAYLAND_SOCKET": "", "SWAYSOCK": "",
		"DBUS_SYSTEM_BUS_ADDRESS":  "unix:path=/nonexistent/bus",
		"DBUS_SESSION_BUS_ADDRESS": "unix:path=/nonexistent/bus",
	} {
		os.Setenv(k, v)
	}
	systemctl = func(args ...string) error { services.add(strings.Join(args, " ")); return nil }
	notify = func(text string) { said.add(text) }
	swaymsg = func(cmd string) { said.add(cmd) }
	openIdle = func() (idleSource, error) { return nil, errors.New("no compositor") }
	loopFile = func(string) string { return "" } // /dev/loop0 стенда — не настоящий loop0
	suspects = func(time.Time) []holder { return nil }
	pinned = func([]string) []holder { return nil }
	unfuse = func(point string) { said.add("unfuse " + point) }
	os.Exit(m.Run())
}
