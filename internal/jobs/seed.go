package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/arturoeanton/repo-atlas/internal/store"
	"github.com/arturoeanton/repo-atlas/internal/store/db"
)

// DemoDescriptions are the "GitHub descriptions" of the synthetic demo repos.
var DemoDescriptions = map[string]string{
	"platform-monorepo": "Frontend, API y workers en un solo repo",
	"api-gateway":       "Entrada pública, auth y ruteo",
	"billing-service":   "Cobros y conciliación",
	"invoices-core":     "Emisión y ciclo de vida de facturas",
	"ml-scoring":        "Modelo de riesgo de cartera",
	"web-portal":        "Portal de clientes",
	"shared-contracts":  "Contratos .proto compartidos",
}

// SeedDemo registers the testdata repos as the demo workspace "acme" and
// analyzes them synchronously (no GitHub access). Returns the workspace id.
func SeedDemo(ctx context.Context, d *Deps) (int64, error) {
	dirs, err := os.ReadDir(d.Cfg.DemoReposDir)
	if err != nil {
		return 0, fmt.Errorf("no encuentro los repos de demo en %s: %w", d.Cfg.DemoReposDir, err)
	}
	ws, err := d.Store.UpsertWorkspace(ctx, db.UpsertWorkspaceParams{Slug: "acme", Name: "acme", IsDemo: true})
	if err != nil {
		return 0, err
	}
	var ids []int64
	for _, e := range dirs {
		if !e.IsDir() {
			continue
		}
		r, err := d.Store.UpsertRepo(ctx, db.UpsertRepoParams{Owner: "acme", Name: e.Name(), FullName: "acme/" + e.Name(), Private: true,
			DefaultBranch: "main", Description: DemoDescriptions[e.Name()], Languages: []byte("[]"), IsDemo: true, LocalPath: e.Name(),
			PushedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}})
		if err != nil {
			return 0, err
		}
		ids = append(ids, r.ID)
	}
	// The repo set is replaced in StartAnalysis' transaction, and only when
	// no analysis of acme is running (it would read a moving set).
	prepare := func(q *db.Queries) error {
		if err := q.ClearWorkspaceRepos(ctx, ws.ID); err != nil {
			return err
		}
		for _, id := range ids {
			if err := q.AddWorkspaceRepo(ctx, db.AddWorkspaceRepoParams{WorkspaceID: ws.ID, RepoID: id}); err != nil {
				return err
			}
		}
		return nil
	}
	// One active analysis per workspace: if another process is seeding (or
	// analyzing) acme, wait for it; a finished one is as good as ours.
	stages, _ := json.Marshal(InitialStages())
	for attempt := 0; ; attempt++ {
		a, existing, err := d.Store.StartAnalysis(ctx, ws.ID, pgtype.Int8{}, stages, prepare, nil)
		if err != nil {
			return 0, err
		}
		if !existing {
			// Closed by a concurrent seed or reaper: try again (a few times).
			if err := Execute(ctx, d, a.ID); err != nil && Lost(err) && attempt < 5 {
				continue
			} else {
				return ws.ID, err
			}
		}
		status, err := waitAnalysis(ctx, d.Store, a.ID)
		if err != nil {
			return 0, err
		}
		if status == "done" {
			return ws.ID, nil
		}
	}
}

// waitAnalysis polls an analysis until it is no longer active (closing it
// if its process died) and returns its final status.
func waitAnalysis(ctx context.Context, st *store.Store, id int64) (string, error) {
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		a, err := st.GetAnalysis(ctx, id)
		if err != nil {
			return "", err
		}
		if a.Status != "queued" && a.Status != "running" {
			return a.Status, nil
		}
		ReapStale(ctx, st)
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-t.C:
		}
	}
}
