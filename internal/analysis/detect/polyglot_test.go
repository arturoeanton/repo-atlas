package detect

import "testing"

// A repo with a React app must still expose the routes of its Go (Fiber) and
// Node (Express) servers; only browser code is skipped.
func TestPolyglotRepoWithReactKeepsServerRoutes(t *testing.T) {
	files := map[string]string{
		"internal/web/server.go": `package web

import "github.com/gofiber/fiber/v3"

func (s *Server) registerRoutes() {
	api := s.app.Group("/api")
	api.Get("/health", s.handleHealth)
	api.Post("/projects", s.createProject)
}

func (s *Server) handleHealth(c fiber.Ctx) error  { return c.SendStatus(200) }
func (s *Server) createProject(c fiber.Ctx) error { return nil }
`,
		"server/index.js": `const express = require('express')
const app = express()
app.get('/status', (req, res) => res.json({ok: true}))
`,
		"ui/src/router.ts": `import { createRouter } from 'vue-router'
const router = createRouter({})
router.get('/not-a-route', () => {})
`,
	}
	r := runSrcWith(t, files, func(in *Input) { in.Inv.Frameworks = []string{"React 18"} })
	wantSet(t, routes(r), "GET /api/health", "POST /api/projects", "GET /status")
}

func TestRoutesInTestFilesAreIgnored(t *testing.T) {
	files := map[string]string{
		"web/server_test.go": `package web

func TestX(t *testing.T) {
	app := fiber.New()
	app.Get("/fixture", h)
}

func h(c fiber.Ctx) error { return nil }
`,
	}
	if got := routes(runSrc(t, files)); len(got) != 0 {
		t.Fatalf("rutas de tests detectadas: %v", got)
	}
}
