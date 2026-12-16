package service

import (
	"context"
	"errors"
	"strings"

	"github.com/acme/usersvc/internal/repository"
)

type CreateUserInput struct {
	Email string `json:"email"`
	Name  string `json:"name"`
}

type UpdateUserInput struct {
	Name string `json:"name"`
}

type UserService struct {
	repo *repository.UserRepository
}

func NewUserService(repo *repository.UserRepository) *UserService {
	return &UserService{repo: repo}
}

func (s *UserService) List(ctx context.Context) ([]repository.User, error) {
	return s.repo.FindAll(ctx)
}

func (s *UserService) GetByID(ctx context.Context, id int64) (*repository.User, error) {
	return s.repo.FindByID(ctx, id)
}

func (s *UserService) Create(ctx context.Context, in CreateUserInput) (*repository.User, error) {
	if !strings.Contains(in.Email, "@") {
		return nil, errors.New("invalid email")
	}
	return s.repo.Insert(ctx, in.Email, in.Name)
}

func (s *UserService) Update(ctx context.Context, id int64, in UpdateUserInput) (*repository.User, error) {
	return s.repo.Update(ctx, id, in.Name)
}

func (s *UserService) Delete(ctx context.Context, id int64) error {
	return s.repo.DeleteByID(ctx, id)
}

func (s *UserService) Count(ctx context.Context) (int64, error) {
	return s.repo.Count(ctx)
}

func (s *UserService) Ban(ctx context.Context, id int64) error {
	return s.repo.SetBanned(ctx, id, true)
}
