package main

import (
	"strings"
	"testing"
)

// Кэш помощника: первая строка — сводка конфигурации, ниже — планки.
// dimm() сводку пропускает, cacheSummary() её читает.
func TestCacheSummary(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	data := "summary\t1\t4\t2\nSamsung\t16384 MiB\tDDR5\t4800 MT/s\n859B\t8192 MiB\tDDR5\t4800 MT/s\n"
	if err := writeCache([]byte(data)); err != nil {
		t.Fatal(err)
	}
	if s, slots, sticks := cacheSummary(); s != 1 || slots != 4 || sticks != 2 {
		t.Errorf("сводка %d/%d/%d, нужно 1/4/2", s, slots, sticks)
	}
	rows := dimm()
	if len(rows) != 2 {
		t.Fatalf("строк %d, нужно 2: %q", len(rows), rows)
	}
	if strings.Contains(strings.Join(rows, "\n"), summaryKey) {
		t.Errorf("сводка просочилась в строки планок: %q", rows)
	}
}

// perSocket — итоги сводки в числа на сокет: слоты и планки делятся на
// сокёты, сводки нет — дефолт 1-4-0.
func TestPerSocket(t *testing.T) {
	for _, tc := range []struct {
		name     string
		in, want [3]int
	}{
		{"нет сводки — дефолт", [3]int{0, 0, 0}, [3]int{1, 4, 0}},
		{"два сокета", [3]int{2, 8, 4}, [3]int{2, 4, 2}},
		{"четыре сокета", [3]int{4, 12, 8}, [3]int{4, 3, 2}},
		{"сокётов нет, слоты есть", [3]int{0, 4, 2}, [3]int{1, 4, 2}},
		{"делёное нацело", [3]int{2, 4, 2}, [3]int{2, 2, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, slots, sticks := perSocket(tc.in[0], tc.in[1], tc.in[2])
			if got := [3]int{s, slots, sticks}; got != tc.want {
				t.Errorf("perSocket(%v) = %v, надо %v", tc.in, got, tc.want)
			}
		})
	}
}

// Нет кэша — сводка нулевая, строка планок «—».
func TestNoCache(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if s, slots, sticks := cacheSummary(); s != 0 || slots != 0 || sticks != 0 {
		t.Errorf("сводка %d/%d/%d, нужно 0/0/0", s, slots, sticks)
	}
	if rows := dimm(); len(rows) != 1 || rows[0] != dash {
		t.Errorf("%q, нужно [—]", rows)
	}
}

// Старый кэш без строки-сводки (помощник до 3.4): сводка нулевая, все
// строки — планки.
func TestOldCache(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	data := "Samsung\t16384 MiB\tDDR5\t4800 MT/s\n"
	if err := writeCache([]byte(data)); err != nil {
		t.Fatal(err)
	}
	if s, slots, sticks := cacheSummary(); s != 0 || slots != 0 || sticks != 0 {
		t.Errorf("сводка %d/%d/%d, нужно 0/0/0", s, slots, sticks)
	}
	if rows := dimm(); len(rows) != 1 {
		t.Errorf("строк %d, нужно 1: %q", len(rows), rows)
	}
}
