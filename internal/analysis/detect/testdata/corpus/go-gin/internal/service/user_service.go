package service

import (
	"context"
	"errors"
	"strings"

	"github.com/acme/catalog/internal/store"
)

type UserService struct {
	repo *store.UserRepository
}

func NewUserService(repo *store.UserRepository) *UserService { return &UserService{repo: repo} }

func (s *UserService) List(ctx context.Context) ([]store.User, error) {
	return s.repo.FindAll(ctx)
}

func (s *UserService) Get(ctx context.Context, id uint) (*store.User, error) {
	return s.repo.FindByID(ctx, id)
}

func (s *UserService) Register(ctx context.Context, u *store.User) error {
	u.Email = strings.ToLower(strings.TrimSpace(u.Email))
	if u.Email == "" {
		return errors.New("email required")
	}
	return s.repo.Create(ctx, u)
}

func (s *UserService) Update(ctx context.Context, u *store.User) error {
	return s.repo.Save(ctx, u)
}
