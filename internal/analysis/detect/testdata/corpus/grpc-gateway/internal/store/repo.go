package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	pb "github.com/acme/orders/gen/order/v1"
)

type Repo struct{ db *pgxpool.Pool }

func (r *Repo) Get(ctx context.Context, id string) (*pb.Order, error) {
	o := &pb.Order{}
	err := r.db.QueryRow(ctx, "SELECT id, customer_id FROM orders WHERE id = $1", id).Scan(&o.Id, &o.CustomerId)
	return o, err
}

func (r *Repo) Insert(ctx context.Context, customer string) (*pb.Order, error) {
	o := &pb.Order{CustomerId: customer}
	err := r.db.QueryRow(ctx, "INSERT INTO orders (customer_id) VALUES ($1) RETURNING id", customer).Scan(&o.Id)
	return o, err
}

func (r *Repo) List(ctx context.Context, customer string) ([]*pb.Order, error) {
	rows, err := r.db.Query(ctx, "SELECT id, customer_id FROM orders WHERE customer_id = $1", customer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return nil, nil
}
