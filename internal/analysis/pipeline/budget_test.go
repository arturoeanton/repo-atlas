package pipeline

import (
	"testing"
	"time"
)

func TestBlameBudget(t *testing.T) {
	for n, want := range map[int]time.Duration{0: 4 * time.Minute, 1: 4 * time.Minute, 2: 4 * time.Minute, 6: 80 * time.Second, 15: 32 * time.Second, 60: 12 * time.Second} {
		if got := blameBudget(n, 0); got != want {
			t.Errorf("%d repos: %s, want %s", n, got, want)
		}
	}
	// A longer time set by the operator reaches each repo.
	if got := blameBudget(15, 30*time.Minute); got != 2*time.Minute {
		t.Errorf("30 min, 15 repos: %s", got)
	}
}
