package main

// Раскладка окна (первый макет — «hybrid · normal»). Рамка во весь
// терминал, под ней — строка подсказок:
//
//	┌─ socket ─────┬─ api ───────┬─ image ──────────┬─ mode ───────────────┬─ emphasis ───────┐
//	│ state: ○ off │ tiles     ○ │ date:   —        │ satellite hybrid map │ normal rail roads│
//	│ rate:  —     │ imagery   ○ │ clouds: —        │ source: esri sentinel│ all lines alike  │
//	│              │             │                  │                      │                  │
//	├──────────────┴─────────────┴──────────────────┴──────────────────────┼─ objects ────────┤
//	│                                                       │                  │
//	│                    карта                              │  дерево          │
//	│                                                       │  объектов        │
//	└─ координаты ─ зум ─ линейка ──────────────────────────┴─ холст ─ ● … ────┘
//	  tab focus · v panels · q quit
//
// Текст секций — в трёх строках блока, картинки (спутник, разъём:
// satind.go, socket.go) стоят справа на все три, без линии.
//
// Две панели прячутся меню V: верхний блок (top) и objects справа во всю
// высоту под блоком. Без верхнего блока режим и
// акцент — вкладками в верхней линии рамки. Последняя секция блока
// (emphasis) стоит ровно над objects: линия objects идёт сверху донизу.

const (
	ObjectsW = 36 // ширина панели objects (без линии слева)
	TopH     = 3  // высота верхнего блока (без линии под ним)

	// Самая маленькая карта, при которой панели ещё показываются. Если
	// места меньше, панели прячутся сами: по высоте — верхний блок, по
	// ширине — objects.
	MinMapW = 40
	MinMapH = 10

	// Самое маленькое окно. Меньше — сообщение вместо окна.
	MinW = 30
	MinH = 9
)

// section — секция верхнего блока.
type section int

const (
	secAPI section = iota
	secImage
	secMode
	secEmph
	secSocket // заглушка: слева от api (socket.go)
	nSections
)

var sectionNames = [nSections]string{"api", "image", "mode", "emphasis", "socket"}

// sectionMinW — самая узкая секция, в которую влезает её содержимое: у
// image — дата (19) и спутник справа (satind.go: знак промежутка и 10
// знаков при клетке 10×21), у socket — самое длинное состояние
// («! error refused») и разъём (8 знаков). В режиме Sentinel image шире
// (ImageMinS2).
var sectionMinW = [nSections]int{24, 31, 28, 25, 32}

// ImageMinS2 — самая узкая секция image у Sentinel: курсор выбора, строка
// clouds в самом длинном виде («≤100%  100% scene», cloudRowW) и спутник
// за пробелом (10 знаков).
const ImageMinS2 = 1 + cloudRowW + 1 + 10

// cloudRowW — строка clouds самая длинная: подпись, шкала, порог, облачность.
const cloudRowW = 9 + cloudBarCols + 6 + 12 // «clouds:», шкала, « ≤100%», «  100% scene»

// span — секция и её ширина в знаках.
type span struct {
	sec section
	w   int
}

// layout — что где на экране.
type layout struct {
	small        bool // окно меньше MinW×MinH
	top, objects bool // панели видны
	sections     []span
	mapW, mapH   int            // место под карту в знаках
	minW         [nSections]int // самые узкие секции (sectionMinW или шире)
}

// newLayout — раскладка для терминала w×h. want — какие панели видны
// по меню V. Нехватка места прячет панели, но выбор в меню не меняет.
func newLayout(w, h int, want [nPanels]bool) layout {
	return newLayoutMin(w, h, want, sectionMinW)
}

// newLayoutMin — то же с самыми узкими секциями minW (у Sentinel image
// шире).
func newLayoutMin(w, h int, want [nPanels]bool, minW [nSections]int) layout {
	if w < MinW || h < MinH {
		return layout{small: true}
	}
	l := layout{top: want[panelTop], objects: want[panelObjects], minW: minW}
	l.measure(w, h)
	if l.mapH < MinMapH && l.top {
		l.top = false
		l.measure(w, h)
	}
	if l.mapW < MinMapW && l.objects {
		l.objects = false
		l.measure(w, h)
	}
	if l.top {
		l.sections = l.split(w - 2)
		if l.sections == nil {
			l.top = false
			l.measure(w, h)
		}
	}
	return l
}

// measure считает место под карту: рамка по краям, внизу — строка
// подсказок, панели — со своими линиями.
func (l *layout) measure(w, h int) {
	l.mapW, l.mapH = w-2, h-3
	if l.top {
		l.mapH -= TopH + 1
	}
	if l.objects {
		l.mapW -= ObjectsW + 1
	}
}

// split делит ширину iw между секциями верхнего блока. emphasis — над
// objects и шириной с неё, остальные — над картой, по возможности
// поровну (equalize). Тесно — без socket, потом без image, потом без api.
// nil — не влезают даже mode и emphasis.
func (l *layout) split(iw int) []span {
	lead := [][]section{{secSocket, secAPI, secImage, secMode}, {secAPI, secImage, secMode}, {secAPI, secMode}, {secMode}}
	room := l.mapW // над картой
	if !l.objects {
		for i := range lead {
			lead[i] = append(lead[i], secEmph)
		}
		room = iw
	}
	for _, secs := range lead {
		need := len(secs) - 1 // линии между секциями
		mins := make([]int, len(secs))
		for i, s := range secs {
			mins[i] = l.minW[s]
			need += mins[i]
		}
		if need > room {
			continue
		}
		ws := equalize(mins, room-(len(secs)-1))
		out := make([]span, len(secs))
		for i, s := range secs {
			out[i] = span{s, ws[i]}
		}
		if l.objects {
			out = append(out, span{secEmph, ObjectsW})
		}
		return out
	}
	return nil
}

// equalize — ширины секций в сумме total, по возможности равные: секция,
// которой равной доли мало, получает свой минимум (mins), остальные
// делят оставшееся поровну, остаток — последней из них. Сумма mins не
// больше total.
func equalize(mins []int, total int) []int {
	ws := make([]int, len(mins))
	fixed := make([]bool, len(mins))
	left, n := total, len(mins)
	for changed := true; changed && n > 0; {
		changed = false
		share := left / n
		for i, m := range mins {
			if !fixed[i] && m > share {
				fixed[i], ws[i] = true, m
				left -= m
				n--
				changed = true
			}
		}
	}
	last := -1
	for i := range mins {
		if !fixed[i] {
			ws[i] = left / n
			last = i
		}
	}
	if last >= 0 {
		ws[last] += left % n
	}
	return ws
}

// innerH — строк внутри рамки.
func innerH(h int) int { return h - 3 }
