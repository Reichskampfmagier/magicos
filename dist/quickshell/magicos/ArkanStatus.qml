// Окошко состояния архива arkancrypt: пока зажаты win+a — справа сверху
// экрана в фокусе, поверх всех окон. Содержимое — как в окне arkancrypt,
// без поля пароля: состояние, место, кто держит файлы, предупреждения.
// Данные даёт arkancrypt status --json, раз в секунду, пока окошко на экране.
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

	// Пробелы — неразрывные: в StyledText несколько пробелов подряд
	// схлопываются в один, как в HTML.
	function esc(s) {
		return String(s).replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/ /g, "&nbsp;")
	}
	function paint(c, s) {
		return "<font color=\"" + c + "\">" + esc(s) + "</font>"
	}
	readonly property color stateColor: {
		const d = ark.data
		if (!d || d.state === "inactive")
			return Theme.gray2
		if (d.state === "progress" && !ark.lit)
			return Theme.gray1
		return Theme[d.state] || Theme.gray2
	}
	// Строка — части {t: текст, c: цвет}: из них и разметка, и длина в знаках.
	function part(t, c) {
		return { t: t, c: c }
	}
	readonly property var lines: {
		const d = ark.data
		if (!d)
			return [[part(" …", Theme.gray1)]]
		const out = [
			[part(" status: ", Theme.gray1), part(d.glyph + " " + d.word, ark.stateColor)],
			[part(" data ", Theme.gray1), part(d.data, Theme.gray3), part(" · home free ", Theme.gray1), part(d.free, Theme.gray3)]
		]
		for (const h of d.holders || []) {
			const cut = h.indexOf(" ") // имя процесса — фиолетовым
			out.push([part("   " + Theme.glyphBusy + " " + h.slice(0, cut), Theme.busy), part(h.slice(cut), Theme.gray3)])
		}
		if (d.more > 0)
			out.push([part("   +" + d.more + " more", Theme.gray1)])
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
	// Справа — квадрат под значок состояния на всю высоту текста; пока в
	// нём крупный глиф состояния (будет свой рисунок).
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
		implicitHeight: box.y + box.height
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
			color: Theme.bg
			border.color: Theme.line
			border.width: bw
			y: Math.ceil(lh / 2)
			width: body.width + 2 * pad
			height: body.height + 2 * pad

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

			Row {
				id: body
				x: box.pad
				y: box.pad
				Column {
					id: col
					width: ark.cols * box.cw
					Repeater {
						model: ark.lines
						Text {
							required property var modelData
							font: metrics.font
							textFormat: Text.StyledText
							text: {
								let h = ""
								for (const p of modelData) h += ark.paint(p.c, p.t)
								return h
							}
						}
					}
				}
				Item { // квадрат значка: сторона — высота текста
					width: Math.max(col.height, 2 * box.lh)
					height: width
					Text {
						anchors.centerIn: parent
						font.family: "monospace"
						font.pixelSize: Math.round(parent.height * 0.8)
						color: ark.stateColor
						text: ark.data ? ark.data.glyph : ""
					}
				}
			}
		}
	}
}
