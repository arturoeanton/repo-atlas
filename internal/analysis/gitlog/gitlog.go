// Package gitlog reads the history of a cloned repo with `git log` (static:
// it never runs code from the repo) to compute churn and bus factor.
package gitlog

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/gitexec"
)

const sep = "\x1e"

// maxLogBytes caps `git log` output (a commit touching a million files).
const maxLogBytes = 64 << 20

// Clean drops NUL bytes and replaces invalid UTF-8.
func Clean(b []byte) []byte {
	b = bytes.ReplaceAll(b, []byte{0}, nil)
	if !utf8.Valid(b) {
		b = bytes.ToValidUTF8(b, []byte("\uFFFD"))
	}
	return b
}

// Read returns git stats for the checkout at dir. If dir is not a git repo
// Available is false and the UI shows "—".
func Read(ctx context.Context, dir string, now time.Time, maxCommits int) model.GitStats {
	st := model.GitStats{Churn90: map[string]int{}, Authors90: map[string]int{}, Churn30: map[string]int{}, Churn365: map[string]int{}}
	if !IsRepoRoot(ctx, dir) {
		return st
	}
	cmd := gitexec.Command(ctx, "", "-C", dir, "-c", "core.quotepath=off", "log", "--no-merges", "--no-show-signature",
		"--no-ext-diff", "--no-textconv", "--no-mailmap", "-n", itoa(maxCommits), "--date=iso-strict", "--name-only",
		"--format="+sep+"%H%x1f%an%x1f%ae%x1f%ad%x1f%s")
	out, err := gitexec.Output(cmd, maxLogBytes)
	if (err != nil && !errors.Is(err, gitexec.ErrOutputTooLarge)) || len(out) == 0 {
		return st
	}
	// Author names, subjects and paths come from the repo: strip NUL and
	// invalid UTF-8 (they break Postgres text/jsonb columns).
	out = Clean(out)
	st.Available = true
	cutoff := now.AddDate(0, 0, -90)
	cut30, cut365 := now.AddDate(0, 0, -30), now.AddDate(0, 0, -365)
	allAuthors := map[string]int{}
	for _, rec := range strings.Split(string(out), sep) {
		rec = strings.TrimSpace(rec)
		if rec == "" {
			continue
		}
		sc := bufio.NewScanner(bytes.NewBufferString(rec))
		if !sc.Scan() {
			continue
		}
		h := strings.Split(sc.Text(), "\x1f")
		if len(h) < 5 {
			continue
		}
		// The email (h[2]) is not kept: only names are shown (privacy).
		c := model.Commit{SHA: h[0], Author: h[1], Date: h[3], Subject: h[4]}
		for sc.Scan() {
			if f := strings.TrimSpace(sc.Text()); f != "" {
				c.Files = append(c.Files, f)
			}
		}
		st.Commits++
		if st.LastCommit == "" {
			st.LastCommit = c.Date
		}
		st.FirstCommit = c.Date
		allAuthors[c.Author]++
		when, err := time.Parse(time.RFC3339, c.Date)
		if err == nil && when.After(cut365) {
			for _, f := range c.Files {
				st.Churn365[f]++
				if when.After(cut30) {
					st.Churn30[f]++
				}
			}
		}
		if err == nil && when.After(cutoff) {
			st.Authors90[c.Author]++
			for _, f := range c.Files {
				st.Churn90[f]++
			}
		}
		if len(st.Recent) < 200 {
			if len(c.Files) > 30 {
				c.Files = c.Files[:30]
			}
			st.Recent = append(st.Recent, c)
		}
	}
	authors := st.Authors90
	if len(authors) == 0 {
		authors = allAuthors
	}
	if bf := busFactor(authors); bf > 0 {
		st.BusFactor = &bf
	}
	return st
}

// busFactor is the smallest number of people that concentrate 50 % of the commits.
func busFactor(counts map[string]int) int {
	var xs []int
	total := 0
	for _, n := range counts {
		xs = append(xs, n)
		total += n
	}
	if total == 0 {
		return 0
	}
	sort.Sort(sort.Reverse(sort.IntSlice(xs)))
	acc := 0
	for i, n := range xs {
		acc += n
		if acc*2 >= total {
			return i + 1
		}
	}
	return len(xs)
}

// IsRepoRoot reports whether dir is the top level of its own git repository
// (and not a folder inside another repo).
func IsRepoRoot(ctx context.Context, dir string) bool {
	out, err := gitexec.Output(gitexec.Command(ctx, "", "-C", dir, "rev-parse", "--show-toplevel"), 64*1024)
	if err != nil {
		return false
	}
	a, err1 := filepath.EvalSymlinks(strings.TrimSpace(string(out)))
	b, err2 := filepath.EvalSymlinks(dir)
	if err1 != nil || err2 != nil {
		return false
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// HeadSHA returns the current commit of a checkout.
func HeadSHA(ctx context.Context, dir string) string {
	if !IsRepoRoot(ctx, dir) {
		return ""
	}
	out, err := gitexec.Output(gitexec.Command(ctx, "", "-C", dir, "rev-parse", "--verify", "HEAD^{commit}"), 1024)
	if err != nil {
		return ""
	}
	sha := strings.TrimSpace(string(out))
	if !shaRe.MatchString(sha) {
		return ""
	}
	return sha
}

var shaRe = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

func itoa(n int) string {
	if n <= 0 {
		n = 500
	}
	return strconv.Itoa(n)
}
