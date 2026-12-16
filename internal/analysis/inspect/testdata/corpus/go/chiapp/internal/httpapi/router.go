package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"example.com/chiapp/internal/auth"
)

// Routes wires the HTTP API. Everything inside the group needs a session;
// the health check and the reindex hook are registered outside of it.
func Routes(h *Handlers) http.Handler {
	r := chi.NewRouter()
	r.Get("/healthz", h.Health)
	r.Post("/internal/reindex", h.Reindex) // want: unauthenticated-endpoint
	r.Group(func(r chi.Router) {
		r.Use(auth.RequireSession)
		r.Get("/files", h.Download)
		r.Get("/export", h.Export)
		r.Post("/reports", h.CreateReport)
		r.Post("/tools/run", h.RunTool)
		r.Delete("/reports/{id}", h.DeleteReport)
		r.Get("/reports", h.ListReports)
	})
	return r
}
