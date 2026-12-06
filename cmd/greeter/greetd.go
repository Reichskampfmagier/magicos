package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
)

// Связь с greetd: сокет из $GREETD_SOCK, сообщения — JSON, перед каждым
// его длина (4 байта, порядок байтов машины — на x86_64 младший первым).
// Протокол: greetd-ipc(7).

// request — запрос к greetd.
type request struct {
	Type     string   `json:"type"`
	Username string   `json:"username,omitempty"`
	Response *string  `json:"response,omitempty"` // нет — просто «дальше» (после info и error)
	Cmd      []string `json:"cmd,omitempty"`
	Env      []string `json:"env,omitempty"`
}

// response — ответ greetd.
type response struct {
	Type        string `json:"type"`              // success, error, auth_message
	ErrorType   string `json:"error_type"`        // auth_error — неверный логин или пароль, error — прочее
	Description string `json:"description"`       // текст ошибки
	MessageType string `json:"auth_message_type"` // visible, secret, info, error
	Message     string `json:"auth_message"`      // текст PAM: «Password: », «account locked…»
}

// Запросы.
func createSession(user string) request { return request{Type: "create_session", Username: user} }
func answer(text string) request        { return request{Type: "post_auth_message_response", Response: &text} }
func next() request                     { return request{Type: "post_auth_message_response"} }
func startSession(cmd []string) request {
	return request{Type: "start_session", Cmd: cmd, Env: []string{}}
}
func cancelSession() request { return request{Type: "cancel_session"} }

// greeter — то, с чем говорит экран входа: greetd или демо (demo.go).
type greeter interface {
	send(request) (response, error)
}

// greetd — настоящий greetd.
type greetd struct{ c net.Conn }

func dialGreetd() (*greetd, error) {
	path := os.Getenv("GREETD_SOCK")
	if path == "" {
		return nil, errors.New("GREETD_SOCK is not set: run under greetd or with --demo")
	}
	c, err := net.Dial("unix", path)
	if err != nil {
		return nil, err
	}
	return &greetd{c}, nil
}

func (g *greetd) send(r request) (response, error) {
	if err := writeMsg(g.c, r); err != nil {
		return response{}, err
	}
	var resp response
	err := readMsg(g.c, &resp)
	return resp, err
}

func writeMsg(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	buf := binary.NativeEndian.AppendUint32(nil, uint32(len(b)))
	_, err = w.Write(append(buf, b...))
	return err
}

func readMsg(r io.Reader, v any) error {
	var n [4]byte
	if _, err := io.ReadFull(r, n[:]); err != nil {
		return err
	}
	size := binary.NativeEndian.Uint32(n[:])
	if size > 1<<20 {
		return fmt.Errorf("greetd: message too long (%d bytes)", size)
	}
	b := make([]byte, size)
	if _, err := io.ReadFull(r, b); err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}
