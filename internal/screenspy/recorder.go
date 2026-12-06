package screenspy

import (
	"path/filepath"
	"slices"
	"strconv"
	"time"
)

// Recorder — программа записи. gpu-screen-recorder — из extra, пишет через
// видеокарту (Intel, AMD, NVIDIA); экран берёт его помощник gsr-kms-server,
// право на это ему даёт сам пакет.
const Recorder = "gpu-screen-recorder"

// SavedHook — скрипт, который gpu-screen-recorder запускает после
// сохранения (-sc): получает путь файла и тип («replay», «regular») и
// передаёт их screenspy saved. -sc принимает только путь без аргументов,
// поэтому это отдельный файл, а не сам screenspy.
const SavedHook = "/usr/lib/magicos/screenspy-saved"

// common — общее у повтора и записи. h264 и запасное кодирование
// процессором: там, где у видеокарты нет кодировщика (виртуальная машина,
// старые карты), видео всё равно пишется, только медленнее.
func common(output string, fps, bitrate int, audio bool, hook string) []string {
	a := []string{
		"-w", output,
		"-c", "mp4",
		"-k", "h264",
		"-fallback-cpu-encoding", "yes",
		"-f", strconv.Itoa(fps),
		"-bm", "cbr", // постоянный битрейт: предсказуемый размер буфера в памяти
		"-q", strconv.Itoa(bitrate),
	}
	if hook != "" {
		a = append(a, "-sc", hook)
	}
	if audio {
		a = append(a, "-a", "default_output") // звук рабочего стола
	}
	return a
}

// ReplayArgs — аргументы gpu-screen-recorder для повтора монитора: буфер в
// памяти, по SIGUSR1 сохраняется в папку повторов этого монитора. hook —
// скрипт после сохранения (SavedHook); пусто — без него. audio — у этого
// монитора звук (он первый из включённых, AudioOutput).
func ReplayArgs(s Settings, output, hook string, audio bool) []string {
	a := common(output, s.Replay.FPS, s.Replay.Bitrate, audio, hook)
	return append(a,
		"-r", strconv.Itoa(s.Replay.Seconds),
		"-replay-storage", "ram",
		"-o", ReplayOutDir(s, output),
	)
}

// ReplayOutDir — папка повторов монитора.
func ReplayOutDir(s Settings, output string) string {
	return filepath.Join(s.ReplayDir(), output)
}

// RecordArgs — аргументы для обычной записи монитора в файл; по SIGINT
// gpu-screen-recorder дописывает файл и выходит. audio — у этого монитора
// звук (он первый из записываемых).
func RecordArgs(s Settings, output, hook string, audio bool, now time.Time) []string {
	a := common(output, s.Record.FPS, s.Record.Bitrate, audio, hook)
	return append(a, "-o", RecordFile(s, output, now))
}

// RecordFile — файл записи: дата, время и монитор.
func RecordFile(s Settings, output string, now time.Time) string {
	return filepath.Join(s.RecordDir(), now.Format("2006-01-02_15-04-05")+"_"+output+".mp4")
}

// AudioOutput — у какого монитора звук: у первого по счёту из outs
// (HDMI-A-1 раньше HDMI-A-2), а не у того, что раньше подключили или
// включили. outs пуст — "".
func AudioOutput(outs []string) string {
	if len(outs) == 0 {
		return ""
	}
	return slices.MinFunc(outs, CompareOutputs)
}

// AudioKbps — битрейт звука gpu-screen-recorder по умолчанию (AAC), для
// оценки размера.
const AudioKbps = 128

// HourBytes — примерно сколько займёт час записи одного монитора.
func HourBytes(bitrate int, audio bool) int64 {
	return kbps(bitrate, audio) * 1000 / 8 * 3600
}

// ReplayBase — сколько памяти занимает рекордер повтора одного монитора с
// пустым буфером: кадры, кодировщик, библиотеки. Замерено на gpu-screen-recorder
// 6.2: 100–130 МБ (Intel VAAPI и NVIDIA NVENC, 1920×1080, 60 кадров).
const ReplayBase = 120_000_000

// replayMargin — буфер держит чуть больше заданного: до ближайшего ключевого
// кадра (замер — секунда-две).
const replayMargin = 2

// ReplayBytes — примерно сколько памяти занимает повтор одного монитора:
// рекордер и буфер (постоянный битрейт, -bm cbr: буфер растёт ровно с ним).
func ReplayBytes(seconds, bitrate int, audio bool) int64 {
	return ReplayBase + kbps(bitrate, audio)*1000/8*int64(seconds+replayMargin)
}

// ReplaySoundBytes — сколько памяти добавляет звук в буфер повтора.
func ReplaySoundBytes(seconds int) int64 {
	return AudioKbps * 1000 / 8 * int64(seconds+replayMargin)
}

func kbps(bitrate int, audio bool) int64 {
	k := int64(bitrate)
	if audio {
		k += AudioKbps
	}
	return k
}
