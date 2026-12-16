package server

import (
	"context"

	pb "github.com/acme/orders/gen/order/v1"
	"github.com/acme/orders/internal/store"
)

type Server struct {
	pb.UnimplementedOrderServiceServer
	repo *store.Repo
}

func New(repo *store.Repo) *Server { return &Server{repo: repo} }

func (s *Server) GetOrder(ctx context.Context, req *pb.GetOrderRequest) (*pb.Order, error) {
	return s.repo.Get(ctx, req.OrderId)
}

func (s *Server) CreateOrder(ctx context.Context, req *pb.CreateOrderRequest) (*pb.Order, error) {
	return s.repo.Insert(ctx, req.CustomerId)
}

func (s *Server) ListOrders(ctx context.Context, req *pb.ListOrdersRequest) (*pb.ListOrdersResponse, error) {
	orders, err := s.repo.List(ctx, req.CustomerId)
	return &pb.ListOrdersResponse{Orders: orders}, err
}

func (s *Server) Ping(ctx context.Context, req *pb.PingRequest) (*pb.PingResponse, error) {
	return &pb.PingResponse{}, nil
}
