package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"magicos/internal/screenspy"
)

// Скриншоты — как было в конфиге sway автора: slurp выделяет зону, grim
// снимает, wl-copy кладёт в буфер обмена, swappy — редактор (до своего
// редактора скриншотов MagicOS).
//
//	area — зона → файл в папке скриншотов и буфер обмена
//	edit — зона → swappy (сохраняет он сам, по своей кнопке)
//	full — все мониторы → файл
func shot(kind string) error {
	s, err := screenspy.Load()
	if err != nil {
		return err
	}
	switch kind {
	case "area":
		geom, ok, err := selectArea()
		if !ok || err != nil {
			return err
		}
		path, err := capture(s, "Area", geom)
		if err != nil {
			return err
		}
		return copyImage(path)
	case "edit":
		geom, ok, err := selectArea()
		if !ok || err != nil {
			return err
		}
		png, err := exec.Command("grim", "-g", geom, "-").Output()
		if err != nil {
			return fmt.Errorf("grim: %w", err)
		}
		cmd := exec.Command("swappy", "-f", "-")
		cmd.Stdin = bytes.NewReader(png)
		return cmd.Run()
	case "full":
		_, err := capture(s, "Full", "")
		return err
	}
	return errUsage
}

// selectArea — зона от slurp. Esc в slurp — не ошибка, а отмена: ok=false.
func selectArea() (geom string, ok bool, err error) {
	out, err := exec.Command("slurp").Output()
	geom = strings.TrimSpace(string(out))
	if err != nil || geom == "" {
		return "", false, nil
	}
	return geom, true, nil
}

// capture — снимок зоны geom (пусто — все мониторы) в файл в папке
// скриншотов; запоминается как последнее сохранённое.
func capture(s screenspy.Settings, prefix, geom string) (string, error) {
	dir := s.ShotsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	now := time.Now()
	path := shotFile(dir, prefix, now, exists)
	args := []string{"-t", "png"}
	if geom != "" {
		args = append(args, "-g", geom)
	}
	if out, err := exec.Command("grim", append(args, path)...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("grim: %s", bytes.TrimSpace(out))
	}
	_ = screenspy.SaveLast(screenspy.Saved{Kind: "screenshot", Path: path, Time: now})
	return path, nil
}

// shotFile — имя файла: приставка, дата и время; два снимка за одну
// секунду — второй с номером.
func shotFile(dir, prefix string, now time.Time, exists func(string) bool) string {
	base := filepath.Join(dir, prefix+"_"+now.Format("2006-01-02_15-04-05"))
	path := base + ".png"
	for i := 2; exists(path); i++ {
		path = fmt.Sprintf("%s_%d.png", base, i)
	}
	return path
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// copyImage — файл в буфер обмена как картинку.
func copyImage(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	cmd := exec.Command("wl-copy", "--type", "image/png")
	cmd.Stdin = f
	return cmd.Run()
}
