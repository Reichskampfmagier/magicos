package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func itoa(n int) string { return strconv.Itoa(n) }

// fakeLogin — поддельный logind: выдаёт блокировки сна и помнит, держат ли их.
type fakeLogin struct {
	conn *dbus.Conn
	mu   sync.Mutex
	fds  []*lockPipe
	kind string // что и как блокируют
	uid  uint32
}

// lockPipe — блокировка: конец w отдан службе, r — у «logind»; служба закрыла
// свой — r кончился.
type lockPipe struct{ r, w *os.File }

const sessionPath = dbus.ObjectPath("/org/freedesktop/login1/session/_31")

func newFakeLogin(t *testing.T, addr string) *fakeLogin {
	t.Helper()
	l := &fakeLogin{conn: busConn(t, addr), uid: uint32(os.Getuid())}
	l.conn.Export(l, login1Path, ifLogin)
	l.conn.Export(fakeSession{l}, sessionPath, "org.freedesktop.DBus.Properties")
	if r, err := l.conn.RequestName(login1, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("name: %v %v", r, err)
	}
	return l
}

func (l *fakeLogin) Inhibit(what, _, _, mode string) (dbus.UnixFD, *dbus.Error) {
	r, w, _ := os.Pipe()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fds, l.kind = append(l.fds, &lockPipe{r, w}), what+" "+mode
	return dbus.UnixFD(w.Fd()), nil
}

type fakeSession struct{ l *fakeLogin }

func (s fakeSession) Get(_, _ string) (dbus.Variant, *dbus.Error) {
	s.l.mu.Lock()
	defer s.l.mu.Unlock()
	return v(struct {
		UID  uint32
		Path dbus.ObjectPath
	}{s.l.uid, "/"}), nil
}

func (l *fakeLogin) what() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.kind
}

func (l *fakeLogin) user(id int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.uid = uint32(id)
}

func (l *fakeLogin) taken() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.fds)
}

// held — держат ли последнюю блокировку.
func (l *fakeLogin) held() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.fds) == 0 {
		return false
	}
	p := l.fds[len(l.fds)-1]
	p.w.Close() // служба свою копию уже получила
	p.r.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
	_, err := p.r.Read(make([]byte, 1))
	return !errors.Is(err, io.EOF)
}

func (l *fakeLogin) emit(path dbus.ObjectPath, name string, args ...any) {
	l.conn.Emit(path, name, args...)
}

// fakeIdle — поддельный композитор.
type fakeIdle struct {
	mu     sync.Mutex
	set    []time.Duration
	events chan bool
	done   chan struct{}
}

func newFakeIdle() *fakeIdle { return &fakeIdle{events: make(chan bool, 4), done: make(chan struct{})} }

func (f *fakeIdle) Set(d time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.set = append(f.set, d)
	return nil
}

func (f *fakeIdle) last() (d time.Duration, n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.set) == 0 {
		return -1, 0
	}
	return f.set[len(f.set)-1], len(f.set)
}
func (f *fakeIdle) Events() <-chan bool   { return f.events }
func (f *fakeIdle) Done() <-chan struct{} { return f.done }
func (f *fakeIdle) Input() bool           { return true }
func (f *fakeIdle) Close() error          { return nil }

// watchRig — служба автозакрытия на стенде: архив открыт, служба работает.
type watchRig struct {
	d     *fakeDisks
	u     udisks
	p     paths
	login *fakeLogin
	idle  *fakeIdle
	sys   *dbus.Conn
	term  chan os.Signal
	end   chan error
	free  atomic.Uint64 // места на диске
}

func testWatch(t *testing.T) *watchRig {
	t.Helper()
	const ms = time.Millisecond
	for v, d := range map[*time.Duration]time.Duration{
		&watchTick: 10 * ms, &forceRetry: 20 * ms, &forceLock: 100 * ms, &idleRetry: 20 * ms, &spaceEvery: 20 * ms, &idleOpen: 20 * ms,
		&SleepBudget: 60 * ms, &LockBudget: 60 * ms, &StopBudget: 60 * ms, &GoneBudget: 60 * ms,
	} {
		old := *v
		*v = d
		t.Cleanup(func() { *v = old })
	}
	r := &watchRig{idle: newFakeIdle(), term: make(chan os.Signal, 1), end: make(chan error, 1)}
	oldIdle, first := openIdle, true
	openIdle = func() (idleSource, error) {
		if !first {
			return nil, errors.New("no compositor")
		}
		first = false
		return r.idle, nil
	}
	t.Cleanup(func() { openIdle = oldIdle })
	r.d, r.u, r.p = testDisks(t)
	r.free.Store(1 << 50)
	freeSpace = func(string) (uint64, error) { return r.free.Load(), nil }
	r.login = newFakeLogin(t, r.d.addr)
	r.d.attach(t, r.p.Archive(), "mounted")
	linkMount(r.p, r.d.mount)
	said.reset()
	r.sys = busConn(t, r.d.addr)
	go func() { r.end <- newWatcher(r.p, r.sys).run(r.term) }()
	t.Cleanup(func() {
		r.sys.Close() // без шины служба выходит
		r.ends(t)
	})
	eventually(t, "watch runs", func() bool { _, n := r.idle.last(); return n > 0 && r.login.taken() > 0 })
	return r
}

// ends ждёт, что служба вышла, и возвращает её ошибку.
func (r *watchRig) ends(t *testing.T) error {
	t.Helper()
	select {
	case err := <-r.end:
		r.end <- err // и для уборки
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("watch still runs")
		return nil
	}
}

func (r *watchRig) closed(t *testing.T) {
	t.Helper()
	if r.d.count() != 0 {
		t.Errorf("archive still open (%s)", r.d.calls())
	}
	if where, _ := os.Readlink(r.p.MountLink()); where != NoMount {
		t.Errorf("mnt leads to %q", where)
	}
}

// still — прошло немного времени, а архив открыт и служба работает.
func (r *watchRig) still(t *testing.T, why string) {
	t.Helper()
	time.Sleep(150 * time.Millisecond)
	if r.d.count() == 0 || len(r.end) > 0 {
		t.Fatalf("closed: %s", why)
	}
}

// Сон и выключение: служба держит блокировку, закрывает архив — и только тогда
// отпускает.
func TestWatchSleep(t *testing.T) {
	for _, signal := range []string{"PrepareForSleep", "PrepareForShutdown"} {
		r := testWatch(t)
		if what := r.login.what(); what != "sleep:shutdown delay" || !r.login.held() {
			t.Fatalf("inhibitor %q, held %v", what, r.login.held())
		}
		var heldWhileClosing atomic.Bool
		r.d.set(func() { r.d.onUnmount = func() { heldWhileClosing.Store(r.login.held()) } })
		r.login.emit(login1Path, ifLogin+"."+signal, true)
		if err := r.ends(t); err != nil {
			t.Fatalf("%s: %v", signal, err)
		}
		r.closed(t)
		if !heldWhileClosing.Load() || r.login.held() {
			t.Errorf("%s: inhibitor held while closing %v, after %v", signal, heldWhileClosing.Load(), r.login.held())
		}
	}
}

// Закрыть перед сном не вышло: блокировка отпущена, об этом сказано, а после
// сна служба пробует ещё раз.
func TestWatchSleepFails(t *testing.T) {
	r := testWatch(t)
	r.d.set(func() { r.d.unmountErr = failedErr("target is busy") })
	r.login.emit(login1Path, ifLogin+".PrepareForSleep", true)
	eventually(t, "inhibitor released", func() bool { return !r.login.held() })
	st, running := watchInfo(r.p)
	if !running || st.Failed != "sleep" {
		t.Errorf("state %+v, running %v", st, running)
	}
	eventually(t, "said", func() bool { return said.has("still open after sleep") })
	if sn := look(r.u, r.p); sn.failed != "sleep" {
		t.Errorf("window does not know: %q", sn.failed)
	}
	r.d.set(func() { r.d.unmountErr = nil })
	r.login.emit(login1Path, ifLogin+".PrepareForSleep", false)
	if err := r.ends(t); err != nil {
		t.Fatal(err)
	}
	r.closed(t)
}

// Сигнал сна от постороннего процесса и блокировка чужой сессии — не повод
// закрывать; блокировка своей — повод.
func TestWatchForeignSignals(t *testing.T) {
	r := testWatch(t)
	forger := busConn(t, r.d.addr)
	forger.Emit(login1Path, ifLogin+".PrepareForSleep", true)
	forger.Emit(sessionPath, ifLoginSession+".Lock")
	r.still(t, "a forged signal")
	r.login.user(os.Getuid() + 1)
	r.login.emit(sessionPath, ifLoginSession+".Lock")
	r.still(t, "someone else's session was locked")
	r.login.user(os.Getuid())
	r.login.emit(sessionPath, ifLoginSession+".Lock")
	if err := r.ends(t); err != nil {
		t.Fatal(err)
	}
	r.closed(t)
}

// Простой: файлы заняты — программу не трогаем, архив остаётся открытым, и окно
// об этом знает; отпустили — закрывается. Начался ввод — отметка снята.
func TestWatchIdle(t *testing.T) {
	r := testWatch(t)
	if d, _ := r.idle.last(); d != DefaultIdle*time.Minute {
		t.Errorf("idle after %v", d)
	}
	c := exec.Command("sleep", "60")
	c.Dir = r.d.mount
	c.Start()
	defer func() { c.Process.Kill(); c.Wait() }()
	r.idle.events <- true
	eventually(t, "waiting", func() bool { st, _ := watchInfo(r.p); return st.IdleWait })
	r.still(t, "files in use")
	if c.Process.Signal(syscall.Signal(0)) != nil {
		t.Fatal("holder was killed")
	}
	r.idle.events <- false
	eventually(t, "not waiting", func() bool { st, _ := watchInfo(r.p); return !st.IdleWait })
	c.Process.Kill()
	c.Wait()
	r.still(t, "no idle any more")
	r.idle.events <- true
	if err := r.ends(t); err != nil {
		t.Fatal(err)
	}
	r.closed(t)
}

// Сменили настройку — служба подхватывает её сама.
func TestWatchConf(t *testing.T) {
	r := testWatch(t)
	saveConf(r.p, conf{IdleOff: true})
	eventually(t, "off", func() bool { d, _ := r.idle.last(); return d == 0 })
	saveConf(r.p, conf{IdleMin: 3})
	eventually(t, "3 minutes", func() bool { d, _ := r.idle.last(); return d == 3*time.Minute })
}

// Конец сеанса: держателям — сигнал, архив закрывается.
func TestWatchSessionEnd(t *testing.T) {
	r := testWatch(t)
	c := exec.Command("sleep", "60")
	c.Dir = r.d.mount
	c.Start()
	gone := make(chan struct{})
	go func() { c.Wait(); close(gone) }()
	r.term <- syscall.SIGTERM
	if err := r.ends(t); err != nil {
		t.Fatal(err)
	}
	r.closed(t)
	select {
	case <-gone:
	case <-time.After(time.Second):
		c.Process.Kill()
		t.Error("holder survived")
	}
	if _, who := lastAlarm(r.p); who != alarmForce {
		t.Errorf("alarm %q: windows would keep passwords on screen", who)
	}
}

// Композитор пропал — закрыть. Файл архива удалён — не закрывать никогда: в
// нём последняя копия данных.
func TestWatchCompositorGone(t *testing.T) {
	r := testWatch(t)
	close(r.idle.done)
	if err := r.ends(t); err != nil {
		t.Fatal(err)
	}
	r.closed(t)
}

func TestWatchDeletedArchive(t *testing.T) {
	r := testWatch(t)
	os.Remove(r.p.Archive())
	eventually(t, "warned", func() bool { return said.has("archive file was deleted") })
	r.idle.events <- true
	r.still(t, "idle, but the file is gone")
	r.login.emit(login1Path, ifLogin+".PrepareForSleep", true)
	eventually(t, "inhibitor released", func() bool { return !r.login.held() })
	r.still(t, "sleep, but the file is gone")
	if strings.Contains(r.d.calls(), "unmount") {
		t.Errorf("touched: %s", r.d.calls())
	}
}

// logind перезапустили: прошлая блокировка пропала вместе с ним — взять новую.
func TestWatchLoginRestart(t *testing.T) {
	r := testWatch(t)
	r.login.conn.ReleaseName(login1)
	next := newFakeLogin(t, r.d.addr)
	eventually(t, "new inhibitor", func() bool { return next.taken() == 1 })
	next.emit(login1Path, ifLogin+".PrepareForSleep", true)
	if err := r.ends(t); err != nil {
		t.Fatal(err)
	}
	r.closed(t)
}

// Шина пропала — ошибка (systemd поднимет службу снова), а не бег по кругу.
func TestWatchBusLost(t *testing.T) {
	r := testWatch(t)
	r.sys.Close()
	if err := r.ends(t); err == nil {
		t.Error("no error")
	}
}

// Служба одна; закрывать нечего — выходит сразу; закрыли снаружи — тоже.
func TestWatchLeaves(t *testing.T) {
	r := testWatch(t)
	if err := newWatcher(r.p, busConn(t, r.d.addr)).run(make(chan os.Signal)); err != nil {
		t.Errorf("second instance: %v", err)
	}
	if _, running := watchInfo(r.p); !running {
		t.Error("first instance lost its lock")
	}
	linkMount(r.p, "/run/media/old")
	s, _ := r.u.find(r.p.Archive())
	if err := r.u.shutdown(s.Loop); err != nil {
		t.Fatal(err)
	}
	if err := r.ends(t); err != nil {
		t.Fatal(err)
	}
	r.closed(t)
	if err := newWatcher(r.p, busConn(t, r.d.addr)).run(make(chan os.Signal)); err != nil {
		t.Errorf("nothing to watch: %v", err)
	}
}

// Место кончается — предупреждение один раз на каждый порог.
func TestWatchSpace(t *testing.T) {
	r := testWatch(t)
	r.free.Store(MinFree - 1)
	eventually(t, "low", func() bool { return said.has("low space") })
	said.reset()
	time.Sleep(100 * time.Millisecond)
	if said.has("space") {
		t.Error("said twice")
	}
	r.free.Store(CritFree - 1)
	eventually(t, "critical", func() bool { return said.has("almost no space") })
}
