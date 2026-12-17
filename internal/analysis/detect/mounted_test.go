package detect

import (
	"sort"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// A route mounted a second time on an in-process app, with the handler
// received as a value, is the same endpoint: it appears once, with the
// handler the program names.
func TestRouteMountedTwice(t *testing.T) {
	res := runSrc(t, map[string]string{
		"svc/routes.go": `package main

import "github.com/gofiber/fiber/v2"

func routes(r fiber.Router, h *AsyncHandler) {
	r.Get("/async/status/:id", h.Status)
	r.Get("/async/jobs", h.List)
}
`,
		"svc/handlers/async.go": `package handlers

import "github.com/gofiber/fiber/v2"

type AsyncHandler struct{}

func (h *AsyncHandler) Status(c *fiber.Ctx) error { return nil }
func (h *AsyncHandler) List(c *fiber.Ctx) error   { return nil }
`,
		"svc/handlers/internal.go": `package handlers

import "github.com/gofiber/fiber/v2"

func NewInternal(status, other fiber.Handler) *fiber.App {
	app := fiber.New()
	app.Get("/async/status/:id", status)
	app.Get("/internal/only", other)
	return app
}
`,
	})
	var got []string
	for _, e := range res.Entries {
		if e.Kind == model.EntryHTTP {
			got = append(got, e.Method+" "+e.Route+" "+e.Handler)
		}
	}
	sort.Strings(got)
	wantSet(t, got,
		"GET /async/jobs List",
		"GET /async/status/{id} Status",
		"GET /internal/only other",
	)
}
