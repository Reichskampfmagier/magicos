package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"
)

// MIME-типы буфера: text/uri-list — копирование (стандарт freedesktop),
// x-special/gnome-copied-files — вырезание (первая строка «cut»).
const (
	mimeURIs  = "text/uri-list"
	mimeGnome = "x-special/gnome-copied-files"
	mimeText  = "text/plain"
)

// wlCopyFn / wlPasteFn — Seam для тестов: по умолчанию вызывают внешние
// wl-copy и wl-paste; тесты подменяют памятью.
var (
	wlCopyFn = func(mime string, data []byte) error {
		bin, err := exec.LookPath("wl-copy")
		if err != nil {
			return fmt.Errorf("no wl-copy: %w", err)
		}
		cmd := exec.Command(bin, "--type", mime)
		cmd.Stdin = bytes.NewReader(data)
		// wl-copy форкается в фон и отдаёт буфер композитору; нас
		// интересует только то, что он принял данные.
		return cmd.Run()
	}
	wlPasteFn = func(mime string) ([]byte, error) {
		bin, err := exec.LookPath("wl-paste")
		if err != nil {
			return nil, fmt.Errorf("no wl-paste: %w", err)
		}
		return exec.Command(bin, "--type", mime).Output()
	}
	wlClearFn = func() error {
		bin, err := exec.LookPath("wl-copy")
		if err != nil {
			return fmt.Errorf("no wl-copy: %w", err)
		}
		return exec.Command(bin, "--clear").Run()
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
		p := u.Path
		if u.Host != "" && u.Host != "localhost" {
			p = filepath.Join("/", u.Host, u.Path)
		}
		out = append(out, p)
	}
	return out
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

// PasteBuffer — прочитать буфер: сперва uri-list (копирование), потом
// gnome-copied-files (вырезание). Пусто → «clipboard empty»; wl-paste
// отсутствует → «no wl-copy».
func PasteBuffer() (paths []string, cut bool, err error) {
	var missing bool
	if data, perr := wlPasteFn(mimeURIs); perr == nil {
		if paths = ParseURIs(data); len(paths) > 0 {
			return paths, false, nil
		}
	} else if errors.Is(perr, exec.ErrNotFound) {
		missing = true
	}
	if data, perr := wlPasteFn(mimeGnome); perr == nil {
		if paths, cut = ParseGnome(data); len(paths) > 0 {
			return paths, cut, nil
		}
	} else if errors.Is(perr, exec.ErrNotFound) {
		missing = true
	}
	if missing {
		return nil, false, errors.New("no wl-copy")
	}
	return nil, false, errClipEmpty
}

// CopyTextBuffer — положить обычный текст в буфер (Alt+C: имя/путь).
func CopyTextBuffer(text string) error {
	return wlCopyFn(mimeText, []byte(text))
}
