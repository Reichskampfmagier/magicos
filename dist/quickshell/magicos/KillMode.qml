// Закрыть окно щелчком: пока зажаты ctrl+win+q, вокруг указателя мигает
// красный прицел — квадрат, от которого остались только углы; щелчок по
// окну закрывает его.
//
// ctrl+win+q в sway — не команда, а сигнал (nop magicos-killmode open):
// окно прицела слышит его по событиям sway и накрывает все экраны.
// Отпускание сочетания sway сообщает вторым сигналом (nop magicos-killmode
// release) — если между ними не нажимали других клавиш; отпускание ctrl
// или win окно видит и само. Esc — выйти, ничего не закрывая.
//
// Окно под указателем ищется в дереве sway: видимые окна, у которых
// прямоугольник содержит точку щелчка; сверху — полноэкранное, потом
// плавающие (последнее — верхнее), потом обычные.
//
// Окно kitty, если оно у своего процесса одно, закрывается сигналом
// SIGTERM процессу: так kitty не спрашивает, закрывать ли окно с
// запущенной программой. Только при этом способе закрытия — win+shift+q и
// крестик по-прежнему спрашивают. Остальные окна — командой sway kill.
import QtQuick
import Quickshell
import Quickshell.Io
import Quickshell.I3
import Quickshell.Wayland

Scope {
	id: kill

	property bool open: false
	property string keyScreen: "" // экран, окно которого держит клавиатуру
	property bool lit: true       // фаза мигания: горит

	function show() {
		if (open)
			return
		const m = I3.focusedMonitor
		keyScreen = m ? m.name : ""
		lit = true
		open = true
	}

	function hide() {
		open = false
	}

	// Требует внимания — горит и гаснет каждую четверть секунды, резко.
	Timer {
		interval: Theme.alertHalf
		repeat: true
		running: kill.open
		onTriggered: kill.lit = !kill.lit
	}

	// Щелчок в точке (x, y) всего пространства sway: дерево читается
	// заново — окна могли сдвинуться.
	property real clickX: 0
	property real clickY: 0
	function clickAt(x, y) {
		clickX = x
		clickY = y
		tree.running = true
	}

	// target — окно под точкой: [полноэкранное, плавающие, обычные];
	// alone — других окон у его процесса нет.
	function target(root, x, y) {
		const full = [], floating = [], tiled = []
		const pids = {}
		const walk = (node, isFloating) => {
			const kids = (node.nodes || []).length + (node.floating_nodes || []).length
			if (kids === 0 && (node.type === "con" || node.type === "floating_con")) {
				if (node.pid > 0)
					pids[node.pid] = (pids[node.pid] || 0) + 1
				const r = node.rect
				if (node.visible && r && x >= r.x && x < r.x + r.width && y >= r.y && y < r.y + r.height) {
					if (node.fullscreen_mode > 0)
						full.push(node)
					else if (isFloating)
						floating.push(node)
					else
						tiled.push(node)
				}
				return
			}
			for (const c of node.nodes || [])
				walk(c, isFloating)
			for (const c of node.floating_nodes || [])
				walk(c, true)
		}
		walk(root, false)
		const t = full[0] || floating[floating.length - 1] || tiled[0] || null
		return t ? { id: t.id, pid: t.pid || 0, alone: t.pid > 0 && pids[t.pid] === 1 } : null
	}

	// close — окно kitty, одно у процесса, — сигналом, иначе командой sway.
	function close(t) {
		if (t.alone) {
			signal.conId = t.id
			signal.command = ["sh", "-c", "[ \"$(cat /proc/$1/comm)\" = kitty ] && kill -TERM \"$1\"", "sh", String(t.pid)]
			signal.running = true
		} else {
			I3.dispatch("[con_id=" + t.id + "] kill")
		}
	}

	// Не kitty или сигнал не дошёл — закрыть командой sway.
	Process {
		id: signal
		property int conId: 0
		onExited: code => {
			if (code !== 0)
				I3.dispatch("[con_id=" + conId + "] kill")
		}
	}

	Process {
		id: tree
		command: ["swaymsg", "-r", "-t", "get_tree"]
		stdout: StdioCollector {
			onStreamFinished: {
				try {
					const t = kill.target(JSON.parse(text), kill.clickX, kill.clickY)
					if (t)
						kill.close(t)
				} catch (e) {
					console.warn("get_tree:", e)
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
			if (d.binding.command === "nop magicos-killmode open")
				kill.show()
			else if (d.binding.command === "nop magicos-killmode release")
				kill.hide()
		}
	}

	// Окно на каждом экране: указатель может быть на любом.
	Variants {
		model: Quickshell.screens

		PanelWindow {
			id: win
			required property var modelData
			screen: modelData
			visible: kill.open
			color: "transparent"
			anchors { top: true; bottom: true; left: true; right: true }
			exclusionMode: ExclusionMode.Ignore
			WlrLayershell.layer: WlrLayer.Overlay
			// Клавиатура — у одного окна: на экране в фокусе.
			readonly property bool keys: modelData.name === kill.keyScreen || kill.keyScreen === ""
			WlrLayershell.keyboardFocus: keys ? WlrKeyboardFocus.Exclusive : WlrKeyboardFocus.None
			WlrLayershell.namespace: "magicos-killmode"

			ShortcutInhibitor { window: win; enabled: kill.open && win.keys }

			Item {
				anchors.fill: parent
				focus: true
				Keys.onPressed: e => {
					if (e.key === Qt.Key_Escape)
						kill.hide()
				}
				Keys.onReleased: e => {
					if (e.key === Qt.Key_Meta || e.key === Qt.Key_Super_L || e.key === Qt.Key_Super_R || e.key === Qt.Key_Control)
						kill.hide() // отпустили ctrl или win
				}
			}

			MouseArea {
				id: mouse
				anchors.fill: parent
				hoverEnabled: true
				acceptedButtons: Qt.LeftButton
				onPressed: m => kill.clickAt(win.modelData.x + m.x, win.modelData.y + m.y)
			}

			// Прицел: квадрат с серединой в указателе, видны только углы.
			// Размер — от меньшей стороны экрана, 32–64 точки.
			Item {
				id: sight
				visible: mouse.containsMouse && kill.lit
				readonly property real size: Math.round(Math.min(Math.max(Math.min(win.width, win.height) / 30, 32), 64))
				readonly property real arm: Math.round(size / 4)
				readonly property real stroke: 2
				width: size
				height: size
				x: Math.round(mouse.mouseX - size / 2)
				y: Math.round(mouse.mouseY - size / 2)

				Repeater {
					model: 4 // углы: слева сверху, справа сверху, слева снизу, справа снизу
					Item {
						required property int index
						readonly property bool atRight: index % 2 === 1
						readonly property bool atBottom: index >= 2
						Rectangle { // по горизонтали
							color: Theme.alert
							width: sight.arm
							height: sight.stroke
							x: parent.atRight ? sight.size - sight.arm : 0
							y: parent.atBottom ? sight.size - sight.stroke : 0
						}
						Rectangle { // по вертикали
							color: Theme.alert
							width: sight.stroke
							height: sight.arm
							x: parent.atRight ? sight.size - sight.stroke : 0
							y: parent.atBottom ? sight.size - sight.arm : 0
						}
					}
				}
			}
		}
	}
}
