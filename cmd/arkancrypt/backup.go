package main

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// Бэкап — файл ~/arkancrypt-ГГГГ-ММ-ДД-ЧЧММ.tar.zst: tar --sparse читает
// только участки с данными (архив номинально 1 ТБ), zstd сжимает. Пароль
// не нужен: данные остаются зашифрованными, и бэкап открывается тем паролем
// и тем ключом восстановления, что были на момент бэкапа. Только при
// закрытом архиве (копия открытого может быть несогласованной);
// существующий файл не перезаписывается никогда. Пока бэкап пишется, он
// лежит рядом под скрытым именем: файл с обычным именем — всегда целый.
//
// Восстановление — только когда архива нет: внутри ли файла архив → zstd -t
// (контрольная сумма) → извлечение во временную папку рядом с архивом
// (наследует +C) → проверка, что это LUKS → на место архива одним
// переименованием, не затирая. Без arkancrypt — tar -xf <файл>: tar сам
// узнаёт zstd и разреженность.
//
// Отменить (Esc, закрыли окно, ctrl+c) можно оба: недоделанное убирается.

// BackupGlob — имена бэкапов в домашней папке; partGlob — недописанные.
const (
	BackupGlob = "arkancrypt-*.tar.zst"
	partGlob   = ".arkancrypt-*.part"
)

// BackupSlack — сверх размера данных, что должно остаться свободным при
// бэкапе (сжатие зашифрованного почти ничего не даёт).
const BackupSlack = 1 << 30

const (
	errBackupOpen   = plain("close the archive first")
	errBackupExists = plain("backup already exists · wait a minute")
	errNoBackups    = plain("no backups in ~")
	errNotBackup    = plain("not an arkancrypt backup")
)

// backup — готовый бэкап в домашней папке.
type backup struct {
	Path string
	Size int64
	mod  time.Time
}

// backupName — путь бэкапа, сделанного в t.
func backupName(p paths, t time.Time) string {
	return filepath.Join(p.Home, "arkancrypt-"+t.Format("2006-01-02-1504")+".tar.zst")
}

// makeBackup пишет бэкап закрытого архива. Проверять, что архив закрыт, и
// держать замок — вызывающему.
func makeBackup(ctx context.Context, p paths, now time.Time) (string, error) {
	if !p.exists() {
		return "", errNoArchive
	}
	if f := p.fault(); f != "" {
		return "", plain(f)
	}
	for _, old := range matching(p.Home, partGlob) {
		os.Remove(old) // недописанное убитым arkancrypt; мы — под замком
	}
	data, _ := used(p.Archive())
	if free, err := freeSpace(p.Home); err == nil && free < data+BackupSlack {
		return "", lowSpace(data + BackupSlack)
	}
	path := backupName(p, now)
	if _, err := os.Lstat(path); err == nil {
		return "", errBackupExists
	}
	out, err := os.CreateTemp(p.Home, partGlob) // права 0600
	if err != nil {
		return "", err
	}
	defer os.Remove(out.Name()) // встал на место — убирать уже нечего
	defer out.Close()
	// --dereference: archive.img бывает ссылкой на другой диск — нужен сам файл.
	err = pipe(ctx,
		command(ctx, binTar, "--sparse", "--dereference", "-C", p.Data, "-cf", "-", ArchiveName),
		command(ctx, binZstd, "-q", "-T0", "-c"), out)
	if err != nil {
		return "", err
	}
	if err := out.Sync(); err != nil {
		return "", err
	}
	if err := backupHead(ctx, out.Name()); err != nil {
		return "", err
	}
	if err := install(out.Name(), path); err != nil {
		if errors.Is(err, errExists) {
			err = errBackupExists
		}
		return "", err
	}
	return path, nil
}

// pipe — a | b > out; ошибка — первой строкой stderr упавшей команды,
// отменили — почему (context.Cause). Свои концы трубы закрываются сразу:
// иначе, если упала вторая команда, первая ждала бы читателя вечно.
func pipe(ctx context.Context, a, b *exec.Cmd, out io.Writer) error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	var ae, be bytes.Buffer
	a.Stdout, b.Stdin, b.Stdout, a.Stderr, b.Stderr = w, r, out, &ae, &be
	err = a.Start()
	w.Close()
	if err != nil {
		r.Close()
		return err
	}
	err = b.Start()
	r.Close()
	if err != nil {
		a.Process.Kill()
		a.Wait()
		return err
	}
	berr, aerr := b.Wait(), a.Wait()
	switch {
	case ctx.Err() != nil:
		return context.Cause(ctx)
	case berr != nil: // первой: из-за неё первая команда падает без читателя
		return fmt.Errorf("%s: %s", filepath.Base(b.Path), complaint(&be, berr))
	case aerr != nil:
		return fmt.Errorf("%s: %s", filepath.Base(a.Path), complaint(&ae, aerr))
	}
	return nil
}

// backupHead — внутри file правда архив: tar с файлом archive.img (не ссылкой
// и не папкой), и тот начинается как LUKS. Читает только начало.
func backupHead(ctx context.Context, file string) error {
	ctx, cancel := context.WithCancel(ctx)
	cmd := command(ctx, binZstd, "-dc", "-q", file)
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		return err
	}
	defer cmd.Wait()
	defer cancel()
	r := tar.NewReader(out)
	h, err := r.Next()
	if err != nil || h.Name != ArchiveName || (h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeGNUSparse) {
		return errNotBackup
	}
	head := make([]byte, 0x8000) // оба заголовка: второй — на 16 КБ
	n, _ := io.ReadFull(r, head)
	if !hasLuks(bytes.NewReader(head[:n])) {
		return errNotBackup
	}
	return nil
}

// matching — файлы папки dir с именами по образцу glob. Сама папка — не
// образец: в её имени бывают скобки и звёздочки.
func matching(dir, glob string) []string {
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		if ok, _ := filepath.Match(glob, e.Name()); ok {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

// listBackups — бэкапы в домашней папке, новые сверху.
func listBackups(p paths) []backup {
	var out []backup
	for _, f := range matching(p.Home, BackupGlob) {
		if fi, err := os.Stat(f); err == nil && fi.Mode().IsRegular() {
			out = append(out, backup{f, fi.Size(), fi.ModTime()})
		}
	}
	slices.SortStableFunc(out, func(a, b backup) int { return b.mod.Compare(a.mod) })
	return out
}

// restoreBackup ставит архив из бэкапа file. Архива быть не должно;
// держать замок — вызывающему.
func restoreBackup(ctx context.Context, p paths, file string) error {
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
	if err := backupHead(ctx, file); err != nil {
		return err
	}
	if _, err := prepareData(p.Data); err != nil {
		return err
	}
	need := uint64(fi.Size()) + MinFree
	if free, err := freeSpace(p.Data); err == nil && free < need {
		return lowSpace(need)
	}
	var e bytes.Buffer
	test := command(ctx, binZstd, "-t", "-q", file)
	test.Stderr = &e
	if err := test.Run(); err != nil {
		if ctx.Err() != nil {
			return errCanceled
		}
		return plainf("damaged backup · %s", complaint(&e, err))
	}
	tmp, err := os.MkdirTemp(p.Data, restorePrefix)
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	// Распакованное бывает больше бэкапа: место на диске проверяется и по ходу.
	ctx, stop := guardSpace(ctx, p.Data)
	defer stop()
	if err := pipe(ctx, command(ctx, binZstd, "-dc", "-q", file),
		command(ctx, binTar, "-C", tmp, "-xf", "-", ArchiveName), io.Discard); err != nil {
		return err
	}
	got := filepath.Join(tmp, ArchiveName)
	if st, err := os.Lstat(got); err != nil || !st.Mode().IsRegular() || !isLuks(got) {
		return errNotBackup
	}
	if err := os.Chmod(got, 0o600); err != nil { // в бэкапе права бывают любые
		return err
	}
	if err := syncPath(got); err != nil {
		return err
	}
	return install(got, p.Archive()) // не затирая: вдруг архив успели создать
}

// guardSpace отменяет ctx (lowSpace), когда на диске dir остаётся меньше
// CritFree: переполненный диск мешает всем.
func guardSpace(ctx context.Context, dir string) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
				if free, err := freeSpace(dir); err == nil && free < CritFree {
					cancel(lowSpace(CritFree))
				}
			}
		}
	}()
	return ctx, func() { cancel(nil) }
}

// closedLock — замок на what, если архив полностью закрыт (нет даже loop).
func closedLock(u udisks, p paths, what string) (*stateLock, error) {
	lock, err := lockWait(p, what, LockWait)
	if err != nil {
		return nil, err
	}
	s, err := u.find(p.Archive())
	if err == nil && s.Stage != stClosed {
		err = errBackupOpen
	}
	if err != nil {
		lock.Close()
		return nil, err
	}
	return lock, nil
}

// backupNow — весь бэкап: замок, проверка, что архив закрыт, и сам файл.
func backupNow(ctx context.Context, u udisks, p paths) (string, error) {
	lock, err := closedLock(u, p, "backing up")
	if err != nil {
		return "", err
	}
	defer lock.Close()
	return makeBackup(ctx, p, time.Now())
}

// restoreNow — всё восстановление из file.
func restoreNow(ctx context.Context, u udisks, p paths, file string) error {
	lock, err := closedLock(u, p, "restoring")
	if err != nil {
		return err
	}
	defer lock.Close()
	sweep(u, p)
	return restoreBackup(ctx, p, file)
}

// runBackup — arkancrypt backup.
func runBackup(p paths) {
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		fail(err)
	}
	defer conn.Close()
	ctx, stop := untilSignal()
	defer stop()
	path, err := backupNow(ctx, udisks{conn}, p)
	if err != nil {
		fail(err)
	}
	fmt.Println(tilde(p, path))
}

// runRestore — arkancrypt restore <файл>.
func runRestore(p paths, args []string) {
	if len(args) != 1 || args[0] == "" || strings.HasPrefix(args[0], "-") {
		usage() // имя с дефисом впереди — через ./
	}
	file, err := filepath.Abs(args[0])
	if err != nil {
		fail(err)
	}
	leaveDir()
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		fail(err)
	}
	defer conn.Close()
	ctx, stop := untilSignal()
	defer stop()
	if err := restoreNow(ctx, udisks{conn}, p, file); err != nil {
		fail(err)
	}
	fmt.Println("restored · " + tilde(p, p.Archive()))
}
