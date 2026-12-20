package main

import (
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// coalesce — события чаще этого склеиваются в одно: вставка 500 файлов
// даёт тысячи событий, а перечитать папку хватит нескольких раз.
const coalesce = 150 * time.Millisecond

// watchMask — что сообщает inotify: появилось, пропало, переименовано,
// изменено, атрибуты; сама папка удалена или переименована.
const watchMask = unix.IN_CREATE | unix.IN_DELETE | unix.IN_MOVED_FROM | unix.IN_MOVED_TO |
	unix.IN_MODIFY | unix.IN_ATTRIB | unix.IN_DELETE_SELF | unix.IN_MOVE_SELF

// watcher — inotify-наблюдение за папкой: события -> callback.
type watcher struct {
	fd     int
	closed chan struct{}
}

// newWatcher — следить за папкой dir и звать cb, когда в ней что-то
// изменилось (или изменилась она сама). Сразу за первым событием — cb,
// дальше не чаще раза в coalesce: последнее событие пачки тоже дойдёт.
// Переполнение очереди (IN_Q_OVERFLOW) — тоже изменение.
func newWatcher(dir string, cb func(string)) (*watcher, error) {
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		return nil, err
	}
	if _, err := unix.InotifyAddWatch(fd, dir, watchMask|unix.IN_ONLYDIR); err != nil {
		unix.Close(fd)
		return nil, err
	}
	w := &watcher{fd: fd, closed: make(chan struct{})}
	go w.loop(cb)
	return w, nil
}

// loop — читать события и звать cb, пока не Close. fd закрывает сама
// горутина, когда выходит: Close только просит её выйти. Так номер fd не
// достанется новому наблюдению, пока эта горутина ещё может его читать.
func (w *watcher) loop(cb func(string)) {
	defer unix.Close(w.fd)
	buf := make([]byte, 4096*8)
	var last time.Time // когда звали cb
	pending := false   // было событие, о котором cb ещё не знает
	fire := func() {
		pending, last = false, time.Now()
		cb("")
	}
	for {
		select {
		case <-w.closed:
			return
		default:
		}
		// Ждём с конечным таймаутом: Close разбудит горутину, и отложенный
		// cb не опоздает больше чем на этот срок.
		pfd := []unix.PollFd{{Fd: int32(w.fd), Events: unix.POLLIN}}
		if _, err := unix.Poll(pfd, 50); err != nil && err != unix.EINTR {
			return
		}
		for {
			n, err := unix.Read(w.fd, buf)
			if err == unix.EINTR {
				continue
			}
			if err == unix.EAGAIN || n <= 0 {
				break // событий пока нет — снова ждём через Poll
			}
			if err != nil {
				return
			}
			if changed(buf[:n]) {
				pending = true
			}
		}
		if pending && time.Since(last) >= coalesce {
			fire()
		}
	}
}

// changed — в буфере событий inotify есть изменение папки.
func changed(buf []byte) bool {
	hit := false
	for off := 0; off+unix.SizeofInotifyEvent <= len(buf); {
		hdr := (*unix.InotifyEvent)(unsafe.Pointer(unsafe.SliceData(buf[off:])))
		next := off + unix.SizeofInotifyEvent + int(hdr.Len)
		if next > len(buf) {
			break // обрезанное событие — разбор стоп
		}
		if hdr.Mask&(watchMask|unix.IN_Q_OVERFLOW) != 0 {
			hit = true
		}
		off = next
	}
	return hit
}

// Close — остановить наблюдение (fd закроет горутина, см. loop).
// Идемпотентно.
func (w *watcher) Close() {
	select {
	case <-w.closed:
	default:
		close(w.closed)
	}
}
