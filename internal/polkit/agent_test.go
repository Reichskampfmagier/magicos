package polkit

import (
	"bufio"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
)

// fakeHelper — сокет по протоколу polkit-agent-helper-1: имя, cookie, на
// запрос — пароль; good — верный пароль.
func fakeHelper(t *testing.T, good string) (got chan string) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "helper.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	old := HelperSocket
	HelperSocket = sock
	t.Cleanup(func() { HelperSocket = old })
	got = make(chan string, 8)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			r := bufio.NewReader(c)
			name, _ := r.ReadString('\n')
			cookie, _ := r.ReadString('\n')
			got <- strings.TrimSpace(name) + "|" + strings.TrimSpace(cookie)
			c.Write([]byte("PAM_TEXT_INFO hello\nPAM_PROMPT_ECHO_OFF Password: \n"))
			pass, _ := r.ReadString('\n')
			if strings.TrimSuffix(pass, "\n") == good {
				c.Write([]byte("SUCCESS\n"))
			} else {
				c.Write([]byte("PAM_ERROR_MSG Authentication failure\nFAILURE\n"))
			}
			c.Close()
		}
	}()
	return got
}

func TestCheckPassword(t *testing.T) {
	got := fakeHelper(t, "s3cret")
	pass := []byte("s3cret")
	if err := CheckPassword("alice", "cookie-1", pass); err != nil {
		t.Fatal(err)
	}
	if g := <-got; g != "alice|cookie-1" {
		t.Fatalf("helper got %q", g)
	}
	if err := CheckPassword("alice", "cookie-1", []byte("nope")); err != ErrWrongPassword {
		t.Fatalf("wrong password: %v", err)
	}
	HelperSocket = "/nonexistent/socket"
	if err := CheckPassword("alice", "c", []byte("x")); err == nil {
		t.Fatal("no socket must be an error")
	}
}

func TestPickUser(t *testing.T) {
	me, _ := user.Current()
	uid, _ := strconv.ParseUint(me.Uid, 10, 32)
	gid, _ := strconv.ParseUint(me.Gid, 10, 32)
	u := func(id uint64) Identity {
		return Identity{"unix-user", map[string]dbus.Variant{"uid": dbus.MakeVariant(uint32(id))}}
	}
	g := func(id uint64) Identity {
		return Identity{"unix-group", map[string]dbus.Variant{"gid": dbus.MakeVariant(uint32(id))}}
	}
	for _, c := range []struct {
		ids  []Identity
		want string
	}{
		{[]Identity{u(0), u(uid)}, me.Username}, // мы среди них — свой пароль
		{[]Identity{g(gid)}, me.Username},       // наша группа (wheel)
		{[]Identity{u(0)}, "root"},              // только root — его пароль
	} {
		if got, ok := PickUser(c.ids); !ok || got != c.want {
			t.Errorf("%v: %q %v, want %q", c.ids, got, ok, c.want)
		}
	}
	if _, ok := PickUser(nil); ok {
		t.Error("nobody to authenticate as")
	}
}

func TestSubject(t *testing.T) {
	s, err := Subject()
	if err != nil {
		t.Fatal(err)
	}
	d := s.(struct {
		Kind    string
		Details map[string]dbus.Variant
	}).Details
	if d["pid"].Value().(uint32) != uint32(os.Getpid()) || d["start-time"].Value().(uint64) == 0 {
		t.Fatalf("%v", d)
	}
}
