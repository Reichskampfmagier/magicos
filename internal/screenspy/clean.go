package screenspy

import (
	"io/fs"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"
)

// Файлы, которые делает screenspy: автоочистка трогает только их, а не
// всё, что лежит в папке (папку могли сменить на общую).
var (
	shotName   = regexp.MustCompile(`^(Area|Full)_\d{4}-\d{2}-\d{2}_\d{2}-\d{2}-\d{2}(_\d+)?\.png$`)
	recordName = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}_\d{2}-\d{2}-\d{2}_[A-Za-z0-9_.:-]+\.mp4$`)
	replayName = regexp.MustCompile(`^Replay_\d{4}-\d{2}-\d{2}_\d{2}-\d{2}-\d{2}\.mp4$`)
)

// Kind — раздел screenspy с папкой.
type Kind int

const (
	KindShots Kind = iota
	KindRecord
	KindReplay
)

// Dir — папка раздела.
func (s Settings) Dir(k Kind) string {
	switch k {
	case KindRecord:
		return s.RecordDir()
	case KindReplay:
		return s.ReplayDir()
	}
	return s.ShotsDir()
}

// CleanOf — автоочистка раздела.
func (s Settings) CleanOf(k Kind) Clean {
	switch k {
	case KindRecord:
		return s.Record.Clean
	case KindReplay:
		return s.Replay.Clean
	}
	return s.Shots.Clean
}

// ours — файл ли это screenspy в разделе k (у повтора — в папке монитора).
func ours(k Kind, dir, path string) bool {
	name := filepath.Base(path)
	switch k {
	case KindShots:
		return filepath.Dir(path) == dir && shotName.MatchString(name)
	case KindRecord:
		return filepath.Dir(path) == dir && recordName.MatchString(name)
	}
	return filepath.Dir(filepath.Dir(path)) == dir && replayName.MatchString(name)
}

// DirSize — сколько места занимает папка (все файлы в ней, а не только
// файлы screenspy: столько она и занимает). Нет папки — 0.
func DirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}

// Old — файлы screenspy раздела k старше days дней на момент now.
func Old(k Kind, dir string, days int, now time.Time) []string {
	cut := now.AddDate(0, 0, -days)
	var old []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || !ours(k, dir, path) {
			return nil
		}
		if fi, err := d.Info(); err == nil && fi.ModTime().Before(cut) {
			old = append(old, path)
		}
		return nil
	})
	return old
}

// Trash — файлы в корзину (gio trash, по правилам freedesktop: файлы на
// других дисках уходят в корзину своего диска).
func Trash(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	return exec.Command("gio", append([]string{"trash", "--"}, paths...)...).Run()
}
