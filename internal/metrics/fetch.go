package metrics

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	gh "github.com/google/go-github/v93/github"

	"github.com/arturoeanton/repo-atlas/internal/github"
)

// FetchOptions tune what is read from the GitHub API.
type FetchOptions struct {
	Since          time.Time // oldest data to read (2 × the longest period)
	MaxPRs         int       // detailed PRs per repo
	DeployWorkflow *regexp.Regexp
	IncidentLabel  string
}

// RepoID identifies a GitHub repo.
type RepoID struct{ Owner, Name string }

// FetchDelivery reads deployments (or releases, or deploy workflow runs),
// pull requests and incident issues. Errors per repo are recorded, not fatal.
func FetchDelivery(ctx context.Context, c *github.Client, repos []RepoID, o FetchOptions) DeliveryRaw {
	if o.MaxPRs <= 0 {
		o.MaxPRs = 50
	}
	if o.DeployWorkflow == nil {
		o.DeployWorkflow = regexp.MustCompile(`(?i)deploy|release`)
	}
	if o.IncidentLabel == "" {
		o.IncidentLabel = "incident"
	}
	raw := DeliveryRaw{FetchedAt: time.Now(), Sources: map[string]string{}, Errors: map[string]string{}, Available: true,
		Deploys: []Deploy{}, PRs: []PR{}, Incidents: []Incident{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 3)
	for _, r := range repos {
		wg.Add(1)
		sem <- struct{}{}
		go func(r RepoID) {
			defer wg.Done()
			defer func() { <-sem }()
			deps, src, err1 := fetchDeploys(ctx, c, r, o)
			prs, err2 := fetchPRs(ctx, c, r, o)
			incs, err3 := fetchIncidents(ctx, c, r, o)
			mu.Lock()
			defer mu.Unlock()
			raw.Deploys = append(raw.Deploys, deps...)
			raw.PRs = append(raw.PRs, prs...)
			raw.Incidents = append(raw.Incidents, incs...)
			if src != "" {
				raw.Sources[r.Name] = src
			}
			for _, err := range []error{err1, err2, err3} {
				if err != nil {
					raw.Errors[r.Name] = err.Error()
					break
				}
			}
		}(r)
	}
	wg.Wait()
	return raw
}

func fetchDeploys(ctx context.Context, c *github.Client, r RepoID, o FetchOptions) ([]Deploy, string, error) {
	var out []Deploy
	// 1. GitHub Deployments (successful ones in production-like environments).
	opts := &gh.DeploymentsListOptions{ListOptions: gh.ListOptions{PerPage: 100}}
	for page := 0; page < 5; page++ {
		ds, resp, err := c.Repositories.ListDeployments(ctx, r.Owner, r.Name, opts)
		if err != nil {
			return nil, "", fmt.Errorf("deployments: %w", err)
		}
		stop := false
		for _, d := range ds {
			at := d.GetCreatedAt().Time
			if at.Before(o.Since) {
				stop = true
				break
			}
			out = append(out, Deploy{Repo: r.Name, At: at, SHA: d.GetSHA(), Name: d.GetEnvironment(), Source: "deployments"})
		}
		if stop || resp.NextPage == 0 {
			break
		}
		opts.Page = resp.NextPage
	}
	if len(out) > 0 {
		return out, "deployments", nil
	}
	// 2. Releases.
	lo := &gh.ListOptions{PerPage: 100}
	for page := 0; page < 5; page++ {
		rs, resp, err := c.Repositories.ListReleases(ctx, r.Owner, r.Name, lo)
		if err != nil {
			return nil, "", fmt.Errorf("releases: %w", err)
		}
		stop := false
		for _, rel := range rs {
			if rel.GetDraft() {
				continue
			}
			at := rel.GetPublishedAt().Time
			if at.Before(o.Since) {
				stop = true
				break
			}
			out = append(out, Deploy{Repo: r.Name, At: at, Name: rel.GetTagName(), Source: "releases"})
		}
		if stop || resp.NextPage == 0 {
			break
		}
		lo.Page = resp.NextPage
	}
	if len(out) > 0 {
		return out, "releases", nil
	}
	// 3. Successful runs of workflows named like deploy/release.
	wo := &gh.ListWorkflowRunsOptions{Status: "success", Created: ">=" + o.Since.Format("2006-01-02"), ListOptions: gh.ListOptions{PerPage: 100}}
	for page := 0; page < 5; page++ {
		runs, resp, err := c.Actions.ListRepositoryWorkflowRuns(ctx, r.Owner, r.Name, wo)
		if err != nil {
			return nil, "", fmt.Errorf("workflow runs: %w", err)
		}
		for _, run := range runs.WorkflowRuns {
			if o.DeployWorkflow.MatchString(run.GetName()) {
				out = append(out, Deploy{Repo: r.Name, At: run.GetUpdatedAt().Time, SHA: run.GetHeadSHA(), Name: run.GetName(), Source: "workflows"})
			}
		}
		if resp.NextPage == 0 {
			break
		}
		wo.Page = resp.NextPage
	}
	if len(out) > 0 {
		return out, "workflows", nil
	}
	return out, "", nil
}

func fetchPRs(ctx context.Context, c *github.Client, r RepoID, o FetchOptions) ([]PR, error) {
	var out []PR
	opts := &gh.PullRequestListOptions{State: "all", Sort: "updated", Direction: "desc", ListOptions: gh.ListOptions{PerPage: 100}}
	detailed := 0
	for page := 0; page < 5; page++ {
		prs, resp, err := c.PullRequests.List(ctx, r.Owner, r.Name, opts)
		if err != nil {
			return out, fmt.Errorf("pull requests: %w", err)
		}
		stop := false
		for _, p := range prs {
			if p.GetUpdatedAt().Before(o.Since) {
				stop = true
				break
			}
			pr := PR{Repo: r.Name, Number: p.GetNumber(), Title: p.GetTitle(), CreatedAt: p.GetCreatedAt().Time, Open: p.GetState() == "open", MergeSHA: p.GetMergeCommitSHA()}
			for _, l := range p.Labels {
				pr.Labels = append(pr.Labels, l.GetName())
			}
			if t := p.GetMergedAt().Time; !t.IsZero() {
				pr.MergedAt = &t
			}
			if t := p.GetClosedAt().Time; !t.IsZero() {
				pr.ClosedAt = &t
			}
			if pr.MergedAt != nil && detailed < o.MaxPRs {
				detailed++
				enrichPR(ctx, c, r, &pr)
			}
			out = append(out, pr)
		}
		if stop || resp.NextPage == 0 {
			break
		}
		opts.Page = resp.NextPage
	}
	return out, nil
}

func enrichPR(ctx context.Context, c *github.Client, r RepoID, pr *PR) {
	if full, _, err := c.PullRequests.Get(ctx, r.Owner, r.Name, pr.Number); err == nil {
		pr.Size = full.GetAdditions() + full.GetDeletions()
	}
	if revs, _, err := c.PullRequests.ListReviews(ctx, r.Owner, r.Name, pr.Number, &gh.ListOptions{PerPage: 30}); err == nil {
		for _, rv := range revs {
			t := rv.GetSubmittedAt().Time
			if !t.IsZero() && (pr.FirstReview == nil || t.Before(*pr.FirstReview)) {
				pr.FirstReview = &t
			}
		}
	}
	if commits, _, err := c.PullRequests.ListCommits(ctx, r.Owner, r.Name, pr.Number, &gh.ListOptions{PerPage: 100}); err == nil {
		for _, cm := range commits {
			t := cm.GetCommit().GetAuthor().GetDate().Time
			if !t.IsZero() && (pr.FirstCommit == nil || t.Before(*pr.FirstCommit)) {
				pr.FirstCommit = &t
			}
		}
	}
}

func fetchIncidents(ctx context.Context, c *github.Client, r RepoID, o FetchOptions) ([]Incident, error) {
	var out []Incident
	issues, _, err := c.Issues.ListByRepo(ctx, r.Owner, r.Name, &gh.IssueListByRepoOptions{State: "all", Labels: []string{o.IncidentLabel}, Since: o.Since, ListOptions: gh.ListOptions{PerPage: 100}})
	if err != nil {
		return nil, fmt.Errorf("issues: %w", err)
	}
	for _, is := range issues {
		if is.IsPullRequest() {
			continue
		}
		inc := Incident{Repo: r.Name, OpenedAt: is.GetCreatedAt().Time}
		if t := is.GetClosedAt().Time; !t.IsZero() {
			inc.ClosedAt = &t
		}
		out = append(out, inc)
	}
	return out, nil
}

var (
	coverageArtifactRe = regexp.MustCompile(`(?i)coverage|lcov|jacoco|cobertura`)
	lcovLF             = regexp.MustCompile(`(?m)^LF:(\d+)`)
	lcovLH             = regexp.MustCompile(`(?m)^LH:(\d+)`)
	coberturaRe        = regexp.MustCompile(`<coverage[^>]*\sline-rate="([0-9.]+)"`)
	jacocoRe           = regexp.MustCompile(`<counter type="LINE" missed="(\d+)" covered="(\d+)"/>\s*(?:<counter[^>]*/>\s*)*</report>`)
)

// FetchCoverage reads the newest coverage report published as a GitHub
// Actions artifact (lcov, Cobertura or JaCoCo). Nil when there is none.
func FetchCoverage(ctx context.Context, c *github.Client, r RepoID) *float64 {
	list, _, err := c.Actions.ListArtifacts(ctx, r.Owner, r.Name, &gh.ListArtifactsOptions{ListOptions: gh.ListOptions{PerPage: 50}})
	if err != nil {
		return nil
	}
	for _, a := range list.Artifacts {
		if a.GetExpired() || !coverageArtifactRe.MatchString(a.GetName()) || a.GetSizeInBytes() > 20<<20 {
			continue
		}
		u, _, err := c.Actions.DownloadArtifact(ctx, r.Owner, r.Name, a.GetID(), 3)
		if err != nil || u == nil {
			continue
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
		if err != nil {
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 25<<20))
		_ = resp.Body.Close()
		if err != nil {
			continue
		}
		if v := ParseCoverageZip(body); v != nil {
			return v
		}
	}
	return nil
}

// ParseCoverageZip finds a coverage report in an artifact zip.
func ParseCoverageZip(data []byte) *float64 {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil
	}
	for _, f := range zr.File {
		if f.UncompressedSize64 > 50<<20 {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(rc, 50<<20))
		_ = rc.Close()
		if v := ParseCoverage(f.Name, b); v != nil {
			return v
		}
	}
	return nil
}

// ParseCoverage parses one lcov, Cobertura or JaCoCo report (line coverage %).
func ParseCoverage(name string, b []byte) *float64 {
	s := string(b)
	round := func(v float64) *float64 { v = float64(int(v*10+0.5)) / 10; return &v }
	if strings.HasSuffix(name, ".info") || strings.Contains(s, "\nLF:") {
		lf, lh := 0, 0
		for _, m := range lcovLF.FindAllStringSubmatch(s, -1) {
			n, _ := strconv.Atoi(m[1])
			lf += n
		}
		for _, m := range lcovLH.FindAllStringSubmatch(s, -1) {
			n, _ := strconv.Atoi(m[1])
			lh += n
		}
		if lf > 0 {
			return round(float64(lh) * 100 / float64(lf))
		}
	}
	if m := coberturaRe.FindStringSubmatch(s); m != nil {
		v, err := strconv.ParseFloat(m[1], 64)
		if err == nil {
			return round(v * 100)
		}
	}
	if m := jacocoRe.FindStringSubmatch(s); m != nil {
		missed, _ := strconv.Atoi(m[1])
		covered, _ := strconv.Atoi(m[2])
		if missed+covered > 0 {
			return round(float64(covered) * 100 / float64(missed+covered))
		}
	}
	return nil
}
