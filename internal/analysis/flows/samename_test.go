package flows

import (
	"strings"
	"testing"
)

// A struct and an interface of two packages share a name: the field that
// points to the struct calls the struct's method.
func TestStructAndInterfaceOfOneName(t *testing.T) {
	fl := build(t, "stock", map[string]string{
		"cmd/server/main.go": `package main

import (
	"net/http"

	"example.com/stock/internal/adapter/handler"
	"example.com/stock/internal/core/services"
)

func main() {
	h := handler.NewAuthHandler(services.NewAuthService(nil))
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login", h.Login)
	http.ListenAndServe(":8080", mux)
}
`,
		"internal/adapter/handler/auth.go": `package handler

import (
	"net/http"

	"example.com/stock/internal/core/services"
)

type AuthHandler struct {
	svc *services.AuthService
}

func NewAuthHandler(svc *services.AuthService) *AuthHandler { return &AuthHandler{svc: svc} }

func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	user, err := h.svc.Login(r.Context(), r.FormValue("email"), r.FormValue("password"))
	if err != nil || user == nil {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	w.WriteHeader(http.StatusOK)
}
`,
		"internal/core/ports/repository.go": `package ports

import "context"

type UserRepository interface {
	GetByEmail(ctx context.Context, email string) (*User, error)
}

type User struct{ Email string }

type AuthService interface {
	Login(ctx context.Context, email, password string) (string, error)
}
`,
		"internal/core/services/auth_service.go": `package services

import (
	"context"

	"example.com/stock/internal/core/ports"
)

type AuthService struct {
	repo ports.UserRepository
}

func NewAuthService(repo ports.UserRepository) *AuthService { return &AuthService{repo: repo} }

func (s *AuthService) Login(ctx context.Context, email, password string) (*ports.User, error) {
	return s.repo.GetByEmail(ctx, email)
}
`,
	})
	got := strings.Join(steps(flowFor(t, fl, "POST /login")), "\n")
	if !strings.Contains(got, `cmp:stock:AuthHandler -> cmp:stock:AuthService "AuthService.Login()" alta`) {
		t.Errorf("la llamada al servicio no está:\n%s", got)
	}
}
