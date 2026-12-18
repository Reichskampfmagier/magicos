// Окошко состояния архива arkancrypt: пока зажаты win+a — справа сверху
// экрана в фокусе, поверх всех окон. Содержимое — как в окне arkancrypt,
// без поля пароля: состояние (кто держит файлы — чипом, как в mnt),
// здоровье, данные в архиве, свободно в home, предупреждения; справа —
// значок (ArkanIcon). Данные даёт arkancrypt status --json, раз в секунду,
// пока окошко на экране.
//
// win+a в sway — не команда, а сигнал (nop magicos-arkancrypt show), как у
// прицела ctrl+win+q: окошко слышит его по событиям sway. Отпускание:
// окошко берёт клавиатуру и видит, что отпустили win (kitty и sway
// --release это часто пропускают); короткое нажатие, отпущенное раньше,
// чем окошко получило клавиатуру, ловит второй сигнал (nop
// magicos-arkancrypt release). Страховка — окошко само исчезает через
// 5 секунд. Esc — тоже скрыть.
import QtQuick
import Quickshell
import Quickshell.Io
import Quickshell.I3
import Quickshell.Wayland

Scope {
	id: ark

	property bool open: false
	property string screenName: ""
	property var data: null // последний ответ arkancrypt status --json
	property bool lit: true // фаза мигания процесса

	readonly property int safety: 5000 // мс: страховка, если отпускание потерялось

	function show() {
		if (open)
			return
		const m = I3.focusedMonitor
		screenName = m ? m.name : ""
		lit = true
		status.running = true
		open = true
		safetyTimer.restart()
	}

	function hide() {
		open = false
		safetyTimer.stop()
	}

	Timer {
		id: safetyTimer
		interval: ark.safety
		onTriggered: ark.hide()
	}

	// Пока на экране — перечитывать состояние: его меняют окно, тревожная
	// кнопка, автозакрытие.
	Timer {
		interval: 1000
		repeat: true
		running: ark.open
		onTriggered: status.running = true
	}

	// Идёт процесс — оранжевый мигает раз в полсекунды.
	Timer {
		interval: Theme.progressHalf
		repeat: true
		running: ark.open && ark.data !== null && ark.data.state === "progress"
		onTriggered: ark.lit = !ark.lit
	}

	Process {
		id: status
		command: [Quickshell.env("MAGICOS_ARKANCRYPT") || "arkancrypt", "status", "--json"]
		stdout: StdioCollector {
			onStreamFinished: {
				try {
					ark.data = JSON.parse(text)
				} catch (e) {
					console.warn("arkancrypt status:", e)
				}
			}
		}
	}

	I3IpcListener {
		subscriptions: ["binding"]
		onIpcEvent: event => {
			const d = JSON.parse(event.data)
			if (!d.binding)
				return
			if (d.binding.command === "nop magicos-arkancrypt show")
				ark.show()
			else if (d.binding.command === "nop magicos-arkancrypt release")
				ark.hide()
		}
	}

	// --- Строки окошка: текст с цветами, как строки в терминале. ---

	readonly property color stateColor: ark.colorOf(ark.data ? ark.data.state : "inactive")
	// Цвет состояния по имени; идёт процесс — мигает, гаснет до gray1.
	function colorOf(state) {
		if (!state || state === "inactive")
			return Theme.gray2
		if (state === "progress" && !ark.lit)
			return Theme.gray1
		return Theme[state] || Theme.gray2
	}
	// Строка — части {t: текст, c: цвет, bg: фон чипа или ""}.
	function part(t, c, bg) {
		return { t: t, c: c, bg: bg || "" }
	}
	// Подписи — колонкой, как в окне: значения начинаются в одном месте.
	readonly property int labelW: "data in archive: ".length
	function label(s) {
		return ark.part(" " + s + " ".repeat(Math.max(ark.labelW - s.length, 0)), Theme.gray1)
	}
	readonly property var lines: {
		const d = ark.data
		if (!d)
			return [[part(" …", Theme.gray1)]]
		// Кто держит файлы — чип вместо слова «busy», как в окне.
		const status = d.busy && d.busy.length > 0
			? [label("status:"), part(d.glyph, ark.stateColor), part(" busy · " + d.busy.join(", ") + " ", Theme.busy, Theme.busyTint)]
			: [label("status:"), part(d.glyph + " " + d.word, ark.stateColor)]
		const h = d.health || {}
		const health = [label("health:"), part((h.glyph || "") + " " + (h.word || ""), ark.colorOf(h.state))]
		if (h.note)
			health.push(part("  " + h.note, Theme.gray1))
		const out = [
			status,
			health,
			[label("data in archive:"), part(d.data, Theme.gray3)],
			[label("home free:"), part(d.free, Theme.gray3)]
		]
		for (const e of d.errors || [])
			out.push([part(" " + Theme.glyphError + " " + e, Theme.error)])
		for (const w of d.warnings || [])
			out.push([part(" " + Theme.glyphCheck + " " + w, Theme.paused)])
		return out
	}
	// Ширина текста в знаках: по самой длинной строке, не шире 70.
	readonly property int cols: {
		let n = 0
		for (const r of ark.lines) {
			let k = 0
			for (const p of r) k += p.t.length
			n = Math.max(n, k)
		}
		return Math.min(n + 1, 70)
	}

	// Рамка — прямоугольником, а не знаками «│»: в Qt строки стоят с
	// промежутком, и линия из знаков рвётся. Название — в верхней линии.
	// Справа — значок на всю высоту рамки.
	PanelWindow {
		id: win
		screen: Quickshell.screens.find(s => s.name === ark.screenName) || Quickshell.screens[0]
		visible: ark.open
		color: "transparent"
		anchors { top: true; right: true }
		margins { top: Math.round(box.lh / 2); right: box.cw * 2 }
		// Окно выше рамки на полстроки: название стоит на верхней линии и
		// выступает над ней — за краем окна-слоя его бы обрезало.
		implicitWidth: box.width
		implicitHeight: Math.ceil(box.y + box.height)
		exclusionMode: ExclusionMode.Ignore
		WlrLayershell.layer: WlrLayer.Overlay
		WlrLayershell.keyboardFocus: ark.open ? WlrKeyboardFocus.Exclusive : WlrKeyboardFocus.None
		WlrLayershell.namespace: "magicos-arkancrypt"

		ShortcutInhibitor { window: win; enabled: ark.open }

		Rectangle {
			id: box
			readonly property real cw: metrics.advanceWidth
			readonly property real lh: metrics.height
			readonly property real bw: Math.max(1, Math.round(lh / 20)) // толщина линии
			readonly property real pad: Math.round(lh / 2)               // от линии до текста
			readonly property real iconGap: Math.round(lh / 3)           // от линии до значка
			readonly property real iconSpace: cw                         // от текста до значка (и пробел в конце строк)
			color: Theme.bg
			border.color: Theme.line
			border.width: bw
			y: Math.ceil(lh / 2)
			// Целые пиксели: окно-слой целое, дробную рамку оно обрезает справа.
			width: Math.ceil(icon.x + icon.width + iconGap)
			height: Math.ceil(Math.max(col.height + 2 * pad, 3 * lh))

			TextMetrics {
				id: metrics
				font.family: "monospace"
				font.pointSize: Theme.fontPoint
				text: "M"
			}

			focus: true
			Keys.onPressed: e => {
				if (e.key === Qt.Key_Escape)
					ark.hide()
			}
			Keys.onReleased: e => {
				if (e.key === Qt.Key_Meta || e.key === Qt.Key_Super_L || e.key === Qt.Key_Super_R)
					ark.hide() // отпустили win
			}

			// Название — поверх верхней линии, на чёрном.
			Rectangle {
				x: box.cw * 1.5
				y: Math.round((box.bw - box.lh) / 2)
				width: title.width
				height: box.lh
				color: Theme.bg
				Text {
					id: title
					font: metrics.font
					color: Theme.gray3
					text: " arkancrypt "
				}
			}

			Column {
				id: col
				x: box.pad
				y: box.pad
				width: ark.cols * box.cw
				clip: true
				Repeater {
					model: ark.lines
					Row {
						required property var modelData
						Repeater {
							model: modelData
							Rectangle { // часть строки; у чипа — свой фон
								required property var modelData
								width: piece.width
								height: piece.height
								color: modelData.bg || "transparent"
								Text {
									id: piece
									font: metrics.font
									textFormat: Text.PlainText
									color: modelData.c
									// Пробелы — неразрывные: подряд они не схлопываются.
									text: modelData.t.replace(/ /g, "\u00a0")
								}
							}
						}
					}
				}
			}

			// Значок — справа на всю высоту рамки: от линии до него сверху,
			// снизу и справа поровну (iconGap), от текста — шире (iconSpace).
			ArkanIcon {
				id: icon
				margin: 4
				x: Math.round(col.x + col.width + box.iconSpace)
				y: box.iconGap
				height: box.height - 2 * box.iconGap
				width: Math.round(height * aspect)
				// Идёт процесс — гаснет до gray0, как значок в окне.
				color: ark.data && ark.data.state === "progress" && !ark.lit ? Theme.gray0 : ark.stateColor
				open: ark.data ? ark.data.open === true : false
			}
		}
	}
}
