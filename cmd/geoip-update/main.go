// geoip-update — скачивает и обновляет базу «IP → страна» DB-IP Lite для
// карты на вкладке vpn утилиты wifi (internal/geo). Ставится пакетом magicos.
//
// Запускает его таймер systemd (dist/geoip/magicos-geoip-update.timer):
// вскоре после загрузки и раз в день. Решает сам:
//   - базы нет (первый запуск) — качает;
//   - база моложе недели — ничего не делает;
//   - старше — спрашивает файл этого месяца, а если его ещё нет (первое
//     число) — прошлого; не изменился (304) — только отмечает проверку.
//
// Работает от своего пользователя magicos-geoip и пишет только в свою папку
// ($STATE_DIRECTORY от systemd). Новая база качается рядом, распаковывается
// с ограничением размера, проверяется и только потом одним rename заменяет
// старую: битый файл карту не ломает.
package main

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	"magicos/internal/geo"
)

const (
	every   = 7 * 24 * time.Hour
	maxSize = 64 << 20 // распакованная база — около 8 МБ; больше 64 — не она
	name    = "country.mmdb"
)

// base, check, now — подменяют тесты.
var (
	base  = "https://download.db-ip.com/free/"
	check = validate
	now   = time.Now
)

func main() {
	dir := os.Getenv("STATE_DIRECTORY")
	if dir == "" {
		dir = filepath.Dir(geo.DBPath)
	}
	client := &http.Client{Timeout: 5 * time.Minute}
	if err := update(client, dir); err != nil {
		fmt.Fprintln(os.Stderr, "geoip-update:", err)
		os.Exit(1)
	}
}

// update — обновить базу в dir, если пора.
func update(client *http.Client, dir string) error {
	path := filepath.Join(dir, name)
	var since time.Time
	if st, err := os.Stat(path); err == nil {
		if now().Sub(st.ModTime()) < every {
			return nil
		}
		since = st.ModTime()
	}
	t := now().UTC()
	for _, month := range []time.Time{t, t.AddDate(0, 0, -t.Day())} {
		url := base + "dbip-country-lite-" + month.Format("2006-01") + ".mmdb.gz"
		got, err := fetch(client, url, since, path)
		if errors.Is(err, errNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if !got { // 304: та же база — отметить проверку, следующая через неделю
			return os.Chtimes(path, now(), now())
		}
		return nil
	}
	return errors.New("no database on " + base)
}

var errNotFound = errors.New("not found")

// fetch — скачать url в path. got — false, если файл не изменился с since.
func fetch(client *http.Client, url string, since time.Time, path string) (got bool, err error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("User-Agent", "magicos-geoip")
	if !since.IsZero() {
		req.Header.Set("If-Modified-Since", since.UTC().Format(http.TimeFormat))
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotModified:
		return false, nil
	case http.StatusNotFound:
		return false, errNotFound
	default:
		return false, fmt.Errorf("%s: %s", url, resp.Status)
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".country-*.mmdb")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name()) // после rename уже нечего удалять
	if err := unpack(tmp, resp.Body); err != nil {
		tmp.Close()
		return false, fmt.Errorf("%s: %w", url, err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if err := check(tmp.Name()); err != nil {
		return false, fmt.Errorf("%s: bad database: %w", url, err)
	}
	return true, os.Rename(tmp.Name(), path)
}

// unpack — распаковать gzip из r в f, не больше maxSize.
func unpack(f *os.File, r io.Reader) error {
	z, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(z, maxSize+1))
	if err != nil {
		return err
	}
	if n > maxSize {
		return errors.New("too large")
	}
	return f.Sync()
}

// validate — база открывается и знает страну известного адреса.
func validate(path string) error {
	db, err := geo.Open(path)
	if err != nil {
		return err
	}
	defer db.Close()
	if c := db.Country(netip.MustParseAddr("8.8.8.8")); len(c) != 2 {
		return fmt.Errorf("8.8.8.8: country %q", c)
	}
	return nil
}
