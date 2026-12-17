package config

import (
	"bytes"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// The deployment a repo declares: what its compose files, Kubernetes
// manifests and .NET Aspire host say it runs, under which name, built from
// which directory, started with which addresses. It is what turns
// «http://shipping:8080» into the program in src/shipping.

// imageKinds maps what an image is called to the infrastructure it is.
var imageKinds = []struct{ frag, kind string }{
	{"postgres", "postgres"}, {"pgvector", "postgres"}, {"timescale", "postgres"}, {"cockroach", "postgres"},
	{"mysql", "mysql"}, {"mariadb", "mariadb"}, {"mssql", "sqlserver"}, {"sql-server", "sqlserver"}, {"azure-sql", "sqlserver"},
	{"mongo", "mongodb"}, {"redis", "redis"}, {"valkey", "redis"}, {"keydb", "redis"}, {"dragonfly", "redis"}, {"garnet", "redis"},
	{"memcached", "memcached"}, {"rabbitmq", "rabbitmq"}, {"kafka", "kafka"}, {"redpanda", "kafka"}, {"nats", "nats"},
	{"elasticsearch", "elasticsearch"}, {"opensearch", "opensearch"}, {"minio", "s3"}, {"localstack", "s3"}, {"azurite", "azureblob"},
	{"clickhouse", "clickhouse"}, {"cassandra", "cassandra"}, {"scylla", "cassandra"}, {"dynamodb", "dynamodb"}, {"etcd", "etcd"},
	{"mosquitto", "mqtt"}, {"emqx", "mqtt"}, {"temporal", "temporal"}, {"oracle", "oracle"},
}

// ImageKind is the infrastructure an image is ("" when it is not one known).
func ImageKind(image string) string {
	img := strings.ToLower(image)
	if i := strings.LastIndexAny(img, ":@"); i > strings.LastIndex(img, "/") {
		img = img[:i] // the tag or digest
	}
	if i := strings.Index(img, "/"); i >= 0 && strings.ContainsAny(img[:i], ".:") {
		img = img[i+1:] // the registry: ghcr.io/org/postgres → org/postgres
	}
	if imageToolRe.MatchString(img) {
		return "" // a tool around the infrastructure, not the infrastructure
	}
	for _, k := range imageKinds {
		if strings.Contains(img, k.frag) {
			return k.kind
		}
	}
	return ""
}

var imageToolRe = regexp.MustCompile(`exporter|admin|insight|backup|migrat|[-_/]ui$|[-_]ui[-_/]|commander|kafdrop|schema-registry|connect$|proxy`)

var (
	varRefRe  = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(?::?-([^}]*))?\}|\$([A-Za-z_][A-Za-z0-9_]*)`)
	addrValRe = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://|^[A-Za-z0-9_.-]+:\d{2,5}(/|$)|(?i)(host|server|data source)\s*=`)
	addrKeyRe = regexp.MustCompile(`(?i)(addr|url|uri|host|endpoint|server|broker|bootstrap|connection|dsn|database|_db$|redis|kafka|amqp|mongo|queue|topic|bucket|service)`)
	secretRe  = regexp.MustCompile(`(?i)(password|passwd|secret|token|api[_-]?key|private)`)
)

// expand resolves ${VAR}, ${VAR:-default} and $VAR with the repo's .env.
func expand(v string, env map[string]string, depth int) string {
	if depth > 4 || !strings.Contains(v, "$") {
		return v
	}
	return varRefRe.ReplaceAllStringFunc(v, func(m string) string {
		x := varRefRe.FindStringSubmatch(m)
		name := x[1] + x[3]
		if val, ok := env[name]; ok && val != "" {
			return expand(val, env, depth+1)
		}
		if x[2] != "" {
			return expand(x[2], env, depth+1)
		}
		return m
	})
}

// keepEnv says whether a setting is worth keeping: an address or a name, and
// never something that looks like a credential.
func keepEnv(k, v string) bool {
	if v == "" || len(v) > 300 || secretRe.MatchString(k) {
		return false
	}
	return addrValRe.MatchString(v) || addrKeyRe.MatchString(k)
}

func cleanDir(d string) string {
	d = path.Clean(strings.ReplaceAll(d, `\`, "/"))
	if d == "." || d == "/" || strings.HasPrefix(d, "..") {
		return ""
	}
	return strings.TrimPrefix(d, "./")
}

// Services reads the declared deployment of a repo.
func Services(repo string, inv model.Inventory, src map[string][]byte, env map[string]string) []model.DeclaredService {
	var out []model.DeclaredService
	seen := map[string]int{}
	add := func(s model.DeclaredService) {
		s.Evidence.Repo = repo
		if i, ok := seen[s.Name]; ok {
			// Several files declare it (compose + its override, a manifest per
			// environment): keep the first, complete it with the rest.
			o := &out[i]
			if o.Dir == "" {
				o.Dir = s.Dir
			}
			if o.Kind == "" {
				o.Kind = s.Kind
			}
			if o.Image == "" {
				o.Image = s.Image
			}
			for k, v := range s.Env {
				if _, ok := o.Env[k]; !ok {
					if o.Env == nil {
						o.Env = map[string]string{}
					}
					o.Env[k] = v
				}
			}
			for _, r := range s.Refs {
				if !contains(o.Refs, r) {
					o.Refs = append(o.Refs, r)
				}
			}
			for _, a := range s.Aliases {
				if !contains(o.Aliases, a) {
					o.Aliases = append(o.Aliases, a)
				}
			}
			return
		}
		seen[s.Name] = len(out)
		out = append(out, s)
	}
	files := append([]string(nil), inv.Compose...)
	sort.Slice(files, func(i, j int) bool { // the main file before its overrides
		return len(files[i]) < len(files[j]) || len(files[i]) == len(files[j]) && files[i] < files[j]
	})
	for _, p := range files {
		composeServices(p, src[p], env, add)
	}
	k8s := append(append([]string(nil), inv.K8s...), inv.Helm...)
	sort.Strings(k8s)
	// ConfigMaps are declared apart from the workloads that take their
	// environment from them (envFrom).
	maps := map[string]map[string]string{}
	// A chart's templates are read with the chart's own values filled in.
	rendered := map[string][]byte{}
	for _, p := range k8s {
		rendered[p] = src[p]
		if contains(inv.Helm, p) {
			rendered[p] = renderHelm(p, src)
		}
		k8sConfigMaps(p, rendered[p], maps)
	}
	for _, p := range k8s {
		if strings.EqualFold(path.Base(p), "chart.yaml") {
			continue
		}
		k8sServices(p, rendered[p], env, maps, add)
	}
	var cs []string
	for p, b := range src {
		if strings.HasSuffix(p, ".cs") && bytes.Contains(b, []byte("DistributedApplication.CreateBuilder")) {
			cs = append(cs, p)
		}
	}
	sort.Strings(cs)
	for _, p := range cs {
		aspireServices(p, src[p], inv, add)
	}
	for i := range out {
		sort.Strings(out[i].Refs)
		sort.Strings(out[i].Aliases)
	}
	return out
}

func composeServices(p string, b []byte, env map[string]string, add func(model.DeclaredService)) {
	var doc struct {
		Services map[string]struct {
			Build       any    `yaml:"build"`
			Image       string `yaml:"image"`
			Environment any    `yaml:"environment"`
			DependsOn   any    `yaml:"depends_on"`
		} `yaml:"services"`
	}
	if yaml.Unmarshal(b, &doc) != nil {
		return
	}
	dir := path.Dir(p)
	names := make([]string, 0, len(doc.Services))
	for n := range doc.Services {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		s := doc.Services[name]
		d := model.DeclaredService{Name: name, Image: expand(s.Image, env, 0), Source: "compose", Env: map[string]string{},
			Evidence: model.Evidence{Path: p, Line: lineOf(b, "  "+name+":"), Snippet: name}}
		ctx, dockerfile := "", ""
		switch bt := s.Build.(type) {
		case string:
			ctx = bt
		case map[string]any:
			ctx, _ = bt["context"].(string)
			dockerfile, _ = bt["dockerfile"].(string)
		}
		if s.Build != nil {
			ctx = path.Join(dir, expand(ctx, env, 0))
			d.Dir = cleanDir(ctx)
			// «context: ./ + dockerfile: ./src/checkout/Dockerfile»: the code
			// is where the Dockerfile is.
			if df := expand(dockerfile, env, 0); df != "" && !strings.Contains(df, "$") {
				if dd := cleanDir(path.Dir(path.Join(ctx, df))); dd != "" {
					d.Dir = dd
				}
			}
		} else {
			d.Kind = ImageKind(d.Image)
		}
		set := func(k, v string) {
			if v = expand(v, env, 0); keepEnv(k, v) && !strings.Contains(v, "${") {
				d.Env[k] = v
			}
		}
		switch e := s.Environment.(type) {
		case map[string]any:
			for k, v := range e {
				if v == nil {
					set(k, env[k])
				} else {
					set(k, fmt.Sprint(v))
				}
			}
		case []any:
			for _, x := range e {
				k, v, ok := strings.Cut(fmt.Sprint(x), "=")
				if !ok {
					v = env[k] // «- SHIPPING_ADDR»: passed from the .env
				}
				set(k, v)
			}
		}
		switch dep := s.DependsOn.(type) {
		case []any:
			for _, x := range dep {
				d.Refs = append(d.Refs, fmt.Sprint(x))
			}
		case map[string]any:
			for k := range dep {
				d.Refs = append(d.Refs, k)
			}
		}
		add(d)
	}
}

var workloadKinds = map[string]bool{"Deployment": true, "StatefulSet": true, "DaemonSet": true, "CronJob": true, "Job": true, "Rollout": true}

// k8sConfigMaps collects the data of the ConfigMaps of a manifest.
//
// Overlays of the same repo redeclare a ConfigMap under the same name: the
// one that counts for a workload is the one declared beside it, so each is
// kept by directory, and by name alone only the first time it is seen.
func k8sConfigMaps(p string, b []byte, maps map[string]map[string]string) {
	if !bytes.Contains(b, []byte("ConfigMap")) {
		return
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	for {
		var doc map[string]any
		if err := dec.Decode(&doc); err != nil {
			return
		}
		meta, _ := doc["metadata"].(map[string]any)
		name, _ := meta["name"].(string)
		data, _ := doc["data"].(map[string]any)
		if kind, _ := doc["kind"].(string); kind != "ConfigMap" || name == "" || len(data) == 0 || len(maps) >= 200 {
			continue
		}
		m := map[string]string{}
		for k, v := range data {
			if s := fmt.Sprint(v); keepEnv(k, s) {
				m[k] = s
			}
		}
		maps[path.Dir(p)+"\x00"+name] = m
		if _, seen := maps[name]; !seen {
			maps[name] = m
		}
	}
}

func k8sServices(p string, b []byte, env map[string]string, maps map[string]map[string]string, add func(model.DeclaredService)) {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	type svc struct {
		name string
		sel  map[string]any
	}
	var services []svc
	var loads []model.DeclaredService
	labels := map[string]map[string]any{}
	for {
		var doc map[string]any
		if err := dec.Decode(&doc); err != nil {
			break
		}
		kind, _ := doc["kind"].(string)
		meta, _ := doc["metadata"].(map[string]any)
		name, _ := meta["name"].(string)
		if name == "" || strings.Contains(name, "{{") {
			continue
		}
		spec, _ := doc["spec"].(map[string]any)
		if kind == "Service" {
			sel, _ := spec["selector"].(map[string]any)
			services = append(services, svc{name, sel})
			continue
		}
		if !workloadKinds[kind] {
			continue
		}
		d := model.DeclaredService{Name: name, Source: "kubernetes", Env: map[string]string{},
			Evidence: model.Evidence{Path: p, Line: lineOf(b, "name: "+name), Snippet: kind + " " + name}}
		var walk func(v any)
		walk = func(v any) {
			switch t := v.(type) {
			case map[string]any:
				if cs, ok := t["containers"].([]any); ok {
					for _, c := range cs {
						cm, _ := c.(map[string]any)
						if img, _ := cm["image"].(string); img != "" && d.Image == "" {
							d.Image = img
						}
						from, _ := cm["envFrom"].([]any)
						for _, f := range from {
							fm, _ := f.(map[string]any)
							ref, _ := fm["configMapRef"].(map[string]any)
							n, _ := ref["name"].(string)
							m, beside := maps[path.Dir(p)+"\x00"+n]
							if !beside {
								m = maps[n]
							}
							for k, v := range m {
								d.Env[k] = v
							}
						}
						es, _ := cm["env"].([]any)
						for _, e := range es {
							em, _ := e.(map[string]any)
							k, _ := em["name"].(string)
							if val, ok := em["value"]; ok {
								if v := expand(fmt.Sprint(val), env, 0); keepEnv(k, v) {
									d.Env[k] = v
								}
							}
						}
					}
				}
				if tm, ok := t["template"].(map[string]any); ok {
					if mm, ok := tm["metadata"].(map[string]any); ok {
						if l, ok := mm["labels"].(map[string]any); ok {
							labels[name] = l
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
		walk(spec)
		d.Kind = ImageKind(d.Image)
		loads = append(loads, d)
	}
	for i := range loads {
		for _, s := range services {
			if s.name == loads[i].Name || len(s.sel) == 0 {
				continue
			}
			match := len(labels[loads[i].Name]) > 0
			for k, v := range s.sel {
				if fmt.Sprint(labels[loads[i].Name][k]) != fmt.Sprint(v) {
					match = false
				}
			}
			if match {
				loads[i].Aliases = append(loads[i].Aliases, s.name)
			}
		}
		add(loads[i])
	}
}

// .NET Aspire: the host program lists every project and resource and wires
// them with WithReference.
var (
	aspireStmtRe = regexp.MustCompile(`(?:(?:var|IResourceBuilder<[^>]+>)\s+(\w+)\s*=\s*)?(\w+)\s*\.\s*Add(\w+?)(?:<\s*Projects\.(\w+)\s*>)?\s*\(\s*"([^"]+)"(?:\s*,\s*@?"([^"]*)")?`)
	aspireRefRe  = regexp.MustCompile(`\.\s*(?:WithReference|WaitFor)\s*\(\s*(\w+)`)
	aspireEnvRe  = regexp.MustCompile(`\.\s*WithEnvironment\s*\(\s*"([^"]+)"\s*,\s*"([^"]*)"`)
	aspireKinds  = map[string]string{
		"redis": "redis", "valkey": "redis", "garnet": "redis", "azureredis": "redis", "azuremanagedredis": "redis",
		"rabbitmq": "rabbitmq", "kafka": "kafka", "nats": "nats", "azureservicebus": "servicebus", "azureeventhubs": "kafka",
		"postgres": "postgres", "azurepostgresflexibleserver": "postgres", "sqlserver": "sqlserver", "azuresqlserver": "sqlserver",
		"mysql": "mysql", "oracle": "oracle", "mongodb": "mongodb", "azurecosmosdb": "cosmosdb", "elasticsearch": "elasticsearch",
		"azurestorage": "azureblob", "minio": "s3", "clickhouse": "clickhouse",
	}
)

func aspireServices(p string, b []byte, inv model.Inventory, add func(model.DeclaredService)) {
	dir := path.Dir(p)
	projects := map[string]string{} // project name -> dir
	for _, m := range inv.Manifests {
		if strings.HasSuffix(strings.ToLower(m), "proj") {
			base := path.Base(m)
			projects[strings.ToLower(strings.TrimSuffix(base, path.Ext(base)))] = cleanDir(path.Dir(m))
		}
	}
	text := string(b)
	vars := map[string]string{}    // variable -> resource name
	varKind := map[string]string{} // variable -> infra kind
	offset := 0
	var pending []model.DeclaredService
	var pendingRefs [][]string
	for _, stmt := range strings.SplitAfter(text, ";") {
		start := offset
		offset += len(stmt)
		m := aspireStmtRe.FindStringSubmatch(stmt)
		if m == nil {
			continue
		}
		v, recv, what, proj, name, second := m[1], m[2], strings.ToLower(m[3]), m[4], m[5], m[6]
		line := 1 + strings.Count(text[:start+strings.Index(stmt, m[0])], "\n")
		d := model.DeclaredService{Name: name, Source: "aspire", Env: map[string]string{}, Evidence: model.Evidence{Path: p, Line: line, Snippet: strings.TrimSpace(m[0])}}
		switch {
		case what == "database" && varKind[recv] != "":
			d.Kind, d.Database = varKind[recv], name
		case aspireKinds[what] != "":
			d.Kind = aspireKinds[what]
		case proj != "":
			d.Dir = projects[strings.ToLower(strings.ReplaceAll(proj, "_", "."))]
			if d.Dir == "" {
				d.Dir = projects[strings.ToLower(proj)]
			}
		case second != "" && (strings.HasPrefix(second, ".") || strings.Contains(second, "/")) && !strings.Contains(second, "://"):
			// AddNpmApp("web", "../web"), AddDockerfile("api", "../api"), a
			// helper of the repo with the project's path.
			d.Dir = cleanDir(path.Join(dir, second))
		default:
			if strings.Contains(what, "project") || strings.Contains(what, "app") || what == "container" || what == "executable" || what == "dockerfile" {
				if what == "container" {
					d.Image = second
					d.Kind = ImageKind(second)
				}
				break
			}
			continue // not a resource (AddParameter, AddConnectionString…)
		}
		if v != "" {
			vars[v] = name
			if d.Kind != "" {
				varKind[v] = d.Kind
			}
		}
		for _, e := range aspireEnvRe.FindAllStringSubmatch(stmt, -1) {
			if keepEnv(e[1], e[2]) {
				d.Env[e[1]] = e[2]
			}
		}
		var refs []string
		for _, r := range aspireRefRe.FindAllStringSubmatch(stmt, -1) {
			refs = append(refs, r[1])
		}
		pending = append(pending, d)
		pendingRefs = append(pendingRefs, refs)
	}
	for i, d := range pending {
		for _, r := range pendingRefs[i] {
			if n := vars[r]; n != "" && n != d.Name && !contains(d.Refs, n) {
				d.Refs = append(d.Refs, n)
			}
		}
		add(d)
	}
}
