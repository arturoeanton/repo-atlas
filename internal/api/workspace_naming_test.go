package api_test

import (
	"context"
	"fmt"
	"testing"
)

// Analyzing a single repo opens that repo's own workspace ("owner/repo"),
// not the owner's: before, every repo of "arturoeanton" landed in
// workspace "arturoeanton" and "Analizar" showed the owner's first repo.
func TestAnalyzeSingleRepoGetsItsOwnWorkspace(t *testing.T) {
	c := setup(t)
	a := newTenant(t, c, "wsname")
	// The test server has no job queue: a no-op runner lets the analysis be
	// created (the workspace repos are written in the same transaction).
	c.srv.RunInline = func(context.Context, int64) {}
	t.Cleanup(func() { c.srv.RunInline = nil })
	if code, b := a.c.do("POST", "/api/analyses", fmt.Sprintf(`{"repo_ids":[%d]}`, a.repoID)); code != 202 {
		t.Fatalf("POST /api/analyses: %d %s", code, b)
	}
	var name string
	var n int
	want := a.user.Login + "-" + a.repo
	err := c.srv.Store.Pool.QueryRow(context.Background(), `SELECT w.name, (SELECT count(*) FROM workspace_repos wr WHERE wr.workspace_id = w.id)
		FROM workspaces w WHERE w.slug = $1 AND w.owner_id = $2`, want, a.user.ID).Scan(&name, &n)
	if err != nil {
		t.Fatalf("no se creó el workspace %q: %v", want, err)
	}
	if name != a.full || n != 1 {
		t.Fatalf("workspace %q: nombre %q con %d repos, quiero %q con 1", want, name, n, a.full)
	}
}
