package theme

import "strings"

// Глифы состояний. Глиф всегда дублирует цвет: состояние читается
// и без цвета (монохромный терминал, дальтонизм).
const (
	GlyphInactive = "○"
	GlyphActive   = "●"
	GlyphBusy     = "◉"
	GlyphProgress = "◌" // временный: в CLAUDE.md глиф для процесса не задан
	GlyphError    = "!" // из спецификации wifi (docs/specs/wifi.md)
	GlyphOff      = "×" // осознанно выключено
	GlyphDone     = "✓" // этап пройден (обновление в powermenu)

	// GlyphMeter — деление шкалы (сигнал, заряд…): полоса в треть высоты
	// знака посередине (U+1FB0B). kitty рисует её сам, без шрифта, и
	// соседние сливаются в сплошную полосу. Горящая часть шкалы и пустая —
	// этот же знак, разного цвета (Level и MeterOff): одна полоса, а не две.
	GlyphMeter = "\U0001FB0B"

	// GlyphArrow — наконечник стрелки после линии «──» там, где картинок
	// нет (не kitty). В kitty наконечник — картинка (ArrowHead).
	GlyphArrow = "→"
	// GlyphStop — конец линии, за которым ничего не будет («──│»).
	GlyphStop = "│"

	GlyphCursor = "›"

	// GlyphAsc и GlyphDesc — направление сортировки: по возрастанию
	// (А→Я, меньше и старше первыми) и по убыванию. Двойные стрелки: они
	// есть в самом моноширинном шрифте (JetBrains Mono, Noto Sans Mono) и
	// рисуются в полный рост; ⬆⬇ берутся из запасного шрифта и мелкие.
	GlyphAsc  = "⇑"
	GlyphDesc = "⇓"

	// GlyphSelect — выделенная строка списка (minicommander): в колонке
	// глифа. Не состояние, поэтому не совпадает с ● ◉ ○.
	GlyphSelect = "▌"

	// GlyphFolded и GlyphUnfolded — свёрнутая и развёрнутая группа в
	// дереве (страна с регионами в карте): ←→ сворачивают и разворачивают.
	GlyphFolded   = "▸"
	GlyphUnfolded = "▾"
	GlyphCaret    = "▏" // место ввода в поле текста
	// Метки строк дерева (lagezentrum), в kitty — картинками: курсор
	// (GlyphRight), слой — стрелка к своему файлу над ним (GlyphUp),
	// перемещение — сюда отпустят (GlyphMove), открытый файл
	// (GlyphOpenFile).
	GlyphRight    = ">"
	GlyphUp       = "↑"
	GlyphMove     = ">>"
	GlyphOpenFile = "⧐"
	// Типы файлов базы (lagezentrum), в kitty — картинками (IconMark).
	GlyphNote      = "▯"
	GlyphBericht   = "▤"
	GlyphSuperfile = "§"
	GlyphBoard     = "▦"

	// GlyphCheck — проверь перед действием: не та раскладка, Caps Lock
	// (меню авторизации neugier-guard). Оранжевый.
	GlyphCheck = "▲"

	// GlyphSecret — знак пароля в поле (меню авторизации neugier-guard).
	GlyphSecret = "*"
)

// Glyph — глиф состояния без цвета.
func Glyph(s State) string {
	switch s {
	case Active:
		return GlyphActive
	case Busy, Paused, Alert, Seen: // пауза, «требует внимания», «замечено» — тоже ◉
		return GlyphBusy
	case Progress:
		return GlyphProgress
	case Error:
		return GlyphError
	case Off:
		return GlyphOff
	default:
		return GlyphInactive
	}
}

// superscript — цифры-степени: маленькие, сверху строки.
var superscript = []rune("⁰¹²³⁴⁵⁶⁷⁸⁹")

// Superscript — число n маленькими цифрами-степенями: 12 → «¹²». Так у
// вкладки подписана цифра, которая её открывает.
func Superscript(n int) string {
	if n < 0 {
		return ""
	}
	var r []rune
	for {
		r = append([]rune{superscript[n%10]}, r...)
		if n /= 10; n == 0 {
			return string(r)
		}
	}
}

// BigGlyphW и BigGlyphH — размер крупного глифа в знаках.
const (
	BigGlyphW = 5
	BigGlyphH = 3
)

// bigGlyphs — крупные глифы состояний из полублоков: там, где вместо
// картинки (терминал без графики) нужен заметный знак.
var bigGlyphs = map[string][BigGlyphH]string{
	GlyphActive:   {"▄███▄", "█████", "▀███▀"},
	GlyphInactive: {"▄▀▀▀▄", "█   █", "▀▄▄▄▀"},
	GlyphOff:      {"▀▄ ▄▀", "  █  ", "▄▀ ▀▄"},
	GlyphError:    {"  █  ", "  █  ", "  ▄  "},
}

// BigGlyph — глиф g крупно: BigGlyphH строк по BigGlyphW знаков. Для
// глифа без крупного вида — сам глиф по центру.
func BigGlyph(g string) [BigGlyphH]string {
	if b, ok := bigGlyphs[g]; ok {
		return b
	}
	pad := strings.Repeat(" ", (BigGlyphW-1)/2)
	return [BigGlyphH]string{strings.Repeat(" ", BigGlyphW), pad + g + pad, strings.Repeat(" ", BigGlyphW)}
}
