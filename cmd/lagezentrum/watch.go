package main

import (
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/sys/unix"
)

// Изменения снаружи (файл создан в ex или другой программой) дерево
// узнаёт от inotify: следит за корнем базы и за раскрытыми папками — теми,
// что видны. Изменилась папка — она перечитывается (treeChangedMsg), курсор
// остаётся на своём файле. Как в ex (watch.go): события склеиваются, папка
// перечитывается не чаще раза в Coalesce.
//
// Скрытые имена не в счёт: служебная папка .lagezentrum и временные файлы
// автосохранения (.имя.pid.lagezentrum~) меняются постоянно, а в дереве их
// нет. Сохранённая заметка всё равно видна: временный файл
// переименовывается в неё (IN_MOVED_TO с её именем).
//
// Наблюдение inotify не держит диск занятым: архив закрывается, как и без
// него (ядро само снимает наблюдения, IN_UNMOUNT).

// Coalesce — события чаще этого склеиваются.
const Coalesce = 150 * time.Millisecond

// watchMask — что сообщает inotify о папке.
const watchMask = unix.IN_CREATE | unix.IN_DELETE | unix.IN_MOVED_FROM | unix.IN_MOVED_TO |
	unix.IN_MODIFY | unix.IN_ATTRIB | unix.IN_DELETE_SELF | unix.IN_MOVE_SELF

// treeChangedMsg — папки (от корня базы) изменились снаружи.
type treeChangedMsg struct {
	base string
	dirs []string
}

// treeWatch — наблюдение за папками базы.
type treeWatch struct {
	base   string
	fd     int
	send   func(tea.Msg)
	closed chan struct{}

	mu   sync.Mutex
	wds  map[int]string // наблюдение → папка
	dirs map[string]int // папка → наблюдение
}

// newTreeWatch — следить за папками базы; изменения — сообщением send.
func newTreeWatch(base string, send func(tea.Msg)) (*treeWatch, error) {
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		return nil, err
	}
	w := &treeWatch{base: base, fd: fd, send: send, closed: make(chan struct{}),
		wds: map[int]string{}, dirs: map[string]int{}}
	go w.loop()
	return w, nil
}

// set — следить ровно за папками dirs.
func (w *treeWatch) set(dirs []string) {
	if w == nil {
		return
	}
	want := map[string]bool{}
	for _, d := range dirs {
		want[d] = true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	select {
	case <-w.closed:
		return
	default:
	}
	for d, wd := range w.dirs {
		if !want[d] {
			unix.InotifyRmWatch(w.fd, uint32(wd))
			delete(w.dirs, d)
			delete(w.wds, wd)
		}
	}
	for d := range want {
		if _, ok := w.dirs[d]; ok {
			continue
		}
		// IN_DONT_FOLLOW нет: ссылка на папку в базе раскрывается, как
		// папка, и следить надо за ней.
		wd, err := unix.InotifyAddWatch(w.fd, filepath.Join(w.base, d), watchMask|unix.IN_ONLYDIR)
		if err != nil {
			continue // папки уже нет — дерево узнает при чтении
		}
		if old, ok := w.wds[wd]; ok { // та же папка под другим путём (ссылка)
			delete(w.dirs, old)
		}
		w.wds[wd], w.dirs[d] = d, wd
	}
}

// loop — читать события, пока не Close; fd закрывает сама горутина, когда
// выходит (как в ex).
func (w *treeWatch) loop() {
	defer unix.Close(w.fd)
	buf := make([]byte, 4096*8)
	var last time.Time
	pending := map[string]bool{}
	for {
		select {
		case <-w.closed:
			return
		default:
		}
		pfd := []unix.PollFd{{Fd: int32(w.fd), Events: unix.POLLIN}}
		if _, err := unix.Poll(pfd, 50); err != nil && err != unix.EINTR {
			return
		}
		for {
			n, err := unix.Read(w.fd, buf)
			if err == unix.EINTR {
				continue
			}
			if err != nil || n <= 0 {
				break
			}
			w.collect(buf[:n], pending)
		}
		if len(pending) > 0 && time.Since(last) >= Coalesce {
			msg := treeChangedMsg{base: w.base}
			for d := range pending {
				msg.dirs = append(msg.dirs, d)
			}
			clear(pending)
			last = time.Now()
			w.send(msg)
		}
	}
}

// collect — папки, где что-то изменилось, из буфера событий.
func (w *treeWatch) collect(buf []byte, pending map[string]bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for off := 0; off+unix.SizeofInotifyEvent <= len(buf); {
		hdr := (*unix.InotifyEvent)(unsafe.Pointer(unsafe.SliceData(buf[off:])))
		next := off + unix.SizeofInotifyEvent + int(hdr.Len)
		if next > len(buf) {
			break
		}
		name := strings.TrimRight(string(buf[off+unix.SizeofInotifyEvent:next]), "\x00")
		off = next
		dir, ok := w.wds[int(hdr.Wd)]
		switch {
		case hdr.Mask&unix.IN_Q_OVERFLOW != 0: // очередь переполнилась — перечитать всё
			for d := range w.dirs {
				pending[d] = true
			}
		case !ok:
		case hdr.Mask&unix.IN_IGNORED != 0: // наблюдение снято (папку удалили)
			delete(w.dirs, dir)
			delete(w.wds, int(hdr.Wd))
		case hdr.Mask&(unix.IN_DELETE_SELF|unix.IN_MOVE_SELF) != 0: // папка сама ушла — её видно в родителе
			pending[dir] = true
			if dir != "" {
				pending[parentOf(dir)] = true
			}
		case hdr.Mask&watchMask != 0 && !strings.HasPrefix(name, "."):
			pending[dir] = true
		}
	}
}

// Close — остановить наблюдение. Повторно — ничего.
func (w *treeWatch) Close() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	select {
	case <-w.closed:
	default:
		close(w.closed)
	}
}
