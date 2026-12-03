// sleep-saver — пора спать (утилита intrusive, вторая вкладка).
//
// Время отхода ко сну (bed time) — общее с clock: его хранит clockd
// (Intrusive.bed). Ввод проходит сквозь рамки.
//
//   - За first warning до него — первое предупреждение: фиолетовая рамка
//     по краям всех экранов, под полноэкранными окнами: сидеть и смотреть
//     фильм можно, работать — нет. Действия ещё не требуется.
//   - В bed time — второе предупреждение: та же рамка, но поверх
//     полноэкранных окон, и sleep-saver требует действия («go to sleep»).
//
// Обе — до подъёма (Intrusive.wake).
//
// Night light — ужелтение экрана, его делает wlsunset (протокол гаммы
// Wayland): от start до full температура плавно опускается до temp, к day
// плавно возвращается к обычной (за то же время, что и вечером). start и
// full отсчитываются от времени отхода ко сну, day — время суток.
//
// Предпросмотр температуры: пока в intrusive правят температуру night
// light, экран сразу показывает её. Температуру держит сам intrusive
// (меняет гамму на месте, без мигания), а здесь на это время только
// останавливается wlsunset: гамму экрана держит один клиент. intrusive раз
// в секунду пишет $XDG_RUNTIME_DIR/magicos-night-preview.json; запись
// старше 3 секунд (intrusive закрыли или он упал) не считается — wlsunset
// запускается снова.
//
// Forced powermenu — с bed time + powermenuAt (может быть и до bed time)
// до подъёма: принудительное меню powermenu (powermenu --forced) в окне
// kitty panel — поверх всех окон, даже полноэкранных, в левом верхнем
// углу экрана. Клавиатура — у того окна, по которому щёлкнули. В меню
// только logout, reboot и poweroff, сразу. Меню закрыли (q, Esc) — оно
// само ставит выход через 5 минут, а здесь открывается снова, с отсчётом;
// после второго закрытия больше не открывается, таймер идёт дальше. Что
// закрыли, а не упало, видно по отметке powermenu —
// $XDG_RUNTIME_DIR/magicos-forced-powermenu.json ({"closed": мс}): код
// выхода kitty не передаёт. Упало или убили — открывается снова через
// пару секунд. Размер окна — как у обычного окна powermenu (служба
// magicos-powermenu): это проверяет TestForcedPanelSize.
//
// Cancel logout выключен (lockLogout) — меню запускается с --locked:
// таймер выхода после закрытия не отменить (RefuseManualStop у systemd).
//
// Idle logout — меню появилось, а за ПК никого: простой дольше after —
// выход (powermenu --logout). Простой считается с появления меню (монитор
// простоя включается вместе с ним), видео его не накапливает.
//
// Состояние для intrusive — $XDG_RUNTIME_DIR/magicos-sleep-saver.json, раз
// в секунду.
import QtQuick
import Quickshell
import Quickshell.Io
import Quickshell.Wayland

Scope {
	id: sleep

	// --- Настройки (секунды; как defaults() в cmd/intrusive). ---

	readonly property var ss: Intrusive.sleepSaver
	readonly property var nl: ss.nightLight || ({})
	readonly property bool enabled: ss.enabled === true // по умолчанию выключен
	readonly property int warnBefore: ss.warnBefore > 0 ? ss.warnBefore : 30 * 60
	readonly property int powermenuAt: ss.powermenuAt !== undefined ? ss.powermenuAt : 5 * 60 // от отхода ко сну
	readonly property bool lockLogout: ss.lockLogout === true

	// guarded — охрана neugier-guard взведена: forced powermenu не
	// показывается, только после снятия; idle logout работает (задаёт
	// shell.qml).
	property bool guarded: false
	onGuardedChanged: syncMenu()
	readonly property var il: ss.idleLogout || ({})
	readonly property bool idleLogout: enabled && il.enabled !== false // по умолчанию включён
	readonly property int idleAfter: il.after > 0 ? il.after : 10 * 60

	readonly property bool nightOn: enabled && nl.enabled !== false // по умолчанию включён
	readonly property int temp: nl.temp > 0 ? nl.temp : 3500
	readonly property int nightStart: nl.start !== undefined ? nl.start : -40 * 60 // от отхода ко сну
	readonly property int nightFull: nl.full !== undefined ? nl.full : -20 * 60
	readonly property int nightDay: nl.day !== undefined ? nl.day : 6 * 60 // минуты от полуночи

	// Обычная температура экрана — у wlsunset по умолчанию.
	readonly property int dayTemp: 6500

	// --- Первое предупреждение. ---

	property bool warning: false // первое предупреждение (и второе тоже)
	property bool alarm: false   // второе: настал bed time

	// mod — остаток от деления на сутки (в минутах), всегда неотрицательный.
	function mod(m) { return ((m % 1440) + 1440) % 1440 }

	// within — момент t внутри отрезка суток [from, to) (минуты от полуночи;
	// отрезок может переходить через полночь).
	function within(t, from, to) { return mod(t - from) < mod(to - from) }

	function step() {
		const d = new Date()
		const t = d.getHours() * 60 + d.getMinutes() + d.getSeconds() / 60
		warning = enabled && within(t, Intrusive.bed - warnBefore / 60, Intrusive.wake)
		alarm = enabled && within(t, Intrusive.bed, Intrusive.wake)
		forced = enabled && within(t, Intrusive.bed + powermenuAt / 60, Intrusive.wake)
		syncMenu()
		readPreview()
		save()
	}

	Timer {
		interval: 1000
		running: true
		repeat: true
		triggeredOnStart: true
		onTriggered: sleep.step()
	}

	// Рамка на экране: над обычными окнами, а со вторым предупреждением
	// (over) — и над полноэкранными.
	component Frame: PanelWindow {
		required property var modelData
		property bool over: false
		screen: modelData
		color: "transparent"
		anchors { top: true; bottom: true; left: true; right: true }
		exclusionMode: ExclusionMode.Ignore
		WlrLayershell.layer: over ? WlrLayer.Overlay : WlrLayer.Top // Top — под полноэкранными окнами
		WlrLayershell.keyboardFocus: WlrKeyboardFocus.None
		WlrLayershell.namespace: "magicos-sleep-saver"
		mask: Region {} // мышь — насквозь

		Rectangle {
			anchors.fill: parent
			color: "transparent"
			border.color: Theme.busy
			// Толщина — от экрана: 4 точки на 1080p, не меньше 3 (как у eye-saver).
			border.width: Math.max(3, Math.round(Math.min(width, height) / 270))
		}
	}

	Variants {
		model: Quickshell.screens
		Frame { visible: sleep.warning && !sleep.alarm }
	}
	Variants {
		model: Quickshell.screens
		Frame { over: true; visible: sleep.alarm }
	}

	// --- Forced powermenu. ---

	property bool forced: false // время принудительного меню
	property int closes: 0      // сколько раз меню закрыли сегодня
	property real launchedAt: 0 // когда открыли меню, мс
	property real notBefore: 0  // упало — открыть снова не раньше, мс

	// Монитор в фокусе: kitty panel выбирает монитор только при создании,
	// поэтому имя берём у sway и при смене монитора открываем меню заново.
	property string focusOut: ""
	property bool moving: false // меню перезапускается на другой монитор

	Process {
		id: focusProc
		command: ["swaymsg", "-r", "-t", "get_outputs"]
		stdout: StdioCollector {
			onStreamFinished: {
				try {
					const f = JSON.parse(text).find(o => o.focused)
					if (f && f.name !== sleep.focusOut) {
						sleep.focusOut = f.name
						if (menu.running) {
							sleep.moving = true
							menu.running = false
						}
					}
				} catch (e) {
				}
			}
		}
	}

	function syncMenu() {
		if (forced && !focusProc.running)
			focusProc.running = true
		if (!forced) {
			closes = 0
			menu.running = false
		} else if (guarded) {
			menu.running = false // убрали мы, а не закрыли: закрытием не считается
		} else if (closes < 2 && !menu.running && focusOut !== "" && Date.now() >= notBefore) {
			launchedAt = Date.now()
			menu.running = true
		}
	}

	Process {
		id: menu
		command: ["kitten", "panel", "--class", "magicos-powermenu-forced"]
			.concat(sleep.focusOut !== "" ? ["--output-name", sleep.focusOut] : [])
			.concat(["--edge", "none", "--layer", "overlay", "--exclusive-zone", "0",
			"--focus-policy", "on-demand", "--columns", "81", "--lines", "21",
			"/usr/bin/powermenu", "--forced"]).concat(sleep.lockLogout ? ["--locked"] : [])
		running: false
		onExited: {
			if (sleep.moving) {
				sleep.moving = false
				sleep.syncMenu()
				return
			}
			let p = null
			try {
				markFile.reload()
				p = JSON.parse(markFile.text())
			} catch (e) {
			}
			if (p && p.closed >= sleep.launchedAt)
				sleep.closes++ // закрыли сами
			else if (!sleep.guarded)
				sleep.notBefore = Date.now() + 2000 // упало: не открывать в цикле
			sleep.syncMenu()
		}
	}

	// Автовыход по простою: монитор включается вместе с меню, поэтому
	// простой считается с его появления.
	IdleWatch {
		enabled: sleep.forced && sleep.idleLogout
		timeout: sleep.idleAfter
		respectInhibitors: true // видео не даёт гаснуть экрану — значит, смотрят
		onIsIdleChanged: if (isIdle) logout.running = true
	}

	Process {
		id: logout
		command: ["/usr/bin/powermenu", "--logout"]
		running: false
	}

	FileView {
		id: markFile
		path: Quickshell.env("XDG_RUNTIME_DIR") + "/magicos-forced-powermenu.json"
		blockAllReads: true // отметку читаем сразу после выхода меню
		printErrors: false
	}

	// --- Night light: wlsunset. ---

	// hhmm — минуты от полуночи как «21:30».
	function hhmm(m) {
		m = Math.round(mod(m))
		return String(Math.floor(m / 60) % 24).padStart(2, "0") + ":" + String(m % 60).padStart(2, "0")
	}

	// Вечером: с start (sunset у wlsunset) за duration до full. Утром — за
	// тот же duration до day (sunrise).
	readonly property int duration: Math.max(mod((nightFull - nightStart) / 60) * 60, 60)
	readonly property var nightCommand: ["wlsunset",
		"-t", String(Math.min(temp, dayTemp - 100)), "-T", String(dayTemp),
		"-s", hhmm(Intrusive.bed + nightStart / 60), "-S", hhmm(nightDay),
		"-d", String(duration)]

	// --- Предпросмотр температуры. ---

	property int previewTemp: 0 // 0 — предпросмотра нет

	FileView {
		id: previewFile
		path: Quickshell.env("XDG_RUNTIME_DIR") + "/magicos-night-preview.json"
		watchChanges: true
		printErrors: false
		onFileChanged: { reload(); sleep.readPreview() }
		onLoaded: sleep.readPreview()
		onLoadFailed: sleep.previewTemp = 0
	}

	function readPreview() {
		let p = null
		try {
			p = JSON.parse(previewFile.text())
		} catch (e) {
		}
		const fresh = p && p.temp >= 1000 && Date.now() - (p.at || 0) < 3000
		previewTemp = fresh ? p.temp : 0
	}

	// Ключ команды: изменился — wlsunset перезапускается с новыми временем
	// и температурой; "" — остановлен (выключено или идёт предпросмотр).
	readonly property string nightKey: previewTemp > 0 || !nightOn ? "" : nightCommand.join(" ")
	onNightKeyChanged: restartNight()

	function restartNight() {
		sunset.running = false
		if (nightKey !== "")
			nightStartTimer.restart() // дать прежнему выйти
	}

	Process {
		id: sunset
		command: sleep.nightCommand
		running: false
	}

	Timer {
		id: nightStartTimer
		interval: 300
		onTriggered: sunset.running = sleep.nightKey !== ""
	}

	Component.onCompleted: restartNight()

	// --- Состояние для intrusive. ---

	FileView {
		id: stateFile
		path: Quickshell.env("XDG_RUNTIME_DIR") + "/magicos-sleep-saver.json"
		printErrors: false
		atomicWrites: true
	}

	function save() {
		stateFile.setText(JSON.stringify({
			at: Date.now(),
			enabled: enabled,
			warning: warning,
			alarm: alarm,
			forced: forced,
			menuCloses: closes,
			night: nightOn,
			nightRunning: sunset.running
		}))
	}
}
