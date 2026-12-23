package theme

import (
	"time"

	"image/color"
)

// Мигание — резкое, без плавных переходов: цвет либо горит, либо погас.
// Это перерисовка по таймеру, а не атрибут терминала. Фаза считается от
// часов, поэтому всё мигающее во всех окнах мигает в такт. Исключение —
// выбранное поле ввода: его ритм начинается с момента выбора (см. Blink).
const (
	// AlertHalf — «требует внимания»: столько горит, потом столько же
	// погашено. В фазе горения ещё и фон под строкой ярче (TintAmountStrong).
	AlertHalf = 250 * time.Millisecond

	// ProgressHalf — «идёт процесс»: так же, но спокойнее.
	ProgressHalf = 500 * time.Millisecond

	// SlowHalf — спокойное мигание (SlowBlink): идёт то, что не требует
	// внимания, например секундомер.
	SlowHalf = 500 * time.Millisecond

	// BlinkPeriod и BlinkOff — у того, что сейчас вводится: сразу после
	// выбора поля гаснет на короткое BlinkOff (видно, куда перешёл ввод),
	// потом так же раз в BlinkPeriod, остальное время горит.
	BlinkPeriod = time.Second
	BlinkOff    = 200 * time.Millisecond

	// PulseFrame — шаг перерисовки мигания. Все длительности выше должны
	// делиться на него без остатка: кадры идут по часам (tea.Every), и
	// тогда переключение попадает ровно в кадр.
	PulseFrame = 50 * time.Millisecond
)

// phase — сколько прошло от начала текущего периода в момент now.
func phase(now time.Time, period time.Duration) time.Duration {
	return time.Duration(now.UnixMilli()%period.Milliseconds()) * time.Millisecond
}

// flashOn — горит ли мигание с половиной периода half в момент now.
func flashOn(now time.Time, half time.Duration) bool { return phase(now, 2*half) < half }

// blinkOn — горит ли вводимое в момент now. Ритм идёт от момента выбора
// поля (picked): сразу гаснет на BlinkOff, потом раз в BlinkPeriod снова.
// Так гашение при выборе не сливается с очередным в двойное. Без picked
// (нулевое) — от часов, в начале каждой секунды.
func blinkOn(now, picked time.Time) bool {
	if picked.IsZero() {
		return phase(now, BlinkPeriod) >= BlinkOff
	}
	since := now.Sub(picked)
	if since < 0 {
		return false // кадр ещё старый, а поле уже выбрано
	}
	return since%BlinkPeriod >= BlinkOff
}

// ProgressOn — горит ли сейчас мигание «идёт процесс» (как Progress в
// Pulse): для картинок, где оранжевое рисуется не стилем.
func ProgressOn(now time.Time) bool { return flashOn(now, ProgressHalf) }

// BlinkOn — горит ли сейчас поле ввода, выбранное в момент picked (то
// же мигание, что у Blink, — для полей, которые гаснут иначе, чем серым).
func BlinkOn(now, picked time.Time) bool { return blinkOn(now, picked) }

// Pulse возвращает стили, в которых мигающие состояния — оранжевый (идёт
// процесс) и красный (требует внимания) — в момент now либо горят своим
// цветом, либо погашены до тусклого серого. У «внимания» в фазе горения
// фон под строкой ярче.
func (s Styles) Pulse(now time.Time) Styles {
	if !flashOn(now, ProgressHalf) {
		s.Progress = s.Gray[0]
	}
	if flashOn(now, AlertHalf) {
		s.Tint[Alert] = s.Strong[Alert]
	} else {
		s.Alert = s.Gray[0]
		s.ButtonBgOn[Alert] = s.ButtonBg[Alert] // кнопка гаснет вместе со строкой
	}
	return s
}

// SlowBlink — цвет c, спокойно мигающий: SlowHalf горит, SlowHalf
// погашен до тёмного оттенка того же цвета (Shade), а не до серого. Для
// того, что идёт и не требует внимания.
func (s Styles) SlowBlink(now time.Time, c color.Color) color.Color {
	if flashOn(now, SlowHalf) {
		return c
	}
	return s.Shade(c)
}

// Blink — серый для того, что сейчас вводится (блок цифр на табло, место
// ввода в поле): ярко горит и коротко гаснет — сразу при выборе поля
// (picked — когда его выбрали) и дальше раз в секунду от этого момента.
// Это не состояние, поэтому не цвет, а яркость.
func (s Styles) Blink(now, picked time.Time) color.Color {
	if blinkOn(now, picked) {
		return s.Gray[3]
	}
	return s.Gray[0]
}

// AppearDim — сколько только что появившийся знак тусклый; потом горит.
const AppearDim = 400 * time.Millisecond

// Appeared — загорелся ли в момент now знак, появившийся в момент since.
func Appeared(now, since time.Time) bool { return now.Sub(since) >= AppearDim }
