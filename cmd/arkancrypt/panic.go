package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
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
// Нажатие не теряется никогда: окно подтверждает, что взяло его на себя
// (идёт другая работа — закроет сразу после неё, а открытие отменит); не
// ответило за AckWait — закрывает сам процесс; окно не показать (нет kitty,
// sway завис) — второе нажатие действует и без него.
//
// Ещё нажатие — отметка «тревога» в файле alarm (такую же ставит служба
// автозакрытия, когда закрывает принудительно). По ней окна — и те, что
// открыты в терминалах, — убирают с экрана пароли и ключ восстановления, а
// начатое открытие архива отменяется, кто бы его ни вёл.
//
// Убиваются только свои процессы, держащие файлы архива (holders); если этого
// мало — ещё те, кто прячет свои файлы, и те, у кого архив смонтирован отдельно
// (forceClose). Чужих и root процесс не видит и не может убить.

const (
	PanicGap   = 1500 * time.Millisecond // второе нажатие — не раньше
	PanicAgain = 10 * time.Second        // …и не позже, если окна с вопросом нет
	AckWait    = 1500 * time.Millisecond // сколько ждать ответа окна
	TermWait   = time.Second             // после SIGTERM — до SIGKILL
	GoneWait   = time.Second             // после SIGKILL — ждём, пока процессы уйдут
	OpenWait   = 15 * time.Second        // другой экземпляр как раз открывает архив: расшифровка — секунды
	KillRounds = 5                       // вместо убитых могли появиться новые, а за одной помехой бывает другая
)

func (p paths) PanicSock() string { return filepath.Join(p.Runtime, "panic.sock") }
func (p paths) AlarmFile() string { return filepath.Join(p.Runtime, "alarm") }

// Кто поднял тревогу.
const (
	alarmPanic = "panic" // тревожная кнопка
	alarmForce = "force" // служба автозакрытия: сон, конец сеанса
)

// raiseAlarm ставит отметку «тревога».
func raiseAlarm(p paths, who string) {
	if os.MkdirAll(p.Runtime, 0o700) == nil {
		os.WriteFile(p.AlarmFile(), []byte(who), 0o600)
	}
}

// lastAlarm — когда тревога была в прошлый раз и кто её поднял (ноль — не
// было).
func lastAlarm(p paths) (at time.Time, who string) {
	fi, err := os.Stat(p.AlarmFile())
	if err != nil {
		return time.Time{}, ""
	}
	b, _ := os.ReadFile(p.AlarmFile())
	return fi.ModTime(), string(b)
}

type (
	// panicMsg — нажали тревожную кнопку; popped — окно открыто ради неё.
	// ack закрывает окно, когда взяло нажатие на себя.
	panicMsg struct {
		popped bool
		ack    chan struct{}
	}
	toggleMsg struct{ ack chan struct{} } // win+shift+a при открытом окне
	// panicAskMsg — закрыть не дали, но есть кого убить — вопрос «kill?». Кто
	// держит файлы — в снимке; никто, и мешает другое — held.
	panicAskMsg struct {
		s    snapshot
		held []holder
	}
	closeMsg struct{} // пора закрыть окно (closeLater)
)

// list — кого убивать.
func (a panicAskMsg) list() []holder {
	if len(a.s.holders) > 0 {
		return a.s.holders
	}
	return a.held
}

func accept(ack chan struct{}) {
	if ack != nil {
		close(ack)
	}
}

// listenPanic — окно слушает нажатия клавиш. Если уже слушает другое окно —
// nil: нажатия идут ему.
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

// servePanic передаёт окну каждое нажатие, пришедшее в сокет, и отвечает
// «ok», когда окно взяло его на себя.
func servePanic(l net.Listener, send func(tea.Msg)) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			c.SetDeadline(time.Now().Add(AckWait))
			line, _ := bufio.NewReader(io.LimitReader(c, 64)).ReadString('\n')
			ack := make(chan struct{})
			var msg tea.Msg
			switch line {
			case "panic\n":
				msg = panicMsg{ack: ack}
			case "popped\n":
				msg = panicMsg{popped: true, ack: ack}
			case "toggle\n":
				msg = toggleMsg{ack}
			default:
				return
			}
			go send(msg) // зависшее окно задержит только этот вызов
			select {
			case <-ack:
				c.Write([]byte("ok\n"))
			case <-time.After(AckWait):
			}
		}()
	}
}

// tell — передать нажатие открытому окну; false — окна нет или оно не
// ответило.
func tell(p paths, line string) bool {
	c, err := net.DialTimeout("unix", p.PanicSock(), AckWait)
	if err != nil {
		return false
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(AckWait))
	if _, err := c.Write([]byte(line)); err != nil {
		return false
	}
	answer, _ := bufio.NewReader(io.LimitReader(c, 16)).ReadString('\n')
	return answer == "ok\n"
}

// runPanic — arkancrypt panic.
func runPanic(p paths) {
	prev, who := lastAlarm(p)
	if who != alarmPanic {
		prev = time.Time{} // это была не кнопка
	}
	raiseAlarm(p, alarmPanic)
	if tell(p, "panic\n") {
		return // окно открыто — решает оно
	}
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		failLoud(err)
	}
	defer conn.Close()
	if err := panicAlone(udisks{conn}, p, prev, func() error { return popPanic(p) }); err != nil {
		failLoud(err)
	}
}

// panicAlone — тревожная кнопка, когда окна нет: закрыть, а держат файлы —
// показать окно с вопросом (pop). Окно не показать — второе нажатие (прошлое
// было в prev) убивает держателей и так.
func panicAlone(u udisks, p paths, prev time.Time, pop func() error) error {
	msg := panicFirst(u, p)
	if done, ok := msg.(doneMsg); ok && done.err == nil {
		return nil
	}
	if pop() == nil {
		return nil // окно спросит «kill?» или скажет, почему не закрылось
	}
	ask, ok := msg.(panicAskMsg)
	if !ok {
		return msg.(doneMsg).err
	}
	if ago := time.Since(prev); ago >= PanicGap && ago <= PanicAgain {
		return forceClose(u, p, true, OpenWait).err
	}
	return plainf("%s · %s · press again to kill", errBusy, fitNames(holderNames(ask.list()), 60))
}

// popPanic открывает окно arkancrypt и передаёт ему нажатие.
func popPanic(p paths) error {
	systemctl("reset-failed", WindowUnit)
	if err := systemctl("start", WindowUnit); err != nil {
		return err
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if tell(p, "popped\n") {
			return nil
		}
	}
	return errors.New("window did not start")
}

// panicLock — замок для закрытия, которое нельзя отложить. Занят — подождать
// не дольше d и закрывать без него (nil). Смену пароля и ключа не ждём: она
// меняет только заголовок файла, закрытию не мешает.
func panicLock(p paths, d time.Duration) *stateLock {
	for deadline := time.Now().Add(d); ; time.Sleep(50 * time.Millisecond) {
		l, err := lockState(p, "closing")
		if err == nil {
			return l
		}
		if !errors.Is(err, errLocked) || peekLock(p) == "updating" || time.Now().After(deadline) {
			return nil
		}
	}
}

// panicFirst — первое нажатие: никто не держит — закрыть, держат — вопрос
// «kill?». Вопрос и тогда, когда среди держателей никого, а закрыть всё равно
// не дали, но есть кого убить или что отцепить: второе нажатие сделает это.
func panicFirst(u udisks, p paths) tea.Msg {
	defer panicLock(p, OpenWait).Close()
	s, err := u.find(p.Archive())
	if err != nil {
		return doneMsg{closing: true, err: err}
	}
	var hs, held []holder
	if s.Stage == stMounted && !s.Other {
		hs = holders(s.Mount)
	}
	if len(hs) == 0 {
		msg := closeWith(u, p)
		if msg.err == nil || len(msg.holders) == 0 {
			return msg
		}
		if held = msg.holders; errors.Is(msg.err, errBusy) {
			hs = held
		}
	}
	sn := look(u, p)
	sn.holders, sn.doing = hs, "" // замок — наш
	return panicAskMsg{sn, held}
}

// forceClose — закрыть архив, что бы ни держало файлы: убить держателей и
// закрыть. soft — сначала SIGTERM и TermWait на то, чтобы выйти самим; wait —
// сколько ждать замок. Не вышло — смотря почему: заняли снова — ещё раз; внутри
// что-то смонтировано — убрать и это (detach); своих держателей нет, а архив
// занят — те, кто прячет свои файлы (hidden); отмонтирован, а ключ в памяти —
// те, у кого он смонтирован отдельно (pinners). Держит root или другой
// пользователь — больше сделать нечего.
func forceClose(u udisks, p paths, soft bool, wait time.Duration) doneMsg {
	defer panicLock(p, wait).Close()
	kill := func(list func() []holder) {
		if soft {
			signalAll(list, unix.SIGTERM)
			waitGone(list, TermWait)
		}
		signalAll(list, unix.SIGKILL)
		waitGone(list, GoneWait)
	}
	for round := 1; ; round++ {
		s, err := u.find(p.Archive())
		if err != nil {
			return doneMsg{closing: true, err: err}
		}
		if s.Other {
			return doneMsg{closing: true, s: s, err: errOtherUser} // чужой архив: и держателей не трогаем
		}
		if s.Stage == stMounted {
			kill(func() []holder { return holders(s.Mount) })
		}
		msg := closeWith(u, p)
		if msg.err == nil || len(msg.holders) == 0 || round == KillRounds {
			return msg
		}
		switch { // держателей (errBusy) убьёт следующий круг
		case errors.Is(msg.err, errNested):
			u.detach(msg.s.Mount, kill)
		case errors.Is(msg.err, errHeldOthers):
			since := openedAt(p, msg.s.Mount)
			kill(func() []holder { return suspects(since) })
		case errors.Is(msg.err, errKeyInRAM):
			kill(func() []holder { return pinned(msg.s.Names) })
		}
	}
}

// signalAll — сигнал процессам из list прямо сейчас: список читается заново
// перед сигналом. Номер процесса мог за это время достаться другому, поэтому
// процесс сначала удерживается (pidfd), потом проверяется ещё раз, и сигнал
// получает именно он.
// Свои предки (оболочка, из которой запущено окно, kitty) не трогаются:
// вместе с ними умерло бы и окно посреди закрытия. Если такой предок держит
// файлы, закрытие скажет «files in use».
func signalAll(list func() []holder, sig unix.Signal) {
	mine := ancestors("/proc", os.Getpid())
	type target struct{ pid, fd int }
	var targets []target
	for _, h := range list() {
		if mine[h.PID] {
			continue
		}
		if fd, err := unix.PidfdOpen(h.PID, 0); err == nil {
			targets = append(targets, target{h.PID, fd})
		}
	}
	if len(targets) == 0 {
		return
	}
	still := map[int]bool{}
	for _, h := range list() {
		still[h.PID] = true
	}
	for _, t := range targets {
		if still[t.pid] {
			unix.PidfdSendSignal(t.fd, sig, nil, 0)
		}
		unix.Close(t.fd)
	}
}

// ancestors — родитель, его родитель и так далее до init.
func ancestors(proc string, pid int) map[int]bool {
	res := map[int]bool{}
	for pid > 1 && !res[pid] {
		res[pid] = true
		f := procStat(filepath.Join(proc, strconv.Itoa(pid)))
		if len(f) < 2 {
			break
		}
		pid, _ = strconv.Atoi(f[1])
	}
	return res
}

// waitGone ждёт, пока в list никого не останется, но не дольше d.
func waitGone(list func() []holder, d time.Duration) {
	for deadline := time.Now().Add(d); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if len(list()) == 0 {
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
// закрыть, любая другая — отмена. Модификаторы не в счёт (modifier):
// повторная ctrl+win+a сначала присылает окну нажатие ctrl.
func (m model) panicKey(k string) (tea.Model, tea.Cmd) {
	if k == "enter" && m.snap.s.Stage != stClosed {
		return m.kill(false)
	}
	m.panicAt, m.panicView, m.held, m.status = time.Time{}, false, nil, ""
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
	c := fmt.Sprintf(`[con_mark="%s"] unmark %s`, PanicMark, PanicMark)
	if on {
		c = fmt.Sprintf(`[app_id="%s"] mark --add %s, move container to workspace current, move position center, focus`, AppID, PanicMark)
	}
	return func() tea.Msg {
		swaymsg(c) // нет sway — окно просто остаётся где есть
		return nil
	}
}
