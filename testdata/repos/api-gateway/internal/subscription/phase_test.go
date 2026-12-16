package subscription

import "testing"

func TestActivate(t *testing.T) {
	s := &Subscription{Phase: PhaseTrial}
	if err := s.Activate(); err != nil || s.Phase != PhaseActive {
		t.Fatal("esperaba ACTIVE")
	}
}

func TestCancel(t *testing.T) {
	s := &Subscription{Phase: PhaseActive}
	s.Cancel()
	if s.Phase != PhaseCancelled {
		t.Fatal("esperaba CANCELLED")
	}
}
