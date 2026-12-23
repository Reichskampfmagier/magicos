package main

// Раскладка окна. Рамка во весь терминал, под ней — строка подсказок:
//
//	┌─ files ──────────┬─ вкладки ─────────────────────────────────┐
//	│ дерево           │ редактор                                  │
//	│                  │                                           │
//	└──────────────────┴─ путь ─ режим ─ строка:столбец ───────────┘
//	  alt+←→ focus · alt+v panels · ctrl+q quit
//
// Зоны три: дерево слева, редактор в центре, справа — будущий
// blackboard (пока его нет). Редактору достаётся то, что осталось от
// панелей. Граница между деревом и редактором тянется мышью.
//
// Текст заметки — колонкой посередине редактора, не шире TextWMax: длинную
// строку трудно читать, глаз теряет начало следующей. Лишнее место поровну
// слева и справа; его мало — колонка во весь редактор, без отступов.

const (
	// TextWMax — самая широкая колонка текста в знаках (выбор автора).
	TextWMax = 82

	TreeWDef = 30 // ширина дерева по умолчанию (без линии справа)
	TreeWMin = 12 // уже дерево не тянется

	// Самый узкий редактор, при котором дерево ещё показывается. Места
	// меньше — дерево сначала сужается, потом прячется само (выбор в меню
	// Alt+V при этом не меняется).
	EditorWMin = 40

	// Самое маленькое окно. Меньше — сообщение вместо окна.
	MinW = 30
	MinH = 8
)

// layout — что где на экране. Столбцы — от левого края окна.
type layout struct {
	small bool // окно меньше MinW×MinH
	tree  bool // дерево видно
	treeW int  // ширина дерева (без линии справа); 0 — не видно
	editX int  // первый столбец редактора
	editW int  // ширина редактора
	textX int  // первый столбец колонки текста (сетки Neovim)
	textW int  // ширина колонки текста: editW, но не больше TextWMax
	h     int  // строк внутри рамки
}

// newLayout — раскладка для терминала w×h. wantTree — дерево выбрано в
// меню Alt+V, treeW — его запомненная ширина (0 — по умолчанию).
func newLayout(w, h int, wantTree bool, treeW int) layout {
	if w < MinW || h < MinH {
		return layout{small: true}
	}
	l := layout{h: innerH(h), editX: 1, editW: w - 2}
	if !wantTree {
		return l.column()
	}
	if treeW <= 0 {
		treeW = TreeWDef
	}
	tw := min(treeW, maxTreeW(w))
	if tw < TreeWMin {
		return l.column() // тесно — дерево прячется
	}
	l.tree, l.treeW = true, tw
	l.editX = 1 + tw + 1 // рамка, дерево, граница
	l.editW = w - 2 - tw - 1
	return l.column()
}

// column — l с колонкой текста посередине редактора. Лишнее место не
// делится пополам — столбец остаётся справа.
func (l layout) column() layout {
	l.textW = min(l.editW, TextWMax)
	l.textX = l.editX + (l.editW-l.textW)/2
	return l
}

// maxTreeW — самое широкое дерево в окне шириной w: редактору остаётся
// EditorWMin.
func maxTreeW(w int) int { return w - 2 - 1 - EditorWMin }

// dragTreeW — ширина дерева, когда границу тянут мышью в столбец x окна
// шириной w: не уже TreeWMin и не шире maxTreeW.
func dragTreeW(x, w int) int {
	return max(min(x-1, maxTreeW(w)), TreeWMin)
}

// border — столбец границы между деревом и редактором; -1 — дерева нет.
func (l layout) border() int {
	if !l.tree {
		return -1
	}
	return 1 + l.treeW
}

// innerH — строк внутри рамки: без верхней и нижней линии и строки
// подсказок.
func innerH(h int) int { return h - 3 }
