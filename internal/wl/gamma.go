package wl

import (
	"encoding/binary"
	"errors"
	"math"

	"golang.org/x/sys/unix"
)

// Gamma — цветовая температура экранов (wlr-gamma-control-unstable-v1),
// тем же способом, что у wlsunset, и тем же расчётом цвета: температура,
// заданная здесь, выглядит так же, как у него. Меняется сразу, без мигания.
// Пока Gamma открыта, гамму держит она; Close (или выход программы)
// возвращает экраны к обычной.
//
// Гамму экрана держит только один клиент: пока работает wlsunset,
// OpenGamma вернёт ErrGammaBusy.
type Gamma struct {
	c     *conn
	ctrls []*gammaCtrl
}

type gammaCtrl struct {
	id     uint32
	size   uint32 // длина таблицы гаммы на цвет
	failed bool
}

var (
	// ErrGammaBusy — гамму экрана уже держит другой клиент (wlsunset).
	ErrGammaBusy = errors.New("gamma is held by another program")
	// ErrNoGamma — композитор не умеет менять гамму.
	ErrNoGamma = errors.New("wayland: no gamma control")
)

// OpenGamma подключается к композитору и берёт гамму всех экранов.
func OpenGamma() (*Gamma, error) {
	c, err := dial()
	if err != nil {
		return nil, err
	}
	var reg, mgr uint32
	var outputs []uint32
	reg = c.newID(func(op uint16, ms *msg) {
		if op != 0 { // global
			return
		}
		name, iface, ver := ms.uint(), ms.string(), ms.uint()
		bind := func() uint32 {
			id := c.newID(nil) // события экрана не нужны
			c.send(reg, 0, name, iface, min(ver, 1), id)
			return id
		}
		switch iface {
		case "wl_output":
			outputs = append(outputs, bind())
		case "zwlr_gamma_control_manager_v1":
			mgr = bind()
		}
	})
	c.send(1, 1, reg) // wl_display.get_registry
	if err := roundtrip(c); err != nil {
		c.c.Close()
		return nil, err
	}
	if mgr == 0 {
		c.c.Close()
		return nil, ErrNoGamma
	}
	g := &Gamma{c: c}
	for _, out := range outputs {
		gc := &gammaCtrl{}
		gc.id = c.newID(func(op uint16, ms *msg) {
			switch op {
			case 0: // gamma_size
				gc.size = ms.uint()
			case 1: // failed
				gc.failed = true
			}
		})
		c.send(mgr, 0, gc.id, out) // get_gamma_control
		g.ctrls = append(g.ctrls, gc)
	}
	if err := roundtrip(c); err != nil {
		c.c.Close()
		return nil, err
	}
	for _, gc := range g.ctrls {
		if gc.failed {
			c.c.Close()
			return nil, ErrGammaBusy
		}
	}
	return g, nil
}

// Set — температура temp (K) на всех экранах.
func (g *Gamma) Set(temp int) error {
	r, gr, b := Whitepoint(temp)
	for _, gc := range g.ctrls {
		if gc.size == 0 {
			continue
		}
		f, err := unix.MemfdCreate("magicos-gamma", unix.MFD_CLOEXEC)
		if err != nil {
			return err
		}
		if _, err := unix.Write(f, gammaTable(gc.size, r, gr, b)); err != nil {
			unix.Close(f)
			return err
		}
		unix.Seek(f, 0, 0)
		g.c.send(gc.id, 0, fd(f)) // set_gamma
		err = g.c.flush()
		unix.Close(f) // композитор получил свою копию
		if err != nil {
			return err
		}
	}
	return nil
}

// Close отдаёт гамму: экраны возвращаются к обычной.
func (g *Gamma) Close() error {
	for _, gc := range g.ctrls {
		g.c.send(gc.id, 1) // destroy
	}
	g.c.flush()
	return g.c.c.Close()
}

// gammaTable — таблица гаммы: size значений красного, зелёного, синего
// (uint16), как fill_gamma_table у wlsunset при гамме 1.
func gammaTable(size uint32, r, g, b float64) []byte {
	out := make([]byte, 0, size*3*2)
	for _, w := range []float64{r, g, b} {
		for i := range size {
			v := float64(i) / float64(size-1)
			out = binary.LittleEndian.AppendUint16(out, uint16(math.MaxUint16*(v*w)))
		}
	}
	return out
}

// Whitepoint — белый цвет при температуре temp (K) как доли красного,
// зелёного, синего (самая большая — 1). Перенесено из wlsunset 0.4
// (color_math.c, calc_whitepoint; © 2020 Kenny Levinsen, лицензия MIT):
// тёплые тусклые тона идут по линии чёрного тела, холодные яркие — по
// дневному свету, между 2500K и 4000K — плавно от одной к другой.
func Whitepoint(temp int) (r, g, b float64) {
	if temp == 6500 {
		return 1, 1, 1
	}
	var x, y float64
	switch {
	case temp >= 25000:
		x, y = illuminantD(25000)
	case temp >= 4000:
		x, y = illuminantD(temp)
	case temp >= 2500:
		x1, y1 := illuminantD(temp)
		x2, y2 := planckian(temp)
		f := (4000 - float64(temp)) / 1500
		s := (math.Cos(math.Pi*f) + 1) / 2
		x, y = x1*s+x2*(1-s), y1*s+y2*(1-s)
	default:
		x, y = planckian(max(temp, 1667))
	}
	z := 1 - x - y
	clamp := func(v float64) float64 { return min(max(v, 0), 1) }
	srgb := func(v float64) float64 {
		if v <= 0.0031308 {
			return 12.92 * v
		}
		return math.Pow(1.055*v, 1/2.2) - 0.055
	}
	r = srgb(clamp(3.2404542*x - 1.5371385*y - 0.4985314*z))
	g = srgb(clamp(-0.9692660*x + 1.8760108*y + 0.0415560*z))
	b = srgb(clamp(0.0556434*x - 0.2040259*y + 1.0572252*z))
	m := max(r, g, b)
	return r / m, g / m, b / m
}

// illuminantD — дневной свет (серия D), 2500–25000K.
func illuminantD(temp int) (x, y float64) {
	t := float64(temp)
	if temp <= 7000 {
		x = 0.244063 + 0.09911e3/t + 2.9678e6/(t*t) - 4.6070e9/(t*t*t)
	} else {
		x = 0.237040 + 0.24748e3/t + 1.9018e6/(t*t) - 2.0064e9/(t*t*t)
	}
	return x, -3*x*x + 2.870*x - 0.275
}

// planckian — линия чёрного тела, 1667–25000K.
func planckian(temp int) (x, y float64) {
	t := float64(temp)
	if temp <= 4000 {
		x = -0.2661239e9/(t*t*t) - 0.2343589e6/(t*t) + 0.8776956e3/t + 0.179910
		if temp <= 2222 {
			return x, -1.1064814*x*x*x - 1.34811020*x*x + 2.18555832*x - 0.20219683
		}
		return x, -0.9549476*x*x*x - 1.37418593*x*x + 2.09137015*x - 0.16748867
	}
	x = -3.0258469e9/(t*t*t) + 2.1070379e6/(t*t) + 0.2226347e3/t + 0.240390
	return x, 3.0817580*x*x*x - 5.87338670*x*x + 3.75112997*x - 0.37001483
}
