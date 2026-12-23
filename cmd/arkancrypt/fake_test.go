package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// Стенд для тестов: своя шина D-Bus (dbus-daemon в папке теста) и на ней
// поддельные udisks2 и logind. Настоящих udisks2, архива, loop-устройств и
// монтирования тесты не касаются. Нет dbus-daemon — такие тесты
// пропускаются.

const busConfig = `<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <listen>unix:path=%s</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*"/>
    <allow receive_sender="*"/>
    <allow own="*"/>
  </policy>
</busconfig>
`

// testBus запускает шину и возвращает её адрес.
func testBus(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("no dbus-daemon")
	}
	dir, err := os.MkdirTemp("", "arkbus") // путь сокета — не длиннее 107 знаков
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	conf := filepath.Join(dir, "bus.conf")
	os.WriteFile(conf, fmt.Appendf(nil, busConfig, filepath.Join(dir, "bus")), 0o600)
	cmd := exec.Command(bin, "--config-file="+conf, "--nofork", "--nopidfile", "--print-address=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	addr, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(addr)
}

func busConn(t *testing.T, addr string) *dbus.Conn {
	t.Helper()
	c, err := dbus.Connect(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// fakeDisks — поддельный udisks2: помнит loop-устройства, «расшифровывает»
// паролем pass, «монтирует» в папку mount. Поля-ошибки — что ответить
// вместо работы. log — что вызывали, по порядку.
type fakeDisks struct {
	conn *dbus.Conn
	addr string // шина

	mu      sync.Mutex
	n       int
	loops   map[dbus.ObjectPath]*fakeLoop
	pass    string
	mount   string
	uid     uint32
	log     []string
	noIface int // столько первых вызовов Encrypted — «нет такого интерфейса»

	unlockErr, mountErr, unmountErr, lockErr, formatErr, setupErr, propErr *dbus.Error
	onUnmount                                                              func() // перед ответом Unmount
	onUnlock, onLock                                                       func()
	deny                                                                   func(l *fakeLoop) *dbus.Error // не дать отмонтировать это
	sticky                                                                 bool                          // Delete отвечает «готово», а loop остаётся
	dev                                                                    string                        // имя расшифрованного устройства в списках монтирования
}

type fakeLoop struct {
	d      *fakeDisks
	path   dbus.ObjectPath
	file   *os.File
	clear  dbus.ObjectPath // "" — заперто
	mounts []string
}

const blockDevs = "/org/freedesktop/UDisks2/block_devices/"

func newFakeDisks(t *testing.T, addr string) *fakeDisks {
	t.Helper()
	d := &fakeDisks{conn: busConn(t, addr), addr: addr, loops: map[dbus.ObjectPath]*fakeLoop{}, pass: "pass",
		mount: t.TempDir(), uid: uint32(os.Getuid())}
	d.conn.Export(fakeObjects{d}, "/org/freedesktop/UDisks2", "org.freedesktop.DBus.ObjectManager")
	d.conn.Export(fakeManager{d}, udisksManager, ifManager)
	if r, err := d.conn.RequestName(udisksDest, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("name: %v %v", r, err)
	}
	t.Cleanup(func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, l := range d.loops {
			l.file.Close()
		}
	})
	return d
}

func (d *fakeDisks) note(s string) { d.log = append(d.log, s) }

func (d *fakeDisks) calls() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return strings.Join(d.log, " ")
}

func (d *fakeDisks) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.loops)
}

// attach — подключить файл как loop; how — "loop", "unlocked" или "mounted".
func (d *fakeDisks) attach(t *testing.T, file, how string) *fakeLoop {
	t.Helper()
	f, err := os.OpenFile(file, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	l := d.add(f)
	if how != "loop" {
		l.unlock()
	}
	if how == "mounted" {
		l.mounts = []string{d.mount}
	}
	return l
}

func (d *fakeDisks) add(f *os.File) *fakeLoop {
	l := &fakeLoop{d: d, path: dbus.ObjectPath(fmt.Sprintf("%sloop%d", blockDevs, d.n)), file: f}
	d.n++
	d.loops[l.path] = l
	d.conn.Export(l, l.path, ifLoop)
	d.conn.Export(fakeCrypt{l}, l.path, ifEncrypted)
	d.conn.Export(fakeBlock{l}, l.path, ifBlock)
	d.conn.Export(fakeProps{l}, l.path, "org.freedesktop.DBus.Properties")
	return l
}

func (l *fakeLoop) unlock() {
	l.clear = dbus.ObjectPath(strings.Replace(string(l.path), "loop", "dm_2d", 1))
	l.d.conn.Export(fakeFS{l}, l.clear, ifFS)
	l.d.conn.Export(fakeProps{l}, l.clear, "org.freedesktop.DBus.Properties")
}

func (l *fakeLoop) backing() []byte {
	p, _ := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", l.file.Fd()))
	return cstr(p)
}

func (l *fakeLoop) mountPoints() [][]byte {
	raw := [][]byte{}
	for _, m := range l.mounts {
		raw = append(raw, cstr(m))
	}
	return raw
}

type (
	fakeObjects struct{ d *fakeDisks }
	fakeManager struct{ d *fakeDisks }
	fakeCrypt   struct{ l *fakeLoop }
	fakeBlock   struct{ l *fakeLoop }
	fakeFS      struct{ l *fakeLoop }
	fakeProps   struct{ l *fakeLoop }
)

func (o fakeObjects) GetManagedObjects() (managed, *dbus.Error) {
	o.d.mu.Lock()
	defer o.d.mu.Unlock()
	out := managed{}
	for p, l := range o.d.loops {
		out[p] = map[string]map[string]dbus.Variant{
			ifLoop:  {"BackingFile": v(l.backing()), "SetupByUID": v(o.d.uid)},
			ifBlock: {"Device": v(cstr("/dev/" + filepath.Base(string(p))))},
		}
		if l.clear != "" {
			out[l.clear] = map[string]map[string]dbus.Variant{
				ifBlock: {"CryptoBackingDevice": v(p), "IdUUID": v("u-u-i-d"), "Device": v(cstr(o.d.dev))},
				ifFS:    {"MountPoints": v(l.mountPoints())},
			}
		}
	}
	return out, nil
}

func (m fakeManager) LoopSetup(fd dbus.UnixFD, _ opts) (dbus.ObjectPath, *dbus.Error) {
	m.d.mu.Lock()
	defer m.d.mu.Unlock()
	m.d.note("setup")
	f := os.NewFile(uintptr(fd), "backing")
	if m.d.setupErr != nil {
		f.Close()
		return "/", m.d.setupErr
	}
	return m.d.add(f).path, nil
}

func (l *fakeLoop) Delete(_ opts) *dbus.Error {
	l.d.mu.Lock()
	defer l.d.mu.Unlock()
	l.d.note("delete")
	if l.clear != "" {
		return failedErr("busy loop")
	}
	if l.d.sticky {
		return nil
	}
	l.file.Close()
	delete(l.d.loops, l.path)
	for _, i := range []string{ifLoop, ifEncrypted, ifBlock, "org.freedesktop.DBus.Properties"} {
		l.d.conn.Export(nil, l.path, i)
	}
	return nil
}

func (c fakeCrypt) Unlock(_ string, o opts) (dbus.ObjectPath, *dbus.Error) {
	d := c.l.d
	d.mu.Lock()
	hook := d.onUnlock
	d.mu.Unlock()
	if hook != nil {
		hook()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.noIface > 0 {
		d.noIface--
		return "/", &dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownMethod", Body: []any{"no such interface"}}
	}
	d.note("unlock")
	if d.unlockErr != nil {
		return "/", d.unlockErr
	}
	secret, _ := o["keyfile_contents"].Value().([]byte)
	if string(secret) != d.pass {
		return "/", failedErr("Error unlocking /dev/loop0: Failed to activate device: Incorrect passphrase.")
	}
	c.l.unlock()
	return c.l.clear, nil
}

func (c fakeCrypt) Lock(_ opts) *dbus.Error {
	d := c.l.d
	d.mu.Lock()
	hook := d.onLock
	d.mu.Unlock()
	if hook != nil {
		hook()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.note("lock")
	if d.lockErr != nil {
		return d.lockErr
	}
	if c.l.clear != "" {
		d.conn.Export(nil, c.l.clear, ifFS)
		d.conn.Export(nil, c.l.clear, "org.freedesktop.DBus.Properties")
	}
	c.l.clear = ""
	return nil
}

func (b fakeBlock) Format(kind string, o opts) *dbus.Error {
	d := b.l.d
	d.mu.Lock()
	defer d.mu.Unlock()
	d.note("format")
	if d.formatErr != nil {
		return d.formatErr
	}
	pass, _ := o["encrypt.passphrase"].Value().([]byte)
	d.pass = string(pass)
	b.l.file.WriteAt([]byte("LUKS\xba\xbe\x00\x02"), 0) // похоже на заголовок LUKS2
	b.l.unlock()
	return nil
}

func (f fakeFS) Mount(_ opts) (string, *dbus.Error) {
	d := f.l.d
	d.mu.Lock()
	defer d.mu.Unlock()
	d.note("mount")
	if d.mountErr != nil {
		return "", d.mountErr
	}
	f.l.mounts = append(f.l.mounts, d.mount)
	return d.mount, nil
}

func (f fakeFS) Unmount(_ opts) *dbus.Error {
	d := f.l.d
	d.mu.Lock()
	hook := d.onUnmount
	d.mu.Unlock()
	if hook != nil {
		hook()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.note("unmount")
	if d.unmountErr != nil {
		return d.unmountErr
	}
	if d.deny != nil {
		if err := d.deny(f.l); err != nil {
			return err
		}
	}
	if len(f.l.mounts) == 0 {
		return &dbus.Error{Name: udisksErr + "NotMounted", Body: []any{"not mounted"}}
	}
	f.l.mounts = f.l.mounts[1:]
	return nil
}

func (p fakeProps) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	p.l.d.mu.Lock()
	defer p.l.d.mu.Unlock()
	if p.l.d.propErr != nil {
		return v(""), p.l.d.propErr
	}
	switch name {
	case "CleartextDevice":
		if p.l.clear == "" {
			return v(dbus.ObjectPath("/")), nil
		}
		return v(p.l.clear), nil
	case "MountPoints":
		return v(p.l.mountPoints()), nil
	}
	return v(""), &dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownProperty", Body: []any{name}}
}

func failedErr(text string) *dbus.Error {
	return &dbus.Error{Name: udisksErr + "Failed", Body: []any{text}}
}

func busyErr() *dbus.Error {
	return &dbus.Error{Name: udisksErr + "DeviceBusy", Body: []any{"target is busy"}}
}

// testDisks — поддельный udisks2, пути и файл архива (не настоящий LUKS).
func testDisks(t *testing.T) (*fakeDisks, udisks, paths) {
	t.Helper()
	addr := testBus(t)
	d := newFakeDisks(t, addr)
	p := testPaths(t)
	os.MkdirAll(p.Home, 0o700)
	os.MkdirAll(p.Data, 0o700)
	if err := os.WriteFile(p.Archive(), append([]byte("LUKS\xba\xbe\x00\x02"), bytes.Repeat([]byte("x"), 4096)...), 0o600); err != nil {
		t.Fatal(err)
	}
	old := freeSpace
	freeSpace = func(string) (uint64, error) { return 1 << 50, nil }
	t.Cleanup(func() { freeSpace = old })
	return d, udisks{busConn(t, addr)}, p
}

// set — поменять поведение поддельного udisks2.
func (d *fakeDisks) set(change func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	change()
}

// quick — ждать устройств и подтверждений не дольше d.
func quick(t *testing.T, d time.Duration) {
	t.Helper()
	g, r, b := GoneAfter, ReadyWait, BusyWait
	GoneAfter, ReadyWait, BusyWait = d, d, d
	t.Cleanup(func() { GoneAfter, ReadyWait, BusyWait = g, r, b })
}

// eventually ждёт, пока ok не станет правдой.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never: %s", what)
}
