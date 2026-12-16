package api

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/gofiber/fiber/v3"
	"golang.org/x/sync/singleflight"

	"github.com/arturoeanton/repo-atlas/internal/analysis/classes"
)

// The class diagram is computed on demand from the stored sources (≈0.2 s
// for 600 files), so every analysis has it without reanalyzing; the model
// is cached per result and visible repo set (a revocation changes the key).
type classCache struct {
	mu     sync.Mutex
	order  []string
	byKey  map[string]*classes.Model
	flight singleflight.Group
}

const classCacheSize = 6

var classModels = &classCache{byKey: map[string]*classes.Model{}}

func classKey(w *wsCtx) string {
	repos := make([]string, 0, len(w.Allowed))
	for r, ok := range w.Allowed {
		if ok {
			repos = append(repos, r)
		}
	}
	sort.Strings(repos)
	return strconv.FormatInt(w.Loaded.ResultID, 10) + "|" + strings.Join(repos, ",")
}

func (cc *classCache) get(ctx context.Context, w *wsCtx) *classes.Model {
	key := classKey(w)
	cc.mu.Lock()
	if m := cc.byKey[key]; m != nil {
		cc.mu.Unlock()
		return m
	}
	cc.mu.Unlock()
	v, _, _ := cc.flight.Do(key, func() (any, error) {
		// Detached from the request: a cancelled request must not leave a
		// truncated model in the cache for everyone else.
		m := classes.Build(context.WithoutCancel(ctx), w.Loaded.Result.Sources)
		cc.mu.Lock()
		defer cc.mu.Unlock()
		if _, ok := cc.byKey[key]; !ok {
			cc.byKey[key] = m
			cc.order = append(cc.order, key)
			if len(cc.order) > classCacheSize {
				delete(cc.byKey, cc.order[0])
				cc.order = cc.order[1:]
			}
		}
		return m, nil
	})
	return v.(*classes.Model)
}

// classDiagram serves GET …/classes?package=&focus=&class=: the packages, a search
// index and the types of one package (or one class and its neighbours).
func (s *Server) classDiagram(c fiber.Ctx) error {
	w := wsOf(c)
	if err := needResult(w); err != nil {
		return err
	}
	m := classModels.get(c.Context(), w)
	return c.JSON(m.View(c.Query("package"), c.Query("focus"), c.Query("class")))
}
