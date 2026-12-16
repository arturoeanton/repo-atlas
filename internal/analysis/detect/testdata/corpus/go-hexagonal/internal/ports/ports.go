package ports

import (
	"context"

	"github.com/acme/orders/internal/domain"
)

// OrderRepository is the driven port for order persistence.
type OrderRepository interface {
	Get(ctx context.Context, id string) (*domain.Order, error)
	Save(ctx context.Context, o *domain.Order) error
}

// PaymentGateway is the driven port for charging customers.
type PaymentGateway interface {
	Charge(ctx context.Context, o *domain.Order) (string, error)
}
