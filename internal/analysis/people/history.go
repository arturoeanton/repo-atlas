package people

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/gitlog"
	"github.com/arturoeanton/repo-atlas/internal/gitexec"
)

const (
	recSep = "\x1e"
	fldSep = "\x1f"
	// maxLogBytes caps `git log` output.
	maxLogBytes = 64 << 20
	// maxFilesPerCommit ignores the file list of huge commits (vendoring,
	// mass renames): they say nothing about who knows an area.
	maxFilesPerCommit = 400
)

// commit is one non-merge commit of the window. The email is read only to
// merge identities and is dropped right after.
type commit struct {
	sha     string
	key     string // identity key (resolved to a root later)
	when    time.Time
	subject string
	files   []string
}

// readHistory runs `git log` over the checkout (newest first).
func readHistory(ctx context.Context, dir string, max int, ids *identities) ([]commit, error) {
	if max <= 0 {
		max = 500
	}
	cmd := gitexec.Command(ctx, "", "-C", dir, "-c", "core.quotepath=off", "log", "--no-merges", "--no-show-signature",
		"--no-ext-diff", "--no-textconv", "--no-mailmap", "--no-renames", "-n", strconv.Itoa(max), "--date=iso-strict", "--name-only",
		"--format="+recSep+"%H"+fldSep+"%an"+fldSep+"%ae"+fldSep+"%ad"+fldSep+"%s")
	out, err := gitexec.Output(cmd, maxLogBytes)
	if err != nil && !errors.Is(err, gitexec.ErrOutputTooLarge) {
		return nil, err
	}
	out = gitlog.Clean(out)
	var commits []commit
	for _, rec := range strings.Split(string(out), recSep) {
		rec = strings.TrimSpace(rec)
		if rec == "" {
			continue
		}
		sc := bufio.NewScanner(bytes.NewBufferString(rec))
		sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
		if !sc.Scan() {
			continue
		}
		h := strings.SplitN(sc.Text(), fldSep, 5)
		if len(h) < 5 || len(h[0]) < 7 {
			continue
		}
		when, err := time.Parse(time.RFC3339, h[3])
		if err != nil {
			continue
		}
		c := commit{sha: h[0], key: ids.add(h[1], h[2]), when: when, subject: trimText(h[4], 160)}
		for sc.Scan() {
			if f := strings.TrimSpace(sc.Text()); f != "" && len(c.files) <= maxFilesPerCommit {
				c.files = append(c.files, f)
			}
		}
		if len(c.files) > maxFilesPerCommit {
			c.files = nil
		}
		commits = append(commits, c)
	}
	return commits, nil
}

// isShallow reports whether the checkout is a shallow clone and returns the
// boundary commits (their lines predate the analyzed history).
func isShallow(ctx context.Context, dir string) (bool, map[string]bool) {
	out, err := gitexec.Output(gitexec.Command(ctx, "", "-C", dir, "rev-parse", "--is-shallow-repository"), 1024)
	if err != nil || strings.TrimSpace(string(out)) != "true" {
		return false, nil
	}
	set := map[string]bool{}
	// .git/shallow lists the grafted commits. Read it as text (never run it).
	b, err := readLimited(filepath.Join(dir, ".git", "shallow"), 1<<20)
	if err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if l = strings.TrimSpace(l); len(l) >= 40 {
				set[l] = true
			}
		}
	}
	return true, set
}

func readLimited(path string, max int64) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > max {
		return nil, errors.New("no es un archivo regular")
	}
	return os.ReadFile(path)
}

var emailRe = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)

// trimText masks emails and cuts a text to n runes on a word boundary when
// possible.
func trimText(s string, n int) string {
	s = emailRe.ReplaceAllString(s, "[email]")
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\t' {
			return ' '
		}
		return r
	}, s))
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	cut := string(r[:n])
	if i := strings.LastIndex(cut, " "); i > n*2/3 {
		cut = cut[:i]
	}
	return strings.TrimSpace(cut) + "…"
}
