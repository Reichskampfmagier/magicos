package theme

import (
	"encoding/base64"
	"fmt"
	stdimage "image"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// Картинки в терминале — протокол изображений kitty. Как и крупный текст
// (Sized), картинка печатается в обход рисовалки Bubble Tea: в кадре под
// неё оставляется пустое место (ReserveBox), Locate находит, где оно
// оказалось, и сразу после кадра утилита печатает туда картинку (Image).

// GraphicsOK — умеет ли терминал показывать картинки: это kitty.
func GraphicsOK() bool {
	return os.Getenv("KITTY_WINDOW_ID") != "" || os.Getenv("TERM") == "xterm-kitty"
}

// CellSize — размер одного знака терминала в пикселях (ширина, высота).
// Терминал сообщает его вместе с размером окна. 0, 0 — не сообщил.
func CellSize() (int, int) {
	ws, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ)
	if err != nil || ws.Col == 0 || ws.Row == 0 {
		return 0, 0
	}
	return int(ws.Xpixel) / int(ws.Col), int(ws.Ypixel) / int(ws.Row)
}

// ReserveBox — пустое место w×h знаков под картинку номер id (номера — общие
// с Reserve).
func ReserveBox(id, w, h int) string {
	row := strings.Repeat(string(reserveRune(id)), w)
	return strings.TrimSuffix(strings.Repeat(row+"\n", h), "\n")
}

// imageChunk — сколько знаков base64 в одной команде: так требует протокол.
const imageChunk = 4096

// Image — команда терминалу: показать картинку png (в формате PNG) в месте
// at, в натуральную величину. id — номер картинки: новая картинка с тем же
// номером заменяет прежнюю, так её можно обновлять. Курсор возвращается
// как был, ответов терминал не шлёт.
func Image(at Spot, id uint32, png []byte) string { return image(at, id, png, 0, 0) }

// ImageUnder — то же, что Image, но картинка лежит под текстом: знаки
// печатаются поверх неё (фон у этих знаков должен быть обычный, без цвета).
func ImageUnder(at Spot, id uint32, png []byte) string { return image(at, id, png, -1, 0) }

// ImageBetween — то же, что Image, но картинка сдвинута вниз на dy пикселей
// внутри клетки at (меньше высоты клетки): так она ложится на границу двух
// строк.
func ImageBetween(at Spot, id uint32, png []byte, dy int) string { return image(at, id, png, 0, dy) }

func image(at Spot, id uint32, png []byte, z, dy int) string {
	data := base64.StdEncoding.EncodeToString(png)
	var b strings.Builder
	b.WriteString(saveCursor(at))
	for first := true; first || data != ""; first = false {
		n := min(len(data), imageChunk)
		chunk := data[:n]
		data = data[n:]
		more := 0
		if data != "" {
			more = 1
		}
		if first {
			fmt.Fprintf(&b, "\x1b_Ga=T,f=100,i=%d,p=1,q=2,C=1,z=%d,Y=%d,m=%d;%s\x1b\\", id, z, dy, more, chunk)
		} else {
			fmt.Fprintf(&b, "\x1b_Gm=%d;%s\x1b\\", more, chunk)
		}
	}
	b.WriteString("\x1b8")
	return b.String()
}

// DeleteImage — команда терминалу: убрать картинку id с экрана и из памяти.
func DeleteImage(id uint32) string {
	return fmt.Sprintf("\x1b_Ga=d,d=I,i=%d,q=2\x1b\\", id)
}

// saveCursor — запомнить курсор и поставить его в at.
func saveCursor(at Spot) string {
	return fmt.Sprintf("\x1b7\x1b[%d;%dH", at.Row+1, at.Col+1)
}

// Проверка поддержки и передача больших картинок (карта).
//
// Поддержку картинок спрашивают у самого терминала (GraphicsQuery):
// пробная картинка с вопросом «загрузилась ли» (a=q), потом вопрос об
// атрибутах терминала (DA1). Кто умеет картинки, отвечает на первый
// вопрос раньше второго; кто не умеет — только на второй. Так же
// спрашивается, читает ли терминал общую память (t=s): тогда большие
// кадры передаются не текстом base64 в потоке, а через неё
// (ImageVirtualShm).

// RequestCellSize — вопрос терминалу о размере клетки в пикселях (CSI 16 t),
// если ioctl его не сообщил (CellSize вернул 0). Ответ — uv.CellSizeEvent.
const RequestCellSize = "\x1b[16t"

// shmDir — где в Linux лежит общая память POSIX (shm_open).
const shmDir = "/dev/shm"

// ShmName — имя объекта общей памяти для этого процесса с меткой tag
// («/magicos-1234-probe»).
func ShmName(tag string) string { return fmt.Sprintf("/magicos-%d-%s", os.Getpid(), tag) }

// WriteShm кладёт data в общую память под именем name. Объект читает и
// удаляет терминал; если не прочитал — RemoveShm.
func WriteShm(name string, data []byte) error {
	f, err := os.OpenFile(shmDir+name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(f.Name())
		return err
	}
	return f.Close()
}

// RemoveShm убирает объект общей памяти, который терминал не забрал.
func RemoveShm(name string) { os.Remove(shmDir + name) }

// GraphicsQuery — вопросы терминалу: умеет ли картинки (ответ на номер
// id), читает ли общую память shm (ответ на номер id+1; объект с одним
// пикселем заранее кладёт WriteShm, пустое имя — не спрашивать), и
// вопрос DA1. Ответы — uv.KittyGraphicsEvent (полезная нагрузка «OK» —
// умеет) и uv.PrimaryDeviceAttributesEvent.
func GraphicsQuery(id uint32, shm string) string {
	q := fmt.Sprintf("\x1b_Gi=%d,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\", id)
	if shm != "" {
		q += fmt.Sprintf("\x1b_Gi=%d,s=1,v=1,a=q,t=s,f=24;%s\x1b\\", id+1,
			base64.StdEncoding.EncodeToString([]byte(shm)))
	}
	return q + "\x1b[c"
}

// ShmProbePixel — пиксель для проверки общей памяти (f=24: RGB).
var ShmProbePixel = []byte{0, 0, 0}

// ImageVirtualShm — то же, что ImageVirtual, но картинка передаётся через
// общую память несжатыми пикселями RGBA (img.Pix, без отступов в
// строках): ни сжатия PNG, ни base64, терминал просто копирует. Объект
// называется ShmName(«img<id>»); терминал удаляет его, прочитав.
func ImageVirtualShm(id uint32, cols, rows int, img *stdimage.NRGBA) (string, error) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if img.Stride != 4*w {
		return "", fmt.Errorf("image rows are padded")
	}
	name := ShmName(fmt.Sprintf("img%d", id))
	if err := WriteShm(name, img.Pix[:4*w*h]); err != nil {
		return "", err
	}
	return fmt.Sprintf("\x1b_Ga=T,U=1,f=32,s=%d,v=%d,t=s,i=%d,c=%d,r=%d,q=2;%s\x1b\\",
		w, h, id, cols, rows, base64.StdEncoding.EncodeToString([]byte(name))), nil
}
