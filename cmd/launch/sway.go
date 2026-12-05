package main

import (
	"cmp"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Что уже запущено — по окнам sway (IPC: get_tree), а не по своему
// списку: состояние живёт в системе. Пока лаунчер работает, он слушает
// события окон и обновляет отметки.

// Типы сообщений IPC sway (i3-ipc).
const (
	ipcCommand   = 0
	ipcSubscribe = 2
	ipcTree      = 4
)

var ipcMagic = []byte("i3-ipc")

// window — окно sway.
type window struct {
	ID      int64  // con_id
	AppID   string // app_id (Wayland)
	Class   string // класс окна X11 (XWayland)
	Focused bool
	Output  string // имя выхода (монитора), на котором окно
}

// windowsMsg — окна sway сейчас (err — sway недоступен).
type windowsMsg struct {
	wins []window
	err  error
}

// windowEventMsg — окна изменились (открылось, закрылось, фокус).
type windowEventMsg struct{}

// focusedMsg — переключились на окно приложения (или не вышло).
type focusedMsg struct{ err error }

// ipc — одно сообщение sway: отправить и прочитать ответ.
func ipc(conn io.ReadWriter, typ uint32, payload []byte) ([]byte, error) {
	if err := ipcSend(conn, typ, payload); err != nil {
		return nil, err
	}
	_, data, err := ipcRead(conn)
	return data, err
}

func ipcSend(w io.Writer, typ uint32, payload []byte) error {
	msg := make([]byte, 0, 14+len(payload))
	msg = append(msg, ipcMagic...)
	msg = binary.NativeEndian.AppendUint32(msg, uint32(len(payload)))
	msg = binary.NativeEndian.AppendUint32(msg, typ)
	msg = append(msg, payload...)
	_, err := w.Write(msg)
	return err
}

func ipcRead(r io.Reader) (typ uint32, data []byte, err error) {
	head := make([]byte, 14)
	if _, err := io.ReadFull(r, head); err != nil {
		return 0, nil, err
	}
	if string(head[:6]) != string(ipcMagic) {
		return 0, nil, errors.New("sway ipc: bad reply")
	}
	n := binary.NativeEndian.Uint32(head[6:10])
	typ = binary.NativeEndian.Uint32(head[10:14])
	data = make([]byte, n)
	_, err = io.ReadFull(r, data)
	return typ, data, err
}

func dialSway() (net.Conn, error) {
	sock := os.Getenv("SWAYSOCK")
	if sock == "" {
		return nil, errors.New("sway is not running")
	}
	return net.Dial("unix", sock)
}

// loadWindows — окна sway в фоне.
func loadWindows() tea.Cmd {
	return func() tea.Msg {
		conn, err := dialSway()
		if err != nil {
			return windowsMsg{err: err}
		}
		defer conn.Close()
		data, err := ipc(conn, ipcTree, nil)
		if err != nil {
			return windowsMsg{err: err}
		}
		wins, err := parseTree(data)
		return windowsMsg{wins, err}
	}
}

// parseTree — окна из ответа get_tree.
func parseTree(data []byte) ([]window, error) {
	type node struct {
		ID       int64  `json:"id"`
		Type     string `json:"type"`
		Name     string `json:"name"`
		AppID    string `json:"app_id"`
		PID      int    `json:"pid"`
		Focused  bool   `json:"focused"`
		WinProps struct {
			Class string `json:"class"`
		} `json:"window_properties"`
		Nodes    []node `json:"nodes"`
		Floating []node `json:"floating_nodes"`
	}
	var root node
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	var out []window
	var walk func(n node, output string)
	walk = func(n node, output string) {
		if n.Type == "output" {
			output = n.Name
		}
		if (n.Type == "con" || n.Type == "floating_con") && (n.AppID != "" || n.WinProps.Class != "") {
			out = append(out, window{ID: n.ID, AppID: n.AppID, Class: n.WinProps.Class, Focused: n.Focused, Output: output})
		}
		for _, c := range n.Nodes {
			walk(c, output)
		}
		for _, c := range n.Floating {
			walk(c, output)
		}
	}
	walk(root, "")
	return out, nil
}

// watchWindows подписывается на события окон sway. Подписка — на всё
// время работы лаунчера: событий мало, а перечитывать окна нужно, пока он
// открыт. nil — sway недоступен.
func watchWindows() (net.Conn, error) {
	conn, err := dialSway()
	if err != nil {
		return nil, err
	}
	if _, err := ipc(conn, ipcSubscribe, []byte(`["window"]`)); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

// nextWindowEvent ждёт следующего события окон. Соединение закрылось —
// команда больше не повторяется.
func nextWindowEvent(conn net.Conn) tea.Cmd {
	if conn == nil {
		return nil
	}
	return func() tea.Msg {
		if _, _, err := ipcRead(conn); err != nil {
			return nil
		}
		return windowEventMsg{}
	}
}

// focusWindow переключает sway на окно id (рабочий стол — как обычно).
func focusWindow(id int64) tea.Cmd {
	return func() tea.Msg {
		conn, err := dialSway()
		if err != nil {
			return focusedMsg{err}
		}
		defer conn.Close()
		data, err := ipc(conn, ipcCommand, []byte("[con_id="+strconv.FormatInt(id, 10)+"] focus"))
		if err != nil {
			return focusedMsg{err}
		}
		var res []struct {
			Success bool   `json:"success"`
			Error   string `json:"error"`
		}
		if json.Unmarshal(data, &res) == nil && len(res) > 0 && !res[0].Success {
			return focusedMsg{errors.New(res[0].Error)}
		}
		return focusedMsg{}
	}
}

// windowsOf — окна приложения a. Сопоставление честное: только точное
// совпадение (без учёта регистра) app_id или класса окна с одним из имён
// приложения — StartupWMClass, id .desktop-файла, имя исполняемого файла.
// Не уверен — не отмечаем.
func windowsOf(a app, wins []window) []window {
	names := matchNames(a)
	var out []window
	for _, w := range wins {
		for _, n := range names {
			if strings.EqualFold(w.AppID, n) || strings.EqualFold(w.Class, n) {
				out = append(out, w)
				break
			}
		}
	}
	slices.SortFunc(out, func(x, y window) int { return cmp.Compare(x.ID, y.ID) })
	return out
}

// matchNames — имена, под которыми окно приложения a видно в sway.
func matchNames(a app) []string {
	var names []string
	if a.WMClass != "" {
		names = append(names, a.WMClass)
	}
	names = append(names, strings.TrimSuffix(a.ID, ".desktop"))
	if !a.Terminal && len(a.Exec) > 0 {
		// Программа в терминале — окно kitty, а не её имя: не сравниваем.
		names = append(names, filepath.Base(a.Exec[0]))
	}
	return names
}

// nextWindow — на какое окно переключиться: после окна в фокусе, если
// оно среди wins (повторный Enter перебирает окна), иначе первое.
func nextWindow(wins []window) window {
	for i, w := range wins {
		if w.Focused {
			return wins[(i+1)%len(wins)]
		}
	}
	return wins[0]
}
