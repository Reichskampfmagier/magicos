package main

// Раскладка окна (первый макет — «hybrid · normal»). Рамка во весь
// терминал, под ней — строка подсказок:
//
//	┌─ api ───────┬─ image ──────────┬─ mode ───────────────┬─ emphasis ───────┐
//	│ tiles     ○ │ date:   —        │ satellite hybrid map │ normal rail roads│
//	│ imagery   ○ │ source: —        │ …                    │ …                │
//	│             │ clouds: —        │                      │                  │
//	├─────────────┴──────────────────┴──────────────────────┼─ objects ────────┤
//	│                                                       │                  │
//	│                    карта                              │  дерево          │
//	│                                                       │  объектов        │
//	└─ координаты ─ зум ─ линейка ──────────────────────────┴─ холст ─ ● … ────┘
//	  tab focus · v panels · q quit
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
	nSections
)

var sectionNames = [nSections]string{"api", "image", "mode", "emphasis"}

// sectionMinW — самая узкая секция, в которую влезает её содержимое.
var sectionMinW = [nSections]int{24, 31, 28, 25}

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
	mapW, mapH   int // место под карту в знаках
}

// newLayout — раскладка для терминала w×h. want — какие панели видны
// по меню V. Нехватка места прячет панели, но выбор в меню не меняет.
func newLayout(w, h int, want [nPanels]bool) layout {
	if w < MinW || h < MinH {
		return layout{small: true}
	}
	l := layout{top: want[panelTop], objects: want[panelObjects]}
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
// objects и шириной с неё, остальные — над картой. Тесно — без image,
// потом без api. nil — не влезают даже mode и emphasis.
func (l *layout) split(iw int) []span {
	lead := [][]section{{secAPI, secImage, secMode}, {secAPI, secMode}, {secMode}}
	room := l.mapW // над картой
	if !l.objects {
		for i := range lead {
			lead[i] = append(lead[i], secEmph)
		}
		room = iw
	}
	for _, secs := range lead {
		need := len(secs) - 1 // линии между секциями
		for _, s := range secs {
			need += sectionMinW[s]
		}
		if need > room {
			continue
		}
		// Лишнее место — поровну всем, остаток — последней.
		extra := room - need
		out := make([]span, len(secs))
		for i, s := range secs {
			out[i] = span{s, sectionMinW[s] + extra/len(secs)}
		}
		out[len(out)-1].w += extra % len(secs)
		if l.objects {
			out = append(out, span{secEmph, ObjectsW})
		}
		return out
	}
	return nil
}

// innerH — строк внутри рамки.
func innerH(h int) int { return h - 3 }
