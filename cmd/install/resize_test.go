package main

import (
	"errors"
	"strings"
	"testing"
)

// fakeRun — подмена runOut: ответ по имени программы; записывает вызовы.
func fakeRun(t *testing.T, answers map[string]string, fail map[string]bool) *[]string {
	t.Helper()
	var calls []string
	old := runOut
	runOut = func(name string, args ...string) ([]byte, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		var err error
		if fail[name] {
			err = errors.New("exit status 1")
		}
		return []byte(answers[name]), err
	}
	oldDir := probeDir
	probeDir = func() (string, error) { return t.TempDir(), nil }
	t.Cleanup(func() { runOut, probeDir = old, oldDir })
	return &calls
}

// Раздел EFI находится по коду типа (в любом регистре), и только он.
func TestESP(t *testing.T) {
	d := testDisks(t)
	rows := espRows(d)
	if len(rows) != 1 || d[rows[0].disk].segs[rows[0].seg].name != "nvme0n1p1" {
		t.Fatalf("esp rows %+v", rows)
	}
	if !isESP("0xef") || isESP("0x07") {
		t.Error("mbr esp code")
	}
}

func fsPart(name, fs string, size uint64) segment {
	return segment{kind: segPart, name: name, path: "/dev/" + name, fs: fs, start: mib, end: mib + size}
}

// Чего не сжать — причина без запуска программ.
func TestResizable(t *testing.T) {
	calls := fakeRun(t, nil, nil)
	cases := map[string]segment{
		"in use":    {kind: segPart, name: "a", fs: "ext4", busy: true},
		"bitlocker": fsPart("b", "BitLocker", 100<<30),
		"efi":       {kind: segPart, name: "c", fs: "vfat", esp: true},
		"encrypted": fsPart("d", "crypto_LUKS", 100<<30),
		"vfat":      fsPart("e", "vfat", 100<<30),
		"unknown":   fsPart("f", "", 100<<30),
	}
	for want, s := range cases {
		if _, why := shrinkMin(s); !strings.Contains(why, want) {
			t.Errorf("%s: %q", want, why)
		}
	}
	if len(*calls) != 0 {
		t.Errorf("ran programs: %v", *calls)
	}
}

// ntfs: занятое из ntfsresize + запас 10% (не меньше 2G), целыми МиБ.
func TestShrinkNTFS(t *testing.T) {
	fakeRun(t, map[string]string{"ntfsresize": "Checking filesystem consistency ...\n" +
		"You might resize at 53687091200 bytes or 53688 MB (freeing 150000 MB).\n"}, nil)
	got, why := shrinkMin(fsPart("sda2", "ntfs", 200<<30))
	if want := uint64(55 << 30); why != "" || got != want {
		t.Errorf("got %d %q, want %d", got, why, want)
	}
	// Мало занято — запас 2G.
	fakeRun(t, map[string]string{"ntfsresize": "You might resize at 1048576 bytes or 1 MB\n"}, nil)
	if got, _ := shrinkMin(fsPart("sda2", "ntfs", 200<<30)); got != 2<<30+mib {
		t.Errorf("small: %d", got)
	}
}

// Windows не выключена полностью или ntfs с ошибками — понятная причина.
func TestShrinkNTFSRefused(t *testing.T) {
	for out, want := range map[string]string{
		"Windows is hibernated, refused to mount.":                   "fast startup",
		"The NTFS partition is in an unsafe state. Please resume":    "fast startup",
		"NTFS is inconsistent. Run chkdsk /f on Windows then reboot": "chkdsk",
		"ERROR: something odd":                                       "ntfsresize: ERROR: something odd",
	} {
		fakeRun(t, map[string]string{"ntfsresize": out}, map[string]bool{"ntfsresize": true})
		if _, why := shrinkMin(fsPart("sda2", "ntfs", 200<<30)); !strings.Contains(why, want) {
			t.Errorf("%q: %q", out, why)
		}
	}
}

// ext4: блоки resize2fs -P × размер блока dumpe2fs.
func TestShrinkExt4(t *testing.T) {
	fakeRun(t, map[string]string{
		"resize2fs": "resize2fs 1.47.4 (6-Mar-2025)\nEstimated minimum size of the filesystem: 5242880\n",
		"dumpe2fs":  "Block count:              26214400\nBlock size:               4096\n",
	}, nil)
	got, why := fsMinSize(fsPart("sdb1", "ext4", 100<<30))
	if why != "" || got != 20<<30 {
		t.Errorf("got %d %q", got, why)
	}
}

// btrfs: подключается только для чтения, считается и отключается.
func TestShrinkBtrfs(t *testing.T) {
	calls := fakeRun(t, map[string]string{"btrfs": "10737418240 bytes (10.00GiB)\n"}, nil)
	got, why := fsMinSize(fsPart("sdc1", "btrfs", 100<<30))
	if why != "" || got != 10<<30 {
		t.Errorf("got %d %q", got, why)
	}
	c := strings.Join(*calls, "\n")
	if !strings.Contains(c, "mount -t btrfs -o ro,nologreplay /dev/sdc1") || !strings.HasPrefix((*calls)[len(*calls)-1], "umount ") {
		t.Errorf("calls:\n%s", c)
	}
	// Не подключилась — причина, btrfs не зовётся.
	calls = fakeRun(t, map[string]string{"mount": "mount: wrong fs type"}, map[string]bool{"mount": true})
	if _, why := fsMinSize(fsPart("sdc1", "btrfs", 100<<30)); why != "mount: mount: wrong fs type" || len(*calls) != 1 {
		t.Errorf("mount fail: %q %v", why, *calls)
	}
}

// Сжать некуда: занято почти всё.
func TestShrinkFull(t *testing.T) {
	fakeRun(t, map[string]string{"ntfsresize": "You might resize at 99857989632 bytes\n"}, nil)
	if _, why := shrinkMin(fsPart("sda2", "ntfs", 100<<30)); !strings.Contains(why, "full") {
		t.Errorf("why %q", why)
	}
}

// Расширить — только на свободное место сразу за разделом.
func TestGrowMax(t *testing.T) {
	d := testDisks(t)[0] // p1, p2, free 49G, p3 (смонтирован), free
	if growMax(d, 0) != 0 {
		t.Error("p1 has no free space after it")
	}
	if got, want := growMax(d, 1), d.segs[2].end-d.segs[1].start; got != want {
		t.Errorf("p2: %d, want %d", got, want)
	}
}
