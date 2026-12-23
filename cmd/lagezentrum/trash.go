package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Корзина базы — внутри неё, в .lagezentrum/trash: удалённое не уходит из
// архива (общая корзина ~/.local/share/Trash лежит снаружи). Устроена,
// как корзина freedesktop.org: files/<имя> — сам файл или папка,
// info/<имя>.trashinfo — откуда он (путь от корня базы) и когда удалён.
// Сначала занимается имя (info-файл с O_EXCL), потом переносится файл.
//
// Все операции с файлами базы — только переименованием в пределах её
// диска: ничего не копируется наружу и ничего не перезаписывается
// (RENAME_NOREPLACE). Пути — от корня базы; папка, где лежит файл, должна
// быть внутри базы и на деле (ссылка на папку снаружи — отказ).

// TrashDir — корзина базы, от её корня.
const TrashDir = MarkerDir + "/trash"

// maxName — предел длины имени файла в байтах (NAME_MAX).
const maxName = 255

var (
	errOutside = errors.New("outside base")
	errExists  = errors.New("already exists")
	errGone    = errors.New("not found")
	errDisk    = errors.New("other disk")
)

// basePath — полный путь к rel внутри базы. rel — путь от корня (не сам
// корень, не служебная папка); папка, где он лежит, — внутри базы и
// после всех ссылок. Сам rel может быть ссылкой: она и переносится.
func basePath(base, rel string) (string, error) {
	if !clean(rel) || rel == MarkerDir || strings.HasPrefix(rel, MarkerDir+"/") {
		return "", fmt.Errorf("%s: %w", rel, errOutside)
	}
	return checkInside(base, filepath.Join(base, rel))
}

// checkInside — путь p, если папка, где он лежит, внутри базы.
func checkInside(base, p string) (string, error) {
	root, err := realBase(base)
	if err != nil {
		return "", err
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(p))
	if err != nil {
		return "", err
	}
	if dir+"/" != root && !strings.HasPrefix(dir+"/", root) {
		return "", fmt.Errorf("%s: %w", p, errOutside)
	}
	return p, nil
}

// moveNoReplace — переименовать src в dst; на месте dst что-то есть —
// отказ. Другой диск — отказ: копировать мимо архива нельзя.
func moveNoReplace(src, dst string) error {
	err := unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, unix.EEXIST):
		return fmt.Errorf("%s: %w", filepath.Base(dst), errExists)
	case errors.Is(err, unix.EXDEV):
		return fmt.Errorf("%s: %w", filepath.Base(src), errDisk)
	case errors.Is(err, unix.EINVAL), errors.Is(err, unix.ENOSYS): // ФС без RENAME_NOREPLACE
		if _, err := os.Lstat(dst); err == nil {
			return fmt.Errorf("%s: %w", filepath.Base(dst), errExists)
		}
		if err := os.Rename(src, dst); errors.Is(err, unix.EXDEV) {
			return fmt.Errorf("%s: %w", filepath.Base(src), errDisk)
		} else if err != nil {
			return err
		}
		return nil
	case errors.Is(err, unix.ENOENT):
		return fmt.Errorf("%s: %w", filepath.Base(src), errGone)
	}
	return &os.LinkError{Op: "rename", Old: src, New: dst, Err: err}
}

// moveIn — перенести или переименовать from в to (оба — от корня базы).
func moveIn(base, from, to string) error {
	src, err := basePath(base, from)
	if err != nil {
		return err
	}
	if !clean(to) {
		return fmt.Errorf("%s: %w", to, errOutside)
	}
	if from == to || strings.HasPrefix(to, from+"/") {
		return fmt.Errorf("%s: into itself", to)
	}
	if _, err := os.Lstat(src); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(from), errGone)
	}
	// Слой — в папку-спутник: её нет (первый слой; отмена возвращает
	// последний) — создать; не вышло перенести — убрать снова.
	if err := ensureLayerDir(base, to); err != nil {
		return err
	}
	dst, err := basePath(base, to)
	if err != nil {
		pruneLayers(base, []string{to})
		return err
	}
	if err := moveNoReplace(src, dst); err != nil {
		pruneLayers(base, []string{to})
		return err
	}
	return nil
}

// trashItem — убрать rel в корзину базы; ответ — имя в корзине.
func trashItem(base, rel string) (string, error) {
	src, err := basePath(base, rel)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(src); err != nil {
		return "", fmt.Errorf("%s: %w", rel, errGone)
	}
	files, info := filepath.Join(base, TrashDir, "files"), filepath.Join(base, TrashDir, "info")
	for _, d := range []string{files, info} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return "", err
		}
	}
	isDir := false
	if st, err := os.Lstat(src); err == nil {
		isDir = st.IsDir()
	}
	name, f, err := reserveName(files, info, filepath.Base(rel), isDir)
	if err != nil {
		return "", err
	}
	_, err = fmt.Fprintf(f, "[Trash Info]\nPath=%s\nDeletionDate=%s\n",
		escapeTrashPath(rel), time.Now().Format("2006-01-02T15:04:05"))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	infoPath := filepath.Join(info, name+".trashinfo")
	if err == nil {
		err = moveNoReplace(src, filepath.Join(files, name))
	}
	if err != nil {
		os.Remove(infoPath) // имя свободно снова: без файла сведения не нужны
		return "", err
	}
	return name, nil
}

// restoreItem — вернуть из корзины name на место rel. Там что-то есть —
// отказ. Папки, где он лежал, нет — создаётся заново.
func restoreItem(base, name, rel string) error {
	if name == "" || strings.ContainsRune(name, '/') || name == "." || name == ".." {
		return fmt.Errorf("%s: %w", name, errOutside)
	}
	dst := filepath.Join(base, rel)
	if !clean(rel) {
		return fmt.Errorf("%s: %w", rel, errOutside)
	}
	if err := mkdirIn(base, filepath.Dir(rel)); err != nil {
		return err
	}
	if _, err := basePath(base, rel); err != nil {
		return err
	}
	src := filepath.Join(base, TrashDir, "files", name)
	if err := moveNoReplace(src, dst); err != nil {
		return err
	}
	os.Remove(filepath.Join(base, TrashDir, "info", name+".trashinfo"))
	return nil
}

// mkdirIn — папка rel внутри базы есть (создаётся по шагам: ни одна часть
// пути не уводит за базу).
func mkdirIn(base, rel string) error {
	if rel == "." || rel == "" {
		return nil
	}
	if err := mkdirIn(base, filepath.Dir(rel)); err != nil {
		return err
	}
	p, err := basePath(base, rel)
	if err != nil {
		return err
	}
	if err := os.Mkdir(p, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	if st, err := os.Stat(p); err != nil || !st.IsDir() {
		return fmt.Errorf("%s: not a folder", rel)
	}
	return nil
}

// reserveName — свободное имя в корзине: files/<имя> нет, а
// info/<имя>.trashinfo создан этим вызовом. При совпадении — номер перед
// расширением («заметка 2.md»); длинное имя укорачивается.
func reserveName(files, info, name string, dir bool) (string, *os.File, error) {
	for i := 0; i < 10000; i++ {
		n := cutName(numbered(name, i, dir), maxName-len(".trashinfo"))
		if _, err := os.Lstat(filepath.Join(files, n)); err == nil {
			continue
		}
		f, err := os.OpenFile(filepath.Join(info, n+".trashinfo"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", nil, err
		}
		return n, f, nil
	}
	return "", nil, fmt.Errorf("%s: no free name in trash", name)
}

// numbered — имя с номером i перед расширением; 0 — само имя.
func numbered(name string, i int, dir bool) string {
	if i == 0 {
		return name
	}
	stem, ext := name, ""
	if e := filepath.Ext(name); !dir && e != name && e != "" && !strings.ContainsRune(e, ' ') && len(e) <= 16 {
		stem, ext = name[:len(name)-len(e)], e
	}
	return fmt.Sprintf("%s %d%s", stem, i+1, ext)
}

// cutName — имя не длиннее limit байт: основа обрезается по границе
// знака, короткое расширение остаётся.
func cutName(name string, limit int) string {
	if len(name) <= limit {
		return name
	}
	ext := filepath.Ext(name)
	if len(ext) > 16 || ext == name {
		ext = ""
	}
	stem := name[:len(name)-len(ext)]
	cut := limit - len(ext)
	for cut > 0 && !utf8RuneStart(stem[cut]) {
		cut--
	}
	return stem[:cut] + ext
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }

// escapeTrashPath — путь для строки Path=, как кодируют gio и trash-cli:
// всё, кроме латинских букв, цифр, «-._~» и «/», — %XX.
func escapeTrashPath(p string) string {
	parts := strings.Split(p, "/")
	for i, s := range parts {
		parts[i] = strings.ReplaceAll(url.PathEscape(s), "+", "%2B")
	}
	return strings.Join(parts, "/")
}
