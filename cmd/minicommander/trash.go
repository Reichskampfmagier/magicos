package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// TrashDir — папка корзины для файла по пути path:
//   - тот же диск, что и дом → $XDG_DATA_HOME/Trash (обычно ~/.local/share/Trash);
//   - другой диск → <корень ФС path>/.Trash-<uid>.
//
// Корень ФС — высший предок с тем же statfs.Dev.
func TrashDir(path string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	var homeSt unix.Stat_t
	if err := unix.Lstat(home, &homeSt); err != nil {
		return "", err
	}
	target := path
	if _, err := os.Lstat(path); err != nil {
		target = filepath.Dir(path) // файла уже нет — смотрим на папку
	}
	var st unix.Stat_t
	if err := unix.Lstat(target, &st); err != nil {
		return "", err
	}
	if st.Dev == homeSt.Dev {
		data := os.Getenv("XDG_DATA_HOME")
		if data == "" {
			data = filepath.Join(home, ".local", "share")
		}
		return filepath.Join(data, "Trash"), nil
	}
	root, err := fsRoot(target)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, fmt.Sprintf(".Trash-%d", os.Getuid())), nil
}

// fsRoot — высший предок p с тем же устройством (корень ФС, его держит p).
func fsRoot(p string) (string, error) {
	var st unix.Stat_t
	if err := unix.Lstat(p, &st); err != nil {
		return "", err
	}
	dir := p
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			return dir, nil
		}
		var pst unix.Stat_t
		if err := unix.Lstat(parent, &pst); err != nil {
			return "", err
		}
		if pst.Dev != st.Dev {
			return dir, nil
		}
		dir = parent
	}
}

// Trash — убрать пути в корзину freedesktop: files/<имя> + info/<имя>.trashinfo.
// Возвращает имена, под которыми файлы лежат в корзине (в порядке paths;
// при совпадении имён — UniqueName). Ошибка первого пути — сразу, частичный
// результат остаётся на диске (как у gio).
func Trash(paths []string) ([]string, error) {
	names := make([]string, 0, len(paths))
	for _, p := range paths {
		name, err := trashOne(p)
		if err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, nil
}

func trashOne(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(abs); err != nil {
		return "", err
	}
	// Смонтированный диск в корзину не переносится: rename его не возьмёт,
	// а запасной путь «копия + удаление» стёр бы сам диск.
	if hasMount(abs) {
		return "", fmt.Errorf("%s: %w", filepath.Base(abs), errMount)
	}
	tdir, err := TrashDir(abs)
	if err != nil {
		return "", err
	}
	files := filepath.Join(tdir, "files")
	info := filepath.Join(tdir, "info")
	if err := os.MkdirAll(files, 0o700); err != nil {
		return "", err
	}
	if err := os.MkdirAll(info, 0o700); err != nil {
		return "", err
	}
	name := UniqueName(files, filepath.Base(abs))
	// корзина на том же устройстве, что и файл, — но XDG_DATA_HOME может
	// лежать на другом; Move на EXDEV скопирует и удалит оригинал.
	if err := Move(abs, filepath.Join(files, name), nil); err != nil {
		return "", err
	}
	content := fmt.Sprintf("[Trash Info]\nPath=%s\nDeletionDate=%s\n",
		abs, time.Now().Format("2006-01-02T15:04:05"))
	if err := os.WriteFile(filepath.Join(info, name+".trashinfo"), []byte(content), 0o600); err != nil {
		return "", err
	}
	return name, nil
}

// RestoreFromTrash — вернуть из корзины файл/папку на исходное место.
func RestoreFromTrash(trashDir, name string) error {
	orig, err := TrashInfo(trashDir, name)
	if err != nil {
		return err
	}
	src := filepath.Join(trashDir, "files", name)
	if _, err := os.Lstat(src); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(orig), 0o700); err != nil {
		return err
	}
	if err := Move(src, orig, nil); err != nil {
		return err
	}
	os.Remove(filepath.Join(trashDir, "info", name+".trashinfo"))
	return nil
}

// TrashInfo — абсолютный путь оригинала для файла в корзине.
func TrashInfo(trashDir, name string) (string, error) {
	data, err := os.ReadFile(filepath.Join(trashDir, "info", name+".trashinfo"))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "Path="); ok {
			return v, nil
		}
	}
	return "", errors.New("no Path= in trashinfo")
}
