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
	function sp(n) {
		return "&nbsp;".repeat(n)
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
	readonly property var rows: {
		const d = ark.data
		const out = []
		if (!d) {
			out.push(sp(2) + paint(Theme.gray1, "…"))
			return out
		}
		out.push(sp(2) + paint(Theme.gray1, "status: ") + paint(ark.stateColor, d.glyph + " " + d.word))
		out.push(sp(2) + paint(Theme.gray1, "data ") + paint(Theme.gray3, d.data)
			+ paint(Theme.gray1, " · home free ") + paint(Theme.gray3, d.free))
		for (const h of d.holders || []) {
			const cut = h.indexOf(" ") // имя процесса — фиолетовым
			out.push(sp(4) + paint(Theme.busy, Theme.glyphBusy + " " + h.slice(0, cut)) + paint(Theme.gray3, h.slice(cut)))
		}
		if (d.more > 0)
			out.push(sp(4) + paint(Theme.gray1, "+" + d.more + " more"))
		for (const e of d.errors || [])
			out.push(sp(2) + paint(Theme.error, Theme.glyphError + " " + e))
		if (d.note)
			out.push(sp(2) + paint(Theme.gray1, d.note))
		for (const w of d.warnings || [])
			out.push(sp(2) + paint(Theme.paused, Theme.glyphCheck + " " + w))
		return out
	}
	// Ширина в знаках: по самой длинной строке, 40–72, как окно arkancrypt.
	readonly property int cols: {
		let n = 0
		const d = ark.data
		if (d) {
			const plain = [
				"  status: " + d.glyph + " " + d.word,
				"  data " + d.data + " · home free " + d.free,
				"  " + (d.note || "")
			]
			for (const h of d.holders || []) plain.push("    ◉ " + h)
			for (const e of d.errors || []) plain.push("  ! " + e)
			for (const w of d.warnings || []) plain.push("  ▲ " + w)
			for (const s of plain) n = Math.max(n, s.length)
		}
		return Math.min(Math.max(n + 2, 40), 72)
	}

	PanelWindow {
		id: win
		screen: Quickshell.screens.find(s => s.name === ark.screenName) || Quickshell.screens[0]
		visible: ark.open
		color: "transparent"
		anchors { top: true; right: true }
		margins { top: box.lh; right: box.cw * 2 }
		implicitWidth: box.width
		implicitHeight: box.height
		exclusionMode: ExclusionMode.Ignore
		WlrLayershell.layer: WlrLayer.Overlay
		WlrLayershell.keyboardFocus: ark.open ? WlrKeyboardFocus.Exclusive : WlrKeyboardFocus.None
		WlrLayershell.namespace: "magicos-arkancrypt"

		ShortcutInhibitor { window: win; enabled: ark.open }

		Rectangle {
			id: box
			readonly property real cw: metrics.advanceWidth
			readonly property real lh: metrics.height
			color: Theme.bg
			width: ark.cols * cw
			height: (ark.rows.length + 2) * lh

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

			Column {
				Text { // верхняя линия с названием
					font: metrics.font
					textFormat: Text.StyledText
					text: ark.paint(Theme.line, "─ ") + ark.paint(Theme.gray3, "arkancrypt")
						+ ark.paint(Theme.line, " " + "─".repeat(Math.max(ark.cols - 13, 0)))
				}
				Repeater {
					model: ark.rows
					Text {
						required property string modelData
						font: metrics.font
						textFormat: Text.StyledText
						text: modelData
					}
				}
				Text { // нижняя линия
					font: metrics.font
					color: Theme.line
					text: "─".repeat(ark.cols)
				}
			}
		}
	}
}
