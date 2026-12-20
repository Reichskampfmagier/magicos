package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestParseURIs(t *testing.T) {
	// uri-list из внешнего FM: CRLF, комментарии, %20, пустые строки
	text := "# comment\r\nfile:///home/u/a%20b.txt\r\n\r\nfile:///home/u/%D0%B2.txt\r\nnot-a-uri\r\n"
	got := ParseURIs([]byte(text))
	want := []string{"/home/u/a b.txt", "/home/u/в.txt"}
	if len(got) != len(want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestFormatURIsRoundTrip(t *testing.T) {
	paths := []string{"/home/u/a b.txt", "/home/u/100%.txt", "/home/u/привет.txt", "/home/u/semi;colon"}
	data := FormatURIs(paths)
	got := ParseURIs(data)
	if len(got) != len(paths) {
		t.Fatalf("round trip: got %q, want %q", got, paths)
	}
	for i := range paths {
		if got[i] != paths[i] {
			t.Fatalf("round trip[%d]: got %q, want %q", i, got[i], paths[i])
		}
	}
}

func TestParseGnome(t *testing.T) {
	paths, cut := ParseGnome([]byte("cut\r\nfile:///home/u/a.txt\r\nfile:///home/u/b.txt\r\n"))
	if !cut {
		t.Fatal("cut not detected")
	}
	if len(paths) != 2 || paths[0] != "/home/u/a.txt" || paths[1] != "/home/u/b.txt" {
		t.Fatalf("gnome cut paths: %q", paths)
	}
	paths, cut = ParseGnome([]byte("copy\nfile:///home/u/a.txt\n"))
	if cut {
		t.Fatal("copy reported as cut")
	}
	if len(paths) != 1 || paths[0] != "/home/u/a.txt" {
		t.Fatalf("gnome copy paths: %q", paths)
	}
	if empty, _ := ParseGnome(nil); len(empty) != 0 {
		t.Fatalf("empty gnome: %q", empty)
	}
}

func TestCopyPasteBuffer(t *testing.T) {
	origCopy, origPaste := wlCopyFn, wlPasteFn
	t.Cleanup(func() { wlCopyFn, wlPasteFn = origCopy, origPaste })

	var memMime string
	var memData []byte
	wlCopyFn = func(mime string, data []byte) error { memMime, memData = mime, data; return nil }
	wlPasteFn = func(mime string) ([]byte, error) {
		if mime == memMime {
			return memData, nil
		}
		return nil, nil
	}

	paths := []string{"/home/u/a.txt", "/home/u/b.txt"}
	if err := CopyBuffer(paths, false); err != nil {
		t.Fatal(err)
	}
	if memMime != "text/uri-list" {
		t.Fatalf("copy mime = %q", memMime)
	}
	got, cut, err := PasteBuffer()
	if err != nil || cut {
		t.Fatalf("paste copy: %v cut=%v", err, cut)
	}
	if len(got) != 2 || got[0] != paths[0] || got[1] != paths[1] {
		t.Fatalf("paste copy paths: %q", got)
	}

	// вырезание: буфер другой формы, cut доходит
	if err := CopyBuffer(paths, true); err != nil {
		t.Fatal(err)
	}
	if memMime != "x-special/gnome-copied-files" {
		t.Fatalf("cut mime = %q", memMime)
	}
	got, cut, err = PasteBuffer()
	if err != nil || !cut {
		t.Fatalf("paste cut: %v cut=%v", err, cut)
	}
	if len(got) != 2 || got[0] != paths[0] {
		t.Fatalf("paste cut paths: %q", got)
	}
}

func TestPasteEmpty(t *testing.T) {
	origCopy, origPaste := wlCopyFn, wlPasteFn
	t.Cleanup(func() { wlCopyFn, wlPasteFn = origCopy, origPaste })
	wlCopyFn = func(string, []byte) error { return nil }
	wlPasteFn = func(string) ([]byte, error) { return nil, nil }
	_, _, err := PasteBuffer()
	if err == nil || !strings.Contains(err.Error(), "clipboard empty") {
		t.Fatalf("want clipboard empty, got %v", err)
	}
}

func TestPasteNoWlCopy(t *testing.T) {
	origCopy, origPaste := wlCopyFn, wlPasteFn
	t.Cleanup(func() { wlCopyFn, wlPasteFn = origCopy, origPaste })
	notFound := fmt.Errorf("%w", exec.ErrNotFound)
	wlCopyFn = func(string, []byte) error { return notFound }
	wlPasteFn = func(string) ([]byte, error) { return nil, notFound }
	_, _, err := PasteBuffer()
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("want not found, got %v", err)
	}
	// CopyBuffer тоже сообщает, что wl-copy нет
	if err := CopyBuffer([]string{"/x"}, false); err == nil || !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("CopyBuffer should propagate not-found: %v", err)
	}
}

// Nautilus, вырезая, кладёт и gnome-copied-files («cut»), и uri-list:
// вставка — перенос, а не копия.
func TestPasteNautilusCut(t *testing.T) {
	origPaste := wlPasteFn
	t.Cleanup(func() { wlPasteFn = origPaste })
	wlPasteFn = func(mime string) ([]byte, error) {
		switch mime {
		case mimeGnome:
			return []byte("cut\nfile:///a/b.txt"), nil
		case mimeURIs:
			return []byte("file:///a/b.txt\r\n"), nil
		}
		return nil, errors.New("no such type")
	}
	paths, cut, err := PasteBuffer()
	if err != nil || !cut || len(paths) != 1 || paths[0] != "/a/b.txt" {
		t.Fatalf("paths %v cut %v err %v", paths, cut, err)
	}
}

// Без Wayland (консоль, SSH) — понятная ошибка, а не «exit status 1».
func TestNoWayland(t *testing.T) {
	t.Setenv("WAYLAND_DISPLAY", "")
	if _, err := wlPasteFn(mimeURIs); !errors.Is(err, errNoWayland) {
		t.Fatalf("paste: %v", err)
	}
	if err := wlCopyFn(mimeURIs, nil); !errors.Is(err, errNoWayland) {
		t.Fatalf("copy: %v", err)
	}
	origPaste := wlPasteFn
	t.Cleanup(func() { wlPasteFn = origPaste })
	if _, _, err := PasteBuffer(); !errors.Is(err, errNoWayland) {
		t.Fatalf("PasteBuffer: %v", err)
	}
}

// file://<другой компьютер>/… — не здешний файл, пропускается; свой хост
// и localhost — путь как есть.
func TestParseURIsHost(t *testing.T) {
	name, _ := os.Hostname()
	got := ParseURIs([]byte("file://elsewhere.example/x\r\nfile://localhost/y\r\nfile://" + name + "/z\r\n"))
	if len(got) != 2 || got[0] != "/y" || got[1] != "/z" {
		t.Fatalf("got %q", got)
	}
}
