package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// renameFn — перемещение имени (переименование). Seam для тестов:
// подменяется на «всегда EXDEV», чтобы проверить путь междустройства.
var renameFn = os.Rename

// errSpecial — канал, сокет или устройство: копировать у них нечего, а
// молча пропустить нельзя — при переносе на другой диск они бы пропали.
var errSpecial = errors.New("pipe, socket or device: not copied")

// CopyAny — копия src в новое место dst (там что-то есть — отказ «exists»):
//   - файл — содержимое, права и время изменения;
//   - ссылка — ссылкой (ведёт туда же, куда вела);
//   - папка — деревом; права и время папок ставятся после содержимого,
//     иначе в папку «только для чтения» было бы не записать.
//
// Канал, сокет или устройство где угодно в дереве — отказ errSpecial ещё
// до начала. Ошибка посередине — недоделанная копия удаляется: в итоге
// либо целая копия, либо ничего. Права и время — по возможности (флешка
// с FAT их не хранит), их ошибки копию не отменяют. prog — (готово, всего)
// байт по мере копирования, может быть nil.
func CopyAny(src, dst string, prog func(done, total int64)) error {
	if exists(dst) {
		return &os.LinkError{Op: "copy", Old: src, New: dst, Err: fs.ErrExist}
	}
	total, err := copyPlan(src)
	if err != nil {
		return err
	}
	if err := copyWalk(src, dst, total, prog); err != nil {
		forceRemove(dst)
		return err
	}
	return nil
}

// copyPlan — сколько байт копировать; особый файл — отказ errSpecial.
func copyPlan(src string) (int64, error) {
	var total int64
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch m := info.Mode(); {
		case m&fs.ModeSymlink != 0, m.IsDir():
		case m.IsRegular():
			total += info.Size()
		default:
			return fmt.Errorf("%s: %w", p, errSpecial)
		}
		return nil
	})
	return total, err
}

// copyWalk — само копирование (см. CopyAny). Папки создаются с правами
// 0700 и получают свои права и время в конце, от глубоких к верхним:
// запись внутрь папки меняет её время.
func copyWalk(src, dst string, total int64, prog func(done, total int64)) error {
	type dirMeta struct {
		path  string
		mode  fs.FileMode
		mtime time.Time
	}
	var dirs []dirMeta
	var done int64
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch m := info.Mode(); {
		case m&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(target, to)
		case m.IsDir():
			if err := os.Mkdir(to, 0o700); err != nil {
				return err
			}
			dirs = append(dirs, dirMeta{to, m.Perm(), info.ModTime()})
			return nil
		case m.IsRegular():
			err := copyFile(p, to, info, func(cd int64) {
				if prog != nil {
					prog(done+cd, total)
				}
			})
			done += info.Size()
			return err
		default:
			return fmt.Errorf("%s: %w", p, errSpecial) // появился после copyPlan
		}
	})
	if err != nil {
		return err
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		os.Chmod(dirs[i].path, dirs[i].mode)
		os.Chtimes(dirs[i].path, time.Time{}, dirs[i].mtime)
	}
	if prog != nil {
		prog(total, total)
	}
	return nil
}

// copyFile — один обычный файл в новое место (O_EXCL: поверх не пишет).
// Источник открывается без ожидания (O_NONBLOCK): если вместо файла уже
// канал, открытие не повиснет, а проверка ниже откажет.
func copyFile(src, dst string, info fs.FileInfo, prog func(done int64)) error {
	in, err := os.OpenFile(src, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	if st, err := in.Stat(); err != nil {
		return err
	} else if !st.Mode().IsRegular() {
		return fmt.Errorf("%s: %w", src, errSpecial)
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = copyProgress(in, out, info.Size(), func(d, _ int64) {
		if prog != nil {
			prog(d)
		}
	})
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst) // неполная копия — мусор
		return err
	}
	os.Chmod(dst, info.Mode().Perm()) // umask мог урезать права при создании
	os.Chtimes(dst, time.Time{}, info.ModTime())
	return nil
}

// forceRemove — удалить недоделанную копию, даже если в ней уже есть
// папки без права записи.
func forceRemove(p string) {
	filepath.WalkDir(p, func(q string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			os.Chmod(q, 0o700)
		}
		return nil
	})
	os.RemoveAll(p)
}

// Move — перемещение: в пределах диска переименованием (мгновенно);
// на другой диск — копия (CopyAny) и только после неё удаление оригинала.
// Смонтированный диск так не переносится: «удаление оригинала» стёрло бы его.
func Move(src, dst string, prog func(done, total int64)) error {
	err := renameFn(src, dst)
	if err == nil {
		return nil
	}
	if !errors.Is(err, unix.EXDEV) {
		return err
	}
	if hasMount(src) {
		return fmt.Errorf("%s: %w", filepath.Base(src), errMount)
	}
	if err := CopyAny(src, dst, prog); err != nil {
		return err
	}
	return RemoveAll(src) // оригинал удаляем только после успешной копии
}

// RemoveAll — удалить файл или папку (насовсем; для корзины есть trash.go).
func RemoveAll(path string) error { return os.RemoveAll(path) }

// errMount — путь сам смонтированный диск или держит такой внутри.
var errMount = errors.New("mounted drive inside")

// mountsFile — список точек монтирования процесса (тесты подменяют).
var mountsFile = "/proc/self/mountinfo"

// hasMount — p или что-то внутри p — точка монтирования. Такое не
// удаляем насовсем и не убираем в корзину: os.RemoveAll зашёл бы на
// смонтированный диск и стёр его содержимое. Список не прочитался — да
// (не знаем — не рискуем). Ссылка — нет: удаляется сама ссылка.
func hasMount(p string) bool {
	if st, err := os.Lstat(p); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return false
	}
	rp, err := filepath.EvalSymlinks(p) // точки монтирования записаны настоящими путями
	if err != nil {
		rp = filepath.Clean(p)
	}
	data, err := os.ReadFile(mountsFile)
	if err != nil {
		return true
	}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		mp := unescapeMount(f[4]) // пятое поле mountinfo — точка монтирования
		if mp == rp || strings.HasPrefix(mp, rp+"/") {
			return true
		}
	}
	return false
}

// unescapeMount — путь из mountinfo: пробел, табуляция, перевод строки и
// обратная косая там записаны восьмеричными \040, \011, \012, \134.
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && isOct(s[i+1]) && isOct(s[i+2]) && isOct(s[i+3]) {
			b.WriteByte((s[i+1]-'0')<<6 | (s[i+2]-'0')<<3 | (s[i+3] - '0'))
			i += 3
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isOct(c byte) bool { return c >= '0' && c <= '7' }

// UniqueName — имя, которого ещё нет в dir: при совпадении номер перед
// расширением («f.txt» → «f 1.txt» → «f 2.txt»; папке — «photos.2024 1»;
// «.bashrc» → «.bashrc 1»; «a.tar.gz» → «a 1.tar.gz»). Папка это или
// файл — по тому, что уже лежит под этим именем.
func UniqueName(dir, name string) string {
	st, err := os.Lstat(filepath.Join(dir, name))
	if err != nil {
		return name
	}
	for i := 1; ; i++ {
		cand := numberedName(name, i, st.IsDir())
		if !exists(filepath.Join(dir, cand)) {
			return cand
		}
	}
}

// numberedName — имя с номером i перед расширением; 0 — само имя.
func numberedName(name string, i int, dir bool) string {
	if i == 0 {
		return name
	}
	base, ext := splitExt(name, dir)
	return fmt.Sprintf("%s %d%s", base, i, ext)
}

// compoundExts — двойные расширения архивов: номер ставится перед ними.
var compoundExts = []string{".tar.gz", ".tar.bz2", ".tar.xz", ".tar.zst", ".tar.lz", ".tar.lz4", ".tar.lzma", ".tar.br"}

// splitExt — основа и расширение имени. У папки и у скрытого файла без
// второй точки («.bashrc») расширения нет; «расширение» с пробелом
// («v1.2 final») или слишком длинное — тоже не расширение.
func splitExt(name string, dir bool) (string, string) {
	if dir {
		return name, ""
	}
	lower := strings.ToLower(name)
	for _, c := range compoundExts {
		if len(name) > len(c) && strings.HasSuffix(lower, c) {
			return name[:len(name)-len(c)], name[len(name)-len(c):]
		}
	}
	ext := filepath.Ext(name)
	if ext == "" || ext == name || strings.ContainsRune(ext, ' ') || len(ext) > 16 {
		return name, ""
	}
	return name[:len(name)-len(ext)], ext
}

// moveNoReplace — перемещение, которое ничего не перезаписывает: на месте
// dst что-то есть — отказ «file exists». Внутри диска — renameat2 с
// RENAME_NOREPLACE (проверка и перенос одним действием ядра); ФС не умеет
// или другой диск — проверка, потом Move.
func moveNoReplace(src, dst string) error {
	err := unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.EEXIST):
		return &os.LinkError{Op: "rename", Old: src, New: dst, Err: fs.ErrExist}
	case errors.Is(err, unix.EXDEV), errors.Is(err, unix.EINVAL), errors.Is(err, unix.ENOSYS):
		if exists(dst) {
			return &os.LinkError{Op: "rename", Old: src, New: dst, Err: fs.ErrExist}
		}
		return Move(src, dst, nil)
	default:
		return &os.LinkError{Op: "rename", Old: src, New: dst, Err: err}
	}
}

// exists — файл или папка на месте.
func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// IsTextFile — текст (для F: $EDITOR против xdg-open): первые 512 байт
// без NUL. Не читается или бинарный — false.
func IsTextFile(path string) bool {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0) // канал не подвесит
	if err != nil {
		return false
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return false
	}
	buf := make([]byte, 512)
	n, _ := f.Read(buf)
	for _, c := range buf[:n] {
		if c == 0 {
			return false
		}
	}
	return true
}

// copyProgress — копирование r в w со счётчиком прогресса.
func copyProgress(r io.Reader, w io.Writer, total int64, prog func(done, total int64)) (int64, error) {
	buf := make([]byte, 32*1024)
	var done int64
	for {
		n, rerr := r.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return done, werr
			}
			done += int64(n)
			if prog != nil {
				prog(done, total)
			}
		}
		if rerr != nil {
			if rerr == io.EOF {
				return done, nil
			}
			return done, rerr
		}
	}
}
