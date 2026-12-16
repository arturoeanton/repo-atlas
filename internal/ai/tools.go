package ai

import (
	"encoding/json"
	"fmt"
	"github.com/arturoeanton/repo-atlas/internal/analysis/states"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/graph"
	"github.com/arturoeanton/repo-atlas/internal/metrics"
)

// Tool limits.
const (
	MaxReadLines    = 200 // read_file lines per call
	MaxHighlightIDs = 60  // ids per highlight_nodes call
	MaxHighlights   = 8   // highlight_nodes calls per question
)

// Highlight is emitted by highlight_nodes for the frontend.
type Highlight struct {
	IDs  []string `json:"ids"`
	Role string   `json:"role"` // source | affected
}

func obj(props map[string]any, required ...string) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": props, "required": required}
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func num(desc string) map[string]any { return map[string]any{"type": "integer", "description": desc} }

// ToolDefs are the agent's read-only tools.
var ToolDefs = []ToolDef{
	{Name: "query_graph", Description: "Consulta el grafo entre repos: op=neighbors (vecinos de un nodo), consumers (consumidores de un tópico o de un contrato .proto), path (caminos entre dos nodos) o summary (todo el grafo)",
		Parameters: obj(map[string]any{"op": map[string]any{"type": "string", "enum": []string{"neighbors", "consumers", "path", "summary"}}, "node": str("id o nombre de nodo, p. ej. repo:api-gateway o api-gateway"), "topic": str("tópico o nombre de contrato/servicio gRPC/archivo .proto"), "from": str("nodo origen"), "to": str("nodo destino")}, "op")},
	{Name: "find_symbol", Description: "Busca funciones, clases, enums y constantes por nombre", Parameters: obj(map[string]any{"name": str("nombre o parte del nombre")}, "name")},
	{Name: "get_references", Description: "Busca usos de un símbolo o texto en todo el código analizado (llamadas y texto)", Parameters: obj(map[string]any{"symbol": str("símbolo o texto exacto")}, "symbol")},
	{Name: "read_file", Description: fmt.Sprintf("Lee líneas de un archivo (máximo %d por llamada)", MaxReadLines), Parameters: obj(map[string]any{"repo": str("nombre del repo"), "path": str("ruta del archivo"), "start": num("primera línea (1)"), "end": num("última línea")}, "repo", "path")},
	{Name: "git_history", Description: "Commits recientes de un repo, opcionalmente de un archivo y desde una fecha (YYYY-MM-DD)", Parameters: obj(map[string]any{"repo": str("nombre del repo"), "path": str("ruta del archivo (opcional)"), "since": str("fecha YYYY-MM-DD (opcional)")}, "repo")},
	{Name: "get_metrics", Description: "Métricas de salud de código (y de entrega si hay datos) de un repo o de todo el workspace", Parameters: obj(map[string]any{"repo": str("nombre del repo (opcional)")})},
	{Name: "get_flow", Description: "Pasos de un flujo de secuencia con evidencia. Sin id, lista los flujos", Parameters: obj(map[string]any{"id": str("id del flujo (opcional)")})},
	{Name: "get_state_machine", Description: "Estados, transiciones y alertas de una máquina de estados. Sin id, las lista", Parameters: obj(map[string]any{"id": str("id de la máquina (opcional)")})},
	{Name: "get_monorepo", Description: "Paquetes internos de un monorepo: dependencias entre paquetes, violaciones de límites, ciclos y huérfanos. Sin repo, usa el primer monorepo", Parameters: obj(map[string]any{"repo": str("nombre del repo monorepo (opcional)")})},
	{Name: "get_repo_summary", Description: "Resumen de un repo para entender rápido qué hace: tipo, stack, cómo se ejecuta, qué expone (rutas agrupadas, gRPC, consumidores, crons, comandos), de qué depende, vocabulario del dominio y por dónde empezar a leer, con citas. Sin repo, resume todos los repos visibles", Parameters: obj(map[string]any{"repo": str("nombre del repo (opcional)")})},
	{Name: "get_data_model", Description: "Modelo de datos inferido (DDL y mapeos ORM): sin tabla, lista las tablas con columnas, lectores, escritores y puntos sensibles; con tabla, da columnas (PK/FK/sensibles), relaciones, cada consulta con cita y los puntos sensibles (datos personales, secretos, SQL concatenado, escrituras compartidas)", Parameters: obj(map[string]any{"table": str("nombre o id de la tabla, p. ej. invoices o postgres:invoices (opcional)")})},
	{Name: "get_security_findings", Description: "Hallazgos de seguridad (inspección estática): inyección, secretos, TLS, autenticación, XSS, SSRF, deserialización… con severidad, CWE y cita; incluye las rutas sin autenticación y dónde hay secretos (nunca su valor)", Parameters: obj(map[string]any{"repo": str("nombre del repo (opcional)"), "severity": map[string]any{"type": "string", "enum": []string{"alto", "medio", "bajo"}, "description": "severidad (opcional)"}, "category": str("categoría o regla, p. ej. injection, auth, transport, secrets, sql-injection (opcional)")})},
	{Name: "get_quality_findings", Description: "Hallazgos de calidad: bugs probables, errores ignorados, recursos sin cerrar, concurrencia, N+1, code smells, con cita", Parameters: obj(map[string]any{"repo": str("nombre del repo (opcional)"), "severity": map[string]any{"type": "string", "enum": []string{"alto", "medio", "bajo"}, "description": "severidad (opcional)"}, "category": str("categoría o regla, p. ej. error-handling, resource, performance, n-plus-one (opcional)")})},
	{Name: "highlight_nodes", Description: "Resalta nodos en el diagrama visible (ids de repos/infra o, en la vista Datos, ids de tablas como postgres:invoices): role=source (origen del cambio) o affected (afectados)", Parameters: obj(map[string]any{"ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}, "role": map[string]any{"type": "string", "enum": []string{"source", "affected"}}}, "ids", "role")},
}

// Tools executes tool calls against a workspace.
type Tools struct {
	W          *Workspace
	Highlights []Highlight
	// Cache, when set, lets get_repo_summary return the cached AI summary.
	Cache Cache
}

// Run executes one tool and returns a compact text result for the model
// plus a one-line summary for the UI.
func (t *Tools) Run(name string, args json.RawMessage) (result, summary string) {
	var a map[string]any
	_ = json.Unmarshal(orEmptyObj(args), &a)
	s := func(k string) string {
		v, _ := a[k].(string)
		return strings.TrimSpace(v)
	}
	n := func(k string) int {
		switch v := a[k].(type) {
		case float64:
			return int(v)
		case string:
			var x int
			_, _ = fmt.Sscan(v, &x)
			return x
		}
		return 0
	}
	switch name {
	case "query_graph":
		return t.queryGraph(s("op"), s("node"), s("topic"), s("from"), s("to"))
	case "find_symbol":
		return t.findSymbol(s("name"))
	case "get_references":
		return t.references(s("symbol"))
	case "read_file":
		return t.readFile(s("repo"), s("path"), n("start"), n("end"))
	case "git_history":
		return t.gitHistory(s("repo"), s("path"), s("since"))
	case "get_metrics":
		return t.metrics(s("repo"))
	case "get_flow":
		return t.flow(s("id"))
	case "get_state_machine":
		return t.stateMachine(s("id"))
	case "get_monorepo":
		return t.monorepo(s("repo"))
	case "get_repo_summary":
		return t.repoSummary(s("repo"))
	case "get_data_model":
		return t.dataModel(s("table"))
	case "get_security_findings":
		return t.securityFindings(s("repo"), s("severity"), s("category"))
	case "get_quality_findings":
		return t.qualityFindings(s("repo"), s("severity"), s("category"))
	case "who_knows":
		return t.whoKnows(s("target"), s("repo"))
	case "highlight_nodes":
		var ids []string
		if xs, ok := a["ids"].([]any); ok {
			for _, x := range xs {
				if v, ok := x.(string); ok {
					ids = append(ids, t.nodeID(v))
				}
			}
		}
		role := s("role")
		if role != "source" {
			role = "affected"
		}
		var valid []string
		for _, id := range ids {
			if len(valid) < MaxHighlightIDs && t.hasNode(id) && !slices.Contains(valid, id) {
				valid = append(valid, id)
			}
		}
		if len(t.Highlights) >= MaxHighlights {
			return "límite de resaltados alcanzado", "highlight_nodes · límite"
		}
		t.Highlights = append(t.Highlights, Highlight{IDs: valid, Role: role})
		return fmt.Sprintf("resaltados %d nodos (%s)", len(valid), role), fmt.Sprintf("highlight_nodes · %d nodos", len(valid))
	}
	return "herramienta desconocida: " + name, name + " · desconocida"
}

func (t *Tools) nodeID(v string) string {
	if strings.Contains(v, ":") {
		return v
	}
	for _, n := range t.W.Result.Topology.Nodes {
		if strings.EqualFold(n.Label, v) || strings.EqualFold(n.Repo, v) {
			return n.ID
		}
	}
	return graph.RepoNodeID(v)
}

func (t *Tools) hasNode(id string) bool {
	for _, n := range t.W.Result.Topology.Nodes {
		if n.ID == id {
			return t.W.Allowed == nil || n.Repo == "" || t.W.Allowed[n.Repo]
		}
	}
	// Tables of the data model (vista Datos), only if a visible repo uses them.
	for _, tb := range t.dm().Tables {
		if tb.ID == id {
			return true
		}
	}
	return false
}

func (t *Tools) edgeVisible(e graph.Edge) bool {
	ok := func(id string) bool {
		if !strings.HasPrefix(id, "repo:") || t.W.Allowed == nil {
			return true
		}
		return t.W.Allowed[strings.TrimPrefix(id, "repo:")]
	}
	return ok(e.From) && ok(e.To)
}

func edgeLine(e graph.Edge) string {
	ev := ""
	if len(e.Evidence) > 0 {
		ev = fmt.Sprintf(" [%s/%s:%d]", e.Evidence[0].Repo, e.Evidence[0].Path, e.Evidence[0].Line)
	}
	extra := strings.Join(append(append([]string{}, e.Routes...), e.Topics...), ", ")
	if extra != "" {
		extra = " (" + extra + ")"
	}
	return fmt.Sprintf("%s -> %s %s %s%s confianza=%s%s", e.From, e.To, e.Kind, e.Protocol, extra, e.Confidence, ev)
}

func (t *Tools) queryGraph(op, node, topic, from, to string) (string, string) {
	topo := t.W.Result.Topology
	var lines []string
	switch op {
	case "neighbors":
		id := t.nodeID(node)
		for _, e := range topo.Edges {
			if (e.From == id || e.To == id) && t.edgeVisible(e) {
				lines = append(lines, edgeLine(e))
			}
		}
		return orNone(lines), fmt.Sprintf("query_graph · vecinos de %s → %d aristas", id, len(lines))
	case "consumers":
		q := strings.ToLower(strings.TrimSuffix(topic, ".proto"))
		seen := map[string]bool{}
		// Topic consumers.
		for _, e := range topo.Edges {
			for _, tp := range e.Topics {
				if strings.ToLower(tp) == q && strings.HasPrefix(e.To, "repo:") && t.edgeVisible(e) {
					seen[e.To] = true
					lines = append(lines, edgeLine(e))
				}
			}
		}
		// Contract users: repos implementing, calling or importing a proto service/file.
		for _, r := range t.W.repos() {
			for _, p := range r.Facts.Protos {
				base := strings.ToLower(strings.TrimSuffix(p.Path[strings.LastIndex(p.Path, "/")+1:], ".proto"))
				match := base == q || strings.ToLower(p.Package) == q
				var svcs []string
				for _, sv := range p.Services {
					svcs = append(svcs, sv.Name)
					if strings.ToLower(sv.Name) == q {
						match = true
					}
				}
				if !match {
					continue
				}
				lines = append(lines, fmt.Sprintf("contrato %s/%s (paquete %s, servicios %s)", r.Repo.Name, p.Path, p.Package, strings.Join(svcs, ", ")))
				for _, other := range t.W.repos() {
					var why []string
					for _, e := range other.Entries {
						for _, sv := range svcs {
							if e.Service == sv {
								why = append(why, fmt.Sprintf("implementa %s.%s [%s/%s:%d]", sv, e.RPC, other.Repo.Name, e.Evidence.Path, e.Evidence.Line))
							}
						}
					}
					for _, o := range other.Outbounds {
						for _, sv := range svcs {
							if o.Service == sv && o.RPC != "" {
								why = append(why, fmt.Sprintf("llama %s.%s [%s/%s:%d]", sv, o.RPC, other.Repo.Name, o.Evidence.Path, o.Evidence.Line))
							}
						}
					}
					for _, d := range other.Config.Dependencies {
						if strings.HasSuffix(strings.ToLower(d.Name), base+".proto") {
							why = append(why, "compila el .proto ("+d.Name+")")
						}
					}
					if len(why) > 0 && !seen[graph.RepoNodeID(other.Repo.Name)] {
						seen[graph.RepoNodeID(other.Repo.Name)] = true
						lines = append(lines, fmt.Sprintf("- %s: %s", other.Repo.Name, strings.Join(dedupe(why), "; ")))
					}
				}
			}
		}
		// Frontends reaching a contract through an HTTP gateway.
		return orNone(lines), fmt.Sprintf("query_graph · consumidores de %s → %d repos", topic, len(seen))
	case "path":
		a, b := t.nodeID(from), t.nodeID(to)
		paths := t.paths(a, b, 5)
		for _, p := range paths {
			lines = append(lines, strings.Join(p, " -> "))
		}
		return orNone(lines), fmt.Sprintf("query_graph · caminos %s → %s: %d", a, b, len(paths))
	default:
		for _, n := range topo.Nodes {
			if n.Repo != "" && t.W.Allowed != nil && !t.W.Allowed[n.Repo] {
				continue
			}
			lines = append(lines, fmt.Sprintf("nodo %s (%s, %s)", n.ID, n.Label, n.Subtitle))
		}
		for _, e := range topo.Edges {
			if t.edgeVisible(e) {
				lines = append(lines, edgeLine(e))
			}
		}
		return orNone(lines), fmt.Sprintf("query_graph · resumen → %d nodos y aristas", len(lines))
	}
}

func (t *Tools) paths(from, to string, max int) [][]string {
	adj := map[string][]string{}
	for _, e := range t.W.Result.Topology.Edges {
		if t.edgeVisible(e) {
			adj[e.From] = append(adj[e.From], e.To)
		}
	}
	var out [][]string
	var walk func(n string, path []string, seen map[string]bool)
	walk = func(n string, path []string, seen map[string]bool) {
		if len(out) >= max || len(path) > 8 {
			return
		}
		if n == to {
			out = append(out, append([]string{}, path...))
			return
		}
		for _, m := range adj[n] {
			if !seen[m] {
				seen[m] = true
				walk(m, append(path, m), seen)
				delete(seen, m)
			}
		}
	}
	walk(from, []string{from}, map[string]bool{from: true})
	return out
}

func (t *Tools) findSymbol(name string) (string, string) {
	q := strings.ToLower(name)
	var lines []string
	add := func(kind, repo, path string, line int, label string) {
		if len(lines) < 30 {
			lines = append(lines, fmt.Sprintf("%s %s [%s/%s:%d]", kind, label, repo, path, line))
		}
	}
	for _, r := range t.W.repos() {
		for _, f := range r.Facts.Functions {
			if strings.Contains(strings.ToLower(f.Name), q) {
				label := f.Name
				if f.Class != "" {
					label = f.Class + "." + f.Name
				}
				add("función", r.Repo.Name, f.Path, f.Start, label)
			}
		}
		for _, c := range r.Facts.Classes {
			if strings.Contains(strings.ToLower(c.Name), q) {
				add("clase", r.Repo.Name, c.Path, c.Line, c.Name)
			}
		}
		for _, e := range r.Facts.Enums {
			if strings.Contains(strings.ToLower(e.Name), q) {
				add("enum", r.Repo.Name, e.Path, e.Line, e.Name+" {"+strings.Join(e.Members, ", ")+"}")
			}
		}
		for _, c := range r.Facts.Consts {
			if strings.Contains(strings.ToLower(c.Name), q) {
				add("constante", r.Repo.Name, c.Path, c.Line, c.Name+" = "+c.Value)
			}
		}
		for _, p := range r.Facts.Protos {
			for _, m := range p.Messages {
				if strings.Contains(strings.ToLower(m), q) {
					add("mensaje proto", r.Repo.Name, p.Path, 0, m)
				}
			}
		}
	}
	return orNone(lines), fmt.Sprintf("find_symbol · %s → %d resultados", name, len(lines))
}

func (t *Tools) references(sym string) (string, string) {
	if len(sym) < 2 || len(sym) > 200 {
		return "símbolo inválido (2 a 200 caracteres)", "get_references · inválido"
	}
	re := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(sym) + `\b`)
	// Also match the camel/pascal spelling of snake_case names (protoc output).
	alt := ""
	if strings.Contains(sym, "_") {
		parts := strings.Split(sym, "_")
		for i, p := range parts {
			if i > 0 && p != "" {
				parts[i] = strings.ToUpper(p[:1]) + p[1:]
			}
		}
		alt = strings.Join(parts, "")
	}
	var altRe *regexp.Regexp
	if alt != "" {
		altRe = regexp.MustCompile(`(?i)` + regexp.QuoteMeta(alt))
	}
	var lines []string
	total, perRepo := 0, map[string]int{}
	for _, r := range t.W.repos() {
		paths := make([]string, 0, len(t.W.Result.Sources[r.Repo.Name]))
		for p := range t.W.Result.Sources[r.Repo.Name] {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		for _, p := range paths {
			for i, l := range strings.Split(string(t.W.Result.Sources[r.Repo.Name][p]), "\n") {
				if re.MatchString(l) || (altRe != nil && altRe.MatchString(l)) {
					total++
					perRepo[r.Repo.Name]++
					if len(lines) < 40 {
						lines = append(lines, fmt.Sprintf("[%s/%s:%d] %s", r.Repo.Name, p, i+1, strings.TrimSpace(trunc(l, 160))))
					}
				}
			}
		}
	}
	var repos []string
	for r, n := range perRepo {
		repos = append(repos, fmt.Sprintf("%s=%d", r, n))
	}
	sort.Strings(repos)
	head := fmt.Sprintf("%d usos en %d repos (%s)", total, len(perRepo), strings.Join(repos, ", "))
	return head + "\n" + strings.Join(lines, "\n"), fmt.Sprintf("get_references · %s → %d usos", sym, total)
}

func (t *Tools) readFile(repo, path string, start, end int) (string, string) {
	if t.W.repo(repo) == nil {
		return "no tengo acceso a ese repo o no está en el análisis", "read_file · sin acceso"
	}
	path = strings.TrimPrefix(path, "./")
	if path == "" || strings.HasPrefix(path, "/") || slices.Contains(strings.Split(path, "/"), "..") || len(path) > 1024 {
		return "ruta inválida: usa una ruta relativa al repo", "read_file · ruta inválida"
	}
	src, ok := t.W.Result.Sources[repo][path]
	if !ok {
		// Accept a suffix match on a path boundary (the model often shortens
		// paths); the shortest match wins so the choice is deterministic.
		found := ""
		for p := range t.W.Result.Sources[repo] {
			if strings.HasSuffix(p, "/"+path) && (found == "" || len(p) < len(found) || len(p) == len(found) && p < found) {
				found = p
			}
		}
		if found != "" {
			path, src, ok = found, t.W.Result.Sources[repo][found], true
		}
	}
	if !ok {
		return "el archivo no existe en el análisis", "read_file · no existe"
	}
	lines := strings.Split(string(src), "\n")
	if start < 1 {
		start = 1
	}
	if end < start || end > len(lines) {
		end = len(lines)
	}
	if end-start+1 > MaxReadLines {
		end = start + MaxReadLines - 1
	}
	if start > len(lines) {
		return "el archivo tiene menos líneas", "read_file · fuera de rango"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s/%s líneas %d-%d de %d\n", repo, path, start, end, len(lines))
	for i := start; i <= end; i++ {
		fmt.Fprintf(&b, "%4d  %s\n", i, clipLine(lines[i-1], MaxPromptLine))
	}
	short := path[strings.LastIndex(path, "/")+1:]
	return b.String(), fmt.Sprintf("read_file · %s:%d-%d", short, start, end)
}

func (t *Tools) gitHistory(repo, path, since string) (string, string) {
	r := t.W.repo(repo)
	if r == nil {
		return "no tengo acceso a ese repo o no está en el análisis", "git_history · sin acceso"
	}
	if !r.Git.Available {
		return "no hay historial de git para este repo en el análisis", "git_history · sin historial"
	}
	var sinceT time.Time
	if since != "" {
		sinceT, _ = time.Parse("2006-01-02", since)
	}
	var lines []string
	for _, c := range r.Git.Recent {
		if path != "" {
			hit := false
			for _, f := range c.Files {
				if f == path || strings.HasSuffix(f, "/"+path) {
					hit = true
				}
			}
			if !hit {
				continue
			}
		}
		if d, err := time.Parse(time.RFC3339, c.Date); err == nil && !sinceT.IsZero() && d.Before(sinceT) {
			continue
		}
		// Author names only: emails are never sent to the model.
		lines = append(lines, fmt.Sprintf("%s %s %s: %s", shortSHA(c.SHA), c.Date[:min(10, len(c.Date))], c.Author, c.Subject))
		if len(lines) >= 25 {
			break
		}
	}
	target := repo
	if path != "" {
		target = path[strings.LastIndex(path, "/")+1:]
	}
	return orNone(lines), fmt.Sprintf("git_history · %s → %d cambios", target, len(lines))
}

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

func (t *Tools) metrics(repo string) (string, string) {
	var lines []string
	f := func(p *float64) string {
		if p == nil {
			return "—"
		}
		return fmt.Sprintf("%.1f", *p)
	}
	for _, h := range t.W.Result.Code.Repos {
		if (repo != "" && h.Repo != repo) || (t.W.Allowed != nil && !t.W.Allowed[h.Repo]) {
			continue
		}
		bf := "—"
		if h.BusFactor != nil {
			bf = fmt.Sprint(*h.BusFactor)
		}
		lines = append(lines, fmt.Sprintf("%s: lenguaje %s, LOC %d, complejidad media %s, duplicación %s%%, cobertura %s, bus factor %s, acoplamiento %d entra / %d sale, salud %d",
			h.Repo, h.Lang, h.LOC, f(h.AvgComplexity), f(h.DuplicationPct), f(h.Coverage), bf, h.FanIn, h.FanOut, h.Health))
	}
	for _, hs := range t.W.Result.Code.Hotspots {
		if repo == "" || hs.Repo == repo {
			lines = append(lines, fmt.Sprintf("hotspot %s/%s: %d cambios × complejidad %d", hs.Repo, hs.Path, hs.Changes, hs.Complexity))
		}
	}
	if t.W.Delivery != nil {
		d := metrics.ComputeDelivery(*t.W.Delivery, time.Now(), 90, nil)
		for _, c := range d.DORA {
			v := "sin datos suficientes"
			if c.Value != nil {
				v = c.Display
			}
			lines = append(lines, fmt.Sprintf("DORA %s (90 días): %s", c.Label, v))
		}
	}
	return orNone(lines), "get_metrics · " + orDefault(repo, "workspace")
}

func (t *Tools) flow(id string) (string, string) {
	var lines []string
	outs := map[string][]model.Outbound{}
	if t.W.URLAI != nil {
		for _, r := range t.W.Result.Repos {
			outs[r.Repo.Name] = r.Outbounds
		}
	}
	for _, f := range t.W.Result.Flows {
		if id != "" && f.ID == id && t.W.URLAI != nil {
			f = ApplyURLs(f, t.W.URLAI, outs)
		}
		if id == "" {
			lines = append(lines, fmt.Sprintf("%s: %s (%s), %d pasos, repos %s", f.ID, f.Name, f.Trigger, len(f.Steps), strings.Join(f.Repos, ", ")))
			continue
		}
		if f.ID != id {
			continue
		}
		lines = append(lines, fmt.Sprintf("flujo %s (%s) crítico=%v", f.Name, f.Trigger, f.Critical))
		for _, s := range f.Steps {
			lines = append(lines, fmt.Sprintf("%d. %s %s -> %s: %s [%s/%s:%d]", s.N, s.Kind, s.From, s.To, s.Label, s.Evidence.Repo, s.Evidence.Path, s.Evidence.Line))
		}
	}
	return orNone(lines), "get_flow · " + orDefault(id, "lista")
}

func (t *Tools) stateMachine(id string) (string, string) {
	var lines []string
	for _, r := range t.W.repos() {
		machines := r.StateMachines
		if t.W.StatesAI != nil {
			machines = states.ApplyAI(r.Repo.Name, machines, t.W.StatesAI, r.Facts, t.W.StatesAI.Provider, t.W.StatesAI.Model)
		}
		for _, sm := range machines {
			if id == "" {
				lines = append(lines, fmt.Sprintf("%s: %s en %s (%d estados)", sm.ID, sm.Name, r.Repo.Name, len(sm.States)))
				continue
			}
			if sm.ID != id && !strings.EqualFold(sm.Name, id) {
				continue
			}
			var states []string
			for _, s := range sm.States {
				states = append(states, s.Name)
			}
			lines = append(lines, fmt.Sprintf("máquina %s [%s/%s:%d] estados: %s", sm.Name, r.Repo.Name, sm.Evidence.Path, sm.Evidence.Line, strings.Join(states, ", ")))
			for _, tr := range sm.Transitions {
				ai := ""
				if tr.AI {
					ai = " (inferida por IA, verificada contra la línea)"
				}
				lines = append(lines, fmt.Sprintf("%s -> %s por %s() [%s/%s:%d]%s", tr.From, tr.To, tr.Trigger, r.Repo.Name, tr.Evidence.Path, tr.Evidence.Line, ai))
			}
			for _, a := range sm.Alerts {
				lines = append(lines, "alerta "+a.Severity+": "+a.Title)
			}
		}
	}
	return orNone(lines), "get_state_machine · " + orDefault(id, "lista")
}

func (t *Tools) monorepo(repo string) (string, string) {
	var lines []string
	for _, r := range t.W.repos() {
		m := r.Monorepo
		if m == nil || (repo != "" && !strings.EqualFold(r.Repo.Name, repo)) {
			continue
		}
		name := r.Repo.Name
		lines = append(lines, fmt.Sprintf("monorepo %s · herramientas: %s", name, strings.Join(m.Tools, ", ")))
		for _, p := range m.Packages {
			lines = append(lines, fmt.Sprintf("paquete %s (%s, %s, capa %s) [%s/%s]", p.Name, p.Dir, p.Lang, p.Layer, name, p.Manifest))
		}
		for _, e := range m.Edges {
			tag := ""
			if e.Violation {
				tag = " VIOLACIÓN DE LÍMITES"
			} else if e.Imported && !e.Declared {
				tag = " (importada sin declarar)"
			}
			ev := ""
			if len(e.Evidence) > 0 {
				ev = fmt.Sprintf(" [%s/%s:%d]", name, e.Evidence[0].Path, e.Evidence[0].Line)
			}
			lines = append(lines, fmt.Sprintf("%s -> %s%s%s", e.From, e.To, tag, ev))
		}
		for _, f := range append(append([]model.Finding{}, m.Violations...), m.Findings...) {
			lines = append(lines, fmt.Sprintf("hallazgo %s: %s [%s/%s:%d]", f.Severity, f.Title, name, f.Evidence.Path, f.Evidence.Line))
		}
		for _, c := range m.Cycles {
			lines = append(lines, "ciclo: "+strings.Join(c, " -> "))
		}
		if len(m.Orphans) > 0 {
			lines = append(lines, "huérfanos: "+strings.Join(m.Orphans, ", "))
		}
	}
	return orNone(lines), "get_monorepo · " + orDefault(repo, "primero")
}

func orNone(lines []string) string {
	if len(lines) == 0 {
		return "(sin resultados en el análisis)"
	}
	return strings.Join(lines, "\n")
}

func dedupe(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

// trunc cuts s to at most n bytes (never inside a UTF-8 sequence).
func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
