package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/acme/usersvc/internal/admin"
	"github.com/acme/usersvc/internal/auth"
)

const (
	APIPrefix  = "/api"
	APIVersion = "/v1"
	UsersPath  = "/users"
)

// NewRouter wires every HTTP route served by the user service.
func NewRouter(uh *UserHandler, ah *admin.AdminHandler) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP, middleware.Logger, middleware.Recoverer)

	r.Get("/healthz", healthz)

	r.Route(APIPrefix, func(r chi.Router) {
		r.Route(APIVersion, func(r chi.Router) {
			r.Route(UsersPath, func(r chi.Router) {
				r.Get("/", uh.List)
				r.With(auth.RequireUser).Post("/", uh.Create)

				r.Route("/{userID}", func(r chi.Router) {
					r.Use(uh.UserCtx)
					r.Get("/", uh.Get)
					r.With(auth.RequireUser).Put("/", uh.Update)
					r.With(auth.RequireAdmin).Delete("/", uh.Delete)
				})
			})

			// Authenticated group: no path prefix of its own.
			r.Group(func(r chi.Router) {
				r.Use(auth.RequireUser)
				r.Get("/me", uh.Me)
			})

			// r.Get("/legacy-users", uh.List) // removed in v1.4
		})
	})

	r.Mount("/admin", admin.Router(ah))

	return r
}

func healthz(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}
