package wifi

import (
	"context"
	"net"
	"net/netip"
	"time"

	tea "charm.land/bubbletea/v2"

	"magicos/internal/geo"
	"magicos/internal/theme"
)

// Карта во вкладке vpn: справа от списка, область списка вытягивается до
// её высоты. Рисует vpnmap.go, у терминала держит theme.Pics.
const (
	mapRows   = 10  // высота в строках
	mapGap    = 2   // пробелов между списком и картой
	mapAspect = 1.8 // ширина к высоте, в пикселях
	mapID     = 0xA17F00
	mapCredit = "IP data by DB-IP" // требование лицензии базы (CC BY 4.0)
)

// vpnMap — карта: где мы, где серверы, что уже у терминала.
//
// Общее для всех копий модели, как antenna.
type vpnMap struct {
	graphics bool
	cw, ch   int // размер знака в пикселях
	home     string
	where    map[string]string // сервер (Endpoint) → страна; "" — не знаем
	asking   map[string]bool   // страну сервера ищем
	pics     *theme.Pics

	// Раскрытие: при появлении карты и при каждой смене вида (viewKey).
	viewKey string    // вид, который сейчас на экране или раскрывается; "" — карта скрыта
	anim    *mapSpec  // что раскрываем; nil — не раскрываем
	start   time.Time // когда пошёл первый кадр; нулевое — кадры ещё в пути
}

func newVPNMap() *vpnMap {
	m := &vpnMap{graphics: theme.GraphicsOK(), home: geo.HomeCountry(),
		where: map[string]string{}, asking: map[string]bool{}, pics: theme.NewPics(mapID)}
	m.measure()
	return m
}

// measure узнаёт размер знака заново (шрифт могли увеличить).
func (v *vpnMap) measure() { v.cw, v.ch = theme.CellSize() }

// cols — ширина карты в знаках; 0 — картой рисовать нельзя.
func (v *vpnMap) cols() int {
	if !v.graphics || v.cw <= 0 || v.ch <= 0 {
		return 0
	}
	return min(int(float64(mapRows*v.ch)*mapAspect/float64(v.cw)+0.5), theme.PlaceholderMax)
}

// mapWhereMsg — страна сервера найдена (или нет).
type mapWhereMsg struct{ endpoint, code string }

// lookup — команда найти страну сервера; nil — уже знаем или ищем.
func (v *vpnMap) lookup(endpoint string) tea.Cmd {
	if endpoint == "" || v.asking[endpoint] {
		return nil
	}
	if _, ok := v.where[endpoint]; ok {
		return nil
	}
	v.asking[endpoint] = true
	return func() tea.Msg { return mapWhereMsg{endpoint, countryOf(endpoint)} }
}

// found — ответ lookup.
func (v *vpnMap) found(msg mapWhereMsg) {
	delete(v.asking, msg.endpoint)
	v.where[msg.endpoint] = msg.code
}

// countryOf — страна сервера «адрес:порт» или «имя:порт» по базе DB-IP;
// "" — базы нет, имя не разрешилось или адрес не знаем.
func countryOf(endpoint string) string {
	host, _, err := net.SplitHostPort(endpoint)
	if err != nil {
		host = endpoint
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil || len(addrs) == 0 {
			return ""
		}
		addr = addrs[0]
	}
	db, err := geo.Open(geo.DBPath)
	if err != nil {
		return ""
	}
	defer db.Close()
	return db.Country(addr)
}

// spec — картинка для подключения r (ok — есть такое: включено,
// включается, выключается или не включилось) в момент now.
func (v *vpnMap) spec(st theme.Styles, r vpnRow, ok bool, now time.Time) mapSpec {
	s := mapSpec{home: v.home, phase: mapOff, w: v.cols() * v.cw, h: mapRows * v.ch, ch: v.ch, theme: st}
	if !ok {
		return s
	}
	s.server = v.where[r.endpoint]
	switch state, _, word := vpnLook(r); {
	case state == theme.Active:
		s.phase = mapOn
	case state == theme.Error:
		s.phase = mapFailed
	case word == "connecting…":
		s.phase, s.lit = mapConnecting, theme.ProgressOn(now)
	case word == "disconnecting…":
		s.phase, s.lit = mapStopping, theme.ProgressOn(now)
	}
	return s
}

// step — учесть кадр: shown — карта видна, s — что на ней сейчас (spec).
// Новый вид — раскрытие заново; кадры раскрытия дошли до терминала —
// пошёл отсчёт; отсчёт кончился — дальше обычная карта.
func (v *vpnMap) step(s mapSpec, shown bool, now time.Time) {
	if !shown {
		v.viewKey, v.anim = "", nil
		v.pics.Reset() // при новом показе — не прежняя карта, а раскрытие с нуля
		return
	}
	if k := s.viewKey(); k != v.viewKey {
		s.lit = true // кадры раскрытия не мигают
		v.viewKey, v.anim, v.start = k, &s, time.Time{}
	}
	if v.anim == nil {
		return
	}
	if v.start.IsZero() {
		for i := 1; i <= mapFrames; i++ {
			if !v.pics.Sent(v.frame(i).key()) {
				return
			}
		}
		v.start = now
	}
	if now.Sub(v.start) >= mapFrames*theme.PulseFrame {
		v.anim = nil
	}
}

// frame — кадр раскрытия i.
func (v *vpnMap) frame(i int) mapSpec {
	f := *v.anim
	f.reveal = i
	return f
}

// revealing — идёт раскрытие (или его кадры в пути): нужен таймер кадров.
func (v *vpnMap) revealing() bool { return v.anim != nil }

// want — картинки, нужные сейчас: кадры раскрытия, если оно идёт, и
// обычная карта — одна или обе фазы мигания.
func (v *vpnMap) want(st theme.Styles, r vpnRow, ok bool) []theme.PicSpec {
	s := v.spec(st, r, ok, time.Time{})
	var frames []mapSpec
	if v.anim != nil {
		for i := 1; i <= mapFrames; i++ {
			frames = append(frames, v.frame(i))
		}
	}
	frames = append(frames, s)
	if s.phase == mapConnecting || s.phase == mapStopping {
		lit := s
		lit.lit = !s.lit
		frames = append(frames, lit)
	}
	out := make([]theme.PicSpec, len(frames))
	for i, f := range frames {
		out[i] = theme.PicSpec{Key: f.key(), Cols: v.cols(), Rows: mapRows, Draw: func() []byte { return encode(mapImage(f)) }}
	}
	return out
}

// mapCell — что показать в кадре: номер картинки и ширина; id 0 — ничего
// (картинки ещё нет у терминала или карта скрыта).
type mapCell struct {
	id   uint32
	cols int
}

func (v *vpnMap) view(st theme.Styles, r vpnRow, ok bool, now time.Time) mapCell {
	if v.cols() == 0 {
		return mapCell{}
	}
	if v.anim != nil {
		if v.start.IsZero() { // кадры в пути — пока прежняя карта (или пусто)
			return mapCell{v.pics.Shown(), v.cols()}
		}
		i := min(max(int(now.Sub(v.start)/theme.PulseFrame)+1, 1), mapFrames)
		return mapCell{v.pics.View(v.frame(i).key()), v.cols()}
	}
	return mapCell{v.pics.View(v.spec(st, r, ok, now).key()), v.cols()}
}
