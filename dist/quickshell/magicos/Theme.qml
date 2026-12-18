// Палитра MagicOS для графического слоя. Файл сделан из internal/theme
// (theme.QML) — не править руками: MAGICOS_UPDATE=1 go test ./internal/theme
pragma Singleton

import QtQuick
import Quickshell

Singleton {
	readonly property color bg: "#000000"
	readonly property color line: "#6E6E6E"
	readonly property color notice: "#5C9DFF"
	readonly property color sortKey: "#F2A65A"
	readonly property color selBg: "#FFFFFF"
	readonly property color selFg: "#000000"
	readonly property color gray0: "#4A4A4A"
	readonly property color gray1: "#6E6E6E"
	readonly property color gray2: "#9A9A9A"
	readonly property color gray3: "#D0D0D0"

	// Глифы и ритм мигания: то, что сейчас вводится, гаснет на blinkOff раз в blinkPeriod (мс).
	readonly property string glyphActive: "●"
	readonly property string glyphInactive: "○"
	readonly property string glyphBusy: "◉"
	readonly property string glyphOff: "×"
	readonly property string glyphProgress: "◌"
	readonly property string glyphError: "!"
	readonly property string glyphCaret: "▏"
	readonly property string glyphCheck: "▲"
	readonly property string glyphSecret: "*"
	readonly property int blinkPeriod: 1000
	readonly property int blinkOff: 200
	readonly property int alertHalf: 250
	readonly property int progressHalf: 500

	// Оттенки рисованных значков: тёмные детали — цвет, доведённый от чёрного
	// на iconDark; светлый контур — цвет, смешанный с белым на iconLight.
	readonly property real iconDark: 0.78
	readonly property real iconLight: 0.5

	// Размер текста — как в терминале: у kitty по умолчанию 11 пунктов.
	readonly property real fontPoint: 11

	// Цвет состояния, фон кнопки (ButtonAmount), выбранной кнопки (ButtonAmountOn) и чипа (Tint).
	readonly property color inactive: "#6E6E6E"
	readonly property color inactiveBg: "#141414"
	readonly property color inactiveBgOn: "#292929"
	readonly property color inactiveTint: "#0C0C0C"
	readonly property color active: "#7FD18B"
	readonly property color activeBg: "#0C140D"
	readonly property color activeBgOn: "#19291B"
	readonly property color activeTint: "#070C08"
	readonly property color busy: "#B48EFF"
	readonly property color busyBg: "#120E19"
	readonly property color busyBgOn: "#241C33"
	readonly property color busyTint: "#0A080F"
	readonly property color progress: "#F2A65A"
	readonly property color progressBg: "#181009"
	readonly property color progressBgOn: "#302112"
	readonly property color progressTint: "#0E0905"
	readonly property color error: "#FF7F6E"
	readonly property color errorBg: "#190C0B"
	readonly property color errorBgOn: "#331916"
	readonly property color errorTint: "#0F0706"
	readonly property color paused: "#F2A65A"
	readonly property color pausedBg: "#181009"
	readonly property color pausedBgOn: "#302112"
	readonly property color pausedTint: "#0E0905"
	readonly property color alert: "#FF4D5E"
	readonly property color alertBg: "#190709"
	readonly property color alertBgOn: "#330F12"
	readonly property color alertTint: "#0F0405"
	readonly property color seen: "#FF4D5E"
	readonly property color seenBg: "#190709"
	readonly property color seenBgOn: "#330F12"
	readonly property color seenTint: "#0F0405"
	readonly property color off: "#FF4D5E"
	readonly property color offBg: "#190709"
	readonly property color offBgOn: "#330F12"
	readonly property color offTint: "#0F0405"
}
