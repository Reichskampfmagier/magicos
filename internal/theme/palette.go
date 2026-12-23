// Package theme — единственное место, где живут цвета, глифы и общие стили
// MagicOS. Утилиты не заводят своих цветов: только то, что есть здесь.
package theme

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// State — состояние объекта. Цвет и глиф выводятся из состояния, поэтому
// одно и то же состояние выглядит одинаково во всех утилитах.
type State int

const (
	Inactive State = iota // серый ○ — неактивно
	Active                // зелёный ● — смонтирован, запущен, подключён
	Busy                  // фиолетовый ◉ — занято прямо сейчас
	Progress              // оранжевый, мигает — идёт процесс
	Error                 // коралловый — ошибка
	Paused                // оранжевый, ровно — остановлено на полпути (пауза)
	Alert                 // красный, мигает — требует внимания (сработал таймер)
	Seen                  // красный, ровно — сработало, и это заметили (событие календаря)
	Off                   // красный, ровно — осознанно выключено (Wi-Fi off)

	nStates // сколько всего состояний
)

// Насколько заметен фон под курсором: доля цвета состояния, подмешанная
// к фону терминала. 0 — фона нет, 1 — чистый цвет состояния.
const (
	TintAmount     = 0.07 // для цветных состояний
	TintAmountGray = 0.07 // для серого (просто выбрано)

	// TintAmountStrong — яркий фон: строка «требует внимания» в фазе горения.
	TintAmountStrong = 0.15

	// Фон кнопок-индикаторов (Button), одинаково для всех состояний:
	// у остальных и у текущей.
	ButtonAmount   = 0.10
	ButtonAmountOn = 0.20

	// MarkAmount — подложка строки списка, отмеченной состоянием (файл в
	// буфере: скопирован — зелёный, вырезан — красный). На глаз не тусклее
	// серой подложки выделения (ListSelBg). Оттенок пробный.
	MarkAmount = 0.22

	// DimAmount — тёмный оттенок цвета (Shade): во что гаснет медленное
	// мигание (SlowBlink).
	DimAmount = 0.4

	// NightAmount — фон времени сна (Night): доля фиолетового.
	NightAmount = 0.18

	// DayAmount — фон светового дня (Day): доля жёлтого.
	DayAmount = 0.07

	// FaintAmount — очень тусклый оттенок цвета (Faint): то, что ещё
	// нескоро (например, событие через 12–24 часа на циферблате).
	FaintAmount = 0.25

	// IconDarkAmount и IconLightAmount — оттенки рисованных значков (по
	// макету значка arkancrypt): тёмные детали — цвет состояния, на
	// столько доведённый от чёрного (IconDark); светлый контур — цвет,
	// на столько смешанный с белым (IconLight).
	IconDarkAmount  = 0.78
	IconLightAmount = 0.5

	// MeterOffAmount — яркость пустой части шкалы (MeterOff): доля самого
	// яркого серого на фоне терминала.
	MeterOffAmount = 0.10

	// LogoGridAmount — сетка клеток на буквах логотипа (установщик): доля
	// фона, подмешанная к цвету букв.
	LogoGridAmount = 0.3

	// Блик на логотипе (экран входа), как в аниме: почти белая полоса
	// (LogoShine) с чёткими краями и тонкая черта за ней. В полосе буквы
	// подмешивают цвет блика (LogoShineAmount), сетка клеток — сильнее,
	// почти белая, как грани стекла (LogoShineGridAmount), подложка —
	// тоже вспыхивает (LogoShineShadowAmount).
	LogoShineAmount       = 0.82
	LogoShineGridAmount   = 1.0
	LogoShineShadowAmount = 0.75
)

// Palette — цвета для конкретного фона терминала.
type Palette struct {
	Active   color.Color
	Busy     color.Color
	Progress color.Color
	Error    color.Color
	Paused   color.Color
	Alert    color.Color
	Seen     color.Color // как Alert, но отдельно: Alert мигает, Seen — нет
	Off      color.Color // как Seen, но отдельно: выключено, а не «сработало»

	// Line — цвет рамки окна и разделительных линий: серый, как всё
	// служебное.
	Line color.Color

	// Notice — первое предупреждение: синяя рамка вокруг экрана, когда
	// пора отдохнуть (eye-saver в intrusive). Тише красного «требует
	// внимания»: пока только напоминает. Оттенок пробный.
	Notice color.Color

	// SortKey — активная колонка/сортировка (ex: S и V): оранжевая роль.
	// Оттенок пробный.
	SortKey color.Color

	// OpenFile — знак открытого файла в дереве (lagezentrum).
	OpenFile color.Color

	// IconNote, IconBericht, IconSuper, IconBoard — значки типов файлов
	// (lagezentrum): не состояние, а тип, поэтому тусклые. Пробные.
	IconNote, IconBericht, IconSuper, IconBoard color.Color

	// Folder — имя папки в списке файлов (minicommander): синий. Это не
	// состояние, а тип строки. Оттенок пробный.
	Folder color.Color

	// SelBg — фон строки под курсором в списке файлов: инверсия — белый
	// фон. Пара с SelFg.
	SelBg color.Color

	// SelFg — текст строки под курсором: чёрный, всегда.
	SelFg color.Color

	// ListSelBg — подложка выделенной строки списка файлов: тёмно-серая,
	// на всю ширину строки. Оттенок пробный.
	ListSelBg color.Color

	// Accent — первый акцент: цифры-клавиши у вкладок. Оттенок пробный.
	Accent color.Color

	// Accent2 — второй акцент: линия между временем и датой. Оттенок пробный.
	Accent2 color.Color

	// BusyDeep — занято системой, трогать нельзя: смонтированный раздел в
	// установщике. Темнее и насыщеннее Busy. Оттенок пробный.
	BusyDeep color.Color

	// LogoTop — верх логотипа MagicOS (установщик): буквы — перелив сверху
	// вниз от LogoTop ко второму акценту (Accent2). Оттенок пробный.
	LogoTop color.Color

	// LogoShine — цвет блика на логотипе (экран входа): белый.
	LogoShine color.Color

	// Crosshair — прицел карты (курсор, от которого ставятся точки):
	// красный, как в макете. Это не состояние, а содержимое карты.
	Crosshair color.Color

	// MapInk — «чернила» растровых тайлов: тайл приглушается до двух
	// цветов — тёмное на нём становится MapInk, светлое — фоном терминала.
	// Так карта OSM не спорит с одноцветным интерфейсом.
	MapInk color.Color

	// Map — цвета векторной карты (свой рендер, cmd/map). Это содержимое,
	// а не состояние: приглушённые, чтобы не спорить с интерфейсом.
	Map MapColors

	// Gray — шкала серого по яркости, от самого тусклого (0) к самому
	// яркому (3). Рамки, курсор, заголовки и подписи берут цвет только отсюда.
	Gray [4]color.Color

	// Tint — тусклые фоны состояний (подложка под строкой курсора).
	// Индекс — State.
	Tint [nStates]color.Color

	// Strong — яркие фоны состояний (TintAmountStrong). Индекс — State.
	Strong [nStates]color.Color

	// ButtonBg и ButtonBgOn — фоны кнопок-индикаторов (ButtonAmount,
	// ButtonAmountOn). Индекс — State.
	ButtonBg   [nStates]color.Color
	ButtonBgOn [nStates]color.Color

	// MarkBg — подложка отмеченной строки списка (MarkAmount). Индекс — State.
	MarkBg [nStates]color.Color

	// Night — фон времени сна на шкале суток: тёмно-фиолетовый
	// (NightAmount фиолетового «занято» на фоне терминала).
	Night color.Color

	// Day — фон светового дня на шкале суток: очень тусклый жёлтый
	// (DayAmount солнечного жёлтого на фоне терминала).
	Day color.Color

	// MeterOff — пустая часть шкалы (GlyphMeter): еле видный серый
	// (MeterOffAmount).
	MeterOff color.Color

	// Bg — фон терминала (настоящий или запасной).
	Bg color.Color
}

// fallbackBg — фон терминала, если узнать настоящий не удалось.
var fallbackBg = lipgloss.Color("#000000")

// NewPalette возвращает палитру под фон терминала. Тема всегда тёмная.
// bg — настоящий цвет фона (может быть nil, тогда берётся чёрный).
//
// ОТТЕНКИ ЕЩЁ НЕ ВЫБРАНЫ — это временные значения. Менять их только здесь.
func NewPalette(bg color.Color) Palette {
	c := lipgloss.Color
	p := Palette{
		Active:   c("#7FD18B"),
		Busy:     c("#B48EFF"),
		Progress: c("#F2A65A"),
		Error:    c("#FF7F6E"),
		Paused:   c("#F2A65A"), // пока как Progress, но отдельно
		Alert:    c("#FF4D5E"),
		Seen:     c("#FF4D5E"), // пока как Alert, но отдельно
		Off:      c("#FF4D5E"), // пока как Alert, но отдельно
		Gray: [4]color.Color{
			c("#4A4A4A"), // 0 — тусклый
			c("#6E6E6E"), // 1
			c("#9A9A9A"), // 2 — обычный текст
			c("#D0D0D0"), // 3 — яркий
		},
	}
	// Рамка — серая. Первый акцент — насыщенный и чуть темнее, чем «активно».
	p.Line = p.Gray[1]
	p.Accent = c("#2BB04F")
	p.Accent2 = c("#E35FE8")     // маджента-орхидея (пробный)
	p.Notice = c("#5C9DFF")      // синий (пробный)
	p.SortKey = c("#F2A65A")     // оранжевый (пробный) — как Progress
	p.OpenFile = c("#F2A65A")    // оранжевый — как SortKey
	p.IconNote = c("#9A8F78")    // тусклый песочный
	p.IconBericht = c("#A8794A") // тусклый оранжевый
	p.IconSuper = c("#4A9A94")   // тусклый бирюзовый
	p.IconBoard = c("#5078AE")   // тусклый синий
	p.Folder = c("#5C9DFF")      // синий (пробный) — пока как Notice
	p.SelBg = c("#FFFFFF")       // инверсия: белый фон
	p.SelFg = c("#000000")       // инверсия: чёрный текст
	p.ListSelBg = c("#2A2A2A")   // подложка выделения (пробный)
	p.Crosshair = c("#F04D4D")   // красный из макета карты
	p.LogoTop = c("#A85CFF")     // фиолетовый (пробный)
	p.LogoShine = c("#FFFFFF")   // блик — белый
	p.BusyDeep = c("#6528D8")    // тёмный насыщенный фиолетовый (пробный)
	p.MapInk = p.Gray[2]         // приглушённые тайлы (пробный)
	if bg == nil {
		bg = fallbackBg
	}
	p.Bg = bg
	p.Map = newMapColors(p) // от фона: Bg уже есть
	p.Night = Mix(bg, p.Busy, NightAmount)
	p.MeterOff = Mix(bg, p.Gray[3], MeterOffAmount)
	p.Day = Mix(bg, c("#E8DCA8"), DayAmount) // бледный солнечный (пробный)
	for st := range nStates {
		c, tint := p.Color(st), TintAmount
		if st == Inactive {
			c, tint = p.Gray[3], TintAmountGray
		}
		p.Tint[st] = Mix(bg, c, tint)
		p.Strong[st] = Mix(bg, c, TintAmountStrong)
		p.ButtonBg[st] = Mix(bg, c, ButtonAmount)
		p.ButtonBgOn[st] = Mix(bg, c, ButtonAmountOn)
		p.MarkBg[st] = Mix(bg, c, MarkAmount)
	}
	return p
}

// Color — цвет состояния.
func (p Palette) Color(s State) color.Color {
	switch s {
	case Active:
		return p.Active
	case Busy:
		return p.Busy
	case Progress:
		return p.Progress
	case Error:
		return p.Error
	case Paused:
		return p.Paused
	case Alert:
		return p.Alert
	case Seen:
		return p.Seen
	case Off:
		return p.Off
	default:
		return p.Gray[1]
	}
}

// Mix смешивает два цвета: t=0 — a, t=1 — b.
func Mix(a, b color.Color, t float64) color.Color {
	ar, ag, ab, _ := a.RGBA()
	br, bg, bb, _ := b.RGBA()
	m := func(x, y uint32) uint8 {
		return uint8((float64(x)*(1-t) + float64(y)*t) / 257)
	}
	return color.RGBA{m(ar, br), m(ag, bg), m(ab, bb), 0xFF}
}

// Shade — тёмный оттенок цвета c: тот же цвет, наполовину растворённый в фоне.
func (p Palette) Shade(c color.Color) color.Color { return Mix(p.Bg, c, DimAmount) }

// Faint — очень тусклый оттенок цвета c (FaintAmount): еле виден на фоне.
func (p Palette) Faint(c color.Color) color.Color { return Mix(p.Bg, c, FaintAmount) }

// IconDark — тёмные детали рисованного значка цвета c (IconDarkAmount).
func IconDark(c color.Color) color.Color { return Mix(color.Black, c, IconDarkAmount) }

// IconLight — светлый контур рисованного значка цвета c (IconLightAmount).
func IconLight(c color.Color) color.Color { return Mix(c, color.White, IconLightAmount) }

// MapColors — цвета векторной карты, по макету карты. ОТТЕНКИ ПРОБНЫЕ —
// менять только здесь. Линии — по акцентам (меню E): [0] normal, [1] rail,
// [2] roads; nil — в этом акценте линию не рисовать.
type MapColors struct {
	Land  color.Color // суша: чуть светлее фона
	Water color.Color // вода: озёра, реки
	Ocean color.Color // море и океан: темнее озёр
	Coast color.Color // морской берег: белой линией (моря площадью нет)
	// Areas — площади по видам (cmd/map: landKind): заливка и цвет узора
	// поверх неё (nil — без). Сам узор (точки, штрихи) выбирает карта.
	Areas map[string]MapArea
	// Buildings — здания по видам (cmd/map: buildingClass): "" — обычные,
	// industrial, religious, public, minor (гаражи, сараи).
	Buildings map[string]color.Color
	Shadow    color.Color // тень высоких зданий на крупном зуме
	// Misc — прочие линии и точки (cmd/map: miscLine, miscPoint): полосы
	// аэродромов, паромы, ЛЭП и опоры, канатные дороги, стены, заборы,
	// изгороди, обрывы, пирсы, плотины, вершины, станции.
	Misc   map[string]color.Color
	Border color.Color // границы: страны, области, районы — доля этого цвета
	Casing color.Color // тёмная обводка под линиями

	// Lines — линии по видам (cmd/map: roadClass, railClass): цвет в
	// каждом акценте. Дороги — от магистрали к тропе, железные дороги —
	// главные пути, станционные, трамвай, метро, узкоколейки.
	Lines      map[string][3]color.Color
	RailTie    [3]color.Color // штрихи на железной дороге: «зебра» или шпалы
	RailGlow   color.Color    // ореол железной дороги в акценте rail
	BridgeEdge color.Color    // края моста — по обе стороны линии
	Arrow      color.Color    // контур стрелок одностороннего движения (заливка — цвет дороги)

	// Label — подписи на карте: [0] города, [1] посёлки и сёла, [2] районы,
	// [3] улицы, [4] номера домов — серые, по яркости; [5] вода — синим,
	// [6] природа (леса, парки, вершины, острова) — зелёным, [7] станции и
	// аэропорты, [8] номера трасс — серые, [9] вершины — как природа,
	// [10] имена объектов холстов (обычно — цветом объекта, cmd/map).
	Label [11]color.Color
	// RouteFill, RouteEdge — табличка номера трассы: заливка и рамка.
	RouteFill, RouteEdge color.Color
	// LabelHalo — обводка вокруг букв подписей: цвет суши, чтобы буквы
	// читались поверх линий и зданий.
	LabelHalo color.Color

	// Draw — палитра рисования на холстах (cmd/map): цвет по имени, первый
	// — по умолчанию. DrawEdge — тёмная обводка фигур и точек, чтобы они
	// читались и на карте, и на снимке.
	Draw     []NamedColor
	DrawEdge color.Color
}

// NamedColor — цвет с именем (палитра рисования).
type NamedColor struct {
	Name string
	C    color.Color
}

// MapArea — как закрашена площадь: заливка и узор (nil — без).
type MapArea struct{ Fill, Mark color.Color }

func newMapColors(p Palette) MapColors {
	c := lipgloss.Color
	bg := p.Bg
	// Акцент rail: главные пути — красные (линия светлее, шпалы — сам
	// цвет), метро — лиловое (макет).
	red, metro := c("#E5534B"), c("#A989F5")
	rl := Mix(red, color.White, 0.25)
	// Суша — тёмно-серая; площади и здания — доля своего цвета на ней.
	land := Mix(bg, p.Gray[3], 0.10)
	return MapColors{
		Land:  land,
		Water: Mix(bg, c("#4F88B0"), 0.40),
		Ocean: Mix(bg, c("#2A5A8C"), 0.30),
		Coast: Mix(bg, c("#FFFFFF"), 0.55),
		Areas: mapAreas(land, p.Gray[3], c),
		Buildings: map[string]color.Color{
			"":           Mix(land, p.Gray[3], 0.12),
			"industrial": Mix(land, c("#9A7A9A"), 0.18),
			"religious":  Mix(land, c("#B0A07A"), 0.24),
			"public":     Mix(land, c("#B08A6A"), 0.18),
			"minor":      Mix(land, p.Gray[3], 0.08),
		},
		Shadow: Mix(bg, color.Black, 0.5),
		Misc:   mapMisc(bg, p.Gray[3], c),
		Border: Mix(bg, c("#FFFFFF"), 0.85),
		Casing: bg,

		Lines:      mapLines(bg, c, red, rl, metro),
		RailTie:    [3]color.Color{bg, red, nil},
		RailGlow:   Mix(bg, red, 0.2),
		BridgeEdge: Mix(bg, p.Gray[3], 0.45),
		Arrow:      Mix(bg, p.Gray[3], 0.12),
		Label: [11]color.Color{p.Gray[3], p.Gray[3], p.Gray[2], p.Gray[2], p.Gray[1],
			Mix(bg, c("#7FB0D8"), 0.9), Mix(bg, c("#9CC090"), 0.8), p.Gray[3], p.Gray[3],
			Mix(bg, c("#9CC090"), 0.8), p.Gray[3]},
		RouteFill: Mix(bg, p.Gray[3], 0.16),
		RouteEdge: Mix(bg, p.Gray[3], 0.45),
		LabelHalo: land,
		Draw: []NamedColor{
			{"yellow", c("#F2C94C")}, {"orange", c("#F2994A")}, {"red", c("#EB5757")},
			{"pink", c("#E879B9")}, {"violet", c("#A98AF5")}, {"blue", c("#56A8F0")},
			{"cyan", c("#4FD1C5")}, {"green", c("#6FCF7A")}, {"white", c("#F2F2F2")},
		},
		DrawEdge: bg,
	}
}

// mapLines — цвета линий по видам: [0] normal — серые и тёплые, по
// важности ярче, железные — тихие серые; [1] rail — дороги тусклые,
// железные яркие: пути красные, трамвай бледно-красный, метро лиловое;
// [2] roads — дороги цветом по классу, железные тусклые.
func mapLines(bg color.Color, c func(string) color.Color, red, railLine, metro color.Color) map[string][3]color.Color {
	return map[string][3]color.Color{
		//                         normal              rail                roads
		"motorway":  {c("#EBD9B4"), c("#6E6E6E"), c("#F08A4B")},
		"trunk":     {c("#E2DCCD"), c("#666666"), c("#F0A35A")},
		"primary":   {c("#CFC8B8"), c("#606060"), c("#F7BE6E")},
		"secondary": {c("#B4AEA1"), c("#5A5A5A"), c("#F7D488")},
		"tertiary":  {c("#A09A8E"), c("#525252"), c("#EDE0B0")},
		"local":     {c("#8C877C"), c("#4A4A4A"), c("#D7CFBD")},
		"street":    {c("#55524B"), c("#3E3E3E"), c("#8F897C")},
		"track":     {c("#4E4638"), nil, c("#7A6A50")},
		"path":      {c("#3A3833"), nil, c("#5A5244")},
		"steps":     {c("#4A4740"), nil, c("#6A6458")},
		"rail":      {c("#858585"), railLine, c("#6A6A6A")},
		"narrow":    {c("#666666"), railLine, c("#646464")},
		"yard":      {c("#555555"), Mix(bg, red, 0.7), c("#5E5E5E")},
		"tram":      {c("#5C5853"), Mix(bg, red, 0.55), c("#555555")},
		"light":     {c("#605C58"), Mix(bg, red, 0.55), c("#555555")},
		"subway":    {c("#56506A"), metro, c("#4A4A4A")},
		"disused":   {c("#3A3A3A"), Mix(bg, red, 0.3), c("#3A3A3A")},
		"platform":  {c("#5A5A5A"), c("#5A5A5A"), c("#4A4A4A")},
	}
}

// mapMisc — цвета прочих линий и точек: серые по яркости; вода (паром)
// — синим, изгородь — зелёным, станции — как железная дорога.
func mapMisc(bg, gray color.Color, c func(string) color.Color) map[string]color.Color {
	g := func(a float64) color.Color { return Mix(bg, gray, a) }
	return map[string]color.Color{
		"runway":      g(0.30),
		"taxiway":     g(0.20),
		"ferry":       Mix(bg, c("#4F88B0"), 0.7),
		"power":       g(0.32),
		"power_minor": g(0.22),
		"tower":       g(0.45),
		"aerialway":   g(0.50),
		"cliff":       g(0.40),
		"pier":        g(0.16),
		"breakwater":  g(0.26),
		"dam":         g(0.30),
		"wall":        g(0.34),
		"fence":       g(0.24),
		"hedge":       Mix(bg, c("#5E8A5A"), 0.5),
		"peak":        g(0.60),
		"saddle":      g(0.45),
		"station":     g(0.75),
		"metro":       c("#A989F5"),
		"halt":        g(0.55),
		"tram_stop":   g(0.40),
	}
}

// mapAreas — цвета площадей: доля цвета на суше bg. Зелень — от тёмного леса
// к светлой траве, жилое и промышленное — еле заметно, чтобы не спорить
// с дорогами; узоры — у болот, садов, кладбищ, скал и военных.
func mapAreas(bg, gray color.Color, c func(string) color.Color) map[string]MapArea {
	on := func(hex string, a float64) color.Color { return Mix(bg, c(hex), a) }
	g := func(a float64) color.Color { return Mix(bg, gray, a) }
	return map[string]MapArea{
		"forest":      {Fill: on("#4E7A4A", 0.30)},
		"scrub":       {Fill: on("#6E8A5A", 0.15), Mark: on("#6E8A5A", 0.42)},
		"park":        {Fill: on("#6A9A5E", 0.22)},
		"grass":       {Fill: on("#7FA06A", 0.13)},
		"pitch":       {Fill: on("#6AA070", 0.24), Mark: on("#6AA070", 0.40)},
		"farmland":    {Fill: on("#F5E6A0", 0.14)},
		"orchard":     {Fill: on("#F5E6A0", 0.14), Mark: on("#7FA06A", 0.40)},
		"allotments":  {Fill: on("#8FA06A", 0.11), Mark: on("#8FA06A", 0.28)},
		"cemetery":    {Fill: on("#5E8A5A", 0.16), Mark: g(0.30)},
		"wetland":     {Fill: on("#4F88B0", 0.08), Mark: on("#4F88B0", 0.45)},
		"sand":        {Fill: on("#C8B078", 0.16)},
		"rock":        {Fill: g(0.10), Mark: g(0.32)},
		"glacier":     {Fill: on("#B8D8F0", 0.24)},
		"quarry":      {Fill: g(0.08), Mark: g(0.20)},
		"residential": {Fill: g(0.07)},
		"commercial":  {Fill: on("#B08A6A", 0.08)},
		"industrial":  {Fill: on("#9A7A9A", 0.09)},
		"civic":       {Fill: on("#B0A07A", 0.08)},
		"military":    {Fill: on("#C06060", 0.05), Mark: on("#C06060", 0.22)},
		"platform":    {Fill: g(0.22)},
		"airport":     {Fill: Mix(bg, c("#8A8AA0"), 0.06)},
		"apron":       {Fill: g(0.12)},
		"runway":      {Fill: g(0.30)},
		"pier":        {Fill: g(0.16)},
		"dam":         {Fill: g(0.30)},
		"reserve":     {Mark: on("#5E8A5A", 0.45)},
	}
}
