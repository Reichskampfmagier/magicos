// Подпись раскладки: «● Ru». Пока открыто круговое меню — выбираемая
// раскладка, после закрытия — ещё linger мс та, что вышла. ● — эта
// раскладка включена (или будет, если отпустить), ○ — нет.
//
// Где подпись:
//   - прямо в поле ввода, если в layouttool включено in-field hint и в поле
//     работает ввод Wayland: её ставит туда помощник layouttool --indicator
//     (метод ввода; quickshell им быть не умеет), подчёркнутым текстом на
//     месте курсора. Помощника запускает этот файл, пока настройка включена;
//   - если in-field hint выключено — у нижнего левого угла окна в фокусе:
//     отдельное маленькое окно-слой, клавиатуру не берёт, мышь пропускает.
import QtQuick
import Quickshell
import Quickshell.Io
import Quickshell.Wayland

Scope {
	id: ind

	property string label: ""
	property bool on: false     // раскладка включена — зелёный ●
	property bool shown: false  // меню открыто
	property real labelPx: 16
	required property FocusedWindow target

	// Linger — сколько подпись висит после закрытия меню.
	readonly property int linger: 500

	// show и hide зовёт меню; hide оставляет подпись ещё на linger.
	function show() {
		lingerTimer.stop()
		shown = true
	}
	function hide() {
		lingerTimer.restart()
	}

	Timer {
		id: lingerTimer
		interval: ind.linger
		onTriggered: ind.shown = false
	}

	// Экран, на котором окно в фокусе.
	readonly property var targetScreen: Quickshell.screens.find(s => target.x >= s.x && target.x < s.x + s.width
		&& target.y >= s.y && target.y < s.y + s.height) || null

	// --- Подпись в поле: помощник layouttool --indicator. ---

	// infield — настройка из layouttool (файл layout-infield: on/off).
	readonly property bool infield: setting.loaded && setting.text().trim() === "on"
	property bool fieldActive: false // помощник: в фокусе поле с вводом Wayland

	FileView {
		id: setting
		path: Quickshell.env("HOME") + "/.config/magicos/layout-infield"
		watchChanges: true
		printErrors: false // файла нет — значит, выключено
		onFileChanged: reload()
	}

	Process {
		id: helper
		command: [Quickshell.env("MAGICOS_LAYOUTTOOL") || "layouttool", "--indicator"]
		running: false
	}
	// Включили — запустить, выключили — остановить: место метода ввода
	// освобождается для fcitx и ibus. Сам помощник не перезапускается:
	// если он вышел (например, метод ввода уже занят), подпись — у окна.
	onInfieldChanged: {
		if (!infield && helperSocket.connected) {
			// Выйти — тому помощнику, что работает, даже если запускал его
			// прежний quickshell: место метода ввода свободно.
			helperSocket.write("quit\n")
			helperSocket.flush()
			helperSocket.connected = false
		}
		helper.running = infield
	}
	Component.onCompleted: helper.running = infield

	Socket {
		id: helperSocket
		path: Quickshell.env("XDG_RUNTIME_DIR") + "/magicos-layout-indicator.sock"
		parser: SplitParser {
			onRead: line => {
				const f = line.split(" ")
				if (f[0] === "active")
					ind.fieldActive = f[1] === "1"
				else if (f[0] === "key")
					ind.key(Number(f[1]), f[2] === "1")
				else if (f[0] === "mods")
					ind.mods(Number(f[1]))
			}
		}
		onConnectedChanged: if (!connected) ind.fieldActive = false
	}
	// Помощник слушает сокет не сразу после запуска, а мог быть запущен и
	// раньше (прежним quickshell, тогда новый сразу выходит) — поэтому
	// подключаемся, пока настройка включена, кто бы его ни запустил; нет
	// ни одного — запускаем снова.
	Timer {
		interval: 300
		repeat: true
		running: ind.infield && !helperSocket.connected
		triggeredOnStart: true
		onTriggered: {
			if (!helper.running)
				helper.running = true // некому ответить — запустить (вышел, упал)
			helperSocket.connected = true
		}
	}

	// --- Клавиатура через помощника, пока открыто меню. ---
	// Тогда поле остаётся в фокусе и подпись в нём меняется вслед за выбором.

	// canGrab — можно: подпись в поле включена и поле с вводом Wayland в фокусе.
	readonly property bool canGrab: infield && helperSocket.connected && fieldActive
	signal key(int code, bool pressed) // код evdev
	signal mods(int depressed)         // маска модификаторов xkb

	function grab() { command("grab") }
	function ungrab() { command("ungrab") }
	function command(c) {
		if (!helperSocket.connected)
			return
		helperSocket.write(c + "\n")
		helperSocket.flush()
	}

	// send — что сейчас должно стоять в поле.
	function send() {
		if (!helperSocket.connected)
			return
		helperSocket.write(shown && label !== "" ? "show " + label + " " + (on ? "1" : "0") + "\n" : "hide\n")
		helperSocket.flush()
	}
	onShownChanged: send()
	onLabelChanged: send()
	onOnChanged: send()

	PanelWindow {
		id: win
		// Подпись в поле включена — прямоугольника нет совсем: пока меню
		// открыто, клавиатура у меню, и поле на это время «не в фокусе».
		visible: ind.shown && !ind.infield && ind.target.valid && ind.targetScreen !== null
		color: "transparent"
		exclusionMode: ExclusionMode.Ignore
		WlrLayershell.layer: WlrLayer.Overlay
		WlrLayershell.keyboardFocus: WlrKeyboardFocus.None
		WlrLayershell.namespace: "magicos-layout-indicator"
		mask: Region {} // мышь — насквозь

		screen: ind.targetScreen

		// У нижнего левого угла окна в фокусе, внутри него.
		readonly property real gap: ind.labelPx * 0.5
		anchors { top: true; left: true }
		margins {
			left: screen ? ind.target.x - screen.x + gap : 0
			top: screen ? ind.target.y - screen.y + ind.target.height - implicitHeight - gap : 0
		}
		implicitWidth: chip.width
		implicitHeight: chip.height

		Rectangle {
			id: chip
			width: row.width + ind.labelPx
			height: row.height + ind.labelPx * 0.5
			color: Theme.bg // без рамки, углы острые — как всё остальное

			Row {
				id: row
				anchors.centerIn: parent
				spacing: ind.labelPx * 0.35
				Rectangle {
					anchors.verticalCenter: parent.verticalCenter
					width: ind.labelPx * 0.6
					height: width
					radius: width / 2
					color: ind.on ? Theme.active : "transparent"
					border.color: ind.on ? Theme.active : Theme.gray3
					border.width: ind.on ? 0 : Math.max(1, ind.labelPx / 12)
				}
				Text {
					text: ind.label
					color: ind.on ? Theme.active : Theme.gray3
					font.family: "monospace"
					font.pixelSize: ind.labelPx
				}
			}
		}
	}
}
