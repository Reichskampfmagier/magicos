package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// renameFn — перемещение имени (переименование). Seam для тестов:
// подменяется на «всегда EXDEV», чтобы проверить путь междустройства.
var renameFn = os.Rename

// CopyFile — копирует файл src в dst; режим dst = режим src. prog
// вызывается с (готово, всего) байт по мере копирования.
func CopyFile(src, dst string, prog func(done, total int64)) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, st.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := copyProgress(in, out, st.Size(), prog); err != nil {
		out.Close()
		os.Remove(dst) // неполная копия — мусор
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(dst)
		return err
	}
	return os.Chmod(dst, st.Mode().Perm())
}

// CopyTree — копирует папку рекурсивно: структуру, файлы (с режимами) и
// симлинки (как симлинки). Прогресс — суммарные байты файлов.
func CopyTree(src, dst string, prog func(done, total int64)) error {
	var total int64
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			target, terr := os.Readlink(p)
			if terr != nil {
				return terr
			}
			rel, rerr := filepath.Rel(src, p)
			if rerr != nil {
				return rerr
			}
			return os.Symlink(target, filepath.Join(dst, rel))
		}
		if d.IsDir() {
			info, ierr := d.Info()
			if ierr != nil {
				return ierr
			}
			return os.MkdirAll(filepath.Join(dst, relOrEmpty(src, p)), info.Mode().Perm())
		}
		info, ierr := d.Info()
		if ierr != nil {
			return ierr
		}
		total += info.Size()
		return nil
	})
	if err != nil {
		return err
	}
	var done int64
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, rerr := filepath.Rel(src, p)
		if rerr != nil {
			return rerr
		}
		if cerr := CopyFile(p, filepath.Join(dst, rel), func(cd, ct int64) {
			if prog != nil {
				prog(done+cd, total)
			}
		}); cerr != nil {
			return cerr
		}
		done += fileSize(p)
		if prog != nil {
			prog(done, total)
		}
		return nil
	})
}

// relOrEmpty — относительный путь p от src (для MkdirAll корня — пусто).
func relOrEmpty(src, p string) string {
	rel, err := filepath.Rel(src, p)
	if err != nil {
		return ""
	}
	return rel
}

// fileSize — размер файла; ошибка — 0 (прогресс не должен падать).
func fileSize(p string) int64 {
	if st, err := os.Stat(p); err == nil {
		return st.Size()
	}
	return 0
}

// Move — перемещение: в пределах диска переименованием (мгновенно);
// междустройства — копирование и только после успеха удаление оригинала.
func Move(src, dst string, prog func(done, total int64)) error {
	err := renameFn(src, dst)
	if err == nil {
		return nil
	}
	if !errors.Is(err, unix.EXDEV) {
		return err
	}
	st, serr := os.Lstat(src)
	if serr != nil {
		return serr
	}
	if st.IsDir() {
		if cerr := CopyTree(src, dst, prog); cerr != nil {
			return cerr
		}
	} else {
		if cerr := CopyFile(src, dst, prog); cerr != nil {
			return cerr
		}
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
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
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
