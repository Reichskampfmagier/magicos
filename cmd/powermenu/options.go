package main

import (
	"time"

	"magicos/internal/power"
)

// Блок выбранного действия под списком: строка action (на ней Enter
// выполняет действие) и строки параметров. Как по нему ходит курсор — см.
// key в model.go.

// field — строка блока выбранного.
type field int

const (
	fConfirm   field = iota // action: выбранное и confirm
	fWhen                   // когда: сразу, через время, к моменту
	fUpdate                 // обновить перед действием
	fOnError                // если обновление не удалось
	fAutosleep              // автосон после выхода
)

// label — подпись строки.
func (f field) label() string {
	switch f {
	case fConfirm:
		return "action:"
	case fWhen:
		return "when"
	case fUpdate:
		return "update"
	case fOnError:
		return "on error"
	case fAutosleep:
		return "autosleep"
	}
	return ""
}

// param — строка параметра (а не подтверждение).
func (f field) param() bool { return f != fConfirm }

// options — выбранное действие и его параметры.
type options struct {
	action power.Action
	inside bool // курсор в блоке (иначе — в списке)
	row    int  // выбранная строка внутри (индекс в fields)

	// Срок: сразу, через время или к моменту. Время набирается цифрами,
	// как на табло: hhmm, новая цифра встаёт справа, старшая выпадает. У
	// «через» и «в» — свои значения.
	when   power.DelayMode
	in, at int       // hhmm
	typed  bool      // в выбранное время уже вводили цифры
	picked time.Time // когда выбрали строку (её поле и шаг цепочки коротко гаснут)

	update    bool
	onErr     power.OnError
	autosleep power.Autosleep

	// forced — принудительное меню sleep-saver (--forced): только сразу,
	// перезагрузка — всегда с обновлением, при сбое обновления — только
	// продолжить.
	forced bool
}

// DefaultIn — срок «через» при открытии меню: 30 минут.
const DefaultIn = 30

// newOptions — выбор действия a; now — момент выбора (от него
// «в» — ближайший целый час), autosleep — текущее положение автосна.
// Курсор — в списке.
func newOptions(a power.Action, now time.Time, autosleep power.Autosleep) options {
	return options{
		action: a,
		in:     DefaultIn, at: (now.Hour() + 1) % 24 * 100,
		autosleep: autosleep,
	}
}

// newForced — выбор действия a в принудительном меню: сразу, у
// перезагрузки обновление включено, при сбое — продолжить.
func newForced(a power.Action, autosleep power.Autosleep) options {
	return options{action: a, autosleep: autosleep, forced: true, update: a == power.Reboot, onErr: power.GoOnError}
}

// updateFixed — обновление не выбирают: у перезагрузки в принудительном
// меню оно всегда включено.
func (o options) updateFixed() bool { return o.forced && o.action == power.Reboot }

// fields — строки меню сверху вниз.
func (o options) fields() []field {
	fs := []field{fConfirm}
	if !o.forced {
		fs = append(fs, fWhen)
	}
	if o.action.CanUpdate() {
		if !o.updateFixed() {
			fs = append(fs, fUpdate)
		}
		if o.update {
			fs = append(fs, fOnError)
		}
	}
	if o.action.CanAutosleep() {
		fs = append(fs, fAutosleep)
	}
	return fs
}

// current — выбранная строка.
func (o options) current() field { return o.fields()[o.row] }

// move — соседняя строка блока, без выхода за его границы.
func (o *options) move(d int) {
	o.row = min(max(o.row+d, 0), len(o.fields())-1)
	o.pickedNow() // шаг цепочки этой строки сразу коротко гаснет
}

func (o *options) pickedNow() { o.picked = time.Now(); o.typed = false }

// time — набранное время выбранной кнопки срока.
func (o *options) time() *int {
	if o.when == power.At {
		return &o.at
	}
	return &o.in
}

// choose — ←/→ на строке параметра: соседнее положение, без перехода по
// кругу.
func (o *options) choose(d int) {
	step := func(v, last int) int { return min(max(v+d, 0), last) }
	switch o.current() {
	case fWhen:
		o.when = power.DelayMode(step(int(o.when), int(power.At)))
		o.pickedNow()
	case fUpdate:
		o.update = d > 0
	case fOnError:
		if !o.forced { // в принудительном меню — только продолжить
			o.onErr = power.OnError(step(int(o.onErr), int(power.GoOnError)))
		}
	case fAutosleep:
		o.autosleep = power.Autosleep(step(int(o.autosleep), int(power.AutosleepAlways)))
	}
}

// digit — цифра времени. Если выбрано «now», цифры идут во «через».
// Первая цифра после выбора поля начинает время заново.
func (o *options) digit(d int) {
	if o.when == power.Now {
		o.when = power.In
		o.pickedNow()
	}
	t := o.time()
	if !o.typed {
		*t = 0
	}
	*t = (*t*10 + d) % 10000
	o.typed = true
}

// delay — срок для запроса. Набранное приводится в порядок: у «через»
// лишние минуты переходят в часы (90 минут — 1:30), всё не больше
// MaxDelay; у «в» — не больше 23:59.
func (o options) delay() power.Delay {
	switch o.when {
	case power.At:
		return power.Delay{Mode: power.At, At: min(o.at/100, 23)*60 + min(o.at%100, 59)}
	case power.In:
		d := time.Duration(o.in/100)*time.Hour + time.Duration(o.in%100)*time.Minute
		return power.Delay{Mode: power.In, In: min(d, power.MaxDelay)}
	}
	return power.Delay{Mode: power.Now}
}

// request — запрос по выбранному.
func (o options) request() power.Request {
	r := power.Request{Action: o.action, Delay: o.delay()}
	if o.action.CanUpdate() && o.update {
		r.Update, r.OnError = true, o.onErr
	}
	if o.action.CanAutosleep() {
		r.Autosleep = o.autosleep
	}
	return r
}
