// Кольцо кругового меню: на чёрном, поделено на места; выбранное место
// подсвечено фоном своего состояния (как выбранная кнопка, Theme.*BgOn).
// В каждом месте — глиф состояния (● включённая, ○ остальные) и короткое
// имя раскладки. Цвета — только из Theme (палитра internal/theme).
import QtQuick

Item {
	id: ring

	property var layouts: []
	property var angles: []   // углы мест, градусы
	property int active: -1
	property int sel: -1
	property real outer: 0
	property real inner: 0

	readonly property real lineW: Math.max(1.5, width / 200)
	readonly property real labelPx: width * 0.11

	// Фон места i: выбранное — цветом состояния, остальные — чёрные.
	function fill(i) {
		if (i !== sel)
			return Theme.bg
		return i === active ? Theme.activeBgOn : Theme.inactiveBgOn
	}

	// Границы места i — посередине между ним и соседями по кругу.
	function bounds(i) {
		const n = angles.length
		const norm = a => (a % 360 + 360) % 360
		const a = norm(angles[i])
		let prev = 360, next = 360
		for (let j = 0; j < n; j++) {
			if (j === i)
				continue
			const b = norm(angles[j])
			prev = Math.min(prev, norm(a - b))
			next = Math.min(next, norm(b - a))
		}
		return [a - prev / 2, a + next / 2]
	}

	onSelChanged: canvas.requestPaint()
	onActiveChanged: canvas.requestPaint()
	onAnglesChanged: canvas.requestPaint()
	onWidthChanged: canvas.requestPaint()

	Canvas {
		id: canvas
		anchors.fill: parent
		onPaint: {
			const g = getContext("2d")
			const c = width / 2, rad = Math.PI / 180
			g.reset()
			for (let i = 0; i < ring.angles.length; i++) {
				const [a, b] = ring.bounds(i)
				g.beginPath()
				g.arc(c, c, ring.outer, a * rad, b * rad, false)
				g.arc(c, c, ring.inner, b * rad, a * rad, true)
				g.closePath()
				g.fillStyle = ring.fill(i)
				g.fill()
			}
			// Середина — пустая, чёрная.
			g.beginPath()
			g.arc(c, c, ring.inner, 0, 2 * Math.PI)
			g.fillStyle = Theme.bg
			g.fill()
			// Линии: края кольца и границы между местами.
			g.strokeStyle = Theme.line
			g.lineWidth = ring.lineW
			for (const r of [ring.outer, ring.inner]) {
				g.beginPath()
				g.arc(c, c, r, 0, 2 * Math.PI)
				g.stroke()
			}
			if (ring.angles.length > 1) {
				for (let i = 0; i < ring.angles.length; i++) {
					const a = ring.bounds(i)[1] * rad
					g.beginPath()
					g.moveTo(c + ring.inner * Math.cos(a), c + ring.inner * Math.sin(a))
					g.lineTo(c + ring.outer * Math.cos(a), c + ring.outer * Math.sin(a))
					g.stroke()
				}
			}
		}
	}

	Repeater {
		model: ring.angles.length
		Row {
			required property int index
			readonly property real mid: (ring.outer + ring.inner) / 2
			readonly property real a: ring.angles[index] * Math.PI / 180
			readonly property color fg: index === ring.active ? Theme.active : index === ring.sel ? Theme.gray3 : Theme.gray2
			x: ring.width / 2 + mid * Math.cos(a) - width / 2
			y: ring.height / 2 + mid * Math.sin(a) - height / 2
			spacing: ring.labelPx * 0.35

			// Глиф состояния: ● — включённая (залит), ○ — остальные.
			Rectangle {
				anchors.verticalCenter: parent.verticalCenter
				width: ring.labelPx * 0.6
				height: width
				radius: width / 2
				color: index === ring.active ? Theme.active : "transparent"
				border.color: parent.fg
				border.width: index === ring.active ? 0 : ring.lineW
			}
			Text {
				text: ring.layouts[index] ? ring.layouts[index].label : ""
				color: parent.fg
				font.family: "monospace"
				font.pixelSize: ring.labelPx
			}
		}
	}
}
