package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/sys/unix"
)

// База — папка lagezentrum внутри архива arkancrypt или своя папка
// (выбирается на экране первого входа, setup.go). Lagezentrum архив не
// открывает и не закрывает: он видит только, есть база или нет. Путь в
// архиве — ссылка, которую ведёт arkancrypt; проверяется каждый раз,
// настоящая точка монтирования не запоминается.
//
// Архив открыли или закрыли — меняется таблица монтирования, и
// /proc/self/mountinfo сообщает об этом через poll (проверено: сигнал
// приходит сразу). Ссылку arkancrypt ставит чуть позже монтирования,
// поэтому после сигнала база проверяется ещё несколько раз. Не вышло
// следить за таблицей — проверка по таймеру.

// BaseEnv — путь к тестовой папке вместо места из настроек: для
// разработки и тестов (в помощи не упоминается).
const BaseEnv = "LAGEZENTRUM_BASE"

// Где может жить база (settings.Store).
const (
	StoreArkan  = "arkancrypt"
	StoreFolder = "folder"
)

// MarkerDir — служебная папка Lagezentrum в базе. По ней видно, что база
// есть: удалили данные — её нет, и снова экран первого входа.
const MarkerDir = ".lagezentrum"

// Когда проверять базу после изменения таблицы монтирования, и как часто
// — без неё (запасной путь, тестовая папка).
var (
	recheck  = []time.Duration{100 * time.Millisecond, 500 * time.Millisecond, 2 * time.Second}
	PollBase = time.Second
)

// arkanBase — папка базы в архиве arkancrypt: ссылка, которую ведёт
// arkancrypt; пока архив закрыт, никуда не ведёт.
func arkanBase() string {
	return filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "arkancrypt", "mnt", "lagezentrum")
}

// defaultBase — папка по умолчанию для базы вне архива.
func defaultBase() string {
	p, err := expandPath(DefaultFolder)
	if err != nil {
		return ""
	}
	return p
}

// locate — где база. Два способа найти её: настройки и скан (архив и
// папка по умолчанию). База одна, и у архива приоритет: база в архиве
// открывается, что бы ни было записано в настройках. found — база есть;
// locked — по настройкам база в архиве, а он недоступен: тогда ждём его,
// а не сканируем дальше. Тестовая папка из BaseEnv — только она.
func (m model) locate() (path, store string, found, locked bool) {
	if m.envBase != "" {
		return m.envBase, StoreFolder, isBase(m.envBase), false
	}
	if a := arkanBase(); isBase(a) {
		return a, StoreArkan, true, false
	}
	if m.set.Store == StoreArkan && !m.arkanOK {
		return "", StoreArkan, false, true
	}
	if m.set.Store == StoreFolder && isBase(m.set.Folder) {
		return m.set.Folder, StoreFolder, true, false
	}
	if d := defaultBase(); isBase(d) {
		return d, StoreFolder, true, false
	}
	return "", "", false, false
}

// isDir — путь ведёт в папку.
func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// isBase — в папке база Lagezentrum: есть служебная папка.
func isBase(path string) bool { return path != "" && isDir(filepath.Join(path, MarkerDir)) }

// workDir — рабочая папка Neovim: пустая служебная папка вне архива,
// чтобы ни Lagezentrum, ни Neovim не держали архив занятым.
func workDir() (string, error) {
	run := os.Getenv("XDG_RUNTIME_DIR")
	if run == "" {
		return "", errors.New("XDG_RUNTIME_DIR not set")
	}
	dir := filepath.Join(run, "lagezentrum")
	return dir, os.MkdirAll(dir, 0o700)
}

// firstNote — заметка, которую открыть: первая .md в корне базы. Пока
// дерева нет (этап 1.3), так открывается тестовая заметка архива.
func firstNote(base string) string {
	entries, err := os.ReadDir(base)
	if err != nil {
		return ""
	}
	var names []string
	for _, e := range entries {
		if n := e.Name(); e.Type().IsRegular() && strings.HasSuffix(n, ".md") && !strings.HasPrefix(n, ".") {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

// mountsMsg — таблица монтирования изменилась (err — следить не вышло).
type mountsMsg struct{ err error }

// baseCheckMsg — пора проверить, на месте ли база.
type baseCheckMsg struct{}

// openMounts — /proc/self/mountinfo, прочитанный до конца: poll сообщит
// о следующем изменении. Тестовая папка — не следим.
func openMounts() *os.File {
	if os.Getenv(BaseEnv) != "" {
		return nil
	}
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil
	}
	drain(f)
	return f
}

// drain — дочитать таблицу: без этого poll сообщает сразу же снова.
func drain(f *os.File) {
	f.Seek(0, 0)
	buf := make([]byte, 1<<16)
	for {
		if n, err := f.Read(buf); n == 0 || err != nil {
			return
		}
	}
}

// watchMounts — ждать изменения таблицы монтирования.
func watchMounts(f *os.File) tea.Cmd {
	return func() tea.Msg {
		fds := []unix.PollFd{{Fd: int32(f.Fd()), Events: unix.POLLPRI | unix.POLLERR}}
		for {
			_, err := unix.Poll(fds, -1)
			if errors.Is(err, unix.EINTR) {
				continue
			}
			if err != nil {
				return mountsMsg{err}
			}
			drain(f)
			return mountsMsg{}
		}
	}
}

// checkAfter — проверить базу через d.
func checkAfter(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return baseCheckMsg{} })
}

// watchBase — начать следить за базой и сразу проверить её.
func (m model) watchBase() tea.Cmd {
	if m.mounts == nil {
		return tea.Batch(checkBase, checkAfter(PollBase))
	}
	return tea.Batch(checkBase, watchMounts(m.mounts))
}

func checkBase() tea.Msg { return baseCheckMsg{} }

// mountsChanged — архив, может быть, открыли или закрыли.
func (m model) mountsChanged(msg mountsMsg) (model, tea.Cmd) {
	if msg.err != nil { // следить не вышло — по таймеру
		m.mounts.Close()
		m.mounts = nil
		return m, checkAfter(PollBase)
	}
	cmds := []tea.Cmd{checkBase, watchMounts(m.mounts)}
	for _, d := range recheck {
		cmds = append(cmds, checkAfter(d))
	}
	return m, tea.Batch(cmds...)
}

// baseCheck — база появилась (запустить Neovim) или пропала (всё
// сбросить). Пока база открыта, другую не ищем: пропала — тогда поиск
// заново. Без базы — экран первого входа, а если база в архиве и архив
// недоступен — экран «нет доступа к архиву» (closed.go). Нашлась, пока
// открыт экран первого входа, — сначала «existing data found, opening»
// (setup.go).
func (m model) baseCheck() (model, tea.Cmd) {
	var tick tea.Cmd
	if m.mounts == nil {
		tick = checkAfter(PollBase)
	}
	m.checked = true
	m.arkanOK = isDir(arkanBase())
	if m.open {
		if isBase(m.base) {
			return m, tick
		}
		m = m.baseClosed()
	}
	if m.setup.opening() {
		return m, tick // уже открываем найденную
	}
	path, store, found, locked := m.locate()
	m.locked = locked
	switch {
	case found && m.setup.shown && !locked:
		m, cmd := m.foundBase(path, store)
		return m, tea.Batch(tick, cmd)
	case found:
		m, cmd := m.openBase(path, store)
		return m, tea.Batch(tick, cmd)
	case !locked && !m.setup.shown:
		m.setup = newSetup(m.set)
	}
	return m, tick
}

// openBase — открыть базу и запомнить, где она (если нашлась сканом —
// теперь она в настройках).
func (m model) openBase(path, store string) (model, tea.Cmd) {
	m.base = path
	m.open, m.err, m.locked, m.setup = true, "", false, setupForm{}
	var save tea.Cmd
	if m.envBase == "" {
		folder := ""
		if store == StoreFolder {
			folder = path
		}
		if m.set.Store != store || m.set.Folder != folder {
			m.set.Store, m.set.Folder = store, folder
			save = m.save()
		}
	}
	// Вкладки прошлого запуска; Neovim открывает текущую, остальные — при
	// переходе на них. Вкладок нет — первая заметка, вкладку она получит,
	// когда Neovim её откроет.
	m.tabs, m.nums, m.tab = loadTabs(path)
	m.file = firstNote(path)
	if len(m.tabs) > 0 {
		m.file = m.tabs[m.tab]
	}
	m.tree = loadTree(path)
	m.watch.Close()
	m.watch = nil
	if m.out != nil {
		if w, err := newTreeWatch(path, m.out.Send); err == nil {
			m.watch = w
		} else {
			m.err = "watch: " + err.Error() // дерево работает и так, только без обновлений снаружи
		}
	}
	dirs := []string{""}
	for d := range m.tree.open {
		dirs = append(dirs, d)
	}
	return m, tea.Batch(save, m.newEditor(), readTree(path, dirs...))
}

// baseClosed — архив закрыли: Neovim завершается вместе с текстами,
// открытые файлы сбрасываются.
func (m model) baseClosed() model {
	if m.ed != nil {
		go m.ed.stop()
	}
	m.open, m.ed, m.scr, m.file = false, nil, nil, ""
	m.pos, m.asked, m.restarts, m.nvimDown = [2]int{}, [2]int{}, nil, false
	m.pressed, m.argNext, m.menu = false, false, false
	m.format, m.nearHeads = formatMenu{}, nil
	m.tree, m.tabs, m.nums, m.conflicts = treeState{}, nil, nil, nil // имена из базы — только пока она открыта
	m.watch.Close()
	m.watch = nil
	return m
}

// sender — куда Neovim шлёт сообщения: в программу (main ставит p.Send,
// когда программа уже создана).
type sender struct{ send func(tea.Msg) }

func (s *sender) Send(msg tea.Msg) {
	if s != nil && s.send != nil {
		s.send(msg)
	}
}

// newEditor — новый Neovim для открытой базы.
func (m *model) newEditor() tea.Cmd {
	ed := newEditor()
	ed.send = m.out.Send
	m.ed = ed
	return m.startEditor()
}
