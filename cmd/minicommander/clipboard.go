package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// MIME-типы буфера: text/uri-list — копирование (стандарт freedesktop),
// x-special/gnome-copied-files — вырезание (первая строка «cut»).
const (
	mimeURIs  = "text/uri-list"
	mimeGnome = "x-special/gnome-copied-files"
	mimeText  = "text/plain"
)

// clipTimeout — дольше wl-copy/wl-paste не ждём: композитор, который не
// отвечает, не должен вешать проводник.
const clipTimeout = 3 * time.Second

// errNoWayland — буфера Wayland нет (консоль, SSH).
var errNoWayland = errors.New("no Wayland clipboard")

// wlCommand — wl-copy или wl-paste с таймаутом; Wayland нет — errNoWayland.
func wlCommand(name string, args ...string) (*exec.Cmd, context.CancelFunc, error) {
	if os.Getenv("WAYLAND_DISPLAY") == "" {
		return nil, nil, errNoWayland
	}
	bin, err := exec.LookPath(name)
	if err != nil {
		return nil, nil, fmt.Errorf("no %s: %w", name, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), clipTimeout)
	return exec.CommandContext(ctx, bin, args...), cancel, nil
}

// wlCopyFn / wlPasteFn / wlClearFn — Seam для тестов: по умолчанию
// вызывают внешние wl-copy и wl-paste; тесты подменяют памятью.
var (
	wlCopyFn = func(mime string, data []byte) error {
		cmd, cancel, err := wlCommand("wl-copy", "--type", mime)
		if err != nil {
			return err
		}
		defer cancel()
		cmd.Stdin = bytes.NewReader(data)
		// wl-copy форкается в фон и отдаёт буфер композитору; нас
		// интересует только то, что он принял данные. Его вывод не
		// читаем: фоновая половина держала бы трубу, и Run ждал бы её.
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("wl-copy: %w", err)
		}
		return nil
	}
	wlPasteFn = func(mime string) ([]byte, error) {
		cmd, cancel, err := wlCommand("wl-paste", "--no-newline", "--type", mime)
		if err != nil {
			return nil, err
		}
		defer cancel()
		return cmd.Output()
	}
	wlClearFn = func() error {
		cmd, cancel, err := wlCommand("wl-copy", "--clear")
		if err != nil {
			return err
		}
		defer cancel()
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("wl-copy: %w", err)
		}
		return nil
	}
)

// errClipEmpty — в буфере нет путей: вставлять нечего.
var errClipEmpty = errors.New("clipboard empty")

// ClearBuffer — опустошить буфер обмена: вырезанное вставляется один раз,
// после этого вставлять его снова нечего.
func ClearBuffer() error { return wlClearFn() }

// ParseURIs — разобрать text/uri-list: строки file://…, комментарии «#»,
// пустые строки и не-URI пропускаются; percent-encoding раскодирован
// (url.Parse сам декодирует u.Path). CRLF — тоже.
func ParseURIs(text []byte) []string {
	var out []string
	for _, line := range strings.Split(string(text), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		u, err := url.Parse(line)
		if err != nil || u.Scheme != "file" {
			continue
		}
		if !localHost(u.Host) {
			continue // файл на другом компьютере — здесь его нет
		}
		out = append(out, u.Path)
	}
	return out
}

// localHost — хост из file:// — этот компьютер: пусто, localhost или
// своё имя.
func localHost(h string) bool {
	if h == "" || h == "localhost" {
		return true
	}
	name, err := os.Hostname()
	return err == nil && strings.EqualFold(h, name)
}

// FormatURIs — собрать text/uri-list из путей (одна строка file://… на путь,
// CRLF, как требует спецификация).
func FormatURIs(paths []string) []byte {
	var b strings.Builder
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			abs = p
		}
		u := &url.URL{Scheme: "file", Path: abs}
		b.WriteString(u.String())
		b.WriteString("\r\n")
	}
	return []byte(b.String())
}

// ParseGnome — разобрать x-special/gnome-copied-files: первая строка
// «cut» или «copy», дальше file:// URI.
func ParseGnome(text []byte) (paths []string, cut bool) {
	s := strings.TrimRight(string(text), "\r\n")
	if s == "" {
		return nil, false
	}
	lines := strings.Split(s, "\n")
	cut = strings.TrimSpace(lines[0]) == "cut"
	return ParseURIs([]byte(strings.Join(lines[1:], "\n"))), cut
}

// CopyBuffer — положить пути в буфер обмена Wayland: вырезание — в форме
// gnome-copied-files (первая строка «cut»), копирование — uri-list.
func CopyBuffer(paths []string, cut bool) error {
	if len(paths) == 0 {
		return errors.New("clipboard empty")
	}
	var mime string
	var data []byte
	if cut {
		mime = mimeGnome
		var b strings.Builder
		b.WriteString("cut\n")
		b.Write(FormatURIs(paths))
		data = []byte(b.String())
	} else {
		mime = mimeURIs
		data = FormatURIs(paths)
	}
	return wlCopyFn(mime, data)
}

// PasteBuffer — прочитать буфер: сперва gnome-copied-files (там видно,
// вырезано или скопировано: Nautilus, вырезая, кладёт и его, и uri-list),
// потом uri-list (копирование). Пусто → errClipEmpty; нет Wayland или
// wl-paste — эта ошибка.
func PasteBuffer() (paths []string, cut bool, err error) {
	var hard error
	if data, perr := wlPasteFn(mimeGnome); perr == nil {
		if paths, cut = ParseGnome(data); len(paths) > 0 {
			return paths, cut, nil
		}
	} else if errors.Is(perr, exec.ErrNotFound) || errors.Is(perr, errNoWayland) {
		hard = perr
	}
	if data, perr := wlPasteFn(mimeURIs); perr == nil {
		if paths = ParseURIs(data); len(paths) > 0 {
			return paths, false, nil
		}
	} else if errors.Is(perr, exec.ErrNotFound) || errors.Is(perr, errNoWayland) {
		hard = perr
	}
	if hard != nil {
		return nil, false, hard
	}
	return nil, false, errClipEmpty
}

// CopyTextBuffer — положить обычный текст в буфер (Alt+C: имя/путь).
func CopyTextBuffer(text string) error {
	return wlCopyFn(mimeText, []byte(text))
}
