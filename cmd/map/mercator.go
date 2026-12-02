package main

import "math"

// Проекция Web Mercator — та же, что у тайлов OSM. Мир на зуме z —
// квадрат TileSize·2^z пикселей: x растёт на восток от долготы −180°,
// y — на юг от широты MaxLat. Полюсов нет: широты дальше ±MaxLat в
// квадрат не попадают.

const (
	TileSize = 256           // сторона тайла в пикселях
	MaxLat   = 85.0511287798 // широта края квадрата мира
	MinZoom  = 2
	MaxZoom  = 19 // самый крупный зум тайлов OSM
)

// view — что видно на карте: центр (прицел) и зум.
type view struct {
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
	Zoom int     `json:"zoom"`
}

// worldSize — сторона мира в пикселях на зуме z.
func worldSize(z int) float64 { return TileSize * math.Exp2(float64(z)) }

// project — точка lat, lon в пикселях мира на зуме z.
func project(lat, lon float64, z int) (x, y float64) {
	lat = clampLat(lat)
	s := worldSize(z)
	x = (lon + 180) / 360 * s
	phi := lat * math.Pi / 180
	y = (1 - math.Log(math.Tan(phi)+1/math.Cos(phi))/math.Pi) / 2 * s
	return x, y
}

// unproject — пиксель мира на зуме z в широту и долготу.
func unproject(x, y float64, z int) (lat, lon float64) {
	s := worldSize(z)
	lon = wrapLon(x/s*360 - 180)
	n := math.Pi * (1 - 2*y/s)
	lat = clampLat(math.Atan(math.Sinh(n)) * 180 / math.Pi)
	return lat, lon
}

// clampLat — широта в пределах квадрата мира.
func clampLat(lat float64) float64 { return max(-MaxLat, min(MaxLat, lat)) }

// wrapLon — долгота в [−180, 180): за линией перемены дат — с другой стороны.
func wrapLon(lon float64) float64 {
	lon = math.Mod(lon+180, 360)
	if lon < 0 {
		lon += 360
	}
	return lon - 180
}

// pan — вид, сдвинутый на dx, dy пикселей экрана (вправо и вниз).
func (v view) pan(dx, dy float64) view {
	x, y := project(v.Lat, v.Lon, v.Zoom)
	v.Lat, v.Lon = unproject(x+dx, y+dy, v.Zoom)
	return v
}

// zoomAt — вид с зумом z, при котором точка экрана в dx, dy пикселях от
// центра остаётся на месте (клавиши + и − — прицел, dx = dy = 0).
func (v view) zoomAt(z int, dx, dy float64) view {
	z = max(MinZoom, min(MaxZoom, z))
	if z == v.Zoom {
		return v
	}
	// Точка под указателем — на новом зуме, потом центр от неё обратно.
	x, y := project(v.Lat, v.Lon, v.Zoom)
	plat, plon := unproject(x+dx, y+dy, v.Zoom)
	px, py := project(plat, plon, z)
	v.Zoom = z
	v.Lat, v.Lon = unproject(px-dx, py-dy, z)
	return v
}

// metersPerPixel — сколько метров в пикселе на широте lat и зуме z.
func metersPerPixel(lat float64, z int) float64 {
	const earth = 2 * math.Pi * 6378137 // длина экватора в Web Mercator, м
	return earth * math.Cos(clampLat(lat)*math.Pi/180) / worldSize(z)
}

// tileBox — тайл в градусах: долготы и широты краёв.
func tileBox(z, x, y int) (lon0, lat0, lon1, lat1 float64) {
	n := float64(int(1) << z)
	lon0, lon1 = float64(x)/n*360-180, float64(x+1)/n*360-180
	lat := func(ty float64) float64 { return math.Atan(math.Sinh(math.Pi*(1-2*ty/n))) * 180 / math.Pi }
	return lon0, lat(float64(y + 1)), lon1, lat(float64(y))
}
