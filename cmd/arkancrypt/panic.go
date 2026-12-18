package main

import (
	"bufio"
	"bytes"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"

	"magicos/internal/theme"
)

// Тревожная кнопка (ctrl+win+a, arkancrypt panic):
//  1. файлы никто не держит — архив закрывается сразу, без вопроса;
//  2. держат — окно arkancrypt с экраном тревоги: состояние с вопросом
//     «kill?», под линией — кто держит файлы;
//  3. второе нажатие не раньше чем через PanicGap — держателям SIGTERM,
//     через TermWait оставшимся SIGKILL, архив закрывается;
//  4. Enter на вопросе — то же, но SIGKILL сразу; любая другая клавиша —
//     отмена.
//
// Окно, которое открыла тревожная кнопка, при отмене закрывается, а
// закрыв архив, секунду показывает sealed и закрывается само. Если окно
// уже было открыто, оно после этого возвращается к обычному виду.
//
// Второй вызов arkancrypt panic — новый процесс: он находит открытое окно
// через сокет и передаёт нажатие ему, правило PanicGap проверяет окно.
// Убиваются только свои процессы, держащие файлы архива (holders), —
// других процесс не видит и не может убить.

const (
	PanicGap = 1500 * time.Millisecond // второе нажатие — не раньше
	TermWait = time.Second             // после SIGTERM — до SIGKILL
	GoneWait = time.Second             // после SIGKILL — ждём, пока процессы уйдут
)

func (p paths) PanicSock() string { return filepath.Join(p.Runtime, "panic.sock") }

type (
	panicMsg    struct{ popped bool } // нажали тревожную кнопку; popped — окно открыто ради неё
	panicAskMsg struct{ s snapshot }  // держатели есть — вопрос «kill?»
	closeMsg    struct{}              // пора закрыть окно (closeLater)
)

// listenPanic — окно слушает нажатия тревожной кнопки. Если уже слушает
// другое окно — nil: нажатия идут ему.
func listenPanic(p paths) net.Listener {
	if os.MkdirAll(p.Runtime, 0o700) != nil {
		return nil
	}
	path := p.PanicSock()
	if c, err := net.Dial("unix", path); err == nil {
		c.Close()
		return nil
	}
	os.Remove(path) // остался от окна, которое не закрылось как следует
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil
	}
	return l
}

// servePanic передаёт окну каждое нажатие, пришедшее в сокет.
func servePanic(l net.Listener, prog *tea.Program) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		line, _ := bufio.NewReader(c).ReadString('\n')
		c.Close()
		switch line {
		case "panic\n":
			prog.Send(panicMsg{})
		case "popped\n":
			prog.Send(panicMsg{popped: true})
		}
	}
}

// sendPanic — передать нажатие открытому окну; false — окна нет.
func sendPanic(p paths) bool { return sendLine(p, "panic\n") }

// sendLine — строка в сокет окна; false — окна нет.
func sendLine(p paths, line string) bool {
	c, err := net.DialTimeout("unix", p.PanicSock(), time.Second)
	if err != nil {
		return false
	}
	defer c.Close()
	_, err = c.Write([]byte(line))
	return err == nil
}

// runPanic — arkancrypt panic.
func runPanic(p paths) {
	if sendPanic(p) {
		return // окно открыто — решает оно
	}
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		fail(err)
	}
	defer conn.Close()
	u := udisks{conn}
	s, err := u.find(p.Archive())
	if err != nil {
		fail(err)
	}
	if s.Stage == stClosed {
		return // закрыт — делать нечего
	}
	if s.Stage != stMounted || len(holders(s.Mount)) == 0 {
		// Никто не держит — закрыть сразу.
		lock, err := lockState(p, "closing")
		if err == nil {
			_, err = u.close(p)
			lock.Close()
		}
		if err == nil {
			return
		}
		// Не вышло (заняли в этот миг, держит чужой процесс) — окно скажет почему.
	}
	if err := popPanic(p); err != nil {
		fail(err)
	}
}

// popPanic открывает окно arkancrypt и передаёт ему нажатие.
func popPanic(p paths) error {
	exec.Command("systemctl", "--user", "reset-failed", WindowUnit).Run()
	if err := exec.Command("systemctl", "--user", "start", WindowUnit).Run(); err != nil {
		return err
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if sendLine(p, "popped\n") {
			return nil
		}
	}
	return errors.New("window did not start")
}

// panicFirst — первое нажатие в окне: никто не держит — закрыть, держат —
// вопрос «kill?».
func panicFirst(u udisks, p paths) tea.Msg {
	lock, err := lockState(p, "closing")
	if err != nil {
		return doneMsg{closing: true, err: err}
	}
	defer lock.Close()
	s, err := u.find(p.Archive())
	if err != nil {
		return doneMsg{closing: true, s: s, err: err}
	}
	if s.Stage == stMounted {
		if hs := holders(s.Mount); len(hs) > 0 {
			sn := look(u, p)
			sn.holders = hs
			return panicAskMsg{sn}
		}
	}
	msg := doneMsg{closing: true}
	msg.s, msg.err = u.close(p)
	if errors.Is(msg.err, errBusy) {
		msg.holders = holders(msg.s.Mount)
	}
	return msg
}

// killAndClose — убить держателей и закрыть архив. soft — сначала SIGTERM
// и TermWait на то, чтобы выйти самим.
func killAndClose(u udisks, p paths, soft bool) tea.Msg {
	lock, err := lockState(p, "closing")
	if err != nil {
		return doneMsg{closing: true, err: err}
	}
	defer lock.Close()
	s, err := u.find(p.Archive())
	if err != nil {
		return doneMsg{closing: true, s: s, err: err}
	}
	if s.Stage == stMounted {
		if soft {
			signalHolders(s.Mount, unix.SIGTERM)
			waitGone(s.Mount, TermWait)
		}
		signalHolders(s.Mount, unix.SIGKILL)
		waitGone(s.Mount, GoneWait)
	}
	msg := doneMsg{closing: true}
	msg.s, msg.err = u.close(p)
	if errors.Is(msg.err, errBusy) {
		msg.holders = holders(msg.s.Mount)
	}
	return msg
}

// signalHolders — сигнал тем, кто держит файлы под mount прямо сейчас:
// список читается заново перед сигналом.
// Свои предки (оболочка, из которой запущено окно, kitty) не трогаются:
// вместе с ними умерло бы и окно посреди закрытия. Если такой предок держит
// файлы, закрытие скажет «files in use».
func signalHolders(mount string, sig unix.Signal) {
	mine := ancestors("/proc", os.Getpid())
	for _, h := range holders(mount) {
		if !mine[h.PID] {
			unix.Kill(h.PID, sig)
		}
	}
}

// ancestors — родитель, его родитель и так далее до init.
func ancestors(proc string, pid int) map[int]bool {
	res := map[int]bool{}
	for pid > 1 && !res[pid] {
		res[pid] = true
		b, err := os.ReadFile(filepath.Join(proc, strconv.Itoa(pid), "stat"))
		if err != nil {
			break
		}
		// pid (comm) state ppid …: имя может содержать скобки — берём после последней.
		f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
		if len(f) < 2 {
			break
		}
		pid, _ = strconv.Atoi(f[1])
	}
	return res
}

// waitGone ждёт, пока держателей не останется, но не дольше d.
func waitGone(mount string, d time.Duration) {
	for deadline := time.Now().Add(d); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if len(holders(mount)) == 0 {
			return
		}
	}
}

// CloseAfter — сколько окно, открытое тревожной кнопкой, показывает sealed.
const CloseAfter = time.Second

func closeLater() tea.Cmd {
	return tea.Tick(CloseAfter, func(time.Time) tea.Msg { return closeMsg{} })
}

// panicKey — клавиша на экране тревоги: Enter — убить сразу (SIGKILL) и
// закрыть, любая другая — отмена. Модификаторы не в счёт: повторная
// ctrl+win+a сначала присылает окну нажатие ctrl.
func (m model) panicKey(msg tea.KeyPressMsg, k string) (tea.Model, tea.Cmd) {
	if msg.Code >= tea.KeyLeftShift && msg.Code <= tea.KeyIsoLevel5Shift {
		return m, nil
	}
	if k == "enter" && m.snap.s.Stage == stMounted {
		return m.kill(false)
	}
	m.panicAt, m.panicView, m.status = time.Time{}, false, ""
	if m.panicPopped {
		return m.exit()
	}
	return m, nil
}

// panicRows — экран тревоги: состояние, под ним линия шириной w, под ней —
// кто держит файлы, n строк вместе с линией и состоянием.
func (m model) panicRows(st theme.Styles, w, n int) []string {
	out := []string{m.statusLine(st, w), sepLine(st, w)}
	return append(out, m.holderLines(st, max(n-len(out), 1))...)
}

// PanicMark — метка sway у окна, пока в нём экран тревожной кнопки. По ней
// окошко ArkanStatus (quickshell) переносит окно за фокусом: сменили
// монитор или рабочий стол — окно переходит туда же, как принудительное
// меню выключения.
const PanicMark = "magicos-arkancrypt-panic"

// pinPanic — экран тревоги открылся (on) — пометить окно и перенести на
// рабочий стол в фокусе, по центру, с фокусом; закрылся — снять метку,
// окно остаётся где есть.
func pinPanic(on bool) tea.Cmd {
	c := `[con_mark="` + PanicMark + `"] unmark ` + PanicMark
	if on {
		c = `[app_id="` + AppID + `"] mark --add ` + PanicMark +
			`, move container to workspace current, move position center, focus`
	}
	return func() tea.Msg {
		exec.Command("swaymsg", c).Run() // нет sway — окно просто остаётся где есть
		return nil
	}
}
