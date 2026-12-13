package main

import (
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
