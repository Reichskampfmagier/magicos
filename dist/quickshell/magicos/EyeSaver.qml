// eye-saver — перерывы для глаз (утилита intrusive, первая вкладка).
//
// Пока компьютером пользуются, идёт отсчёт работы. Простой дольше idle
// reset (нет ввода; видео, которое не даёт гаснуть экрану, — не простой)
// считается перерывом и обнуляет отсчёт. Дошёл отсчёт до first warning —
// первое предупреждение: синяя рамка по краям всех экранов, поверх всего,
// ввод проходит сквозь неё.
//
// win+q (правило sway, qs ipc call eyesaver lock) — перерыв: отсчёт
// обнуляется, экран блокируется на lock time — чёрный экран «screen
// locked» с отсчётом на всех мониторах, ввод не проходит никуда
// (блокировка сеанса Wayland, как у экрана блокировки). Когда уходить на
// перерыв и ставить ли что-то на паузу — решает человек.
//
// Настройки — из intrusive (Intrusive.qml),
// состояние для intrusive — $XDG_RUNTIME_DIR/magicos-eye-saver.json,
// раз в секунду.
import QtQuick
import Quickshell
import Quickshell.Io
import Quickshell.Wayland

Scope {
	id: eye

	// --- Настройки. ---

	readonly property var es: Intrusive.eyeSaver
	readonly property bool enabled: es.enabled === true // по умолчанию выключен
	readonly property int warnAfter: es.warnAfter > 0 ? es.warnAfter : 45 * 60 // секунд
	readonly property int idleReset: es.idleReset > 0 ? es.idleReset : 5 * 60
	readonly property int lockFor: es.lockFor > 0 ? es.lockFor : 60

	// guarded — охрана neugier-guard взведена: работу не считаем, отсчёт
	// с нуля, рамки нет (задаёт shell.qml).
	property bool guarded: false

	// --- Состояние. ---

	property real work: 0       // секунд работы с последнего перерыва
	property bool warning: false // первое предупреждение: рамка
	property bool locked: false  // перерыв: экран заблокирован
	property real lockUntil: 0   // до какого момента (мс от эпохи)
	property real now: Date.now()
	property real last: Date.now() // прошлый шаг отсчёта

	// reset — перерыв засчитан: отсчёт с нуля, рамки нет.
	function reset() {
		work = 0
		warning = false
		save()
	}

	// lock — перерыв по win+q: отсчёт с нуля, блокировка. Помощник
	// выключен — win+q ничего не делает.
	function lock() {
		if (!enabled || guarded)
			return
		work = 0
		warning = false
		now = Date.now()
		lockUntil = now + lockFor * 1000
		locked = true
		save()
	}

	// left — сколько осталось блокировки, «0:42».
	function left() {
		const s = Math.max(Math.ceil((lockUntil - now) / 1000), 0)
		return Math.floor(s / 60) + ":" + String(s % 60).padStart(2, "0")
	}

	// step — шаг отсчёта, раз в секунду. Время — по часам, а не числом
	// шагов: если компьютер спал дольше idle reset, это тоже перерыв.
	function step() {
		const t = Date.now()
		const d = (t - last) / 1000
		last = t
		now = t
		if (locked) {
			// Снимать — когда блокировка уже взялась (secure); не взялась за
			// 5 секунд после срока — всё равно снять, иначе не выйти.
			if (t >= lockUntil && (sessionLock.secure || t >= lockUntil + 5000))
				locked = false
		} else if (!enabled || guarded || d > idleReset) {
			work = 0
			warning = false
		} else if (!idle.isIdle) {
			work += d
			if (work >= warnAfter)
				warning = true
		}
		save()
	}

	Timer {
		interval: 1000
		running: true
		repeat: true
		onTriggered: eye.step()
	}

	IdleWatch {
		id: idle
		enabled: eye.enabled && !eye.locked
		timeout: eye.idleReset
		respectInhibitors: true // видео не даёт гаснуть экрану — значит, смотрят
		onIsIdleChanged: if (isIdle) eye.reset()
	}

	IpcHandler {
		target: "eyesaver"
		function lock(): void { eye.lock() }
		function reset(): void { eye.reset() }
	}

	// Состояние для intrusive. Читается и при запуске: quickshell мог
	// перезапуститься (упал, обновили пакет), и отсчёт продолжается, если
	// с прошлой записи прошло меньше idle reset.
	FileView {
		id: stateFile
		path: Quickshell.env("XDG_RUNTIME_DIR") + "/magicos-eye-saver.json"
		printErrors: false
		blockLoading: true
		atomicWrites: true
	}

	function save() {
		stateFile.setText(JSON.stringify({
			at: Date.now(),
			enabled: enabled,
			work: Math.floor(work),
			warnAfter: warnAfter,
			warning: warning,
			locked: locked,
			lockUntil: lockUntil
		}))
	}

	Component.onCompleted: {
		let s = null
		try {
			s = JSON.parse(stateFile.text())
		} catch (e) {
			return
		}
		const t = Date.now()
		if (s.locked) {
			// Упали во время перерыва: экран так и остался заблокирован
			// (sway держит блокировку, пока её не снимут). Берём её снова —
			// до прежнего срока или на миг, если срок прошёл, — и снимаем.
			lockUntil = Math.max(s.lockUntil || 0, t)
			locked = true
			return
		}
		if ((t - (s.at || 0)) / 1000 < idleReset) {
			work = s.work || 0
			warning = !!s.warning
		}
	}

	// --- Первое предупреждение: рамка на каждом экране. ---

	Variants {
		model: Quickshell.screens

		PanelWindow {
			required property var modelData
			screen: modelData
			visible: eye.warning && !eye.locked
			color: "transparent"
			anchors { top: true; bottom: true; left: true; right: true }
			exclusionMode: ExclusionMode.Ignore
			WlrLayershell.layer: WlrLayer.Overlay // поверх всего, и полноэкранного тоже
			WlrLayershell.keyboardFocus: WlrKeyboardFocus.None
			WlrLayershell.namespace: "magicos-eye-saver"
			mask: Region {} // мышь — насквозь

			Rectangle {
				anchors.fill: parent
				color: "transparent"
				border.color: Theme.notice
				// Толщина — от экрана: 4 точки на 1080p, не меньше 3.
				border.width: Math.max(3, Math.round(Math.min(width, height) / 270))
			}
		}
	}

	// --- Перерыв: блокировка сеанса на всех экранах. ---

	WlSessionLock {
		id: sessionLock
		locked: eye.locked

		WlSessionLockSurface {
			color: Theme.bg

			// Сверху — «screen locked» обычным размером, под ним — отсчёт
			// чуть крупнее.
			Item {
				id: face
				anchors.fill: parent
				readonly property real px: Math.max(Math.min(width, height) / 45, 16)

				Column {
					anchors.centerIn: parent
					spacing: face.px * 0.6

					Text {
						anchors.horizontalCenter: parent.horizontalCenter
						text: "screen locked"
						color: Theme.gray1
						font.family: "monospace"
						font.pixelSize: face.px
					}
					Text {
						anchors.horizontalCenter: parent.horizontalCenter
						text: eye.left()
						color: Theme.gray3
						font.family: "monospace"
						font.pixelSize: face.px * 1.6
					}
				}
			}
		}
	}
}
