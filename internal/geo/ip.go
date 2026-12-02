package geo

import (
	"net/netip"

	"github.com/oschwald/maxminddb-golang/v2"
)

// DBPath — база «IP → страна» DB-IP Lite (CC BY 4.0, https://db-ip.com).
// Её держит пакет magicos: скачивает и обновляет geoip-update по таймеру.
const DBPath = "/var/lib/magicos-geoip/country.mmdb"

// DB — открытая база стран.
type DB struct{ r *maxminddb.Reader }

// Open — открыть базу. Нет базы — ошибка: карта тогда без страны сервера.
func Open(path string) (*DB, error) {
	r, err := maxminddb.Open(path)
	if err != nil {
		return nil, err
	}
	return &DB{r}, nil
}

// Country — страна адреса: код ISO 3166 («NL»); "" — не знаем.
func (d *DB) Country(addr netip.Addr) string {
	var rec struct {
		Country struct {
			ISOCode string `maxminddb:"iso_code"`
		} `maxminddb:"country"`
	}
	if err := d.r.Lookup(addr.Unmap()).Decode(&rec); err != nil {
		return ""
	}
	return rec.Country.ISOCode
}

// Close — закрыть базу.
func (d *DB) Close() error { return d.r.Close() }
