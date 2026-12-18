package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// MinFree — меньше этого свободного места в home архив не открывается,
// а открытый показывает оранжевое предупреждение.
const MinFree = 5 << 30 // 5 ГБ

// freeSpace — сколько места свободно для пользователя на ФС папки dir.
// Переменная, чтобы тесты не зависели от места на диске сборки.
var freeSpace = statFree

func statFree(dir string) (uint64, error) {
	var fs unix.Statfs_t
	if err := unix.Statfs(dir, &fs); err != nil {
		return 0, err
	}
	return fs.Bavail * uint64(fs.Bsize), nil
}

// used — сколько файл занимает на диске на самом деле (разреженный).
func used(path string) (uint64, bool) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	return uint64(st.Sys().(*syscall.Stat_t).Blocks) * 512, true
}

// humanSize — размер с единицей, ширина всегда 8 знаков: «  12.3 GB».
func humanSize(n uint64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	f := float64(n)
	i := 0
	for f >= 1000 && i < len(units)-1 {
		f /= 1000
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%5d %-2s", n, units[i])
	}
	return fmt.Sprintf("%5.1f %-2s", f, units[i])
}

// readOnly — смонтирована ли ФС только для чтения (btrfs так делает,
// когда кончилось место во время записи).
func readOnly(mount string) bool {
	if mount == "" {
		return false
	}
	var fs unix.Statfs_t
	if err := unix.Statfs(mount, &fs); err != nil {
		return false
	}
	return fs.Flags&unix.ST_RDONLY != 0
}

// plainSwap — swap на диске без шифрования (не zram и не на dm-crypt):
// туда может попасть расшифрованное из памяти открытых программ, в том
// числе при гибернации. Возвращает имена таких swap.
func plainSwap() []string {
	f, err := os.Open("/proc/swaps")
	if err != nil {
		return nil
	}
	defer f.Close()
	return parseSwaps(f, devEncrypted)
}

func parseSwaps(r io.Reader, safe func(name, kind string) bool) []string {
	var res []string
	sc := bufio.NewScanner(r)
	sc.Scan() // заголовок
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		name := strings.ReplaceAll(f[0], `\040`, " ")
		if !safe(name, f[1]) {
			res = append(res, name)
		}
	}
	return res
}

// devEncrypted — swap в памяти (zram) или на зашифрованном устройстве.
// Для файла смотрим устройство, на котором он лежит.
func devEncrypted(name, kind string) bool {
	var st unix.Stat_t
	if err := unix.Stat(name, &st); err != nil {
		return false
	}
	dev := st.Rdev
	if kind == "file" {
		dev = st.Dev
	}
	sys := fmt.Sprintf("/sys/dev/block/%d:%d", unix.Major(dev), unix.Minor(dev))
	return blockEncrypted(sys, 0)
}

// blockEncrypted — устройство в /sys — zram, dm-crypt или стоит поверх
// dm-crypt (LVM на LUKS): все устройства под ним зашифрованы. Обычный
// раздел — не зашифрован.
func blockEncrypted(sys string, depth int) bool {
	if depth > 8 {
		return false
	}
	real, err := filepath.EvalSymlinks(sys)
	if err != nil {
		return false
	}
	if strings.HasPrefix(filepath.Base(real), "zram") {
		return true
	}
	if uuid, err := os.ReadFile(filepath.Join(real, "dm", "uuid")); err == nil && strings.HasPrefix(string(uuid), "CRYPT-") {
		return true
	}
	slaves, _ := os.ReadDir(filepath.Join(real, "slaves"))
	if len(slaves) == 0 {
		return false
	}
	for _, s := range slaves {
		if !blockEncrypted(filepath.Join(real, "slaves", s.Name()), depth+1) {
			return false
		}
	}
	return true
}

// swayLayout — активная раскладка клавиатуры по IPC Sway: пароль,
// набранный в русской раскладке, — частая причина «неверного пароля».
func swayLayout() string {
	sock := os.Getenv("SWAYSOCK")
	if sock == "" {
		return ""
	}
	c, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		return ""
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(time.Second))
	const getInputs = 100
	hdr := append([]byte("i3-ipc"), make([]byte, 8)...)
	binary.NativeEndian.PutUint32(hdr[10:], getInputs)
	if _, err := c.Write(hdr); err != nil {
		return ""
	}
	if _, err := io.ReadFull(c, hdr); err != nil {
		return ""
	}
	body := make([]byte, binary.NativeEndian.Uint32(hdr[6:]))
	if _, err := io.ReadFull(c, body); err != nil {
		return ""
	}
	var inputs []struct {
		Type string `json:"type"`
		XKB  string `json:"xkb_active_layout_name"`
	}
	if json.Unmarshal(body, &inputs) != nil {
		return ""
	}
	for _, in := range inputs {
		if in.Type == "keyboard" && in.XKB != "" {
			return in.XKB
		}
	}
	return ""
}
