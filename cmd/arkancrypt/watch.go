package main

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"

	"magicos/internal/wl"
)

// arkancrypt watch — служба автозакрытия (magicos-arkancrypt-watch). Её
// запускает открытие архива — и sway в начале сеанса: вдруг архив остался
// открытым с прошлого. Архив закрыт (кем угодно) — она выходит сама.
// Закрывает архив:
//
//   - перед сном, гибернацией и выключением: блокировка logind типа delay, по
//     сигналу PrepareForSleep или PrepareForShutdown закрыть и отпустить её;
//   - по сигналу Lock сессии logind (loginctl lock-session);
//   - когда сеанс кончился: systemd останавливает службу (SIGTERM) или
//     пропало соединение с композитором;
//   - после простоя (настройка в окне, меню S).
//
// Взведение охраны (neugier-guard) архив не закрывает: охрана взводится
// раньше простоя, а при чужом доступе сама усыпляет компьютер — и тогда
// архив закроет сон.
//
// Всё, кроме простоя, закрывает как тревожная кнопка (forceClose): программы,
// которые держат файлы, получают SIGTERM, через секунду SIGKILL, пароли
// убираются с экрана. Не вышло — ещё и ещё, пока есть время (Budget), потом
// уведомление. Простой программы не трогает: держат файлы — архив остаётся
// открытым, а окно и окошко Win+A показывают оранжевое предупреждение. Когда
// файлы отпустят, а ввода всё ещё не было, — архив закроется.
//
// Ещё служба следит за местом на диске: кончится — запись в архив оборвётся,
// и он станет только для чтения. Предупреждает уведомлением.
//
// Что она знает (простой ждёт, закрыть не вышло), окно читает из файла её
// замка (watchInfo).

// WatchUnit — служба автозакрытия.
const WatchUnit = "magicos-arkancrypt-watch.service"

// startWatch запускает службу автозакрытия (уже работает — ничего).
func startWatch() { systemctl("start", "--no-block", WatchUnit) }

const (
	login1         = "org.freedesktop.login1"
	login1Path     = dbus.ObjectPath("/org/freedesktop/login1")
	ifLogin        = login1 + ".Manager"
	ifLoginSession = login1 + ".Session"
	busName        = "org.freedesktop.DBus"
)

// Сколько принудительное закрытие пробует снова и снова. Переменные — для
// тестов.
var (
	SleepBudget = 12 * time.Second // сон и выключение: logind ждёт 15 с (dist/systemd/logind.conf.d)
	LockBudget  = 10 * time.Second // блокировка экрана
	StopBudget  = 25 * time.Second // конец сеанса: systemd ждёт 30 с (TimeoutStopSec службы)
	GoneBudget  = time.Minute      // композитора больше нет, торопить некому
)

// Паузы службы. Переменные — для тестов.
var (
	watchTick  = time.Second
	forceRetry = 2 * time.Second  // между попытками принудительного закрытия
	forceLock  = 8 * time.Second  // сколько ждать замок другого экземпляра: открывает — расшифровка идёт секунды
	idleRetry  = 30 * time.Second // закрыть после простоя не вышло — не дёргать udisks2 каждую секунду
	spaceEvery = 10 * time.Second // проверка места на диске
	idleOpen   = 10 * time.Second // композитора нет — искать его снова
)

// watchState — что служба говорит окну и окошку Win+A.
type watchState struct {
	IdleWait bool   `json:"idleWait,omitempty"` // простой наступил, но файлы заняты
	NoIdle   bool   `json:"noIdle,omitempty"`   // о простое не узнать: нет композитора
	Failed   string `json:"failed,omitempty"`   // закрыть принудительно не вышло: когда
}

// watchInfo — работает ли служба автозакрытия и что она говорит. Замка нет,
// а systemd считает её запущенной, — только что стартовала.
func watchInfo(p paths) (st watchState, running bool) {
	text, held := peek(p, "watch")
	if held {
		json.Unmarshal([]byte(text), &st)
		return st, true
	}
	return st, systemctl("is-active", "--quiet", WatchUnit) == nil
}

// idleSource — простой от композитора (wl.Idle; тесты подставляют свой).
type idleSource interface {
	Set(time.Duration) error
	Events() <-chan bool
	Done() <-chan struct{}
	Input() bool
	Close() error
}

var openIdle = func() (idleSource, error) {
	d, err := wl.OpenIdle()
	if err != nil {
		return nil, err // не *wl.Idle(nil) в интерфейсе
	}
	return d, nil
}

type watcher struct {
	p    paths
	u    udisks
	sys  *dbus.Conn
	file *stateLock // замок службы: она одна; в нём — watchState (set)
	watchState

	owner   string // кто сейчас logind на шине: сигналы — только от него
	inhibit int    // блокировка сна и выключения; -1 — нет

	source  idleSource // простой; nil — композитора нет
	sourced time.Time  // когда его искали
	stamp   time.Time  // настройки, с которыми он следит
	idle    bool       // простой сейчас
	idleAt  time.Time  // раньше этого после ошибки не пробовать
	lastErr string     // последняя ошибка закрытия по простою: в журнал — один раз

	spaceAt time.Time // когда проверили место
	low     int       // о чём уже сказали (spaceLevel)
}

func runWatch(p paths) {
	log.SetFlags(0) // время ставит журнал
	term := make(chan os.Signal, 1)
	signal.Notify(term, unix.SIGTERM, unix.SIGINT, unix.SIGHUP)
	sys, err := dbus.ConnectSystemBus()
	if err != nil {
		fail(err)
	}
	defer sys.Close()
	if err := newWatcher(p, sys).run(term); err != nil {
		fail(err) // systemd запустит службу заново
	}
}

func newWatcher(p paths, sys *dbus.Conn) *watcher {
	return &watcher{p: p, u: udisks{sys}, sys: sys, inhibit: -1}
}

func (w *watcher) run(term <-chan os.Signal) error {
	file, err := takeLock(w.p, "watch", "{}")
	if errors.Is(err, errLocked) {
		log.Printf("already running")
		return nil
	}
	if err != nil {
		return err
	}
	w.file = file
	defer file.Close()
	defer w.leave()
	if !w.needed() {
		return nil
	}

	sigs := make(chan *dbus.Signal, 64)
	w.sys.Signal(sigs)
	defer w.sys.RemoveSignal(sigs)
	for _, member := range []string{"PrepareForSleep", "PrepareForShutdown"} {
		w.sys.AddMatchSignal(dbus.WithMatchSender(login1), dbus.WithMatchObjectPath(login1Path),
			dbus.WithMatchInterface(ifLogin), dbus.WithMatchMember(member))
	}
	w.sys.AddMatchSignal(dbus.WithMatchSender(login1), dbus.WithMatchInterface(ifLoginSession), dbus.WithMatchMember("Lock"))
	w.sys.AddMatchSignal(dbus.WithMatchSender(busName), dbus.WithMatchInterface(busName),
		dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, login1))
	w.sys.BusObject().Call(busName+".GetNameOwner", 0, login1).Store(&w.owner)
	w.takeInhibit()
	defer w.dropInhibit()
	w.findIdle()
	defer func() {
		if w.source != nil {
			w.source.Close()
		}
	}()

	tick := time.NewTicker(watchTick)
	defer tick.Stop()
	for {
		var events <-chan bool
		var gone <-chan struct{}
		if w.source != nil {
			events, gone = w.source.Events(), w.source.Done()
		}
		select {
		case <-term:
			return w.force("session end", StopBudget)
		case <-gone:
			// Закрыть не вышло — служба живёт дальше: сон и выключение ещё
			// впереди, а новый композитор она найдёт сама.
			w.source.Close()
			w.source, w.sourced, w.idle = nil, time.Now(), false
			w.force("compositor gone", GoneBudget)
		case s, ok := <-sigs:
			if !ok {
				return plain("lost the system bus") // без неё службе нечем ни узнать о сне, ни закрыть
			}
			w.signal(s)
		case v := <-events:
			w.setIdle(v)
		case <-tick.C:
			w.everySecond()
		}
		if !w.needed() {
			return nil // закрыли — здесь или снаружи
		}
	}
}

// needed — есть ли что закрывать: архив открыт хоть наполовину или его как
// раз открывают. udisks2 не ответил — считаем, что есть.
func (w *watcher) needed() bool {
	if peekLock(w.p) == "opening" {
		return true
	}
	s, err := w.u.find(w.p.Archive())
	return err != nil || len(s.Own) > 0
}

// leave — служба выходит. Архив закрыт — ссылка mnt ведёт в никуда, кто бы
// его ни закрыл.
func (w *watcher) leave() {
	lock, err := lockState(w.p, "closing")
	if err != nil {
		return // другой экземпляр работает: ссылку поставит он
	}
	defer lock.Close()
	if s, err := w.u.find(w.p.Archive()); err == nil && s.Stage == stClosed {
		linkMount(w.p, NoMount)
	}
}

// signal — сигнал шины. Отправителя проверяем: такой же сигнал может послать
// любой процесс, а мы по нему убиваем программы.
func (w *watcher) signal(s *dbus.Signal) {
	if s.Name == busName+".NameOwnerChanged" && s.Sender == busName && len(s.Body) == 3 && s.Body[0] == login1 {
		w.owner, _ = s.Body[2].(string)
		w.dropInhibit() // блокировку держал прошлый logind
		if w.owner != "" {
			w.takeInhibit()
		}
		return
	}
	if w.owner == "" || s.Sender != w.owner {
		return
	}
	starts := len(s.Body) == 1 && s.Body[0] == true
	switch {
	case s.Name == ifLogin+".PrepareForSleep" && !starts:
		w.takeInhibit() // проснулись, а архив всё ещё открыт
		if w.Failed != "" {
			w.force("sleep", LockBudget)
		}
	case s.Name == ifLogin+".PrepareForSleep":
		w.force("sleep", SleepBudget)
		w.dropInhibit() // logind ждёт только нас
	case s.Name == ifLogin+".PrepareForShutdown" && !starts:
		w.takeInhibit() // выключение отменили
	case s.Name == ifLogin+".PrepareForShutdown":
		w.force("shutdown", SleepBudget)
		w.dropInhibit()
	case s.Name == ifLoginSession+".Lock" && w.mine(s.Path):
		w.force("screen lock", LockBudget)
	}
}

// everySecond — то, о чём никто не сообщает: сменили настройки, файлы
// отпустили, кончается место, появился композитор.
func (w *watcher) everySecond() {
	if w.source == nil && time.Since(w.sourced) > idleOpen {
		w.findIdle()
	}
	if st := confStamp(w.p); w.source != nil && !st.Equal(w.stamp) {
		w.watchIdle() // отсчёт — заново
	}
	if w.idle {
		w.idleClose()
	}
	if time.Since(w.spaceAt) > spaceEvery {
		w.spaceAt = time.Now()
		w.checkSpace()
	}
}

// force — закрыть, что бы ни держало файлы (как тревожная кнопка), и пробовать
// снова, пока не вышло budget.
//
// Файл архива удалили, пока он открыт, — не закрывать: данные пропали бы
// навсегда, а так их ещё можно скопировать.
func (w *watcher) force(why string, budget time.Duration) error {
	t0 := time.Now()
	raiseAlarm(w.p, alarmForce)
	if s, err := w.u.find(w.p.Archive()); err == nil && s.Gone {
		return w.failed(why, errGone)
	}
	for {
		msg := forceClose(w.u, w.p, true, forceLock)
		ms := time.Since(t0).Milliseconds()
		if msg.err == nil {
			log.Printf("closed (%s) in %d ms", why, ms)
			w.set(watchState{NoIdle: w.NoIdle})
			return nil
		}
		if time.Since(t0)+forceRetry > budget {
			log.Printf("close (%s) failed after %d ms", why, ms)
			return w.failed(why, msg.err)
		}
		time.Sleep(forceRetry)
	}
}

// failed — закрыть принудительно не вышло: сказать об этом везде.
func (w *watcher) failed(why string, err error) error {
	log.Printf("not closed (%s): %s", why, explain(err))
	w.set(watchState{NoIdle: w.NoIdle, Failed: why})
	go notify("still open after " + why + " · " + explain(err))
	return plainf("not closed · %s", explain(err))
}

// findIdle ищет композитор: о простое знает он. Нет его (служба запущена вне
// сеанса Wayland) — без простоя.
func (w *watcher) findIdle() {
	first := w.sourced.IsZero()
	w.sourced = time.Now()
	source, err := openIdle()
	if err != nil {
		if first {
			log.Printf("idle: %v", err)
		}
		w.set(watchState{IdleWait: w.IdleWait, NoIdle: true, Failed: w.Failed})
		return
	}
	if !source.Input() {
		log.Printf("idle: compositor counts inhibitors (no ext-idle-notify v2)")
	}
	w.source = source
	w.watchIdle()
}

// watchIdle — следить за простоем по настройкам, какие они сейчас.
func (w *watcher) watchIdle() {
	w.stamp = confStamp(w.p)
	w.idle = false
	d := loadConf(w.p).idle()
	err := w.source.Set(d)
	switch {
	case err != nil:
		log.Printf("idle: %v", err)
	case d == 0:
		log.Printf("idle: off")
	default:
		log.Printf("idle: closes after %v without input", d)
	}
	w.set(watchState{NoIdle: err != nil, Failed: w.Failed})
}

// setIdle — простой начался или кончился.
func (w *watcher) setIdle(on bool) {
	w.idle, w.idleAt, w.lastErr = on, time.Time{}, ""
	if on {
		log.Printf("idle: no input")
		w.idleClose()
		return
	}
	log.Printf("idle: input again")
	w.setWaiting(false)
}

// idleClose — закрыть после простоя, если файлы никто не держит; держат —
// отметка «ждём». Сначала — держатели, потом замок: пока файлы заняты, служба
// никому не мешает.
func (w *watcher) idleClose() {
	if time.Now().Before(w.idleAt) {
		return
	}
	s, err := w.u.find(w.p.Archive())
	if err != nil {
		w.idleFailed(err)
		return
	}
	if len(s.Own) == 0 {
		return
	}
	if s.Gone {
		w.idleFailed(errGone)
		return
	}
	if hs := holders(s.Mount); len(hs) > 0 {
		if !w.IdleWait {
			log.Printf("idle: files in use by %s, not closing", strings.Join(holderNames(hs), ", "))
		}
		w.setWaiting(true)
		return
	}
	lock, err := lockState(w.p, "closing")
	if err != nil {
		return // другой экземпляр занят: попробуем через секунду
	}
	defer lock.Close()
	msg := closeWith(w.u, w.p)
	if msg.err != nil {
		w.setWaiting(errors.Is(msg.err, errBusy) || errors.Is(msg.err, errHeldOthers) || errors.Is(msg.err, errNested))
		if !errors.Is(msg.err, errBusy) {
			w.idleFailed(msg.err)
		}
		return
	}
	w.setWaiting(false)
	log.Printf("closed (idle)")
}

// idleFailed — закрыть после простоя не вышло: в журнал (если ошибка новая), и
// ещё раз — не сразу.
func (w *watcher) idleFailed(err error) {
	w.idleAt = time.Now().Add(idleRetry)
	if e := explain(err); e != w.lastErr {
		w.lastErr = e
		log.Printf("close (idle) failed: %s", e)
	}
}

// checkSpace предупреждает, когда на диске с архивом кончается место, архив
// стал только для чтения или его файл удалили. О каждом — один раз.
func (w *watcher) checkSpace() {
	s, err := w.u.find(w.p.Archive())
	if err != nil || s.Stage != stMounted {
		return
	}
	free, err := archiveFree(w.p)
	if err != nil {
		return
	}
	level, text := 0, ""
	left := strings.TrimSpace(humanSize(free)) + " free"
	switch {
	case s.Gone:
		level, text = 4, "archive file was deleted · copy your data out, closing loses it"
	case readOnly(s.Mount):
		level, text = 3, "archive is read-only · free space, close and open it"
	case free < CritFree:
		level, text = 2, "almost no space left · "+left
	case free < MinFree:
		level, text = 1, "low space · "+left
	}
	if level > w.low {
		log.Printf("space: %s", text)
		go notify(text)
	}
	if level > w.low || free > MinFree+CritFree { // у самого порога не повторяемся
		w.low = level
	}
}

func (w *watcher) setWaiting(on bool) {
	st := w.watchState
	st.IdleWait = on
	w.set(st)
}

// set — новое состояние службы; изменилось — записать для окна.
func (w *watcher) set(st watchState) {
	if st == w.watchState {
		return
	}
	w.watchState = st
	if b, err := json.Marshal(st); err == nil && w.file != nil {
		w.file.write(string(b))
	}
}

// takeInhibit — блокировка сна и выключения типа delay: logind ждёт, пока
// архив закроется (не дольше InhibitDelayMaxSec).
func (w *watcher) takeInhibit() {
	if w.inhibit >= 0 {
		return
	}
	var fd dbus.UnixFD
	err := w.sys.Object(login1, login1Path).Call(ifLogin+".Inhibit", 0,
		"sleep:shutdown", "arkancrypt", "close the encrypted archive", "delay").Store(&fd)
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
