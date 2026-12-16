package api_test

// Session 9 (concurrency and data): concurrent analyses, stale analyses,
// transactional saves, retention and migrations, against repoatlas_test.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/pipeline"
	"github.com/arturoeanton/repo-atlas/internal/jobs"
	"github.com/arturoeanton/repo-atlas/internal/store"
)

func acmeID(t *testing.T, st *store.Store) int64 {
	t.Helper()
	var id int64
	if err := st.Pool.QueryRow(context.Background(), `SELECT id FROM workspaces WHERE slug = 'acme'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// Double click, two tabs, two users of the demo: one analysis, same id.
func TestConcurrentAnalysesOfOneWorkspaceAreDeduplicated(t *testing.T) {
	c := setup(t)
	if code, b := c.do(http.MethodPost, "/api/auth/dev", ""); code != 200 {
		t.Fatalf("dev login: %d %s", code, b)
	}
	other := newTenant(t, c, "dedupe")
	st := c.srv.Store
	ws := acmeID(t, st)

	release := make(chan struct{})
	var mu sync.Mutex
	runs := 0
	c.srv.RunInline = func(ctx context.Context, id int64) {
		mu.Lock()
		runs++
		mu.Unlock()
		select {
		case <-release:
		case <-ctx.Done():
		}
	}
	var createdID int64
	t.Cleanup(func() {
		close(release)
		_, _ = st.Pool.Exec(context.Background(), `UPDATE analyses SET status = 'failed', error = 'fin del test' WHERE id = $1 AND status IN ('queued', 'running')`, createdID)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = c.srv.Close(ctx)
	})

	type answer struct {
		code int
		id   int64
	}
	var wg sync.WaitGroup
	out := make(chan answer, 8)
	for i := 0; i < 8; i++ {
		cl := c
		if i%2 == 1 {
			cl = other.c
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, b := cl.do(http.MethodPost, "/api/analyses", `{"workspace":"acme"}`)
			var r struct {
				ID int64 `json:"id"`
			}
			_ = json.Unmarshal(b, &r)
			out <- answer{code, r.ID}
		}()
	}
	wg.Wait()
	close(out)
	created, ids := 0, map[int64]bool{}
	for a := range out {
		switch a.code {
		case 202:
			created++
		case 200:
		default:
			t.Fatalf("POST /api/analyses: %d", a.code)
		}
		ids[a.id] = true
		createdID = a.id
	}
	if created != 1 || len(ids) != 1 {
		t.Fatalf("8 pedidos simultáneos: %d creados, ids %v; quiero 1 creado y el mismo id", created, ids)
	}
	var active int
	if err := st.Pool.QueryRow(context.Background(), `SELECT count(*) FROM analyses WHERE workspace_id = $1 AND status IN ('queued', 'running')`, ws).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != 1 {
		t.Fatalf("análisis activos: %d, quiero 1", active)
	}
	// The database refuses a second active analysis even bypassing the API.
	if _, err := st.Pool.Exec(context.Background(), `INSERT INTO analyses (workspace_id) VALUES ($1)`, ws); err == nil {
		t.Fatal("la base aceptó un segundo análisis activo del mismo workspace")
	}
	mu.Lock()
	defer mu.Unlock()
	if runs != 1 {
		t.Fatalf("ejecuciones iniciadas: %d, quiero 1", runs)
	}
}

// A worker that died leaves its analysis "running": it is failed with a
// clear message and the UI stops polling.
func TestStaleAnalysisIsFailedWithAClearMessage(t *testing.T) {
	c := setup(t)
	if code, b := c.do(http.MethodPost, "/api/auth/dev", ""); code != 200 {
		t.Fatalf("dev login: %d %s", code, b)
	}
	st := c.srv.Store
	tn := newTenant(t, c, "stale")
	ctx := context.Background()
	var ws int64
	if err := st.Pool.QueryRow(ctx, `SELECT id FROM workspaces WHERE slug = $1`, tn.ws).Scan(&ws); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := st.Pool.QueryRow(ctx, `INSERT INTO analyses (workspace_id, status, stages, started_at, heartbeat_at)
		VALUES ($1, 'running', '[{"key":"clone","status":"done"},{"key":"symbols","status":"running"}]', now() - interval '20 minutes', now() - interval '10 minutes') RETURNING id`, ws).Scan(&id); err != nil {
		t.Fatal(err)
	}
	tn.c.t = t
	var a struct {
		Status string `json:"status"`
		Error  string `json:"error"`
		Stages []struct {
			Key, Status string
		} `json:"stages"`
	}
	tn.c.json(fmt.Sprintf("/api/analyses/%d", id), &a)
	if a.Status != "failed" || a.Error != store.StaleRunningMsg {
		t.Fatalf("análisis colgado: %s %q", a.Status, a.Error)
	}
	if a.Stages[1].Status != "failed" || a.Stages[0].Status != "done" {
		t.Fatalf("etapas: %+v", a.Stages)
	}
	// A live one (recent heartbeat) is left alone.
	if err := st.Pool.QueryRow(ctx, `INSERT INTO analyses (workspace_id, status, heartbeat_at) VALUES ($1, 'running', now()) RETURNING id`, ws).Scan(&id); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = st.CancelActiveAnalyses(ctx, ws, "fin del test") }()
	if n, err := st.FailStaleAnalyses(ctx, jobs.StaleAfter, jobs.QueuedStaleAfter); err != nil || n != 0 {
		t.Fatalf("FailStaleAnalyses con uno vivo: %d %v", n, err)
	}
	// A job retried for a finished analysis does nothing.
	_, _ = st.CancelActiveAnalyses(ctx, ws, "x")
	if err := jobs.ExecuteAttempt(ctx, &jobs.Deps{Store: st}, id, false); !errors.Is(err, jobs.ErrNotActive) {
		t.Fatalf("ExecuteAttempt de un análisis terminado: %v, quiero ErrNotActive", err)
	}
}

func fakeResult(repo model.RepoRef, sha string, files map[string]string) *pipeline.WorkspaceResult {
	src := map[string][]byte{}
	for p, c := range files {
		src[p] = []byte(c)
	}
	return &pipeline.WorkspaceResult{
		Repos:   []model.RepoResult{{Repo: repo, CommitSHA: sha}},
		Sources: map[string]map[string][]byte{repo.Name: src},
	}
}

// Two workspaces sharing a repo save at once (no deadlock), the sources of a
// commit are replaced as a whole (a reader never sees half of them), and old
// results are pruned.
func TestSaveIsTransactionalAndPrunes(t *testing.T) {
	c := setup(t)
	st := c.srv.Store
	ctx := context.Background()
	a, b := newTenant(t, c, "savea"), newTenant(t, c, "saveb")
	var wsA, wsB int64
	for _, x := range []struct {
		slug string
		id   *int64
	}{{a.ws, &wsA}, {b.ws, &wsB}} {
		if err := st.Pool.QueryRow(ctx, `SELECT id FROM workspaces WHERE slug = $1`, x.slug).Scan(x.id); err != nil {
			t.Fatal(err)
		}
	}
	repo := model.RepoRef{ID: a.repoID, Name: a.repo, FullName: a.full}
	files := func(n int, v string) map[string]string {
		m := map[string]string{}
		for i := 0; i < n; i++ {
			m[fmt.Sprintf("f%04d.go", i)] = v
		}
		return m
	}
	// Readers count the files of the commit while two saves rewrite it.
	stop := make(chan struct{})
	var seen sync.Map
	var rwg sync.WaitGroup
	for i := 0; i < 2; i++ {
		rwg.Add(1)
		go func() {
			defer rwg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				var n int
				if err := st.Pool.QueryRow(ctx, `SELECT count(*) FROM repo_files WHERE repo_id = $1 AND commit_sha = 'c1'`, a.repoID).Scan(&n); err == nil {
					seen.Store(n, true)
				}
			}
		}()
	}
	var wg sync.WaitGroup
	errs := make(chan error, 6)
	for i := 0; i < 6; i++ {
		ws := wsA
		if i%2 == 1 {
			ws = wsB
		}
		n := 300
		if i%3 == 0 {
			n = 200
		}
		wg.Add(1)
		go func(ws int64, n int) {
			defer wg.Done()
			errs <- jobs.Save(ctx, st, ws, 0, fakeResult(repo, "c1", files(n, "package x\n")), nil)
		}(ws, n)
	}
	wg.Wait()
	close(stop)
	rwg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("guardados concurrentes del mismo repo: %v", err)
		}
	}
	seen.Range(func(k, _ any) bool {
		if n := k.(int); n != 0 && n != 200 && n != 300 {
			t.Errorf("un lector vio %d archivos: el reemplazo no es atómico", n)
		}
		return true
	})

	// Retention: keep the newest 2 results of A; sources of commits that no
	// result references any more go away, the referenced ones stay.
	for i, sha := range []string{"c2", "c3", "c4"} {
		if err := jobs.Save(ctx, st, wsA, 0, fakeResult(repo, sha, files(3+i, "v")), nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.PruneResults(ctx, wsA, []int64{a.repoID}, 2); err != nil {
		t.Fatal(err)
	}
	var nRes int
	_ = st.Pool.QueryRow(ctx, `SELECT count(*) FROM workspace_results WHERE workspace_id = $1`, wsA).Scan(&nRes)
	if nRes != 2 {
		t.Fatalf("resultados de A tras podar: %d, quiero 2", nRes)
	}
	shas := map[string]int{}
	rows, _ := st.Pool.Query(ctx, `SELECT commit_sha, count(*) FROM repo_files WHERE repo_id = $1 GROUP BY 1`, a.repoID)
	for rows.Next() {
		var s string
		var n int
		_ = rows.Scan(&s, &n)
		shas[s] = n
	}
	rows.Close()
	// c3, c4: A's last two; c1: still referenced by B's results.
	if shas["c2"] != 0 || shas["c3"] != 4 || shas["c4"] != 5 || shas["c1"] == 0 {
		t.Fatalf("fuentes tras podar: %v", shas)
	}
}

// Migrations are idempotent: applying 00002's statements again is a no-op,
// and Migrate twice is fine.
func TestMigrationsIdempotent(t *testing.T) {
	c := setup(t)
	st := c.srv.Store
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile("../store/migrations/00002_concurrency.sql")
	if err != nil {
		t.Fatal(err)
	}
	up := strings.SplitN(strings.SplitN(string(b), "-- +goose Up", 2)[1], "-- +goose Down", 2)[0]
	if _, err := st.Pool.Exec(ctx, up); err != nil {
		t.Fatalf("00002 aplicada dos veces: %v", err)
	}
}
