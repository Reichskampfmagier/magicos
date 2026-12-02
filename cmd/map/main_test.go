package main

import (
	"os"
	"testing"
)

// Тесты не ходят в сеть, не пишут в настоящий кеш и не читают настоящий
// файл региона: тайлы — с закрытого адреса и без диска, региона нет.
func TestMain(m *testing.M) {
	newStore = func(settings) *tileStore { return newTileStore("http://127.0.0.1:1/{z}/{x}/{y}.png", "") }
	newRegions = func(settings) *vecSet { return &vecSet{} } // без скачанных областей
	os.Exit(m.Run())
}
