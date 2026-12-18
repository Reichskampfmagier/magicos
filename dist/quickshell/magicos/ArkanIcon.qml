// Значок arkancrypt — тот же рисунок, что в окне arkancrypt (cmd/arkancrypt/
// icon.go, макет docs/arkancrypt — значок.html): круглый сейф с тремя
// корпусами через 120°, в каждом штырь. Запечатан — штыри задвинуты, метка
// ядра наверху; открыт — штыри выдвинуты, ядро повёрнуто на 60°. У штырей
// и ядра по три положения (pin, mark: 0 — запечатан, 1 — посередине, 2 —
// открыт): по ним идёт анимация (ArkanStatus, anim.go). Ядро
// поворачивается вместе с прорезями внутри бороздки. Цвета — цвет
// состояния (color — корпус, pinColor — штыри): тёмные детали —
// Theme.iconDark, контур — Theme.iconLight, прорези — фон. Мигает и
// двигает тот, кто ставит свойства (резко, как всё в MagicOS).
import QtQuick

Canvas {
	id: icon

	property color color: Theme.gray2
	property color pinColor: color
	property int pin: 0
	property int mark: 0

	onColorChanged: requestPaint()
	onPinColorChanged: requestPaint()
	onPinChanged: requestPaint()
	onMarkChanged: requestPaint()
	onWidthChanged: requestPaint()
	onHeightChanged: requestPaint()

	// Видимая часть рисунка в координатах макета (как в icon.go): прорези
	// цвета фона не в счёт. Центр — один для обоих видов, посередине
	// запечатанного (−248…145.75): при открытии значок не сдвигается,
	// выдвинутый верхний штырь (до −288) просто ближе к краю; размер — чтобы
	// он помещался. margin — воздух вокруг (4 — только под сглаживание).
	readonly property real halfW: 254.75
	readonly property real centerY: (-248 + 145.75) / 2
	readonly property real halfH: centerY + 288
	property real margin: 24
	// Ширина рисунка к высоте при этом воздухе.
	readonly property real aspect: (2 * halfW + 2 * margin) / (2 * halfH + 2 * margin)
	readonly property real line: 3.5

	function dark(c) {
		return Qt.rgba(c.r * Theme.iconDark, c.g * Theme.iconDark, c.b * Theme.iconDark, 1)
	}
	function light(c) {
		const t = Theme.iconLight
		return Qt.rgba(c.r + (1 - c.r) * t, c.g + (1 - c.g) * t, c.b + (1 - c.b) * t, 1)
	}

	onPaint: {
		const ctx = getContext("2d")
		ctx.reset()
		const k = Math.min(width / (2 * halfW + 2 * margin), height / (2 * halfH + 2 * margin))
		ctx.translate(width / 2, height / 2 - k * centerY)
		ctx.scale(k, k)
		const c = icon.color
		const turns = [0, 120, 240]
		const housing = [[-58, -125.8], [-58, -182.43], [-34, -224], [34, -224], [58, -182.43], [58, -125.8]]

		function turned(deg, draw) {
			ctx.save()
			ctx.rotate(deg * Math.PI / 180)
			draw()
			ctx.restore()
		}
		function housings() {
			ctx.beginPath()
			for (const t of turns)
				turned(t, () => {
					ctx.moveTo(housing[0][0], housing[0][1])
					for (const p of housing.slice(1))
						ctx.lineTo(p[0], p[1])
					ctx.closePath()
				})
		}
		function disc(r, col) {
			ctx.beginPath()
			ctx.arc(0, 0, r, 0, 2 * Math.PI)
			ctx.fillStyle = col
			ctx.fill()
		}

		// Контур — по краю сейфа вместе с корпусами: линия двойной толщины
		// под заливкой, видна её внешняя половина.
		ctx.lineWidth = 2 * line
		ctx.strokeStyle = light(c)
		housings()
		ctx.stroke()
		ctx.beginPath()
		ctx.arc(0, 0, 144, 0, 2 * Math.PI)
		ctx.stroke()

		ctx.fillStyle = dark(c)
		housings()
		ctx.fill()
		disc(144, c)
		disc(104, dark(c))
		disc(64, c)
		turned(30 * mark, () => {
			ctx.fillStyle = dark(c)
			ctx.fillRect(-8, -65, 16, 27)
		})
		ctx.beginPath() // бороздка
		ctx.arc(0, 0, 124, 0, 2 * Math.PI)
		ctx.lineWidth = line
		ctx.strokeStyle = Theme.bg
		ctx.stroke()

		// Прорези под штыри: снаружи бороздки (split) — на месте, внутри —
		// поворачиваются вместе с ядром (как slotSplit в icon.go). Запечатан —
		// совпадают.
		const split = 124
		function slots(deg) {
			ctx.fillStyle = Theme.bg
			for (const t of turns)
				turned(t + deg, () => ctx.fillRect(-14.5, -291.5, 29, 211))
		}
		ctx.save() // снаружи бороздки
		ctx.beginPath()
		ctx.rect(-400, -400, 800, 800)
		ctx.arc(0, 0, split, 0, 2 * Math.PI, true)
		ctx.clip()
		slots(0)
		ctx.restore()
		ctx.save() // внутри бороздки
		ctx.beginPath()
		ctx.arc(0, 0, split, 0, 2 * Math.PI)
		ctx.clip()
		slots(30 * mark)
		ctx.restore()

		for (const t of turns)
			turned(t, () => {
				ctx.fillStyle = icon.pinColor
				ctx.fillRect(-11, -248 - 20 * pin, 22, 164)
			})
	}
}
