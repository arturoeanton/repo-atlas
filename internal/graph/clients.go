package graph

import (
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Client is an external client of a repo, as the topology shows it: a type
// from a package that receives the repo's data calls. It becomes an edge only
// when a person confirms where it goes (Target).
type Client struct {
	Repo string `json:"repo"`
	model.ExternalClient
}

var urlValueRe = regexp.MustCompile(`^(?i)(https?|grpcs?)://\S+$|^[A-Za-z0-9.-]+:\d{2,5}$`)

// nameWords splits a repo or config name into lowercased words:
// «Siigo.Microservice.DataGateway» → siigo, microservice, datagateway.
func nameWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})
}

// SuggestTargets fills Clients[].Suggest: a configuration key whose value is
// a service address and whose first section names exactly one other repo
// of the workspace («DataGateway:BaseUri = http://…» and a repo named
// «Siigo.Microservice.DataGateway»). It is a suggestion: the edge exists
// only when a person confirms it.
func SuggestTargets(repos []model.RepoResult) {
	for i := range repos {
		r := &repos[i]
		if len(r.Clients) == 0 {
			continue
		}
		var keys []string
		for k := range r.Config.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var sug *model.ClientSuggestion
		ambiguous := false
		for _, k := range keys {
			v := strings.Trim(strings.TrimSpace(r.Config.Env[k]), `"'`)
			if !urlValueRe.MatchString(v) {
				continue
			}
			section := k
			for _, sep := range []string{":", "__"} {
				if i := strings.Index(section, sep); i > 0 {
					section = section[:i]
				}
			}
			sw := strings.Join(nameWords(section), "")
			if len(sw) < 4 {
				continue
			}
			for _, o := range repos {
				if o.Repo.Name == r.Repo.Name {
					continue
				}
				words := nameWords(o.Repo.Name)
				for _, s := range o.Config.ServiceNames {
					words = append(words, strings.Join(nameWords(s), ""))
				}
				if !contains(words, sw) {
					continue
				}
				if sug != nil && sug.Repo != o.Repo.Name {
					ambiguous = true
				}
				if sug == nil {
					sug = &model.ClientSuggestion{Repo: o.Repo.Name, Key: k, Evidence: model.Evidence{Repo: r.Repo.Name, Path: r.Config.EnvSource[k], Snippet: k + " = " + v}}
				}
			}
		}
		if sug == nil || ambiguous {
			continue
		}
		cs := append([]model.ExternalClient(nil), r.Clients...)
		for j := range cs {
			if cs[j].Target == "" {
				s := *sug
				cs[j].Suggest = &s
			}
		}
		r.Clients = cs
	}
}

// clientEdges adds one edge per confirmed client target.
func clientEdges(repos []model.RepoResult, byName map[string]*model.RepoResult, add func(from, to, kind, proto, label, conf string, ev model.Evidence) *Edge) []Client {
	var out []Client
	for _, r := range repos {
		for _, c := range r.Clients {
			out = append(out, Client{Repo: r.Repo.Name, ExternalClient: c})
			if c.Target == "" || c.Target == r.Repo.Name || byName[c.Target] == nil {
				continue
			}
			var e *Edge
			for _, ev := range c.Evidence {
				e = add(RepoNodeID(r.Repo.Name), RepoNodeID(c.Target), EdgeSync, "cliente", c.Type, model.ConfDeclared, ev)
			}
			if e != nil && !strings.Contains(e.Label, c.Type) {
				e.Label += ", " + c.Type
			}
		}
	}
	return out
}
