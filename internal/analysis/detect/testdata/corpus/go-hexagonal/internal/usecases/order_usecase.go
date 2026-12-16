package usecases

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/acme/orders/internal/domain"
	"github.com/acme/orders/internal/ports"
)

type OrderUseCase struct {
	repo     ports.OrderRepository
	payments ports.PaymentGateway
}

func NewOrderUseCase(repo ports.OrderRepository, payments ports.PaymentGateway) *OrderUseCase {
	return &OrderUseCase{repo: repo, payments: payments}
}

func (uc *OrderUseCase) GetOrder(ctx context.Context, id string) (*domain.Order, error) {
	return uc.repo.Get(ctx, id)
}

func (uc *OrderUseCase) PlaceOrder(ctx context.Context, in domain.Order) (*domain.Order, error) {
	if in.AmountCents <= 0 {
		return nil, errors.New("amount must be positive")
	}
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	in.ID = hex.EncodeToString(b)
	in.Status = domain.StatusPending
	in.CreatedAt = time.Now().UTC()
	if err := uc.repo.Save(ctx, &in); err != nil {
		return nil, err
	}
	return &in, nil
}

func (uc *OrderUseCase) PayOrder(ctx context.Context, id string) (*domain.Order, error) {
	o, err := uc.repo.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if o.Status == domain.StatusPaid {
		return o, nil
	}
	if _, err := uc.payments.Charge(ctx, o); err != nil {
		return nil, err
	}
	o.Status = domain.StatusPaid
	return o, uc.repo.Save(ctx, o)
}
