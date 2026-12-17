package metrics

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gh "github.com/google/go-github/v93/github"

	"github.com/arturoeanton/repo-atlas/internal/github"
)

// fakeGitHub answers what FetchDelivery asks: 20 merged PRs per repo, each
// with its detail, every call taking delay.
func fakeGitHub(t *testing.T, delay time.Duration, calls *atomic.Int64) *github.Client {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/pulls"):
			var b strings.Builder
			b.WriteString("[")
			for i := 1; i <= 20; i++ {
				if i > 1 {
					b.WriteString(",")
				}
				fmt.Fprintf(&b, `{"number":%d,"title":"pr","state":"closed","created_at":%q,"updated_at":%q,"merged_at":%q,"closed_at":%q}`, i, now, now, now, now)
			}
			b.WriteString("]")
			_, _ = w.Write([]byte(b.String()))
		case strings.HasSuffix(p, "/reviews"):
			_, _ = fmt.Fprintf(w, `[{"submitted_at":%q}]`, now)
		case strings.HasSuffix(p, "/commits"):
			_, _ = fmt.Fprintf(w, `[{"commit":{"author":{"date":%q}}}]`, now)
		case strings.Contains(p, "/pulls/"):
			_, _ = w.Write([]byte(`{"additions":7,"deletions":3}`))
		default: // deployments, releases, workflow runs, issues: none
			if strings.HasSuffix(p, "/runs") {
				_, _ = w.Write([]byte(`{"total_count":0,"workflow_runs":[]}`))
				return
			}
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	t.Cleanup(srv.Close)
	c, err := gh.NewClient(gh.WithAuthToken("t"), gh.WithEnterpriseURLs(srv.URL, srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	return &github.Client{Client: c}
}

func repoIDs(n int) []RepoID {
	out := make([]RepoID, n)
	for i := range out {
		out[i] = RepoID{Owner: "acme", Name: fmt.Sprintf("r%02d", i)}
	}
	return out
}

// Fifteen repos are read in parallel: every PR gets its detail and the
// progress is told repo by repo.
func TestFetchDeliveryManyRepos(t *testing.T) {
	var calls atomic.Int64
	c := fakeGitHub(t, 2*time.Millisecond, &calls)
	var told atomic.Int64
	start := time.Now()
	raw := FetchDelivery(context.Background(), c, repoIDs(15), FetchOptions{Since: time.Now().AddDate(-1, 0, 0), MaxPRs: 50,
		Progress: func(done, total int) {
			if total != 15 {
				t.Errorf("total %d", total)
			}
			told.Add(1)
		}})
	if len(raw.Errors) != 0 {
		t.Fatalf("errors: %v", raw.Errors)
	}
	if len(raw.PRs) != 15*20 {
		t.Fatalf("%d PRs, want %d", len(raw.PRs), 15*20)
	}
	for _, pr := range raw.PRs {
		if pr.Size != 10 || pr.FirstReview == nil || pr.FirstCommit == nil {
			t.Fatalf("PR without its detail: %+v", pr)
		}
	}
	if told.Load() != 15 {
		t.Errorf("progress told %d times, want 15", told.Load())
	}
	// 15 × (3 lists + 20 × 3 details) ≈ 950 calls of 2 ms: one after another
	// that is about 2 s.
	if d := time.Since(start); d > 1500*time.Millisecond {
		t.Errorf("took %s with %d calls: not read in parallel", d, calls.Load())
	}
}

// When the time is over the read stops and says so, repo by repo: the
// analysis is not left waiting for GitHub.
func TestFetchDeliveryBudget(t *testing.T) {
	var calls atomic.Int64
	c := fakeGitHub(t, 60*time.Millisecond, &calls)
	start := time.Now()
	raw := FetchDelivery(context.Background(), c, repoIDs(15), FetchOptions{Since: time.Now().AddDate(-1, 0, 0), MaxPRs: 50, Budget: 400 * time.Millisecond})
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("took %s with a budget of 400 ms", d)
	}
	late := 0
	for _, msg := range raw.Errors {
		if strings.HasPrefix(msg, "se agotó el tiempo para consultar GitHub") {
			late++
		}
	}
	if late == 0 || len(raw.Errors) != late {
		t.Errorf("errors: %d out of time of %d: %v", late, len(raw.Errors), raw.Errors)
	}
	if !raw.Available {
		t.Errorf("what was read is still there")
	}
}
