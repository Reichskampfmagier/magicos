package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// collector — собирает события watcher'а.
type collector struct {
	mu   sync.Mutex
	evs  []string
	done chan struct{}
}

func (c *collector) add(s string) {
	c.mu.Lock()
	c.evs = append(c.evs, s)
	c.mu.Unlock()
	select {
	case c.done <- struct{}{}:
	default:
	}
}

func (c *collector) got(n int, d time.Duration) bool {
	deadline := time.After(d)
	for {
		c.mu.Lock()
		nHave := len(c.evs)
		c.mu.Unlock()
		if nHave >= n {
			return true
		}
		select {
		case <-c.done:
		case <-deadline:
			return false
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// TestInotifyWatch — создание/удаление файла в папке даёт события.
func TestInotifyWatch(t *testing.T) {
	dir := t.TempDir()
	c := &collector{done: make(chan struct{}, 1)}
	w, err := newWatcher(dir, c.add)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	f := filepath.Join(dir, "new.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !c.got(1, 5*time.Second) {
		t.Fatalf("no event after create: %v", c.evs)
	}
	if err := os.Remove(f); err != nil {
		t.Fatal(err)
	}
	if !c.got(2, 5*time.Second) {
		t.Fatalf("no event after remove: %v", c.evs)
	}
}

// TestInotifyClose — Close освобождает ресурсы, повторный Close не паникует.
func TestInotifyClose(t *testing.T) {
	dir := t.TempDir()
	c := &collector{done: make(chan struct{}, 1)}
	w, err := newWatcher(dir, c.add)
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	w.Close() // идемпотентно
}

// Шторм событий склеивается: 300 файлов — считанные вызовы, и последний
// — уже после конца шторма (итог не теряется).
func TestInotifyCoalesce(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	var calls []time.Time
	w, err := newWatcher(dir, func(string) {
		mu.Lock()
		calls = append(calls, time.Now())
		mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	for i := range 300 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%03d", i)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	end := time.Now()
	time.Sleep(3 * coalesce)
	mu.Lock()
	defer mu.Unlock()
	if len(calls) == 0 || len(calls) > 30 {
		t.Fatalf("вызовов %d", len(calls))
	}
	if calls[len(calls)-1].Before(end) {
		t.Fatal("после конца шторма вызова не было — итог потерян")
	}
}
