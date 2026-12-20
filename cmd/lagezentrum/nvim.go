package main

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/neovim/go-client/nvim"
)

// Встроенный Neovim: невидимый процесс (--embed), один на приложение.
// Он присылает события интерфейса (screen.go), Lagezentrum шлёт ему
// клавиши и размер.
//
// Запросы к Neovim идут через очередь в отдельной горутине, по порядку:
// Update никогда не ждёт Neovim, поэтому окно не замирает, даже если
// Neovim задумался.

// uiOptions — что Neovim рисует сам, а что отдаёт нам. Сетка одна, цвета
// rgb. Вкладки (ext_tabline), командную строку, меню дополнения и
// сообщения Neovim не рисует: их рисует Lagezentrum (cmdview.go). Вся
// сетка — под текст, строки команд в ней нет.
var uiOptions = map[string]any{
	"rgb":           true,
	"ext_linegrid":  true,
	"ext_tabline":   true,
	"ext_cmdline":   true,
	"ext_popupmenu": true,
	"ext_messages":  true,
}

// setupLua — настройки Neovim после запуска: без строки состояния и
// линейки (режим и позиция — в нижней линии рамки), мягкий перенос
// строк, системный буфер — только явной командой. О движении курсора
// Neovim сообщает сам: строка и столбец в знаках (не в байтах).
const setupLua = `
local o = vim.o
o.laststatus = 0
o.showtabline = 0
o.ruler = false
o.showmode = false
o.showcmd = false
o.shortmess = o.shortmess .. 'I'
o.wrap = true
o.linebreak = true
o.breakindent = true
o.clipboard = ''
o.swapfile = false
o.undofile = false
o.signcolumn = 'auto' -- поле для меток (marks.go) — только когда они есть
o.mouse = 'a'          -- мышь передаёт Lagezentrum (mouse.go)
o.mousemodel = 'extend' -- правая кнопка — без меню Neovim
local function cursor()
	vim.rpcnotify(0, 'lagezentrum', 'cursor', vim.fn.line('.'), vim.fn.charcol('.'))
end
vim.api.nvim_create_autocmd({'CursorMoved', 'CursorMovedI', 'BufEnter'}, {callback = cursor})
-- Выделение для замены набранным (select) интерфейс называет так же, как
-- обычное, — visual; какое оно, Neovim сообщает сам.
vim.api.nvim_create_autocmd('ModeChanged', {callback = function()
	vim.rpcnotify(0, 'lagezentrum', 'select', vim.fn.mode():match('^[sS\19]') ~= nil)
end})
`

// QueueLen — сколько запросов ждёт Neovim, пока он занят. Очередь полна —
// Neovim не отвечает, запрос теряется (nvimLost).
const QueueLen = 4096

// redrawMsg — события Neovim с прошлого flush до этого включительно:
// готовый кадр.
type redrawMsg struct{ events [][]any }

// nvimStartedMsg — Neovim запущен (err — не вышло).
type nvimStartedMsg struct{ err error }

// nvimExitedMsg — процесс Neovim завершился; ed — чей (после
// перезапуска старый уже не нужен).
type nvimExitedMsg struct{ ed *editor }

// nvimSelectMsg — выделение — select (набранное заменяет его), не visual.
type nvimSelectMsg bool

// nvimCursorMsg — курсор в тексте: строка и столбец в знаках, с 1.
type nvimCursorMsg struct{ line, col int }

// nvimErrMsg — запрос к Neovim не выполнился.
type nvimErrMsg struct{ err error }

// editor — процесс Neovim и очередь запросов к нему. Общий для копий
// модели — указатель.
type editor struct {
	send  func(tea.Msg) // сообщение программе (tea.Program.Send)
	reqs  chan func(*nvim.Nvim) error
	batch [][]any // события с прошлого flush (только горутина событий)

	once    sync.Once
	running atomic.Bool   // очередь запросов работает (Neovim запущен)
	done    chan struct{} // очередь закрыта, Neovim завершён
}

func newEditor() *editor {
	return &editor{reqs: make(chan func(*nvim.Nvim) error, QueueLen), done: make(chan struct{})}
}

// errLost — очередь запросов полна: Neovim не отвечает.
var errLost = errors.New("not responding")

// request — поставить запрос в очередь; false — очередь полна.
func (e *editor) request(f func(*nvim.Nvim) error) bool {
	select {
	case e.reqs <- f:
		return true
	default:
		return false
	}
}

// start — команда: запустить Neovim в папке dir с сеткой w×h и открыть
// file. Запросы, поставленные раньше, выполнятся после запуска.
func (e *editor) start(dir, file string, w, h int) tea.Cmd {
	return func() tea.Msg {
		v, err := nvim.NewChildProcess(
			nvim.ChildProcessArgs("--embed", "--clean", "-n", "-i", "NONE"),
			nvim.ChildProcessDir(dir),
			nvim.ChildProcessServe(false),
			// Свой журнал клиента молчит: он писал бы поверх окна.
			nvim.ChildProcessLogf(func(string, ...any) {}),
		)
		if err != nil {
			return nvimStartedMsg{err}
		}
		if err := v.RegisterHandler("redraw", e.redraw); err != nil {
			v.Close()
			return nvimStartedMsg{err}
		}
		if err := v.RegisterHandler("lagezentrum", e.notify); err != nil {
			v.Close()
			return nvimStartedMsg{err}
		}
		go func() {
			v.Serve()
			e.send(nvimExitedMsg{e})
		}()
		for _, step := range []func() error{
			func() error { return v.ExecLua(setupLua+modeLua+marksLua+quitLua, nil) },
			func() error { return v.AttachUI(max(w, 1), max(h, 1), uiOptions) },
			func() error {
				if file == "" { // все файлы закрыты (:q) — пусто
					return nil
				}
				return v.Command("edit " + escapePath(file))
			},
		} {
			if err := step(); err != nil {
				v.Close()
				return nvimStartedMsg{err}
			}
		}
		e.running.Store(true)
		go e.serve(v)
		return nvimStartedMsg{}
	}
}

// serve выполняет запросы по очереди, пока её не закроют (stop).
func (e *editor) serve(v *nvim.Nvim) {
	defer close(e.done)
	defer v.Close()
	for f := range e.reqs {
		if err := f(v); err != nil {
			e.send(nvimErrMsg{err})
		}
	}
}

// stop — закрыть очередь и дождаться, пока Neovim завершится (не дольше
// секунды). Neovim не запускался — сразу.
func (e *editor) stop() {
	e.once.Do(func() { close(e.reqs) })
	if !e.running.Load() {
		return
	}
	select {
	case <-e.done:
	case <-time.After(time.Second):
	}
}

// redraw — обработчик событий интерфейса. Копит события до flush и
// отдаёт программе пачкой: рисуется только целый кадр.
func (e *editor) redraw(updates ...[]any) {
	for _, u := range updates {
		e.batch = append(e.batch, u)
		if len(u) > 0 && u[0] == "flush" {
			e.send(redrawMsg{e.batch})
			e.batch = nil
		}
	}
}

// notify — свои уведомления из setupLua: rpcnotify(0, 'lagezentrum', …).
func (e *editor) notify(args ...any) {
	if len(args) == 3 && args[0] == "cursor" {
		e.send(nvimCursorMsg{line: toInt(args[1]), col: toInt(args[2])})
	}
	if len(args) == 2 && args[0] == "closed" {
		e.send(nvimClosedMsg{toStr(args[1])})
	}
	if len(args) == 2 && args[0] == "select" {
		b, _ := args[1].(bool)
		e.send(nvimSelectMsg(b))
	}
}

// input — клавиши в нотации Neovim (keys.go).
func (e *editor) input(keys string) bool {
	return e.request(func(v *nvim.Nvim) error {
		_, err := v.Input(keys)
		return err
	})
}

// mouse — событие мыши в клетке сетки (nvim_input_mouse): button —
// left, wheel; action — press, drag, release, up, down; mod — S, C, A.
func (e *editor) mouse(button, action, mod string, row, col int) bool {
	return e.request(func(v *nvim.Nvim) error { return v.InputMouse(button, action, mod, 0, row, col) })
}

// resize — новый размер сетки.
func (e *editor) resize(w, h int) bool {
	return e.request(func(v *nvim.Nvim) error { return v.TryResizeUI(max(w, 1), max(h, 1)) })
}

// lua — выполнить код Lua с аргументами (их код получает через «...»).
func (e *editor) lua(code string, args ...any) bool {
	return e.request(func(v *nvim.Nvim) error { return v.ExecLua(code, nil, args...) })
}

// escapePath — путь для команды :edit: пробелы и особые знаки Ex —
// с обратной косой чертой (как fnameescape).
func escapePath(p string) string {
	var b []rune
	for _, r := range p {
		switch r {
		case ' ', '\t', '\n', '*', '?', '[', '{', '`', '$', '\\', '%', '#', '\'', '"', '|', '!', '<':
			b = append(b, '\\')
		}
		b = append(b, r)
	}
	return string(b)
}
