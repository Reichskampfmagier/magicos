package main

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// watcher — inotify-наблюдение за папкой: события -> callback.
type watcher struct {
	fd     int
	done   chan struct{}
	closed chan struct{}
}

// newWatcher — следить за папкой dir; на каждое событие звать cb(name).
// События: создание, удаление, переименование, изменение, атрибуты.
// Переполнение очереди (IN_Q_OVERFLOW) — cb("overflow").
func newWatcher(dir string, cb func(string)) (*watcher, error) {
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		return nil, err
	}
	mask := uint32(unix.IN_CREATE | unix.IN_DELETE | unix.IN_MOVED_FROM |
		unix.IN_MOVED_TO | unix.IN_MODIFY | unix.IN_ATTRIB | unix.IN_ONLYDIR)
	if _, err := unix.InotifyAddWatch(fd, dir, mask); err != nil {
		unix.Close(fd)
		return nil, err
	}
	w := &watcher{fd: fd, done: make(chan struct{}), closed: make(chan struct{})}
	go w.loop(cb)
	return w, nil
}

// loop — читать события inotify и звать cb, пока не Close.
func (w *watcher) loop(cb func(string)) {
	buf := make([]byte, 4096*8)
	for {
		// Уже закрыто — выходим (Close мог закрыться во время Poll).
		select {
		case <-w.closed:
			return
		default:
		}
		// Ждём события с конечным таймаутом: так Close разбудит горутину
		// даже если fd ещё открыт (иначе Poll(-1) спит до первого события,
		// а fd к тому moment может быть закрыт и переиспользован).
		pfd := []unix.PollFd{{Fd: int32(w.fd), Events: unix.POLLIN}}
		_, err := unix.Poll(pfd, 100)
		if err != nil && err != unix.EINTR {
			return // fd закрыт (Close) или ошибка — выходим
		}
		if err == unix.EINTR {
			continue
		}
		for {
			n, err := unix.Read(w.fd, buf)
			if err != nil {
				if err == unix.EINTR {
					continue // прервано сигналом — повторяем
				}
				if err == unix.EAGAIN {
					break // событий пока нет — снова ждём через Poll
				}
				return // EBADF и прочие — fd закрыт (Close)
			}
			if n <= 0 {
				break
			}
			w.dispatch(buf[:n], cb)
		}
	}
}

// dispatch — разобрать буфер событий inotify и позвать cb.
func (w *watcher) dispatch(buf []byte, cb func(string)) {
	for off := 0; off+unix.SizeofInotifyEvent <= len(buf); {
		hdr := (*unix.InotifyEvent)(unsafe.Pointer(unsafe.SliceData(buf[off:])))
		// Len — длина имени с завершающим NUL; за границами буфера быть не
		// может. Если прочитался мусор (гонка с закрытием fd) — разбор стоп.
		if int(hdr.Len) < 0 || off+unix.SizeofInotifyEvent+int(hdr.Len) > len(buf) {
			return
		}
		name := ""
		if hdr.Len > 0 {
			name = inotifyName(buf[off+unix.SizeofInotifyEvent : off+int(hdr.Len)])
		}
		if hdr.Mask&unix.IN_Q_OVERFLOW != 0 {
			cb("overflow")
		} else if hdr.Mask&(unix.IN_CREATE|unix.IN_DELETE|unix.IN_MOVED_FROM|
			unix.IN_MOVED_TO|unix.IN_MODIFY|unix.IN_ATTRIB|unix.IN_ONLYDIR) != 0 {
			cb(name)
		}
		off += unix.SizeofInotifyEvent + int(hdr.Len)
	}
}

// inotifyName — имя события из буфера (inotify fname — NUL-terminated).
func inotifyName(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

// Close — остановить наблюдение и закрыть fd. Идемпотентно.
func (w *watcher) Close() {
	select {
	case <-w.closed:
		return
	default:
	}
	close(w.closed)
	unix.Close(w.fd)
}
