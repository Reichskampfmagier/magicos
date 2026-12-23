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

// Ответ на запрос, которого уже нет (polkitd передумал, окно закрывается),
// не ждёт вечно, а пароль затирается; живой запрос отвечает итогом.
func TestRequestDone(t *testing.T) {
	gone := Request{Reply: make(chan []byte), Result: make(chan error, 1), Done: make(chan struct{})}
	close(gone.Done)
	pass := []byte("s3cret")
	if err := gone.Answer(pass); err != ErrCanceled {
		t.Errorf("answer to a finished request: %v", err)
	}
	if string(pass) != "\x00\x00\x00\x00\x00\x00" {
		t.Errorf("password left in memory: %q", pass)
	}
	gone.Cancel()

	live := Request{Reply: make(chan []byte), Result: make(chan error, 1), Done: make(chan struct{})}
	go func() {
		<-live.Reply
		live.Result <- ErrWrongPassword
		if p := <-live.Reply; p != nil {
			t.Errorf("cancel sent %q", p)
		}
		close(live.Done)
	}()
	if err := live.Answer([]byte("x")); err != ErrWrongPassword {
		t.Errorf("answer: %v", err)
	}
	live.Cancel()
	<-live.Done

	// Итог и конец запроса — в один миг: итог не теряется.
	for range 100 {
		both := Request{Reply: make(chan []byte), Result: make(chan error, 1), Done: make(chan struct{})}
		go func() { <-both.Reply; both.Result <- nil; close(both.Done) }()
		if err := both.Answer([]byte("x")); err != nil {
			t.Fatalf("result lost: %v", err)
		}
	}
}

// Stop: запрос, который ждёт пароля, получает отказ, как и новые.
func TestStop(t *testing.T) {
	a := &Agent{actions: map[string]bool{}, requests: make(chan Request), canceled: map[string]chan struct{}{}, stop: make(chan struct{})}
	a.Stop()
	a.Stop() // повторно — ничего
	select {
	case <-a.stop:
	default:
		t.Error("not stopped")
	}
}
