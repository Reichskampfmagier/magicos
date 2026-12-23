package main

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"magicos/internal/theme"
)

// Программы — полным путём: своя cryptsetup, подложенная раньше в PATH,
// получила бы пароль архива.
const (
	binBtrfs      = "/usr/bin/btrfs"
	binCryptsetup = "/usr/bin/cryptsetup"
	binFusermount = "/usr/bin/fusermount3"
	binNotify     = "/usr/bin/notify-send"
	binSwaymsg    = "/usr/bin/swaymsg"
	binSwaynag    = "/usr/bin/swaynag"
	binSystemctl  = "/usr/bin/systemctl"
	binSystemdRun = "/usr/bin/systemd-run"
	binTar        = "/usr/bin/tar"
	binZstd       = "/usr/bin/zstd"
)

// command — чужая программа: сообщения на английском (их читает код), без
// чужих настроек tar; отменили ctx — программа убита.
func command(ctx context.Context, bin string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANGUAGE=", "TAR_OPTIONS=")
	cmd.WaitDelay = time.Second
	return cmd
}

// systemctl — службы пользователя. Переменная, чтобы тесты не трогали
// настоящие.
var systemctl = func(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return command(ctx, binSystemctl, append([]string{"--user"}, args...)...).Run()
}

// swaymsg — команда sway. Переменная — для тестов.
var swaymsg = func(cmd string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	command(ctx, binSwaymsg, cmd).Run()
}

// notify говорит то, что нельзя пропустить, когда окна arkancrypt может и не
// быть: уведомлением, а если уведомления в системе никто не показывает —
// полосой sway вверху экрана. Полоса — отдельной службой: она переживает
// процесс, который её показал. Переменная — для тестов.
var notify = func(text string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	text = theme.Safe(text)
	if command(ctx, binNotify, "-a", "arkancrypt", "-u", "critical", "arkancrypt", text).Run() == nil {
		return
	}
	st := theme.New()
	systemctl("stop", NoteUnit) // полоса одна: новая вместо прошлой
	command(ctx, binSystemdRun, "--user", "--collect", "--quiet", "--unit="+NoteUnit, "--",
		binSwaynag, "--layer", "overlay", "--message", "arkancrypt · "+text, "--dismiss-button", "ok",
		"--background", hex(st.Bg), "--text", hex(st.Gray[3]), "--border-bottom", hex(st.Color(theme.Error)),
		"--button-background", hex(st.Bg), "--button-text", hex(st.Gray[2]), "--border", hex(st.Gray[0])).Run()
}

// unfuse — отцепить свою файловую систему FUSE (sshfs, rclone), смонтированную в
// point: root для этого не нужен. Переменная — для тестов.
var unfuse = func(point string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	command(ctx, binFusermount, "-u", "-z", "--", point).Run()
}

// NoteUnit — служба с полосой сообщения (notify).
const NoteUnit = "magicos-arkancrypt-note.service"

// MinFree — меньше этого свободного места на диске архив не открывается, а
// открытый показывает оранжевое предупреждение. CritFree — место вот-вот
// кончится: запись в архив оборвётся, и он станет только для чтения.
const (
	MinFree  = 5 << 30 // 5 ГБ
	CritFree = 1 << 30
)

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

// archiveFree — сколько места осталось там, где лежит архив (он бывает
// ссылкой на другой диск); архива нет — в домашней папке.
func archiveFree(p paths) (uint64, error) {
	if !p.exists() {
		return freeSpace(p.Home)
	}
	return freeSpace(filepath.Dir(p.realArchive()))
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
	if n < 1000 {
		return fmt.Sprintf("%5d %-2s", n, units[0])
	}
	f := float64(n) / 1000
	i := 1
	for f >= 999.95 && i < len(units)-1 { // 999.96 после округления — уже 1000.0
		f /= 1000
		i++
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
		name := unescape(f[0])
		if !safe(name, f[1]) {
			res = append(res, name)
		}
	}
	return res
}

// devEncrypted — swap в памяти (zram) или на зашифрованном устройстве. Для
// файла смотрим устройство, на котором он лежит, — по списку монтирований: у
// файла на btrfs номер устройства — это номер подтома, а не диска.
func devEncrypted(name, kind string) bool {
	if kind == "file" {
		name = mountSource(name)
	}
	var st unix.Stat_t
	if err := unix.Stat(name, &st); err != nil {
		return false
	}
	return blockEncrypted(fmt.Sprintf("/sys/dev/block/%d:%d", unix.Major(st.Rdev), unix.Minor(st.Rdev)), 0)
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
		// zram умеет вытеснять страницы на диск (backing_dev): тогда важен диск.
		b, _ := os.ReadFile(filepath.Join(real, "backing_dev"))
		disk := strings.TrimSpace(string(b))
		return disk == "" || disk == "none" || devEncrypted(disk, "partition")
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
	n := binary.NativeEndian.Uint32(hdr[6:])
	if n > 4<<20 {
		return "" // это не ответ sway
	}
	body := make([]byte, n)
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
			return theme.Safe(in.XKB)
		}
	}
	return ""
}
