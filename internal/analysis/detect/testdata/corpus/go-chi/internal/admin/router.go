package admin

import (
	"github.com/go-chi/chi/v5"

	"github.com/acme/usersvc/internal/auth"
)

// Router returns the admin sub-router; it is mounted under /admin by httpapi.NewRouter.
func Router(h *AdminHandler) chi.Router {
	r := chi.NewRouter()
	r.Use(auth.RequireAdmin)

	r.Get("/stats", h.Stats)
	r.Post("/users/{userID}/ban", h.BanUser)

	return r
}
