// Круговое меню раскладок: на экране, пока зажат win+space.
//
// win+space в sway — не команда, а сигнал (nop magicos-layoutmenu open):
// меню слышит его по событиям sway (I3IpcListener) и появляется под
// указателем мыши, выбрана включённая раскладка. Сочетания sway, пока
// меню на экране, отключены (ShortcutInhibitor), поэтому win+стрелки
// приходят сюда.
//
//   - стрелки и мышь — выбор; Esc — назад на включённую; щелчок, Enter — сразу;
//   - отпустили win — включается выбранная раскладка, меню исчезает;
//   - меню появляется, только если сочетание держат дольше holdMs; быстрое
//     нажатие — обычное переключение на следующую раскладку. Об отпускании
//     до этого sway шлёт второй сигнал (nop magicos-layoutmenu release).
//
// Места фиксированные и зависят от порядка раскладок в layouttool:
// 2 — слева и справа; 3 — углы треугольника (сверху, слева внизу, справа
// внизу); 4 — сверху, слева, справа, снизу. Раскладки и какая включена —
// от layouttool --menu-data; переключает меню само, командой sway.
import QtQuick
import Quickshell
import Quickshell.Io
import Quickshell.I3
import Quickshell.Wayland

Scope {
	id: menu

	property var layouts: []  // [{label: "En", desc: "English (US)"}]
	property int active: -1   // включённая; -1 — неизвестно
	property int sel: -1      // выбранная
	property bool open: false
	property bool placed: false // круг поставлен (под указателем или в середине)
	property real cx: 0         // середина круга в окне
	property real cy: 0
	property int shown: -1      // что показывает подпись после закрытия: включённая теперь

	// Углы мест (градусы; 0 — вправо, 90 — вниз) и что выбирает стрелка.
	readonly property var slotAngles: ({ 2: [180, 0], 3: [-90, 150, 30], 4: [-90, 180, 0, 90] })
	readonly property var arrowSlots: ({
		2: { [Qt.Key_Left]: 0, [Qt.Key_Right]: 1 },
		3: { [Qt.Key_Up]: 0, [Qt.Key_Left]: 1, [Qt.Key_Right]: 2 },
		4: { [Qt.Key_Up]: 0, [Qt.Key_Left]: 1, [Qt.Key_Right]: 2, [Qt.Key_Down]: 3 }
	})

	// Размер круга: восьмая часть меньшей стороны экрана, 110–210 точек.
	readonly property real size: win.screen ? Math.min(Math.max(Math.min(win.screen.width, win.screen.height) / 8, 110), 210) : 135
	readonly property real outer: size / 2 - 2
	readonly property real inner: outer * 0.36

	function angles() { return slotAngles[layouts.length] || [] }

	// slotAt — место в направлении (dx, dy) от середины; -1 — в середине.
	function slotAt(dx, dy) {
		if (Math.hypot(dx, dy) < inner)
			return -1
		const a = Math.atan2(dy, dx) * 180 / Math.PI
		let best = -1, bd = 999
		angles().forEach((s, i) => {
			let d = Math.abs(a - s) % 360
			d = Math.min(d, 360 - d)
			if (d < bd) { best = i; bd = d }
		})
		return best
	}

	// holdMs — сколько держать win+space, чтобы появилось меню.
	readonly property int holdMs: 150
	// tapMs — отпустили раньше и ничего не выбирали — это быстрое нажатие
	// (следующая раскладка), даже если меню уже мелькнуло: обычное нажатие
	// сочетания длится 120–250 мс.
	readonly property int tapMs: 300
	property real pressedAt: 0   // когда нажали win+space
	property bool chose: false   // выбирали стрелками или мышью

	// press — нажали win+space: меню — если продержат holdMs.
	function press() {
		if (open || layouts.length < 2)
			return
		pressedAt = Date.now()
		chose = false
		holdTimer.restart()
	}

	// release — sway сообщил об отпускании сочетания (без других клавиш
	// между): до появления меню — обычное переключение на следующую
	// раскладку, после — выбор сделан.
	function release() {
		if (holdTimer.running) {
			holdTimer.stop()
			tapSwitch()
			return
		}
		finish(true)
	}

	// tapSwitch — быстрое нажатие: следующая раскладка, и полсекунды
	// подпись с ней (в поле или у окна).
	function tapSwitch() {
		shown = (active + 1) % layouts.length
		indicator.show()
		indicator.hide()
		I3.dispatch("input type:keyboard xkb_switch_layout next")
	}

	Timer {
		id: holdTimer
		interval: menu.holdMs
		onTriggered: menu.show()
	}

	// keyPressed — клавиша (Qt.Key_*) при открытом меню: стрелки — выбор,
	// Esc — назад на включённую, Enter — сразу.
	function keyPressed(k) {
		const i = (arrowSlots[layouts.length] || {})[k]
		if (i !== undefined) {
			sel = i
			chose = true
		} else if (k === Qt.Key_Escape) {
			sel = active
			chose = true
		} else if (k === Qt.Key_Return || k === Qt.Key_Enter) {
			finish(true)
		}
	}

	// Клавиши через помощника (коды evdev), пока он держит клавиатуру.
	readonly property var evdevKeys: ({ 1: Qt.Key_Escape, 28: Qt.Key_Return, 103: Qt.Key_Up, 105: Qt.Key_Left, 106: Qt.Key_Right, 108: Qt.Key_Down })
	Connections {
		target: indicator
		function onKey(code, pressed) {
			if (!menu.open || !menu.grabbing)
				return
			if (pressed && menu.evdevKeys[code] !== undefined)
				menu.keyPressed(menu.evdevKeys[code])
			else if (!pressed && (code === 125 || code === 126))
				menu.finish(true) // отпустили win
		}
		function onMods(depressed) {
			if (menu.open && menu.grabbing && depressed === 0)
				menu.finish(true) // модификаторов не осталось — win отпущен
		}
	}

	// grabbing — пока меню открыто, клавиатуру держит помощник (подпись в
	// поле включена и поле в фокусе): поле не теряет фокус, и подпись в нём
	// меняется вслед за выбором. Сочетания sway на это время глушит режим
	// без сочетаний (magicos-layoutmenu); иначе — окно меню берёт клавиатуру
	// и глушит их само (ShortcutInhibitor).
	property bool grabbing: false

	function show() {
		if (open || layouts.length < 2)
			return
		grabbing = indicator.canGrab
		if (grabbing) {
			I3.dispatch("mode magicos-layoutmenu")
			indicator.grab()
		}
		const m = I3.focusedMonitor
		const s = m ? Quickshell.screens.find(x => x.name === m.name) : null
		if (s)
			win.screen = s
		sel = active
		placed = false
		open = true
		indicator.show()
		centerTimer.restart()
	}

	// place ставит круг серединой в (x, y), но целиком на экране.
	function place(x, y) {
		const r = size / 2
		cx = Math.min(Math.max(x, r), Math.max(win.width - r, r))
		cy = Math.min(Math.max(y, r), Math.max(win.height - r, r))
		placed = true
	}

	function finish(commit) {
		if (!open)
			return
		open = false
		if (grabbing) {
			indicator.ungrab()
			I3.dispatch("mode default")
			grabbing = false
		}
		if (commit && !chose && Date.now() - pressedAt < tapMs) {
			tapSwitch() // быстрое нажатие, меню только мелькнуло
			return
		}
		shown = commit && sel >= 0 ? sel : active
		indicator.hide()
		if (commit && sel >= 0 && sel !== active)
			I3.dispatch("input type:keyboard xkb_switch_layout " + sel)
	}

	// Данные — заранее: при запуске и после каждой смены раскладки,
	// чтобы меню появлялось сразу.
	Process {
		id: data
		command: [Quickshell.env("MAGICOS_LAYOUTTOOL") || "layouttool", "--menu-data"]
		running: true
		stdout: StdioCollector {
			onStreamFinished: {
				try {
					const d = JSON.parse(text)
					menu.layouts = d.layouts
					menu.active = d.active
				} catch (e) {
					console.warn("layouttool --menu-data:", e)
				}
			}
		}
	}

	I3IpcListener {
		subscriptions: ["binding", "input"]
		onIpcEvent: event => {
			const d = JSON.parse(event.data)
			if (d.binding) {
				if (d.binding.command === "nop magicos-layoutmenu open")
					menu.press()
				else if (d.binding.command === "nop magicos-layoutmenu release")
					menu.release()
			} else if (d.input && d.input.type === "keyboard") {
				refresh.restart() // sway шлёт событие на каждую клавиатуру — перечитываем один раз
			}
		}
	}

	Timer {
		id: refresh
		interval: 50
		onTriggered: data.running = true
	}

	// Указатель не сообщили — круг в середине экрана.
	Timer {
		id: centerTimer
		interval: 80
		onTriggered: if (menu.open && !menu.placed) menu.place(win.width / 2, win.height / 2)
	}

	// Подпись у окна в фокусе: выбираемая раскладка, после закрытия — ещё
	// полсекунды та, что включена.
	FocusedWindow { id: focusedWin }
	Indicator {
		id: indicator
		target: focusedWin
		readonly property int i: menu.open ? menu.sel : menu.shown
		label: menu.layouts[i] ? menu.layouts[i].label : ""
		on: !menu.open || menu.sel === menu.active
		labelPx: menu.size * 0.11
	}

	PanelWindow {
		id: win
		visible: menu.open
		color: "transparent"
		anchors { top: true; bottom: true; left: true; right: true }
		exclusionMode: ExclusionMode.Ignore
		WlrLayershell.layer: WlrLayer.Overlay
		// Клавиатура — у меню, если её не держит помощник (grabbing).
		WlrLayershell.keyboardFocus: menu.grabbing ? WlrKeyboardFocus.None : WlrKeyboardFocus.Exclusive
		WlrLayershell.namespace: "magicos-layoutmenu"

		ShortcutInhibitor { window: win; enabled: menu.open && !menu.grabbing }

		Item {
			anchors.fill: parent
			focus: true
			Keys.onPressed: e => menu.keyPressed(e.key)
			Keys.onReleased: e => {
				if (e.key === Qt.Key_Meta || e.key === Qt.Key_Super_L || e.key === Qt.Key_Super_R)
					menu.finish(true) // отпустили win — выбор сделан
			}
		}

		MouseArea {
			anchors.fill: parent
			hoverEnabled: true
			onPositionChanged: mouse => {
				if (!menu.placed) {
					menu.place(mouse.x, mouse.y) // первое, что сообщили, — где указатель
					return
				}
				const i = menu.slotAt(mouse.x - menu.cx, mouse.y - menu.cy)
				if (i >= 0) {
					menu.sel = i
					menu.chose = true
				}
			}
			onPressed: mouse => {
				const i = menu.slotAt(mouse.x - menu.cx, mouse.y - menu.cy)
				if (i >= 0)
					menu.sel = i
				menu.chose = true
				menu.finish(true)
			}
		}

		Ring {
			visible: menu.placed
			x: menu.cx - width / 2
			y: menu.cy - height / 2
			width: menu.size
			height: menu.size
			layouts: menu.layouts
			angles: menu.angles()
			active: menu.active
			sel: menu.sel
			outer: menu.outer
			inner: menu.inner
		}
	}
}
