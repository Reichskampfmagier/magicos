package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// История буфера живёт в cliphist (его база — ~/.cache/cliphist/db, пишет
// её служба magicos-clipboard): clip её только показывает и меняет —
// командами cliphist. Свои у clip только закрепы (pins.go).

// PreviewWidth — сколько знаков записи показывает cliphist list: по ним же
// идёт поиск.
const PreviewWidth = 500

// entry — запись истории.
type entry struct {
	ID      string // номер в cliphist
	Preview string // текст в одну строку (cliphist сжимает пробелы и переводы строк)
	Image   bool   // картинка: Preview тогда — «png 996×95 · 18 KiB»
	Mime    string // тип для wl-copy: у картинок image/png и т. п., у текста ""
}

// parseList разбирает вывод cliphist list: «номер<TAB>превью» на строку,
// новые сверху.
func parseList(out []byte) []entry {
	var es []entry
	for _, line := range strings.Split(string(out), "\n") {
		id, preview, ok := strings.Cut(line, "\t")
		if !ok || id == "" {
			continue
		}
		e := entry{ID: id, Preview: preview}
		if p, mime, ok := binaryPreview(preview); ok {
			e.Preview, e.Mime, e.Image = p, mime, true
		}
		es = append(es, e)
	}
	return es
}

// binaryPreview — превью двоичной записи cliphist «[[ binary data 18 KiB png
// 996x95 ]]» по-нашему: «png 996×95 · 18 KiB» и тип для wl-copy.
func binaryPreview(p string) (preview, mime string, ok bool) {
	in, ok := strings.CutPrefix(p, "[[ binary data ")
	if !ok {
		return "", "", false
	}
	in, ok = strings.CutSuffix(in, " ]]")
	f := strings.Fields(in)
	if !ok || len(f) < 3 {
		return "", "", false
	}
	size, format := f[0]+" "+f[1], f[2]
	preview = format
	if len(f) > 3 {
		preview += " " + strings.Replace(f[3], "x", "×", 1)
	}
	preview += " · " + size
	if !strings.Contains(format, "/") {
		mime = "image/" + format
	}
	return preview, mime, true
}

// run — команда с вводом in; вывод — stdout. Ошибка — с текстом stderr.
func run(in []byte, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	if in != nil {
		cmd.Stdin = bytes.NewReader(in)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("no %s", name)
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, errors.New(msg)
		}
	}
	return out, err
}

// listHistory — записи истории, новые сверху.
func listHistory() ([]entry, error) {
	out, err := run(nil, "cliphist", "-preview-width", fmt.Sprint(PreviewWidth), "list")
	return parseList(out), err
}

// decode — содержимое записи id.
func decode(id string) ([]byte, error) { return run(nil, "cliphist", "decode", id) }

// deleteEntries убирает записи из истории.
func deleteEntries(es []entry) error {
	if len(es) == 0 {
		return nil
	}
	var in strings.Builder
	for _, e := range es {
		in.WriteString(e.ID + "\t\n")
	}
	_, err := run([]byte(in.String()), "cliphist", "delete")
	return err
}

// wipe очищает всю историю cliphist. Закрепы живут отдельно и остаются.
func wipe() error {
	_, err := run(nil, "cliphist", "wipe")
	return err
}

// store кладёт data в историю новой записью (для снятого закрепа, которого
// в истории уже нет).
func store(data []byte) error {
	_, err := run(data, "cliphist", "store")
	return err
}

// current — что сейчас в буфере обмена (пусто — ничего или не вышло).
func current() []byte {
	out, _ := run(nil, "wl-paste", "-n")
	return out
}

// copyData кладёт data в буфер обмена: wl-copy остаётся в фоне и отдаёт
// данные, пока буфер не займёт кто-то другой. Своя сессия — чтобы его не
// задело закрытие терминала. Служба magicos-clipboard тут же положит
// запись в историю — она станет первой.
//
// Ошибки wl-copy — в файл, а не в канал: фоновый wl-copy держит свой
// stderr открытым, и ожидание канала длилось бы до следующего копирования
// (первый Enter «не срабатывал», второй находил запись уже под другим
// номером).
func copyData(data []byte, mime string) error {
	args := []string{}
	if mime != "" {
		args = append(args, "--type", mime)
	}
	cmd := exec.Command("wl-copy", args...)
	cmd.Stdin = bytes.NewReader(data)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = os.Environ()
	stderr, err := os.CreateTemp("", "clip-wl-copy-*")
	if err != nil {
		return err
	}
	os.Remove(stderr.Name()) // файл живёт, пока открыт
	defer stderr.Close()
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return errors.New("no wl-copy")
		}
		if msg, _ := io.ReadAll(io.NewSectionReader(stderr, 0, 4096)); len(bytes.TrimSpace(msg)) > 0 {
			return errors.New(strings.TrimSpace(string(msg)))
		}
		return err
	}
	return nil
}

// same — одно ли содержимое (без перевода строки в конце: wl-paste и
// программы ставят его по-разному).
func same(a, b []byte) bool {
	return len(a) > 0 && bytes.Equal(bytes.TrimRight(a, "\n"), bytes.TrimRight(b, "\n"))
}
