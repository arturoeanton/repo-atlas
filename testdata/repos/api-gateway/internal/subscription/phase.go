package subscription

import "errors"

type SubscriptionPhase string

const (
	PhaseTrial     SubscriptionPhase = "TRIAL"
	PhaseActive    SubscriptionPhase = "ACTIVE"
	PhasePastDue   SubscriptionPhase = "PAST_DUE"
	PhaseSuspended SubscriptionPhase = "SUSPENDED"
	PhaseCancelled SubscriptionPhase = "CANCELLED"
)

type Subscription struct {
	ID    string
	Phase SubscriptionPhase
}

func (s *Subscription) Activate() error {
	if s.Phase != PhaseTrial {
		return errors.New("solo se activa desde prueba")
	}
	s.Phase = PhaseActive
	return nil
}

func (s *Subscription) MarkPastDue() {
	if s.Phase == PhaseActive {
		s.Phase = PhasePastDue
	}
}

func (s *Subscription) Suspend() {
	if s.Phase == PhasePastDue {
		s.Phase = PhaseSuspended
	}
}

func (s *Subscription) Reactivate() {
	if s.Phase == PhaseSuspended {
		s.Phase = PhaseActive
	}
}

func (s *Subscription) Cancel() {
	if s.Phase == PhaseActive {
		s.Phase = PhaseCancelled
	}
}
