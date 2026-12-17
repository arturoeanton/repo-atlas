package graph

import (
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/config"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Client is an external client of a repo, as the topology shows it: a type
// from a package that receives the repo's data calls. It becomes an edge when
// its Target is known: read from the code (a setting the code uses) or
// declared by a person.
type Client struct {
	Repo string `json:"repo"`
	model.ExternalClient
}

// nameWords splits a repo or config name into lowercased words:
// «Acme.Microservice.DataGateway» → acme, microservice, datagateway.
func nameWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})
}

// SuggestTargets resolves where each repo's settings point. A key whose value
// is a service address and whose first section names exactly one other repo
// of the workspace («DataGateway:BaseUri = http://…» and a repo named
// «Acme.Microservice.DataGateway») is:
//   - a ConfigLink when the repo's code reads that section
//     (GetSection("DataGateway"), DataGatewayOptions…): an edge with
//     confidence «media», and the target of its package clients;
//   - otherwise only a suggestion on the clients, for a person to confirm.
//
// Clients with a declared target keep it.
func SuggestTargets(repos []model.RepoResult) {
	for i := range repos {
		r := &repos[i]
		r.ConfigLinks = nil
		var keys []string
		for k := range r.Config.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var sug *model.ClientSuggestion
		ambiguous := false
		linked := map[string]bool{}
		for _, k := range keys {
			v := strings.Trim(strings.TrimSpace(r.Config.Env[k]), `"'`)
			if !config.IsServiceAddress(v) {
				continue
			}
			section := config.Section(k)
			sw := strings.Join(nameWords(section), "")
			if len(sw) < 4 {
				continue
			}
			target := ""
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
				if target != "" && target != o.Repo.Name {
					target = "\x00" // the section names several repos
					break
				}
				target = o.Repo.Name
			}
			if target == "" || target == "\x00" {
				continue
			}
			ev := model.Evidence{Repo: r.Repo.Name, Path: r.Config.EnvSource[k], Snippet: k + " = " + v}
			if code, ok := r.Config.Used[strings.ToLower(section)]; ok {
				if !linked[target] {
					linked[target] = true
					scheme := ""
					if j := strings.Index(v, "://"); j > 0 {
						scheme = strings.ToLower(v[:j])
					}
					r.ConfigLinks = append(r.ConfigLinks, model.ConfigLink{Repo: target, Key: k, Scheme: scheme, Evidence: ev, Code: code})
				}
				continue
			}
			if sug != nil && sug.Repo != target {
				ambiguous = true
			}
			if sug == nil {
				sug = &model.ClientSuggestion{Repo: target, Key: k, Evidence: ev}
			}
		}
		if len(r.Clients) == 0 {
			continue
		}
		cs := append([]model.ExternalClient(nil), r.Clients...)
		for j := range cs {
			switch {
			case cs[j].Target != "" && cs[j].TargetBy != model.TargetByCode:
				// declared by a person; when the code says the same, the
				// code is what it is known by (the person added the entry)
				if len(r.ConfigLinks) == 1 && r.ConfigLinks[0].Repo == cs[j].Target {
					cs[j].TargetBy = model.TargetByCode
				}
			case len(r.ConfigLinks) == 1:
				cs[j].Target, cs[j].TargetBy, cs[j].Suggest = r.ConfigLinks[0].Repo, model.TargetByCode, nil
			case sug != nil && !ambiguous && len(r.ConfigLinks) == 0:
				s := *sug
				cs[j].Target, cs[j].TargetBy, cs[j].Suggest = "", "", &s
			}
		}
		r.Clients = cs
	}
}

// configEdges adds the ConfigLinks no client edge already draws: a service
// that calls another through a setting the code reads.
func configEdges(repos []model.RepoResult, byName map[string]*model.RepoResult, add func(from, to, kind, proto, label, conf string, ev model.Evidence) *Edge) {
	for _, r := range repos {
		for _, l := range r.ConfigLinks {
			if byName[l.Repo] == nil || l.Repo == r.Repo.Name {
				continue
			}
			viaClient := false
			for _, c := range r.Clients {
				viaClient = viaClient || c.Target == l.Repo
			}
			if viaClient {
				continue
			}
			proto := "HTTP"
			if strings.HasPrefix(l.Scheme, "grpc") {
				proto = "gRPC"
			}
			add(RepoNodeID(r.Repo.Name), RepoNodeID(l.Repo), EdgeSync, proto, l.Key, model.ConfMedium, l.Evidence)
			add(RepoNodeID(r.Repo.Name), RepoNodeID(l.Repo), EdgeSync, proto, l.Key, model.ConfMedium, l.Code)
		}
	}
}

// clientEdges adds one edge per client target (declared, or read from code).
func clientEdges(repos []model.RepoResult, byName map[string]*model.RepoResult, add func(from, to, kind, proto, label, conf string, ev model.Evidence) *Edge) []Client {
	var out []Client
	for _, r := range repos {
		for _, c := range r.Clients {
			out = append(out, Client{Repo: r.Repo.Name, ExternalClient: c})
			if c.Target == "" || c.Target == r.Repo.Name || byName[c.Target] == nil {
				continue
			}
			conf := model.ConfDeclared
			evs := c.Evidence
			if c.TargetBy == model.TargetByCode {
				// Read from the code: the setting and where the code reads it.
				conf = model.ConfMedium
				for _, l := range r.ConfigLinks {
					if l.Repo == c.Target {
						evs = append([]model.Evidence{l.Evidence, l.Code}, evs...)
					}
				}
			}
			var e *Edge
			for _, ev := range evs {
				e = add(RepoNodeID(r.Repo.Name), RepoNodeID(c.Target), EdgeSync, "cliente", c.Type, conf, ev)
			}
			if e != nil && !strings.Contains(e.Label, c.Type) {
				e.Label += ", " + c.Type
			}
		}
	}
	return out
}
