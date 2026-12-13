// neugier-guard — охрана (утилита intrusive, третья вкладка).
//
//   - ПК простаивает дольше arm after — охрана взведена: красная рамка по
//     краям всех экранов, ровная (в тихом режиме, silent, рамки нет).
//     Клавиатуру держит невидимое окно: набрать что-то в окнах (например,
//     остановить quickshell в терминале) нельзя, сочетания sway тоже не
//     работают — кроме win+q, его ловит само окно.
//   - За ПК сели (клавиатура, мышь) — окно ожидания (wait): рамка мигает
//     (требует внимания). За это время нужно нажать win+q — откроется меню
//     авторизации по центру экрана (GuardMenu.qml). Не нажали — выход из
//     сессии (powermenu --logout).
//   - Меню авторизации: пароль системы, его проверяет PAM
//     (/etc/pam.d/magicos-guard — как system-auth), за AuthFor секунд и
//     Tries попыток; не успели или обе неверные — выход. Пока меню
//     открыто, весь ввод — только в него: клавиатура и сочетания sway
//     (ShortcutInhibitor), мышь ловят прозрачные окна на всех экранах.
//     Заливки вокруг нет. Итог (снята, время вышло, пароль не принят)
//     меню показывает секунду, потом закрывается или выходит. Попыток две: неверные считает pam_faillock (три
//     подряд — вход заблокирован на 10 минут), и чужой не должен успеть
//     заблокировать его хозяину.
//   - Пока охрана взведена, eye-saver не считает работу (отсчёт с нуля), а
//     forced powermenu у sleep-saver не показывается — только после снятия;
//     idle logout работает (shell.qml передаёт им guard.armed).
//
// win+q — общая клавиша: охрана взведена — авторизация, иначе перерыв
// eye-saver (shell.qml, ipc intrusive winq). win+alt+q — взвести охрану
// вручную, сразу (ipc intrusive arm); за ПК «сели» — с первого ввода после
// секунды тишины, так что отпустить клавиши можно спокойно.
//
// Видео, которое не даёт гаснуть экрану, простоем не считается. А «за ПК
// сели» — только настоящий ввод: блокировка простоя, включившаяся после
// взвода (заиграло видео), охрану не будит. Простой — через IdleWatch (IdleMonitor не
// подхватывает новый timeout).
//
// Состояние для intrusive — $XDG_RUNTIME_DIR/magicos-neugier-guard.json,
// раз в секунду.
import QtQuick
import Quickshell
import Quickshell.Io
import Quickshell.Wayland
import Quickshell.I3
import Quickshell.Services.Pam

Scope {
	id: guard

	// --- Настройки (секунды; как defaults() в cmd/intrusive). ---

	readonly property var ng: Intrusive.neugierGuard
	readonly property bool enabled: ng.enabled === true // по умолчанию выключена
	readonly property int armAfter: ng.armAfter > 0 ? ng.armAfter : 20 * 60
	readonly property bool silent: ng.silent === true
	readonly property int wait: ng.wait > 0 ? ng.wait : 10

	readonly property int authFor: 30 // секунд на пароль в меню

	// keyQ — клавиша Q по месту (код xkb = evdev KEY_Q 16 + 8): win+q на
	// любой раскладке.
	readonly property int keyQ: 24
	readonly property int keySpace: 65 // пробел: KEY_SPACE 57 + 8
	readonly property int tries: 2

	// --- Состояние. ---

	property bool armed: false   // взведена
	property bool waiting: false // за ПК сели: ждём win+q
	property real deadline: 0    // до какого момента, мс от эпохи
	property bool blinkOn: true

	// Меню авторизации.
	property bool authOpen: false
	property real authDeadline: 0 // мс от эпохи
	property int triesLeft: tries
	property bool checking: false
	property string typed: ""
	property string phase: ""     // "", checking, wrong, passed, timeout, denied (GuardMenu)
	property bool caps: false     // Caps Lock: видно по набранной букве
	property real armedAt: 0      // мс: когда взвелась (для «away … min»)
	property real picked: 0
	property real now: Date.now()
	property var menuScreen: null // экран с меню: тот, где фокус

	// Раскладка в меню. Сочетания sway в меню не работают, и обычный
	// win+space тоже, поэтому меню само открывается на первой раскладке
	// (пароли обычно латиницей), win+space переключает её здесь же, а
	// после верного пароля возвращается прежняя.
	property string layoutName: ""
	property int layoutIndex: 0
	property int layoutBefore: -1 // раскладка до меню; -1 — ещё не узнали
	property bool rememberLayout: false

	onEnabledChanged: if (!enabled) disarm() // выключили — всё снято, без выхода

	// armNow — win+alt+q: взвести сразу, не дожидаясь простоя. Только у
	// включённой охраны; уже взведённую не трогает.
	function armNow() {
		if (enabled && !armed)
			arm()
	}

	function arm() {
		console.info("neugier-guard: armed")
		armedAt = Date.now()
		armed = true
		save()
	}

	// trigger — за ПК сели: окно ожидания.
	function trigger() {
		console.info("neugier-guard: activity, waiting for win+q")
		waiting = true
		deadline = Date.now() + wait * 1000
		blinkOn = true
		save()
	}

	function disarm() {
		if (checking)
			pam.abort()
		armed = waiting = authOpen = checking = false
		typed = phase = ""
		hold.stop()
		save()
	}

	// auth — win+q, пока охрана взведена: меню авторизации, отсчёт окна
	// ожидания останавливается. false — охрана не взведена: win+q не наш.
	function auth() {
		if (!armed)
			return false
		if (!authOpen) {
			console.info("neugier-guard: auth menu")
			const m = I3.focusedMonitor
			menuScreen = (m && Quickshell.screens.find(x => x.name === m.name)) || Quickshell.screens[0]
			now = picked = Date.now()
			authDeadline = now + authFor * 1000
			triesLeft = tries
			typed = phase = ""
			caps = false
			authOpen = true // до waiting: монитор простоя выключается раньше
			waiting = false
			layoutBefore = -1
			rememberLayout = true
			layout("") // узнать прежнюю, потом — первая (layoutRead)
			save()
		}
		return true
	}

	// typing — в меню можно набирать: не проверяем и не закрываемся.
	readonly property bool typing: authOpen && (phase === "" || phase === "wrong")

	function submit() {
		if (typed === "" || !typing)
			return
		phase = "checking"
		checking = true
		if (!pam.start())
			wrong()
	}

	// wrong — пароль не принят: ещё попытка или выход (секунду видно,
	// почему).
	function wrong() {
		checking = false
		typed = ""
		triesLeft--
		if (triesLeft <= 0) {
			finish("denied")
			return
		}
		phase = "wrong"
	}

	// finish — меню секунду показывает итог (passed, timeout, denied), потом
	// закрывается (hold).
	function finish(p) {
		phase = p
		hold.restart()
	}

	Timer {
		id: hold
		interval: 1000
		onTriggered: guard.phase === "passed" ? guard.passed() : guard.fail()
	}


	// layout — команда sway для раскладки ("" — только узнать), потом —
	// какая раскладка стала (layoutRead). Аргументы — только наши
	// постоянные и числа.
	function layout(arg) {
		const set = arg === "" ? "" : "swaymsg input type:keyboard xkb_switch_layout " + arg + " >/dev/null; "
		layoutProc.command = ["sh", "-c", set + "swaymsg -r -t get_inputs"]
		layoutProc.running = true
	}

	function layoutRead(text) {
		let kb = null
		try {
			kb = JSON.parse(text).find(i => i.type === "keyboard" && (i.xkb_layout_names || []).length > 0)
		} catch (e) {
		}
		if (!kb)
			return
		const idx = kb.xkb_active_layout_index
		layoutIndex = idx
		layoutName = kb.xkb_layout_names[idx] || ""
		if (rememberLayout) {
			rememberLayout = false
			layoutBefore = idx
			if (idx !== 0)
				layout("0")
		}
	}

	Process {
		id: layoutProc
		stdout: StdioCollector { onStreamFinished: guard.layoutRead(text) }
	}

	// layoutShort — раскладка коротко: «EurKEY (US)» — US, «Russian» — RU.
	function layoutShort(name) {
		const m = name.match(/\(([^)]+)\)/)
		return (m ? m[1] : name.slice(0, 2)).toUpperCase()
	}

	// passed — пароль верный и итог показан: охрана снята, раскладка —
	// прежняя.
	function passed() {
		const before = layoutBefore
		disarm()
		if (before > 0)
			layout(String(before))
	}

	// key — клавиша в меню: буквы — в поле, Backspace стирает знак, с
	// Ctrl или Alt — всё, Esc — всё поле, Enter — проверить, win+space —
	// другая раскладка.
	function key(e) {
		e.accepted = true
		if (!typing)
			return
		if ((e.modifiers & Qt.MetaModifier) && (e.key === Qt.Key_Space || e.nativeScanCode === keySpace)) {
			layout("next")
			return
		}
		if (e.modifiers & Qt.MetaModifier)
			return // прочие сочетания с win — не в поле
		const mods = e.modifiers & (Qt.ControlModifier | Qt.AltModifier)
		if (e.key === Qt.Key_Return || e.key === Qt.Key_Enter) {
			submit()
			return
		}
		if (e.key === Qt.Key_Backspace)
			typed = mods ? "" : typed.slice(0, -1)
		else if (e.key === Qt.Key_Escape)
			typed = ""
		else if (e.text.length > 0 && !mods && e.text.charCodeAt(0) >= 32) {
			typed += e.text
			// Caps Lock: буква заглавная без Shift или строчная с Shift.
			const up = e.text.toUpperCase(), low = e.text.toLowerCase()
			if (up !== low)
				caps = (e.text === up) !== !!(e.modifiers & Qt.ShiftModifier)
		}
	}

	// fail — не успели или пароль не приняли: выход из сессии.
	function fail() {
		console.info("neugier-guard: logout")
		disarm()
		logout.running = true
	}

	// Взвести: простой дольше arm after, видео простоем не считается.
	IdleWatch {
		enabled: guard.enabled && !guard.armed
		timeout: guard.armAfter
		respectInhibitors: true // видео не даёт гаснуть экрану — значит, смотрят
		onIsIdleChanged: if (isIdle && !guard.armed) guard.arm()
	}

	// За ПК сели — только настоящий ввод (клавиатура, мышь). Монитор с
	// блокировками для этого не годится: sway (wlroots) сообщает «простой
	// кончился» и тогда, когда кто-то просто включил блокировку простоя —
	// заиграло видео, приложение не даёт гаснуть экрану. Из-за этого
	// охрана выходила из сессии, хотя к ПК никто не подходил.
	//
	// Простой в секунду: монитор сначала становится idle (ввода нет), и
	// только переход idle → не idle — это ввод.
	property bool inputIdle: false
	IdleWatch {
		enabled: guard.armed && !guard.waiting && !guard.authOpen
		timeout: 1
		respectInhibitors: false
		onIsIdleChanged: {
			if (isIdle)
				guard.inputIdle = true
			else if (guard.inputIdle && enabled)
				guard.trigger()
		}
		onEnabledChanged: guard.inputIdle = false
	}

	PamContext {
		id: pam
		config: "magicos-guard"
		onPamMessage: {
			if (responseRequired) {
				respond(guard.typed)
				guard.typed = ""
			}
		}
		onCompleted: result => {
			if (result === PamResult.Success) {
				guard.checking = false
				guard.finish("passed")
			} else {
				guard.wrong()
			}
		}
		onError: guard.wrong()
	}

	// Срок меню и мигание места ввода.
	Timer {
		interval: 50
		running: guard.authOpen
		repeat: true
		onTriggered: {
			guard.now = Date.now()
			if (guard.typing && guard.now >= guard.authDeadline)
				guard.finish("timeout")
		}
	}

	Process {
		id: logout
		command: ["/usr/bin/powermenu", "--logout"]
		running: false
	}

	// Срок и мигание: четверть секунды горит, четверть — нет.
	Timer {
		interval: 250
		running: guard.waiting
		repeat: true
		onTriggered: {
			guard.blinkOn = !guard.blinkOn
			if (Date.now() >= guard.deadline)
				guard.fail()
		}
	}

	Timer {
		interval: 1000
		running: true
		repeat: true
		triggeredOnStart: true
		onTriggered: guard.save()
	}

	// Невидимое окно в точку: держит клавиатуру, пока охрана взведена, а
	// меню ещё не открыто. Сочетания sway при этом не работают (проверено),
	// поэтому win+q ловит само окно — по месту клавиши Q, на любой раскладке.
	PanelWindow {
		visible: guard.armed && !guard.authOpen
		color: "transparent"
		implicitWidth: 1
		implicitHeight: 1
		anchors { top: true; left: true }
		exclusionMode: ExclusionMode.Ignore
		WlrLayershell.layer: WlrLayer.Overlay
		WlrLayershell.keyboardFocus: WlrKeyboardFocus.Exclusive
		WlrLayershell.namespace: "magicos-neugier-guard-grab"
		mask: Region {} // мышь — насквозь

		Item {
			anchors.fill: parent
			focus: true
			Keys.onPressed: e => {
				e.accepted = true // набранное — никуда, кроме win+q
				const q = e.nativeScanCode === guard.keyQ || e.key === Qt.Key_Q || e.key === 0x419 // 0x419 — «й»
				if ((e.modifiers & Qt.MetaModifier) && q) {
					console.info("win+q (guard window)")
					guard.auth()
				}
			}
		}
	}

	// Меню авторизации: прозрачное окно на каждом экране ловит мышь, на
	// экране с фокусом — ещё клавиатуру и сочетания sway, и на нём меню.
	Variants {
		model: Quickshell.screens

		PanelWindow {
			id: authWin
			required property var modelData
			readonly property bool main: modelData === guard.menuScreen
			screen: modelData
			visible: guard.authOpen
			color: "transparent"
			anchors { top: true; bottom: true; left: true; right: true }
			exclusionMode: ExclusionMode.Ignore
			WlrLayershell.layer: WlrLayer.Overlay
			WlrLayershell.keyboardFocus: main ? WlrKeyboardFocus.Exclusive : WlrKeyboardFocus.None
			WlrLayershell.namespace: "magicos-neugier-guard-auth"

			ShortcutInhibitor { window: authWin; enabled: guard.authOpen && authWin.main }

			Item {
				anchors.fill: parent
				focus: true
				Keys.onPressed: e => guard.key(e)

				GuardMenu {
					visible: authWin.main
					anchors.centerIn: parent
					fraction: (guard.authDeadline - guard.now) / (guard.authFor * 1000)
					secondsLeft: Math.max(Math.ceil((guard.authDeadline - guard.now) / 1000), 0)
					phase: guard.phase
					count: guard.typed.length
					layout: guard.layoutShort(guard.layoutName)
					layoutOk: guard.layoutIndex === 0
					caps: guard.caps
					triesLeft: guard.triesLeft
					tries: guard.tries
					away: Math.round((guard.now - guard.armedAt) / 60000 + guard.armAfter / 60)
					now: guard.now
					picked: guard.picked
				}
			}
		}
	}

	// Рамка на каждом экране: взведена — ровная, окно ожидания — мигает.
	Variants {
		model: Quickshell.screens

		PanelWindow {
			required property var modelData
			screen: modelData
			visible: guard.armed && !guard.silent && (!guard.waiting || guard.blinkOn)
			color: "transparent"
			anchors { top: true; bottom: true; left: true; right: true }
			exclusionMode: ExclusionMode.Ignore
			WlrLayershell.layer: WlrLayer.Overlay // поверх всего, и полноэкранного тоже
			WlrLayershell.keyboardFocus: WlrKeyboardFocus.None
			WlrLayershell.namespace: "magicos-neugier-guard"
			mask: Region {} // мышь — насквозь

			Rectangle {
				anchors.fill: parent
				color: "transparent"
				border.color: Theme.alert
				// Толщина — как у рамок eye-saver и sleep-saver.
				border.width: Math.max(3, Math.round(Math.min(width, height) / 270))
			}
		}
	}

	// --- Состояние для intrusive. ---

	FileView {
		id: stateFile
		path: Quickshell.env("XDG_RUNTIME_DIR") + "/magicos-neugier-guard.json"
		printErrors: false
		atomicWrites: true
	}

	function save() {
		stateFile.setText(JSON.stringify({
			at: Date.now(),
			enabled: enabled,
			armed: armed,
			waiting: waiting,
			auth: authOpen,
			deadline: authOpen ? authDeadline : deadline
		}))
	}
}
