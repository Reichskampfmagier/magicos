package main

import (
	"errors"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"

	"magicos/internal/wl"
)

// arkancrypt watch — служба автозакрытия (magicos-arkancrypt-watch). Её
// запускает открытие архива; когда архив закрыт (кем угодно), она выходит
// сама. Закрывает архив:
//
//   - перед сном и гибернацией: блокировка logind типа delay, по сигналу
//     PrepareForSleep закрыть и отпустить блокировку;
//   - по сигналу Lock сессии logind (loginctl lock-session);
//   - когда сеанс кончился: systemd останавливает службу (SIGTERM) или
//     пропало соединение с композитором;
//   - после простоя (настройка в окне, меню S).
//
// Взведение охраны (neugier-guard) архив не закрывает: охрана взводится
// раньше простоя, а при чужом доступе сама усыпляет компьютер — и тогда
// архив закроет сон.
//
// Всё, кроме простоя, закрывает как тревожная кнопка: программы, которые
// держат файлы, получают SIGTERM, через секунду SIGKILL. Простой программы
// не трогает: держат файлы — архив остаётся открытым, а окно и окошко Win+A
// показывают оранжевое предупреждение. Когда файлы отпустят, а ввода всё ещё
// не было, — архив закроется.

// WatchUnit — служба автозакрытия.
const WatchUnit = "magicos-arkancrypt-watch.service"

// startWatch запускает службу автозакрытия (уже работает — ничего).
func startWatch() {
	exec.Command("systemctl", "--user", "start", "--no-block", WatchUnit).Run()
}

const (
	login1         = "org.freedesktop.login1"
	login1Path     = dbus.ObjectPath("/org/freedesktop/login1")
	ifLogin        = login1 + ".Manager"
	ifLoginSession = login1 + ".Session"

	// LockWait — сколько ждать, пока другой экземпляр arkancrypt отпустит
	// блокировку, при обязательном закрытии.
	LockWait = 3 * time.Second
)

// IdleWait — файл-отметка: простой наступил, но файлы заняты, архив открыт.
func (p paths) IdleWait() string { return filepath.Join(p.Runtime, "idle-wait") }

type watcher struct {
	p       paths
	u       udisks
	sys     *dbus.Conn
	inhibit int    // блокировка сна logind; -1 — нет
	idle    bool   // простой сейчас
	waiting bool   // простой, но файлы заняты
	lastErr string // последняя ошибка закрытия по простою: в журнал — один раз
}

func runWatch(p paths) {
	log.SetFlags(0) // время ставит журнал
	sys, err := dbus.ConnectSystemBus()
	if err != nil {
		fail(err)
	}
	defer sys.Close()
	w := &watcher{p: p, u: udisks{sys}, sys: sys, inhibit: -1}
	w.run()
}

func (w *watcher) run() {
	defer os.Remove(w.p.IdleWait())
	if !w.open() {
		return
	}
	w.takeInhibit()
	defer w.dropInhibit()

	sigs := make(chan *dbus.Signal, 16)
	w.sys.Signal(sigs)
	w.sys.AddMatchSignal(dbus.WithMatchObjectPath(login1Path), dbus.WithMatchInterface(ifLogin), dbus.WithMatchMember("PrepareForSleep"))
	w.sys.AddMatchSignal(dbus.WithMatchInterface(ifLoginSession), dbus.WithMatchMember("Lock"))

	term := make(chan os.Signal, 1)
	signal.Notify(term, unix.SIGTERM, unix.SIGINT, unix.SIGHUP)

	// Простой — у композитора. Нет его (служба запущена вне сеанса Wayland) —
	// без простоя и без конца сеанса по соединению.
	var idleEv <-chan bool
	var gone <-chan struct{}
	idle, err := wl.OpenIdle()
	if err != nil {
		log.Printf("idle: %v", err)
	} else {
		defer idle.Close()
		if !idle.Input() {
			log.Printf("idle: compositor counts inhibitors (no ext-idle-notify v2)")
		}
		idleEv, gone = idle.Events(), idle.Done()
	}
	stamp := confStamp(w.p)
	if idle != nil {
		setIdle(idle, loadConf(w.p))
	}

	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-term:
			w.force("session end")
			return
		case <-gone:
			w.force("compositor gone")
			return
		case s := <-sigs:
			switch {
			case s.Name == ifLogin+".PrepareForSleep" && len(s.Body) == 1:
				if going, _ := s.Body[0].(bool); going {
					w.force("sleep")
					w.dropInhibit() // logind ждёт только нас
				} else {
					w.takeInhibit() // проснулись: архив открыт, если закрыть не вышло
				}
			case s.Name == ifLoginSession+".Lock" && w.mine(s.Path):
				w.force("screen lock")
			}
		case v := <-idleEv:
			w.idle = v
			if v {
				log.Printf("idle: no input")
				w.idleClose()
			} else {
				log.Printf("idle: input again")
				w.setWaiting(false)
				w.lastErr = ""
			}
		case <-tick.C:
			if st := confStamp(w.p); !st.Equal(stamp) && idle != nil {
				stamp = st
				setIdle(idle, loadConf(w.p)) // отсчёт — заново
				w.idle = false
				w.setWaiting(false)
			}
			if w.idle {
				w.idleClose() // простой длится, архив открыт: файлы отпустили, замок освободился
			}
		}
		if !w.open() {
			return // закрыли — здесь или снаружи
		}
	}
}

// open — открыт ли архив хоть наполовину (есть что закрывать).
func (w *watcher) open() bool {
	s, err := w.u.find(w.p.Archive())
	return err != nil || s.Stage != stClosed
}

// force — закрыть, что бы ни держало файлы (как тревожная кнопка).
func (w *watcher) force(why string) {
	t0 := time.Now()
	var msg doneMsg
	for {
		msg, _ = killAndClose(w.u, w.p, true).(doneMsg)
		if !errors.Is(msg.err, errLocked) || time.Since(t0) > LockWait {
			break
		}
		time.Sleep(100 * time.Millisecond) // окно как раз открывает или закрывает
	}
	ms := time.Since(t0).Milliseconds()
	if msg.err != nil {
		log.Printf("close (%s) failed after %d ms: %v", why, ms, msg.err)
		return
	}
	w.setWaiting(false)
	log.Printf("closed (%s) in %d ms", why, ms)
}

// idleClose — закрыть после простоя, если файлы никто не держит; держат —
// отметка «ждём».
func (w *watcher) idleClose() {
	lock, err := lockState(w.p, "closing")
	if err != nil {
		return // другой экземпляр занят: попробуем через секунду
	}
	defer lock.Close()
	s, err := w.u.find(w.p.Archive())
	if err != nil {
		w.idleErr(err)
		return
	}
	if s.Stage == stClosed {
		return
	}
	if s.Stage == stMounted {
		if hs := holders(s.Mount); len(hs) > 0 {
			if !w.waiting {
				log.Printf("idle: %d programs hold files, not closing", len(hs))
			}
			w.setWaiting(true)
			return
		}
	}
	if _, err := w.u.close(w.p); err != nil {
		if errors.Is(err, errBusy) {
			w.setWaiting(true)
			return
		}
		w.idleErr(err)
		return
	}
	w.setWaiting(false)
	log.Printf("closed (idle)")
}

// idleErr — ошибка закрытия по простою: в журнал, если она новая (служба
// пробует каждую секунду).
func (w *watcher) idleErr(err error) {
	if e := err.Error(); e != w.lastErr {
		w.lastErr = e
		log.Printf("close (idle) failed: %v", err)
	}
}

// setWaiting — отметка «простой, но файлы заняты» для окна и окошка.
func (w *watcher) setWaiting(on bool) {
	if on == w.waiting {
		return
	}
	w.waiting = on
	if on {
		os.WriteFile(w.p.IdleWait(), nil, 0o600)
	} else {
		os.Remove(w.p.IdleWait())
	}
}

// takeInhibit — блокировка сна типа delay: logind ждёт, пока архив
// закроется (не дольше InhibitDelayMaxSec, по умолчанию 5 с).
func (w *watcher) takeInhibit() {
	if w.inhibit >= 0 {
		return
	}
	var fd dbus.UnixFD
	err := w.sys.Object(login1, login1Path).Call(ifLogin+".Inhibit", 0,
		"sleep", "arkancrypt", "close the encrypted archive", "delay").Store(&fd)
	if err != nil {
		log.Printf("inhibit: %v", err)
		return
	}
	w.inhibit = int(fd)
}

func (w *watcher) dropInhibit() {
	if w.inhibit >= 0 {
		unix.Close(w.inhibit)
		w.inhibit = -1
	}
}

// mine — сессия path принадлежит этому пользователю.
func (w *watcher) mine(path dbus.ObjectPath) bool {
	v, err := w.sys.Object(login1, path).GetProperty(ifLoginSession + ".User")
	if err != nil {
		return false
	}
	user, ok := v.Value().([]any)
	if !ok || len(user) == 0 {
		return false
	}
	uid, ok := user[0].(uint32)
	return ok && int(uid) == os.Getuid()
}

// setIdle — простой из настроек c; что вышло — в журнал.
func setIdle(idle *wl.Idle, c conf) {
	d := c.idle()
	if err := idle.Set(d); err != nil {
		log.Printf("idle: %v", err)
		return
	}
	if d == 0 {
		log.Printf("idle: off")
		return
	}
	log.Printf("idle: closes after %v without input", d)
}
