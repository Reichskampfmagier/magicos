package theme

import (
	"fmt"
	"image/color"
	"strings"
	"time"
)

// Графический слой (quickshell, QML) не может прочитать этот пакет, поэтому
// палитра для него — файл Theme.qml, который делает QML из этого пакета.
// Файл лежит в dist/quickshell/magicos; TestThemeQML следит, чтобы он
// совпадал с палитрой (обновить: MAGICOS_UPDATE=1 go test ./internal/theme).
// Окна графического слоя — поверх рабочего стола, фон у них чёрный, поэтому
// палитра — тёмная, на чёрном.

// FontPoint — размер текста графического слоя в пунктах: как у kitty по
// умолчанию, чтобы окна выглядели как утилиты в терминале.
const FontPoint = 11.0

// QMLFile — путь к Theme.qml от корня репозитория.
const QMLFile = "dist/quickshell/magicos/Theme.qml"

// stateNames — имена состояний в QML (как State в Go, с маленькой буквы).
var stateNames = [nStates]string{"inactive", "active", "busy", "progress", "error", "paused", "alert", "seen", "off"}

// StateName — имя состояния в QML: им утилиты называют цвет графическому
// слою (Theme[имя]).
func StateName(s State) string { return stateNames[s] }

// QML — Theme.qml: синглтон quickshell с цветами палитры.
func QML() string {
	p := NewPalette(nil)
	hex := func(c color.Color) string {
		r, g, b, _ := c.RGBA()
		return fmt.Sprintf("\"#%02X%02X%02X\"", r>>8, g>>8, b>>8)
	}
	var b strings.Builder
	b.WriteString("// Палитра MagicOS для графического слоя. Файл сделан из internal/theme\n")
	b.WriteString("// (theme.QML) — не править руками: MAGICOS_UPDATE=1 go test ./internal/theme\n")
	b.WriteString("pragma Singleton\n\nimport QtQuick\nimport Quickshell\n\nSingleton {\n")
	prop := func(name string, c color.Color) { fmt.Fprintf(&b, "\treadonly property color %s: %s\n", name, hex(c)) }
	prop("bg", p.Bg)
	prop("line", p.Line)
	prop("notice", p.Notice)   // первое предупреждение: синяя рамка
	prop("sortKey", p.SortKey) // активная колонка/сортировка (ex)
	prop("selBg", p.SelBg)     // фон строки под курсором (minicommander)
	prop("selFg", p.SelFg)     // текст строки под курсором: инверсия
	for i, g := range p.Gray {
		prop(fmt.Sprintf("gray%d", i), g)
	}
	b.WriteString("\n\t// Глифы и ритм мигания: то, что сейчас вводится, гаснет на blinkOff раз в blinkPeriod (мс).\n")
	str := func(name, v string) { fmt.Fprintf(&b, "\treadonly property string %s: %q\n", name, v) }
	str("glyphActive", GlyphActive)
	str("glyphInactive", GlyphInactive)
	str("glyphBusy", GlyphBusy)
	str("glyphOff", GlyphOff)
	str("glyphProgress", GlyphProgress)
	str("glyphError", GlyphError)
	str("glyphCaret", GlyphCaret)
	str("glyphCheck", GlyphCheck)
	str("glyphSecret", GlyphSecret)
	ms := func(name string, d time.Duration) {
		fmt.Fprintf(&b, "\treadonly property int %s: %d\n", name, d.Milliseconds())
	}
	ms("blinkPeriod", BlinkPeriod)
	ms("blinkOff", BlinkOff)
	ms("alertHalf", AlertHalf)       // требует внимания: горит и гаснет
	ms("progressHalf", ProgressHalf) // идёт процесс
	b.WriteString("\n\t// Оттенки рисованных значков: тёмные детали — цвет, доведённый от чёрного\n")
	b.WriteString("\t// на iconDark; светлый контур — цвет, смешанный с белым на iconLight.\n")
	fmt.Fprintf(&b, "\treadonly property real iconDark: %g\n", IconDarkAmount)
	fmt.Fprintf(&b, "\treadonly property real iconLight: %g\n", IconLightAmount)
	b.WriteString("\n\t// Размер текста — как в терминале: у kitty по умолчанию 11 пунктов.\n")
	fmt.Fprintf(&b, "\treadonly property real fontPoint: %g\n", FontPoint)
	b.WriteString("\n\t// Цвет состояния, фон кнопки (ButtonAmount), выбранной кнопки (ButtonAmountOn) и чипа (Tint).\n")
	for s := range nStates {
		c := p.Color(s)
		prop(stateNames[s], c)
		prop(stateNames[s]+"Bg", p.ButtonBg[s])
		prop(stateNames[s]+"BgOn", p.ButtonBgOn[s])
		prop(stateNames[s]+"Tint", p.Tint[s]) // фон чипа (Chip)
	}
	b.WriteString("}\n")
	return b.String()
}
