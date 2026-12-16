package ai

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/summary"
)

// Mention kinds the chat can reference with «@».
const (
	MentionRepo      = "repo"
	MentionFile      = "file"
	MentionEndpoint  = "endpoint" // a flow: HTTP route, gRPC method, consumer, cron…
	MentionTable     = "table"
	MentionComponent = "component" // infrastructure node of the topology
	MentionMachine   = "machine"
)

// MentionRef is what the UI sends: an exact id picked from the suggestions.
type MentionRef struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// Mention is a suggestion (and a resolved reference).
type Mention struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
	Repo   string `json:"repo,omitempty"`
	score  int
}

// MaxMentions bounds the references of one message.
const MaxMentions = 10

func (w *Workspace) visible(repo string) bool {
	return repo == "" || w.Allowed == nil || w.Allowed[repo]
}

// FileMentionID joins repo and path; repo names never contain ":".
func FileMentionID(repo, p string) string { return repo + ":" + p }

// candidates lists every referenceable thing of the workspace the user can
// see. Labels come from the analysis (never from the user's text).
func (w *Workspace) candidates(withFiles bool) []Mention {
	var out []Mention
	kindLabel := map[string]string{}
	for _, c := range w.Result.Summaries {
		kindLabel[c.Repo] = c.KindLabel
	}
	for _, r := range w.Result.Repos {
		if !w.visible(r.Repo.Name) {
			continue
		}
		out = append(out, Mention{Kind: MentionRepo, ID: r.Repo.Name, Label: r.Repo.Name, Detail: orDefault(kindLabel[r.Repo.Name], "repositorio"), Repo: r.Repo.Name})
		if withFiles {
			for _, f := range r.Files {
				// Copied libraries and minified bundles are not what anyone means by
				// «@user» (jquery.spectrum-de.js…).
				if summary.Vendored(f.Path, nil) {
					continue
				}
				out = append(out, Mention{Kind: MentionFile, ID: FileMentionID(r.Repo.Name, f.Path), Label: path.Base(f.Path), Detail: f.Path, Repo: r.Repo.Name})
			}
		}
	}
	for _, f := range w.Result.Flows {
		if !w.visible(f.Repo) {
			continue
		}
		label := strings.TrimSpace(f.Method + " " + f.Route)
		if label == "" {
			label = f.Trigger
		}
		if label == "" {
			label = f.Name
		}
		// Handler and file tell two flows with the same route apart.
		var parts []string
		if f.Name != "" && f.Name != label && f.Name != f.Handler {
			parts = append(parts, f.Name)
		}
		if f.Handler != "" {
			parts = append(parts, f.Handler)
		}
		if f.File != "" {
			parts = append(parts, path.Base(f.File))
		}
		detail := strings.Join(parts, " · ")
		out = append(out, Mention{Kind: MentionEndpoint, ID: f.ID, Label: label, Detail: strings.Trim(detail, " ·"), Repo: f.Repo})
	}
	for _, t := range w.Result.DataModel.Tables {
		if !w.anyVisible(t.DefinedIn) {
			continue
		}
		kind := "tabla"
		if t.Kind != "" && t.Kind != "table" {
			kind = map[string]string{"collection": "colección", "keyspace": "keyspace", "bucket": "bucket", "index": "índice"}[t.Kind]
		}
		detail := kind
		if t.Entity != "" && !strings.EqualFold(t.Entity, t.Name) {
			detail += " · " + t.Entity
		}
		out = append(out, Mention{Kind: MentionTable, ID: t.ID, Label: t.Name, Detail: detail})
	}
	for _, n := range w.Result.Topology.Nodes {
		if n.Kind == "repo" || !w.visible(n.Repo) {
			continue
		}
		out = append(out, Mention{Kind: MentionComponent, ID: n.ID, Label: n.Label, Detail: n.Subtitle})
	}
	for _, r := range w.Result.Repos {
		if !w.visible(r.Repo.Name) {
			continue
		}
		for _, m := range r.StateMachines {
			label := m.Name
			if label == "" {
				label = m.Entity
			}
			out = append(out, Mention{Kind: MentionMachine, ID: m.ID, Label: label, Detail: "máquina de estados · " + m.Entity, Repo: r.Repo.Name})
		}
	}
	return out
}

func (w *Workspace) anyVisible(repos []string) bool {
	if w.Allowed == nil || len(repos) == 0 {
		return true
	}
	for _, r := range repos {
		if w.Allowed[r] {
			return true
		}
	}
	return false
}

var kindRank = map[string]int{MentionRepo: 0, MentionEndpoint: 1, MentionFile: 2, MentionTable: 3, MentionComponent: 4, MentionMachine: 5}

// matchScore ranks a candidate for the typed text: exact > prefix > word
// prefix > substring > in-order letters; 0 = no match.
func matchScore(q string, fields ...string) int {
	best := 0
	for i, f := range fields {
		f = strings.ToLower(f)
		s := 0
		switch {
		case f == q:
			s = 100
		case strings.HasPrefix(f, q):
			s = 80
		case wordPrefix(f, q):
			s = 60
		case strings.Contains(f, q):
			s = 40
		case i == 0 && subsequence(f, q): // scattered letters only on the name
			s = 10
		}
		if i > 0 { // secondary fields (path, detail) weigh less
			s = s * 3 / 4
		}
		best = max(best, s)
	}
	return best
}

func wordPrefix(s, q string) bool {
	for i := 1; i < len(s); i++ {
		if strings.ContainsRune("/._- :", rune(s[i-1])) && strings.HasPrefix(s[i:], q) {
			return true
		}
	}
	return false
}

func subsequence(s, q string) bool {
	if len(q) < 2 {
		return false
	}
	i := 0
	for _, r := range s {
		if i < len(q) && r == rune(q[i]) {
			i++
		}
	}
	return i == len(q)
}

// SearchMentions returns the best references for the text typed after «@».
// With no text it proposes a little of everything (no files).
func SearchMentions(w *Workspace, q string, limit int) []Mention {
	q = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(q, "@")))
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	cands := w.candidates(q != "")
	var out []Mention
	perKind := map[string]int{}
	for _, c := range cands {
		if q == "" {
			if perKind[c.Kind] >= 4 {
				continue
			}
			perKind[c.Kind]++
			c.score = 50
		} else if c.score = matchScore(q, c.Label, c.Detail, c.ID); c.score == 0 {
			continue
		}
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.score != b.score {
			return a.score > b.score
		}
		if kindRank[a.Kind] != kindRank[b.Kind] {
			return kindRank[a.Kind] < kindRank[b.Kind]
		}
		if len(a.Label) != len(b.Label) {
			return len(a.Label) < len(b.Label)
		}
		return a.ID < b.ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// ResolveMentions keeps the references that exist and are visible, and
// describes them for the model with the exact ids its tools take. Unknown
// ids are dropped (the UI only offers real ones; a forged id gets nothing).
func ResolveMentions(w *Workspace, refs []MentionRef) ([]Mention, string) {
	if len(refs) == 0 {
		return nil, ""
	}
	byKey := map[string]Mention{}
	for _, c := range w.candidates(true) {
		byKey[c.Kind+"\x00"+c.ID] = c
	}
	var got []Mention
	var lines []string
	seen := map[string]bool{}
	for _, r := range refs {
		k := r.Kind + "\x00" + r.ID
		m, ok := byKey[k]
		if !ok || seen[k] || len(got) >= MaxMentions {
			continue
		}
		seen[k] = true
		got = append(got, m)
		lines = append(lines, "- @"+m.Label+" → "+mentionHint(m))
	}
	if len(got) == 0 {
		return nil, ""
	}
	block := "El usuario marcó estas referencias con @ (existen en el análisis; úsalas tal cual con las herramientas indicadas):\n" + strings.Join(lines, "\n")
	return got, toolEnvelope("referencias", block)
}

func mentionHint(m Mention) string {
	switch m.Kind {
	case MentionRepo:
		return fmt.Sprintf("repositorio %q (get_repo_summary repo=%q)", m.ID, m.ID)
	case MentionFile:
		repo, p, _ := strings.Cut(m.ID, ":")
		return fmt.Sprintf("archivo %s/%s (read_file repo=%q path=%q)", repo, p, repo, p)
	case MentionEndpoint:
		return fmt.Sprintf("flujo/endpoint del repo %s, handler %s (get_flow id=%q)", m.Repo, orDefault(m.Detail, "—"), m.ID)
	case MentionTable:
		return fmt.Sprintf("%s %q (get_data_model table=%q)", m.Detail, m.Label, m.ID)
	case MentionComponent:
		return fmt.Sprintf("componente de infraestructura %s (query_graph op=neighbors node=%q)", m.Detail, m.ID)
	case MentionMachine:
		return fmt.Sprintf("máquina de estados del repo %s (get_state_machine id=%q)", m.Repo, m.ID)
	}
	return m.ID
}
