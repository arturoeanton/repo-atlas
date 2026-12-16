package people

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"time"

	gh "github.com/google/go-github/v93/github"
)

// MaxGitHubCalls caps the GitHub API calls of one analysis for «Personas».
const MaxGitHubCalls = 30

// GitHubRepo identifies a repo on GitHub.
type GitHubRepo struct{ Owner, Name string }

// CommitAuthor is the GitHub account behind a commit.
type CommitAuthor struct{ Login, AvatarURL string }

// GitHubAPI is the read-only subset of the GitHub API used here.
type GitHubAPI interface {
	// CommitAuthors maps commit SHAs (newest first, up to 100) to accounts.
	CommitAuthors(ctx context.Context, r GitHubRepo) (map[string]CommitAuthor, error)
	// PullsWithCommit lists the pull requests that contain a commit.
	PullsWithCommit(ctx context.Context, r GitHubRepo, sha string) ([]PR, error)
}

// ErrRateLimited stops the enrichment.
var ErrRateLimited = errors.New("límite de la API de GitHub")

type ghAPI struct{ c *gh.Client }

// NewGitHubAPI wraps a go-github client. Only GET endpoints are called.
func NewGitHubAPI(c *gh.Client) GitHubAPI { return ghAPI{c} }

func limited(resp *gh.Response, err error) error {
	var rl *gh.RateLimitError
	var ab *gh.AbuseRateLimitError
	if errors.As(err, &rl) || errors.As(err, &ab) || (resp != nil && (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden)) {
		return ErrRateLimited
	}
	return err
}

func (g ghAPI) CommitAuthors(ctx context.Context, r GitHubRepo) (map[string]CommitAuthor, error) {
	cs, resp, err := g.c.Repositories.ListCommits(ctx, r.Owner, r.Name, &gh.CommitsListOptions{ListOptions: gh.ListOptions{PerPage: 100}})
	if err != nil {
		return nil, limited(resp, err)
	}
	out := map[string]CommitAuthor{}
	for _, c := range cs {
		if a := c.GetAuthor(); a != nil && a.GetLogin() != "" {
			out[c.GetSHA()] = CommitAuthor{Login: a.GetLogin(), AvatarURL: a.GetAvatarURL()}
		}
	}
	return out, nil
}

func (g ghAPI) PullsWithCommit(ctx context.Context, r GitHubRepo, sha string) ([]PR, error) {
	prs, resp, err := g.c.PullRequests.ListPullRequestsWithCommit(ctx, r.Owner, r.Name, sha, &gh.ListOptions{PerPage: 5})
	if err != nil {
		return nil, limited(resp, err)
	}
	var out []PR
	for _, p := range prs {
		if p.MergedAt == nil {
			continue
		}
		out = append(out, PR{Number: p.GetNumber(), Title: trimText(p.GetTitle(), 160), Author: p.GetUser().GetLogin(),
			MergedAt: p.GetMergedAt().Format(time.RFC3339), URL: p.GetHTMLURL()})
	}
	return out, nil
}

// EnrichGitHub adds GitHub logins/avatars to contributors and the merged
// PRs behind the last change of the top files. At most budget calls are
// made across all repos; a rate limit or any error stops quietly (the view
// works without it). It never writes to GitHub.
func EnrichGitHub(ctx context.Context, api GitHubAPI, w *Workspace, repos map[string]GitHubRepo, budget int) {
	if api == nil || budget <= 0 {
		return
	}
	calls := 0
	targets := 0
	for _, r := range w.Repos {
		if _, ok := repos[r.Repo]; ok && r.Available {
			targets++
		}
	}
	if targets == 0 {
		return
	}
	perRepoPRs := max(2, (budget-targets)/targets)
	for i := range w.Repos {
		r := &w.Repos[i]
		gr, ok := repos[r.Repo]
		if !ok || !r.Available || calls >= budget || ctx.Err() != nil {
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		calls++
		authors, err := api.CommitAuthors(cctx, gr)
		cancel()
		if errors.Is(err, ErrRateLimited) {
			return
		}
		if err == nil {
			applyLogins(r, authors)
		}
		// PRs of the most important files (blamed first, by recent activity).
		files := append([]File{}, r.Files...)
		sort.SliceStable(files, func(a, b int) bool {
			if files[a].Blamed != files[b].Blamed {
				return files[a].Blamed
			}
			return files[a].Commits > files[b].Commits
		})
		seen := map[string]bool{}
		byNum := map[int]*PR{}
		n := 0
		for _, f := range files {
			if f.Last == nil || n >= perRepoPRs || calls >= budget {
				break
			}
			if seen[f.Last.SHA] {
				for _, p := range byNum {
					if p.Paths != nil && containsSHA(p, f.Last.SHA) {
						p.Paths = appendUnique(p.Paths, f.Path)
					}
				}
				continue
			}
			seen[f.Last.SHA] = true
			n++
			calls++
			cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			prs, err := api.PullsWithCommit(cctx, gr, f.Last.SHA)
			cancel()
			if errors.Is(err, ErrRateLimited) {
				finishPRs(r, byNum)
				return
			}
			for _, p := range prs {
				if x := byNum[p.Number]; x != nil {
					x.Paths = appendUnique(x.Paths, f.Path)
					continue
				}
				p := p
				p.Paths = []string{f.Path}
				p.shas = []string{f.Last.SHA}
				byNum[p.Number] = &p
			}
		}
		finishPRs(r, byNum)
	}
}

func containsSHA(p *PR, sha string) bool {
	for _, s := range p.shas {
		if s == sha {
			return true
		}
	}
	return false
}

func appendUnique(xs []string, s string) []string {
	for _, x := range xs {
		if x == s {
			return xs
		}
	}
	return append(xs, s)
}

func finishPRs(r *Repo, byNum map[int]*PR) {
	for _, p := range byNum {
		p.shas = nil
		r.PRs = append(r.PRs, *p)
	}
	sort.Slice(r.PRs, func(i, j int) bool {
		if r.PRs[i].MergedAt != r.PRs[j].MergedAt {
			return r.PRs[i].MergedAt > r.PRs[j].MergedAt
		}
		return r.PRs[i].Number > r.PRs[j].Number
	})
}

// applyLogins sets the GitHub login of each contributor whose recent
// commits map to one account (the most frequent wins).
func applyLogins(r *Repo, authors map[string]CommitAuthor) {
	for i := range r.Contributors {
		p := &r.Contributors[i]
		votes := map[string]int{}
		avatar := map[string]string{}
		for _, c := range p.Recent {
			if a, ok := authors[c.SHA]; ok {
				votes[a.Login]++
				avatar[a.Login] = a.AvatarURL
			}
		}
		best, n := "", 0
		for l, v := range votes {
			if v > n || (v == n && l < best) {
				best, n = l, v
			}
		}
		if best == "" {
			continue
		}
		if p.Login == "" {
			p.Login = best
		}
		if p.AvatarURL == "" && avatar[best] != "" {
			p.AvatarURL = avatar[best]
		}
		if IsBot(best) {
			p.Bot = true
		}
	}
}
