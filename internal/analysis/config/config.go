// Package config reads deployment and application configuration (.env,
// docker-compose, Kubernetes, appsettings, application.yml) to learn the
// names a repo is reachable by, its environment variables, the
// infrastructure it talks to and its declared dependencies.
package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Parse extracts the configuration of a repo from its files.
func Parse(repo string, inv model.Inventory, src map[string][]byte) model.Config {
	c := model.Config{Env: map[string]string{}, EnvSource: map[string]string{}}
	svc := map[string]bool{}
	setEnv := func(k, v, from string) {
		if k == "" || v == "" {
			return
		}
		if _, ok := c.Env[k]; !ok {
			c.Env[k] = v
			c.EnvSource[k] = from
		}
	}
	paths := make([]string, 0, len(src))
	for p := range src {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		b := src[p]
		base := strings.ToLower(filepath.Base(p))
		ext := filepath.Ext(base)
		switch {
		case strings.HasPrefix(base, ".env"):
			for _, ln := range strings.Split(string(b), "\n") {
				ln = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(ln), "export "))
				if ln == "" || strings.HasPrefix(ln, "#") {
					continue
				}
				if k, v, ok := strings.Cut(ln, "="); ok {
					setEnv(strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`), p)
				}
			}
		case contains(inv.Compose, p):
			parseCompose(p, b, svc, setEnv)
		case contains(inv.K8s, p):
			parseK8s(p, b, svc, setEnv)
		case contains(inv.Helm, p):
			parseK8s(p, renderHelm(p, src), svc, setEnv)
		case strings.HasPrefix(base, "appsettings") && ext == ".json":
			var m map[string]any
			if json.Unmarshal(b, &m) == nil {
				flatten("", ":", m, func(k, v string) { setEnv(k, v, p) })
			}
		case (strings.HasPrefix(base, "application") || strings.HasPrefix(base, "bootstrap")) && (ext == ".yml" || ext == ".yaml"):
			var m map[string]any
			if yaml.Unmarshal(b, &m) == nil {
				flatten("", ".", m, func(k, v string) { setEnv(k, v, p) })
			}
		case strings.HasPrefix(base, "application") && ext == ".properties":
			for _, ln := range strings.Split(string(b), "\n") {
				if k, v, ok := strings.Cut(strings.TrimSpace(ln), "="); ok && !strings.HasPrefix(ln, "#") {
					setEnv(strings.TrimSpace(k), strings.TrimSpace(v), p)
				}
			}
		}
	}
	for s := range svc {
		c.ServiceNames = append(c.ServiceNames, s)
	}
	sort.Strings(c.ServiceNames)
	c.Infra = detectInfra(repo, c.Env, c.EnvSource, src, inv)
	c.Services = Services(repo, inv, src, c.Env)
	c.Dependencies, c.ModuleName = parseDependencies(repo, src, inv)
	c.Used = usedSections(c, src)
	for k, ev := range c.Used {
		ev.Repo = repo
		c.Used[k] = ev
	}
	return c
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func flatten(prefix, sep string, v any, emit func(k, v string)) {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			key := k
			if prefix != "" {
				key = prefix + sep + k
			}
			flatten(key, sep, x, emit)
		}
	case []any:
		for i, x := range t {
			flatten(fmt.Sprintf("%s%s%d", prefix, sep, i), sep, x, emit)
		}
	case nil:
	default:
		emit(prefix, fmt.Sprint(t))
	}
}

func parseCompose(p string, b []byte, svc map[string]bool, setEnv func(k, v, from string)) {
	var doc struct {
		Services map[string]struct {
			Build       any `yaml:"build"`
			Image       string
			Environment any `yaml:"environment"`
		} `yaml:"services"`
	}
	if yaml.Unmarshal(b, &doc) != nil {
		return
	}
	dir := filepath.Dir(p)
	for name, s := range doc.Services {
		ctx := ""
		switch bt := s.Build.(type) {
		case string:
			ctx = bt
		case map[string]any:
			if c, ok := bt["context"].(string); ok {
				ctx = c
			}
		}
		// A service built from this repo is a name this repo answers to.
		if s.Build != nil && (ctx == "." || ctx == "./" || ctx == "" || filepath.Clean(filepath.Join(dir, ctx)) == ".") {
			svc[name] = true
			switch env := s.Environment.(type) {
			case map[string]any:
				for k, v := range env {
					setEnv(k, fmt.Sprint(v), p)
				}
			case []any:
				for _, x := range env {
					if k, v, ok := strings.Cut(fmt.Sprint(x), "="); ok {
						setEnv(k, v, p)
					}
				}
			}
		}
	}
}

func parseK8s(p string, b []byte, svc map[string]bool, setEnv func(k, v, from string)) {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	for {
		var doc map[string]any
		if err := dec.Decode(&doc); err != nil {
			break
		}
		kind, _ := doc["kind"].(string)
		meta, _ := doc["metadata"].(map[string]any)
		name, _ := meta["name"].(string)
		if kind == "Service" && name != "" && !strings.Contains(name, "{{") {
			svc[name] = true
		}
		// Walk containers[].env[] wherever they are.
		var walk func(v any)
		walk = func(v any) {
			switch t := v.(type) {
			case map[string]any:
				if env, ok := t["env"].([]any); ok {
					for _, e := range env {
						if em, ok := e.(map[string]any); ok {
							k, _ := em["name"].(string)
							if val, ok := em["value"]; ok {
								setEnv(k, fmt.Sprint(val), p)
							}
						}
					}
				}
				for _, x := range t {
					walk(x)
				}
			case []any:
				for _, x := range t {
					walk(x)
				}
			}
		}
		walk(doc)
	}
}

var (
	jdbcRe   = regexp.MustCompile(`(?i)(?:jdbc:)?(postgres(?:ql)?|mysql|mariadb|sqlserver|mongodb(?:\+srv)?|redis|amqp)://(?:[^@/\s]*@)?([A-Za-z0-9_.-]+)(?::\d+)?(?:/([A-Za-z0-9_-]+))?`)
	adoHost  = regexp.MustCompile(`(?i)(?:Host|Server)=([A-Za-z0-9_.-]+)`)
	adoDB    = regexp.MustCompile(`(?i)Database=([A-Za-z0-9_-]+)`)
	kafkaKey = regexp.MustCompile(`(?i)(bootstrap[._-]?servers|kafka)`)
)

func detectInfra(repo string, env, envSrc map[string]string, src map[string][]byte, inv model.Inventory) []model.InfraRef {
	var out []model.InfraRef
	seen := map[string]bool{}
	add := func(r model.InfraRef) {
		key := r.Kind + "|" + r.Database
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, r)
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := env[k]
		ev := model.Evidence{Repo: repo, Path: envSrc[k], Snippet: k + "=" + v}
		if m := jdbcRe.FindStringSubmatch(v); m != nil {
			kind := strings.ToLower(m[1])
			switch {
			case strings.HasPrefix(kind, "postgres"):
				kind = "postgres"
			case strings.HasPrefix(kind, "mongodb"):
				kind = "mongodb"
			case kind == "amqp":
				kind = "rabbitmq"
			case kind == "mariadb":
				kind = "mysql"
			}
			add(model.InfraRef{Kind: kind, Name: kind, Database: m[3], Evidence: ev})
			continue
		}
		if (strings.Contains(strings.ToLower(k), "connectionstring") || strings.Contains(v, "Host=")) && adoHost.MatchString(v) {
			db := ""
			if m := adoDB.FindStringSubmatch(v); m != nil {
				db = m[1]
			}
			add(model.InfraRef{Kind: "postgres", Name: "postgres", Database: db, Evidence: ev})
			continue
		}
		if kafkaKey.MatchString(k) && strings.Contains(v, ":") {
			add(model.InfraRef{Kind: "kafka", Name: "kafka", Evidence: ev})
		}
	}
	// Images in compose files are infrastructure too.
	for _, p := range inv.Compose {
		var doc struct {
			Services map[string]struct{ Image string } `yaml:"services"`
		}
		if yaml.Unmarshal(src[p], &doc) != nil {
			continue
		}
		names := make([]string, 0, len(doc.Services))
		for n := range doc.Services {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			img := strings.ToLower(doc.Services[n].Image)
			for _, k := range []string{"postgres", "kafka", "redis", "rabbitmq", "mysql", "mongo", "elasticsearch", "redpanda"} {
				if strings.Contains(img, k) {
					kind := k
					if k == "mongo" {
						kind = "mongodb"
					}
					if k == "redpanda" {
						kind = "kafka"
					}
					if !seen[kind+"|"] && !hasKind(out, kind) {
						add(model.InfraRef{Kind: kind, Name: n, Evidence: model.Evidence{Repo: repo, Path: p, Snippet: "image: " + doc.Services[n].Image}})
					}
				}
			}
		}
	}
	// Terraform: the managed services the repo provisions, one per kind
	// and name.
	for _, r := range terraformInfra(repo, inv, src) {
		key := r.Kind + "|tf|" + r.Name
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, r)
	}
	return out
}

func hasKind(xs []model.InfraRef, k string) bool {
	for _, x := range xs {
		if x.Kind == k {
			return true
		}
	}
	return false
}

// HostOf extracts the host from a URL, "host:port" or bare host.
func HostOf(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.Contains(s, "${") || strings.HasPrefix(s, "{") {
		return ""
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil {
			return u.Hostname()
		}
		return ""
	}
	h := s
	if i := strings.IndexAny(h, "/?"); i >= 0 {
		h = h[:i]
	}
	if i := strings.LastIndex(h, ":"); i >= 0 {
		h = h[:i]
	}
	if regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`).MatchString(h) {
		return h
	}
	return ""
}

var (
	goRequireRe = regexp.MustCompile(`(?m)^\s*(?:require\s+)?([a-zA-Z0-9.\-_/]+\.[a-z]{2,}/[^\s]+)\s+(v[^\s]+)([^\n]*)`)
	goModuleRe  = regexp.MustCompile(`(?m)^module\s+(\S+)`)
	pomDepRe    = regexp.MustCompile(`(?s)<dependency>\s*<groupId>([^<]+)</groupId>\s*<artifactId>([^<]+)</artifactId>(?:\s*<version>([^<]+)</version>)?`)
	pomArtRe    = regexp.MustCompile(`<artifactId>([^<]+)</artifactId>`)
	pomParentRe = regexp.MustCompile(`(?s)<parent>.*?</parent>`)
	pomDepsRe   = regexp.MustCompile(`(?s)<dependencies>.*?</dependencies>`)
	csprojRefRe = regexp.MustCompile(`<(PackageReference|ProjectReference|Protobuf)\s+Include="([^"]+)"(?:\s+Version="([^"]+)")?`)
	pyDepRe     = regexp.MustCompile(`"([A-Za-z0-9_.\-\[\]]+)\s*([<>=~!^][^"]*)?"`)
	reqLineRe   = regexp.MustCompile(`^([A-Za-z0-9_.\-]+)`)
)

func lineOf(b []byte, needle string) int {
	i := bytes.Index(b, []byte(needle))
	if i < 0 {
		return 0
	}
	return bytes.Count(b[:i], []byte("\n")) + 1
}

func parseDependencies(repo string, src map[string][]byte, inv model.Inventory) ([]model.Dependency, string) {
	var deps []model.Dependency
	module := ""
	for _, p := range inv.Manifests {
		b := src[p]
		base := strings.ToLower(filepath.Base(p))
		dep := func(name, ver string) {
			deps = append(deps, model.Dependency{Name: name, Version: ver, Manifest: p, Evidence: model.Evidence{Repo: repo, Path: p, Line: lineOf(b, name)}})
		}
		switch {
		case base == "go.mod":
			if m := goModuleRe.FindSubmatch(b); m != nil && (module == "" || filepath.Dir(p) == ".") {
				module = string(m[1])
			}
			for _, m := range goRequireRe.FindAllSubmatch(b, -1) {
				// "// indirect" requires are transitive: the repo doesn't use them itself.
				if string(m[1]) != "module" && !strings.Contains(string(m[3]), "indirect") {
					dep(string(m[1]), string(m[2]))
				}
			}
		case base == "package.json":
			var pj struct {
				Name    string            `json:"name"`
				Deps    map[string]string `json:"dependencies"`
				DevDeps map[string]string `json:"devDependencies"`
			}
			if json.Unmarshal(b, &pj) == nil {
				if filepath.Dir(p) == "." && pj.Name != "" {
					module = pj.Name
				}
				for _, set := range []map[string]string{pj.Deps, pj.DevDeps} {
					names := make([]string, 0, len(set))
					for n := range set {
						names = append(names, n)
					}
					sort.Strings(names)
					for _, n := range names {
						dep(n, set[n])
					}
				}
			}
		case base == "pom.xml":
			if module == "" {
				// The project's own artifactId, ignoring <parent> and <dependencies>.
				s := pomParentRe.ReplaceAllString(pomDepsRe.ReplaceAllString(string(b), ""), "")
				if m := pomArtRe.FindStringSubmatch(s); m != nil {
					module = m[1]
				}
			}
			for _, m := range pomDepRe.FindAllSubmatch(b, -1) {
				dep(string(m[2]), string(m[3]))
			}
		case strings.HasSuffix(base, ".csproj"):
			for _, m := range csprojRefRe.FindAllSubmatch(b, -1) {
				dep(string(m[2]), string(m[3]))
			}
		case base == "pyproject.toml":
			s := string(b)
			if i := strings.Index(s, "dependencies"); i >= 0 {
				if j := strings.Index(s[i:], "]"); j >= 0 {
					for _, m := range pyDepRe.FindAllStringSubmatch(s[i:i+j], -1) {
						dep(strings.Split(m[1], "[")[0], strings.TrimSpace(m[2]))
					}
				}
			}
		case strings.HasPrefix(base, "requirements"):
			for _, ln := range strings.Split(string(b), "\n") {
				if m := reqLineRe.FindString(strings.TrimSpace(ln)); m != "" {
					dep(m, "")
				}
			}
		}
	}
	return deps, module
}
