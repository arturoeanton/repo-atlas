package pipeline

import (
	"testing"
	"time"
)

func TestBlameBudget(t *testing.T) {
	for n, want := range map[int]time.Duration{0: 90 * time.Second, 1: 90 * time.Second, 2: 90 * time.Second, 6: 30 * time.Second, 15: 12 * time.Second, 40: 12 * time.Second} {
		if got := blameBudget(n); got != want {
			t.Errorf("%d repos: %s, want %s", n, got, want)
		}
	}
}
