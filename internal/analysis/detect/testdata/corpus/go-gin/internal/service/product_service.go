package service

import (
	"context"
	"errors"

	"github.com/acme/catalog/internal/store"
)

type ProductService struct {
	products   *store.ProductRepository
	categories *store.CategoryRepository
}

func NewProductService(p *store.ProductRepository, c *store.CategoryRepository) *ProductService {
	return &ProductService{products: p, categories: c}
}

func (s *ProductService) List(ctx context.Context, category string) ([]store.Product, error) {
	return s.products.FindAll(ctx, category)
}

func (s *ProductService) Get(ctx context.Context, id uint) (*store.Product, error) {
	return s.products.FindByID(ctx, id)
}

func (s *ProductService) Create(ctx context.Context, p *store.Product) error {
	if p.PriceCents <= 0 {
		return errors.New("price must be positive")
	}
	if _, err := s.categories.FindByID(ctx, p.CategoryID); err != nil {
		return errors.New("unknown category")
	}
	return s.products.Create(ctx, p)
}

func (s *ProductService) Delete(ctx context.Context, id uint) error {
	return s.products.Delete(ctx, id)
}
