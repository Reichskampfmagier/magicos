// Где окно в фокусе — то, куда идёт ввод с клавиатуры. Нужно, чтобы
// показывать подписи рядом с ним мгновенно: прямоугольник держится заранее.
// Курсор ввода внутри окна Wayland не сообщает никому, кроме метода ввода,
// поэтому точнее окна не узнать.
//
// Дерево окон sway читается при запуске и при смене стола, дальше —
// события окон (фокус, перенос, плавающее, полный экран).
import QtQuick
import Quickshell
import Quickshell.Io
import Quickshell.I3

Scope {
	id: focused

	// Прямоугольник окна в координатах всего рабочего пространства sway;
	// valid — окно в фокусе есть (на пустом столе — нет).
	property bool valid: false
	property real x: 0
	property real y: 0
	property real width: 0
	property real height: 0

	function set(node) {
		const r = node && node.rect
		valid = !!r && (node.type === "con" || node.type === "floating_con")
		if (valid) {
			x = r.x
			y = r.y
			width = r.width
			height = r.height
		}
	}

	// find — узел в фокусе в дереве sway.
	function find(node) {
		if (node.focused)
			return node
		for (const c of (node.nodes || []).concat(node.floating_nodes || [])) {
			const f = find(c)
			if (f)
				return f
		}
		return null
	}

	Process {
		id: tree
		command: ["swaymsg", "-r", "-t", "get_tree"]
		running: true
		stdout: StdioCollector {
			onStreamFinished: {
				try {
					focused.set(focused.find(JSON.parse(text)))
				} catch (e) {
					console.warn("get_tree:", e)
				}
			}
		}
	}

	I3IpcListener {
		subscriptions: ["window", "workspace"]
		onIpcEvent: event => {
			const d = JSON.parse(event.data)
			if (d.container) {
				if (d.container.focused)
					focused.set(d.container)
				else if (d.change === "close")
					tree.running = true // закрыли окно — фокус ушёл к другому
			} else if (d.current) {
				tree.running = true // сменили стол
			}
		}
	}
}
