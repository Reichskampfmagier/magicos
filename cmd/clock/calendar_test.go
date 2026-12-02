package main

import "testing"

func TestDots(t *testing.T) {
	for n, want := range map[int]string{0: "", 1: "•", 3: "•••", 4: "••+", 9: "••+"} {
		if got := dots(n); got != want {
			t.Fatalf("%d: %q, want %q", n, got, want)
		}
	}
}
