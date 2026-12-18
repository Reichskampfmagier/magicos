package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

// Где живёт архив и его служебные файлы. Состояние «открыт / закрыт»
// здесь не хранится: его каждый раз говорит udisks2 (udisks.go).

// Nominal — номинальный размер архива. Файл разреженный: на диске он
// занимает столько, сколько в нём данных.
const Nominal = 1 << 40 // 1 ТБ

// ArchiveName — имя файла архива в папке DataDir.
const ArchiveName = "archive.img"

// errExists — архив уже есть: create его никогда не перезаписывает.
var errExists = errors.New("archive already exists")

// errLocked — другой экземпляр arkancrypt сейчас открывает или закрывает.
var errLocked = errors.New("another arkancrypt is busy")

// paths — все пути arkancrypt. Тесты подставляют свои.
type paths struct {
	Data    string // ~/.local/share/arkancrypt: архив
	Runtime string // $XDG_RUNTIME_DIR/arkancrypt: ссылка mnt, блокировка
	Home    string // для ~/Depot
}

func defaultPaths() paths {
	home, _ := os.UserHomeDir()
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	run := os.Getenv("XDG_RUNTIME_DIR")
	if run == "" {
		run = "/run/user/" + strconv.Itoa(os.Getuid())
	}
	return paths{
		Data:    filepath.Join(data, "arkancrypt"),
		Runtime: filepath.Join(run, "arkancrypt"),
		Home:    home,
	}
}

func (p paths) Archive() string   { return filepath.Join(p.Data, ArchiveName) }
func (p paths) MountLink() string { return filepath.Join(p.Runtime, "mnt") }
func (p paths) Depot() string     { return filepath.Join(p.Home, "Depot") }

// exists — есть ли файл архива (любой: даже пустой или испорченный).
func (p paths) exists() bool {
	_, err := os.Lstat(p.Archive())
	return err == nil
}

// fsNoCOW — флаг «без копирования при записи» (chattr +C), linux/fs.h.
const fsNoCOW = 0x00800000

// prepareData создаёт папку архива. На btrfs это отдельный подтом — он не
// попадает в снимки home — с chattr +C: всё, что в нём создаётся (архив,
// архив из бэкапа), наследует отключённое копирование при записи. На других
// файловых системах — обычная папка. Возвращает, btrfs ли это.
func prepareData(dir string) (btrfs bool, err error) {
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return false, err
	}
	var fs unix.Statfs_t
	if err := unix.Statfs(parent, &fs); err != nil {
		return false, err
	}
	btrfs = fs.Type == unix.BTRFS_SUPER_MAGIC

	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		if btrfs {
			// Подтом без root: ядро разрешает его создать в своей папке.
			if out, err := exec.Command("btrfs", "subvolume", "create", dir).CombinedOutput(); err != nil {
				return true, fmt.Errorf("btrfs subvolume: %s", firstLine(string(out)))
			}
		} else if err := os.Mkdir(dir, 0o700); err != nil {
			return false, err
		}
	} else if err != nil {
		return btrfs, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return btrfs, err
	}
	if btrfs {
		if err := setNoCOW(dir); err != nil {
			return true, fmt.Errorf("chattr +C: %w", err)
		}
	}
	return btrfs, nil
}

// setNoCOW ставит на папку chattr +C.
func setNoCOW(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	flags, err := unix.IoctlGetUint32(int(f.Fd()), unix.FS_IOC_GETFLAGS)
	if err != nil {
		return err
	}
	return unix.IoctlSetPointerInt(int(f.Fd()), unix.FS_IOC_SETFLAGS, int(flags|fsNoCOW))
}

// newArchive создаёт пустой разреженный файл архива. Существующий файл
// не трогает никогда (O_EXCL): errExists.
func newArchive(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil, errExists
	}
	if err != nil {
		return nil, err
	}
	if err := f.Truncate(Nominal); err != nil {
		f.Close()
		os.Remove(path)
		return nil, err
	}
	return f, nil
}

// lockState — блокировка действий, меняющих состояние: два экземпляра
// arkancrypt не делают одно и то же одновременно. Снимается закрытием
// файла (и сама — когда процесс умирает). В файле — что делается
// (what: opening, closing, creating, backing up, restoring, updating): его читает peekLock.
func lockState(p paths, what string) (*os.File, error) {
	if err := os.MkdirAll(p.Runtime, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(p.Runtime, "lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errLocked
		}
		return nil, err
	}
	f.Truncate(0)
	f.WriteAt([]byte(what), 0)
	return f, nil
}

// peekLock — что сейчас делает другой экземпляр (opening, closing,
// creating); "" — никто ничего не делает.
func peekLock(p paths) string {
	f, err := os.Open(filepath.Join(p.Runtime, "lock"))
	if err != nil {
		return ""
	}
	defer f.Close()
	if unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB) == nil {
		return "" // замок свободен
	}
	b := make([]byte, 16)
	n, _ := f.ReadAt(b, 0)
	switch w := string(b[:n]); w {
	case "opening", "closing", "creating", "backing up", "restoring", "updating", "deleting":
		return w
	}
	return ""
}

// linkMount направляет $XDG_RUNTIME_DIR/arkancrypt/mnt на точку
// монтирования, которую выбрал udisks2. Подмена — одним переименованием:
// ссылка не пропадает ни на миг.
func linkMount(p paths, where string) error {
	if err := os.MkdirAll(p.Runtime, 0o700); err != nil {
		return err
	}
	tmp := p.MountLink() + ".new"
	os.Remove(tmp)
	if err := os.Symlink(where, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, p.MountLink())
}

// errDepotTaken — ~/Depot уже есть, и это не наша ссылка: не трогаем.
var errDepotTaken = errors.New("~/Depot exists · not linked")

// linkDepot делает ~/Depot ссылкой на depot внутри архива (через
// стабильную ссылку mnt). Пока архив закрыт, ссылка никуда не ведёт —
// это нормально. Чужой файл или папку с этим именем не трогает.
func linkDepot(p paths) error {
	target := filepath.Join(p.MountLink(), "depot")
	cur, err := os.Readlink(p.Depot())
	switch {
	case err == nil && cur == target:
		return nil
	case err == nil, !errors.Is(err, os.ErrNotExist):
		if _, lerr := os.Lstat(p.Depot()); lerr == nil {
			return errDepotTaken
		}
		return err
	}
	return os.Symlink(target, p.Depot())
}

func firstLine(s string) string {
	for i, c := range s {
		if c == '\n' {
			return s[:i]
		}
	}
	return s
}
