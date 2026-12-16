package people

import (
	"path"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// declaredOwners returns the CODEOWNERS owners of a path (the last matching
// rule wins, as on GitHub). Emails are dropped: only @users and @org/teams.
// dir marks an area (directory) rather than a file.
func declaredOwners(rules []model.OwnerRule, p string, dir bool) []string {
	var owners []string
	for _, r := range rules {
		if matchOwner(r.Pattern, p, dir) {
			owners = owners[:0]
			for _, o := range r.Owners {
				if strings.HasPrefix(o, "@") && !strings.Contains(o[1:], "@") {
					owners = append(owners, o)
				}
			}
		}
	}
	return append([]string{}, owners...)
}

// matchOwner implements the subset of gitignore patterns CODEOWNERS uses:
// "*", "/dir/", "dir/", "*.go", "/a/b/*", "docs/**", "**/logs".
func matchOwner(pattern, p string, dir bool) bool {
	pat := strings.TrimSpace(pattern)
	if pat == "" || strings.HasPrefix(pat, "!") {
		return false
	}
	if pat == "*" || pat == "/*" && !strings.Contains(p, "/") || pat == "**" {
		return true
	}
	anchored := strings.HasPrefix(pat, "/") || strings.Contains(strings.TrimSuffix(pat, "/"), "/")
	pat = strings.TrimPrefix(pat, "/")
	dirOnly := strings.HasSuffix(pat, "/")
	pat = strings.TrimSuffix(pat, "/")
	pat = strings.TrimSuffix(pat, "/**")
	segs := strings.Split(p, "/")
	// Candidates: every prefix of the path (a directory pattern owns what is
	// below it); for an unanchored pattern, every suffix start as well.
	for start := 0; start < len(segs); start++ {
		if anchored && start > 0 {
			break
		}
		for end := start + 1; end <= len(segs); end++ {
			cand := strings.Join(segs[start:end], "/")
			isDir := end < len(segs) || dir
			if dirOnly && !isDir {
				continue
			}
			if globMatch(pat, cand) {
				return true
			}
		}
	}
	return false
}

func globMatch(pat, s string) bool {
	if strings.Contains(pat, "**") {
		// "**/x" or "a/**/b": try every number of middle segments.
		i := strings.Index(pat, "**")
		pre, post := strings.TrimSuffix(pat[:i], "/"), strings.TrimPrefix(pat[i+2:], "/")
		segs := strings.Split(s, "/")
		for a := 0; a <= len(segs); a++ {
			head := strings.Join(segs[:a], "/")
			if pre != "" && !globMatch(pre, head) {
				continue
			}
			for b := a; b <= len(segs); b++ {
				tail := strings.Join(segs[b:], "/")
				if post == "" || globMatch(post, tail) {
					return true
				}
			}
		}
		return false
	}
	ok, err := path.Match(pat, s)
	return err == nil && ok
}
