package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Где живёт архив и его служебные файлы. Состояние «открыт / закрыт»
// здесь не хранится: его каждый раз говорит udisks2 (udisks.go).

// Nominal — номинальный размер архива. Файл разреженный: на диске он
// занимает столько, сколько в нём данных.
const Nominal = 1 << 40 // 1 ТБ

// ArchiveName — имя файла архива в папке DataDir.
const ArchiveName = "archive.img"

// paths — все пути arkancrypt. Тесты подставляют свои.
type paths struct {
	Data    string // ~/.local/share/arkancrypt: архив
	Runtime string // $XDG_RUNTIME_DIR/arkancrypt: ссылка mnt, замки
	Home    string // для ~/Depot
}

// defaultPaths — пути этого пользователя. Относительные XDG-пути по
// стандарту не считаются заданными.
func defaultPaths() (paths, error) {
	home, _ := os.UserHomeDir()
	if !filepath.IsAbs(home) { // HOME не задан — папка из базы пользователей
		if u, err := user.Current(); err == nil {
			home = u.HomeDir
		}
	}
	if !filepath.IsAbs(home) {
		return paths{}, plain("no home folder")
	}
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		data = filepath.Join(home, ".local", "share")
	}
	run := os.Getenv("XDG_RUNTIME_DIR")
	if !filepath.IsAbs(run) {
		run = "/run/user/" + strconv.Itoa(os.Getuid())
	}
	return paths{
		Data:    filepath.Join(data, "arkancrypt"),
		Runtime: filepath.Join(run, "arkancrypt"),
		Home:    home,
	}, nil
}

func (p paths) Archive() string   { return filepath.Join(p.Data, ArchiveName) }
func (p paths) MountLink() string { return filepath.Join(p.Runtime, "mnt") }
func (p paths) Depot() string     { return filepath.Join(p.Home, "Depot") }

// depotTarget — куда ведёт наша ссылка ~/Depot.
func (p paths) depotTarget() string { return filepath.Join(p.MountLink(), "depot") }

// exists — занято ли место архива (чем угодно: и пустым файлом, и ссылкой в
// никуда).
func (p paths) exists() bool {
	_, err := os.Lstat(p.Archive())
	return err == nil
}

// realArchive — сам файл архива: archive.img или папка с ним бывают
// ссылками, например на другой диск.
func (p paths) realArchive() string { return realName(p.Archive()) }

// realName — путь без ссылок. Самого файла уже нет — без ссылок только папка.
func realName(path string) string {
	if r, err := filepath.EvalSymlinks(path); err == nil {
		return r
	}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		return filepath.Join(dir, filepath.Base(path))
	}
	return path
}

// fault — почему файл на месте архива не открыть; "" — с ним всё в порядке.
func (p paths) fault() string {
	f, err := os.Open(p.Archive())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "archive file is away · connect its disk" // ссылка в никуда
		}
		return "can't read the archive file"
	}
	defer f.Close()
	if !hasLuks(f) {
		return "damaged · not an encrypted archive"
	}
	return ""
}

// hasLuks — в начале файла заголовок LUKS2: первый или, если он испорчен,
// второй (cryptsetup чинит первый по второму сам).
func hasLuks(f io.ReaderAt) bool {
	b := make([]byte, 6)
	if _, err := f.ReadAt(b, 0); err == nil && bytes.Equal(b, []byte("LUKS\xba\xbe")) {
		return true
	}
	for off := int64(0x4000); off <= 0x400000; off *= 2 { // все места второго заголовка
		if _, err := f.ReadAt(b, off); err == nil && bytes.Equal(b, []byte("SKUL\xba\xbe")) {
			return true
		}
	}
	return false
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
			if out, err := command(context.Background(), binBtrfs, "subvolume", "create", dir).CombinedOutput(); err != nil {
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

// Новый архив и архив из бэкапа делаются под временным именем рядом с местом
// архива и встают на него одним переименованием (install): недоделанный
// архивом не выглядит, что бы ни случилось по дороге. Брошенное убитым
// процессом убирает sweep.
const (
	newPrefix     = ".new-"     // создаётся (createArchive)
	restorePrefix = ".restore-" // достаётся из бэкапа (restoreBackup)
)

// install ставит готовый файл tmp на место dst, ничего не затирая: занято —
// errExists. Возвращается, когда новое имя записано на диск.
func install(tmp, dst string) error {
	err := unix.Renameat2(unix.AT_FDCWD, tmp, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) { // файловая система так не умеет
		if _, serr := os.Lstat(dst); serr == nil {
			err = unix.EEXIST
		} else {
			err = os.Rename(tmp, dst)
		}
	}
	if errors.Is(err, unix.EEXIST) {
		return errExists
	}
	if err != nil {
		return err
	}
	return syncPath(filepath.Dir(dst))
}

// syncPath — записать на диск файл или папку (имена в ней).
func syncPath(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// stateLock — замок: два экземпляра arkancrypt не меняют состояние
// одновременно. Держится за открытый файл (OFD) и снимается сам, когда
// процесс умирает. В файле — что делается; его читает peek, и замок для этого
// не занимает.
type stateLock struct{ f *os.File }

// lockState — замок действия what: opening, closing, creating, backing up,
// restoring, updating, deleting. Занят — errLocked.
func lockState(p paths, what string) (*stateLock, error) { return takeLock(p, "lock", what) }

func takeLock(p paths, name, text string) (*stateLock, error) {
	if err := os.MkdirAll(p.Runtime, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(p.Runtime, name), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.FcntlFlock(f.Fd(), unix.F_OFD_SETLK, &unix.Flock_t{Type: unix.F_WRLCK}); err != nil {
		f.Close()
		if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EACCES) {
			return nil, errLocked
		}
		return nil, err
	}
	l := &stateLock{f}
	l.write(text)
	return l, nil
}

// LockWait — сколько окно ждёт замок, прежде чем сказать «занято»: другой
// экземпляр держит его и мгновение, когда работы почти нет.
const LockWait = 2 * time.Second

// lockWait — замок, а если он занят — подождать его не дольше d.
func lockWait(p paths, what string, d time.Duration) (*stateLock, error) {
	for deadline := time.Now().Add(d); ; time.Sleep(50 * time.Millisecond) {
		l, err := lockState(p, what)
		if !errors.Is(err, errLocked) || time.Now().After(deadline) {
			return l, err
		}
	}
}

func (l *stateLock) write(text string) {
	l.f.Truncate(0)
	l.f.WriteAt([]byte(text), 0)
}

// Close снимает замок (nil — замка и не было).
func (l *stateLock) Close() error {
	if l == nil {
		return nil
	}
	l.f.Truncate(0) // следующий не увидит чужое слово
	return l.f.Close()
}

// peek — занят ли замок name и что в нём написано.
func peek(p paths, name string) (text string, held bool) {
	f, err := os.Open(filepath.Join(p.Runtime, name))
	if err != nil {
		return "", false
	}
	defer f.Close()
	q := unix.Flock_t{Type: unix.F_WRLCK}
	if unix.FcntlFlock(f.Fd(), unix.F_OFD_GETLK, &q) != nil || q.Type == unix.F_UNLCK {
		return "", false
	}
	b, _ := io.ReadAll(io.LimitReader(f, 4096))
	return string(b), true
}

// peekLock — что сейчас делает другой экземпляр (opening, closing,
// creating…); "" — никто ничего не делает.
func peekLock(p paths) string {
	w, held := peek(p, "lock")
	switch {
	case !held:
		return ""
	case w == "opening", w == "closing", w == "creating", w == "backing up", w == "restoring", w == "updating", w == "deleting":
		return w
	}
	return "working" // замок взяли только что или другая версия
}

// NoMount — куда ведёт ссылка mnt, пока архив закрыт: в никуда, и создать это
// место без root нельзя. Оставь она старую точку монтирования — туда мог бы
// встать чужой диск с той же меткой, и ~/Depot вела бы на него; не будь ссылки
// совсем — программа могла бы создать на её месте обычную папку.
const NoMount = "/nonexistent/arkancrypt"

// linkMount направляет $XDG_RUNTIME_DIR/arkancrypt/mnt на точку
// монтирования, которую выбрал udisks2 (NoMount — архив закрыт). Подмена —
// одним переименованием: ссылка не пропадает ни на миг.
func linkMount(p paths, where string) error {
	if err := os.MkdirAll(p.Runtime, 0o700); err != nil {
		return err
	}
	link := p.MountLink()
	if cur, err := os.Readlink(link); err == nil && cur == where && where == NoMount {
		return nil // на открытом — всегда заново: по её времени видно, когда открыли (openedAt)
	}
	if fi, err := os.Lstat(link); err == nil && fi.IsDir() {
		os.Remove(filepath.Join(link, "depot")) // пустые папки — убрать, с файлами — не трогать
		if os.Remove(link) != nil {
			return plainf("%s is a folder · move your files out of it", link)
		}
	}
	tmp := link + ".new"
	os.Remove(tmp)
	if err := os.Symlink(where, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, link)
}

// openedAt — когда архив открыли: тогда поставлена ссылка mnt. Ноль — она
// ведёт не на mount.
func openedAt(p paths, mount string) time.Time {
	if cur, err := os.Readlink(p.MountLink()); err != nil || cur != mount || mount == "" {
		return time.Time{}
	}
	fi, err := os.Lstat(p.MountLink())
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

// linkDepot делает ~/Depot ссылкой на depot внутри архива (через
// стабильную ссылку mnt). Пока архив закрыт, ссылка никуда не ведёт —
// это нормально. Чужой файл или папку с этим именем не трогает.
func linkDepot(p paths) error {
	if depotTaken(p) {
		return errDepotTaken
	}
	if _, err := os.Lstat(p.Depot()); err == nil {
		return nil
	}
	return os.Symlink(p.depotTarget(), p.Depot())
}

// depotTaken — ~/Depot есть, но это не наша ссылка: то, что туда сохраняют,
// в архив не попадает и не шифруется.
func depotTaken(p paths) bool {
	if cur, err := os.Readlink(p.Depot()); err == nil {
		return cur != p.depotTarget()
	}
	_, err := os.Lstat(p.Depot())
	return err == nil
}

// unlinkDepot — убрать ~/Depot, если это наша ссылка на архив; чужое не
// трогаем.
func unlinkDepot(p paths) {
	if cur, err := os.Readlink(p.Depot()); err == nil && cur == p.depotTarget() {
		os.Remove(p.Depot())
	}
}

// tilde — путь с ~ вместо домашней папки.
func tilde(p paths, path string) string {
	if p.Home != "" && strings.HasPrefix(path, p.Home+"/") {
		return "~" + path[len(p.Home):]
	}
	return path
}
