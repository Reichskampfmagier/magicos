package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

// Бэкап — файл ~/arkancrypt-ГГГГ-ММ-ДД-ЧЧММ.tar.zst: tar --sparse читает
// только участки с данными (архив номинально 1 ТБ), zstd сжимает. Пароль
// не нужен: данные остаются зашифрованными, и бэкап открывается тем паролем
// и тем ключом восстановления, что были на момент бэкапа. Только при
// закрытом архиве (копия открытого может быть несогласованной);
// существующий файл не перезаписывается никогда.
//
// Восстановление — только когда архива нет: zstd -t (контрольная сумма) →
// извлечение во временную папку рядом с архивом (наследует +C) → проверка,
// что это LUKS → на место архива одним переименованием, не затирая. Без
// arkancrypt — tar -xf <файл>: tar сам узнаёт zstd и разреженность.

// BackupGlob — имена бэкапов в домашней папке.
const BackupGlob = "arkancrypt-*.tar.zst"

// BackupSlack — сверх размера данных, что должно остаться свободным при
// бэкапе (сжатие зашифрованного почти ничего не даёт).
const BackupSlack = 1 << 30

var (
	errBackupOpen   = errors.New("close the archive first")
	errBackupExists = errors.New("backup already exists · wait a minute")
	errNoBackups    = errors.New("no backups in ~")
	errNotBackup    = errors.New("not an arkancrypt backup")
)

// backupName — путь бэкапа, сделанного в t.
func backupName(p paths, t time.Time) string {
	return filepath.Join(p.Home, "arkancrypt-"+t.Format("2006-01-02-1504")+".tar.zst")
}

// makeBackup пишет бэкап закрытого архива. Проверять, что архив закрыт, и
// держать замок — вызывающему.
func makeBackup(p paths, now time.Time) (string, error) {
	if !p.exists() {
		return "", errNoArchive
	}
	data, _ := used(p.Archive())
	if free, err := freeSpace(p.Home); err == nil && free < data+BackupSlack {
		return "", fmt.Errorf("low space in home · need %s", strings.TrimSpace(humanSize(data+BackupSlack)))
	}
	path := backupName(p, now)
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return "", errBackupExists
	}
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		out.Close()
		if !ok {
			os.Remove(path)
		}
	}()
	tar := exec.Command("tar", "--sparse", "-C", p.Data, "-cf", "-", ArchiveName)
	zst := exec.Command("zstd", "-q", "-T0", "-c")
	if err := pipe(tar, zst, out); err != nil {
		return "", err
	}
	if err := out.Sync(); err != nil {
		return "", err
	}
	ok = true
	return path, nil
}

// pipe — a | b > out; ошибка — первой строкой stderr упавшей команды.
func pipe(a, b *exec.Cmd, out io.Writer) error {
	r, err := a.StdoutPipe()
	if err != nil {
		return err
	}
	var ae, be bytes.Buffer
	a.Stderr, b.Stderr, b.Stdin, b.Stdout = &ae, &be, r, out
	if err := a.Start(); err != nil {
		return err
	}
	if err := b.Start(); err != nil {
		a.Process.Kill()
		a.Wait()
		return err
	}
	berr := b.Wait()
	aerr := a.Wait()
	switch {
	case aerr != nil:
		return fmt.Errorf("%s: %s", filepath.Base(a.Path), firstLine(strings.TrimSpace(ae.String()+" "+aerr.Error())))
	case berr != nil:
		return fmt.Errorf("%s: %s", filepath.Base(b.Path), firstLine(strings.TrimSpace(be.String()+" "+berr.Error())))
	}
	return nil
}

// listBackups — бэкапы в домашней папке, новые сверху.
func listBackups(p paths) []string {
	files, _ := filepath.Glob(filepath.Join(p.Home, BackupGlob))
	mod := map[string]time.Time{}
	var out []string
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil && fi.Mode().IsRegular() {
			mod[f] = fi.ModTime()
			out = append(out, f)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return mod[out[i]].After(mod[out[j]]) })
	return out
}

// restoreBackup ставит архив из бэкапа file. Архива быть не должно;
// держать замок — вызывающему.
func restoreBackup(p paths, file string) error {
	if p.exists() {
		return errExists
	}
	fi, err := os.Stat(file)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return errNotBackup
	}
	if _, err := prepareData(p.Data); err != nil {
		return err
	}
	if free, err := freeSpace(p.Data); err == nil && free < uint64(fi.Size())+MinFree {
		return fmt.Errorf("low space in home · need %s", strings.TrimSpace(humanSize(uint64(fi.Size())+MinFree)))
	}
	var e bytes.Buffer
	test := exec.Command("zstd", "-t", "-q", file)
	test.Stderr = &e
	if err := test.Run(); err != nil {
		return fmt.Errorf("damaged backup · %s", firstLine(strings.TrimSpace(e.String())))
	}
	tmp, err := os.MkdirTemp(p.Data, ".restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	zst := exec.Command("zstd", "-dc", "-q", file)
	tar := exec.Command("tar", "-C", tmp, "-xf", "-", ArchiveName)
	if err := pipe(zst, tar, io.Discard); err != nil {
		return errNotBackup
	}
	got := filepath.Join(tmp, ArchiveName)
	if st, err := os.Lstat(got); err != nil || !st.Mode().IsRegular() {
		return errNotBackup
	}
	if !isLuks(got) {
		return errNotBackup
	}
	// На место архива — не затирая: вдруг его успели создать.
	err = unix.Renameat2(unix.AT_FDCWD, got, unix.AT_FDCWD, p.Archive(), unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.EEXIST) {
		return errExists
	}
	return err
}

// runBackup — arkancrypt backup.
func runBackup(p paths) {
	lock := lockClosed(p, "backing up")
	defer lock.Close()
	path, err := makeBackup(p, time.Now())
	if err != nil {
		fail(err)
	}
	fmt.Println(tilde(p, path))
}

// runRestore — arkancrypt restore <файл>.
func runRestore(p paths, args []string) {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, usageText)
		os.Exit(2)
	}
	lock := lockClosed(p, "restoring")
	defer lock.Close()
	if err := restoreBackup(p, args[0]); err != nil {
		fail(err)
	}
	fmt.Println("restored · " + tilde(p, p.Archive()))
}

// lockClosed — замок на what, если архив полностью закрыт (нет даже loop).
func lockClosed(p paths, what string) *os.File {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		fail(err)
	}
	defer conn.Close()
	lock, err := lockState(p, what)
	if err != nil {
		fail(err)
	}
	s, err := udisks{conn}.find(p.Archive())
	if err != nil {
		lock.Close()
		fail(err)
	}
	if s.Stage != stClosed {
		lock.Close()
		fail(errBackupOpen)
	}
	return lock
}
