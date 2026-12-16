package ai

import (
	"regexp"
	"strconv"
	"strings"
)

// Citation points to code ({repo, path, line_start, line_end}) or to a node.
type Citation struct {
	Repo      string `json:"repo,omitempty"`
	Path      string `json:"path,omitempty"`
	LineStart int    `json:"line_start,omitempty"`
	LineEnd   int    `json:"line_end,omitempty"`
	NodeID    string `json:"node_id,omitempty"`
}

var (
	fileCiteRe = regexp.MustCompile(`\[([A-Za-z0-9_.\-]+)/([^\]\s:]+):(\d+)(?:-(\d+))?\]`)
	nodeCiteRe = regexp.MustCompile(`\[node:([a-z]+:[A-Za-z0-9_.\-]+)\]`)
)

// ExtractCitations finds citations in a text and keeps only those that exist
// in the analysis (file present, line within range; node present).
func ExtractCitations(w *Workspace, text string) []Citation {
	var out []Citation
	seen := map[string]bool{}
	for _, m := range fileCiteRe.FindAllStringSubmatch(text, -1) {
		c, ok := ValidateFile(w, m[1], m[2], atoi(m[3]), atoi(m[4]))
		if ok && !seen[c.Repo+c.Path+m[3]] {
			seen[c.Repo+c.Path+m[3]] = true
			out = append(out, c)
		}
	}
	for _, m := range nodeCiteRe.FindAllStringSubmatch(text, -1) {
		t := Tools{W: w}
		if t.hasNode(m[1]) && !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, Citation{NodeID: m[1]})
		}
	}
	if out == nil {
		out = []Citation{}
	}
	return out
}

// ValidateFile resolves a (possibly shortened) path and checks the lines.
func ValidateFile(w *Workspace, repo, path string, start, end int) (Citation, bool) {
	files := w.Result.Sources[repo]
	if files == nil || (w.Allowed != nil && !w.Allowed[repo]) {
		return Citation{}, false
	}
	path = strings.TrimPrefix(path, "./")
	if _, ok := files[path]; !ok {
		found := ""
		for p := range files {
			if strings.HasSuffix(p, "/"+path) || strings.HasSuffix(p, path) && strings.Contains(path, "/") {
				if found == "" || len(p) < len(found) {
					found = p
				}
			}
		}
		if found == "" {
			return Citation{}, false
		}
		path = found
	}
	n := w.FileLines(repo, path)
	if start <= 0 {
		start = 1
	}
	if start > n {
		return Citation{}, false
	}
	if end < start {
		end = start
	}
	if end > n {
		end = n
	}
	return Citation{Repo: repo, Path: path, LineStart: start, LineEnd: end}, true
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

// CheckCitations returns the valid citations of a text and how many
// citation markers in it point to nothing in the analysis (invented files,
// lines out of range, hidden repos, unknown nodes).
func CheckCitations(w *Workspace, text string) ([]Citation, int) {
	invalid := 0
	t := Tools{W: w}
	for _, m := range fileCiteRe.FindAllStringSubmatch(text, -1) {
		if _, ok := ValidateFile(w, m[1], m[2], atoi(m[3]), atoi(m[4])); !ok {
			invalid++
		}
	}
	for _, m := range nodeCiteRe.FindAllStringSubmatch(text, -1) {
		if !t.hasNode(m[1]) {
			invalid++
		}
	}
	return ExtractCitations(w, text), invalid
}

// Verified is the one rule behind every «verificado / no verificado» mark
// (agent, theory FAQ, fix): at least one valid file citation and no
// citation that fails validation.
func Verified(cites []Citation, invalid int) bool {
	if invalid > 0 {
		return false
	}
	for _, c := range cites {
		if c.Path != "" {
			return true
		}
	}
	return false
}
