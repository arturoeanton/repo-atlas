package report

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
	"github.com/arturoeanton/repo-atlas/internal/analysis/flows"
	"github.com/arturoeanton/repo-atlas/internal/analysis/importance"
	"github.com/arturoeanton/repo-atlas/internal/analysis/inspect"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/people"
	"github.com/arturoeanton/repo-atlas/internal/graph"
	"github.com/arturoeanton/repo-atlas/internal/metrics"
)

// Limits keep the PDF readable: full detail for the most relevant items and a
// compact table (also capped) for the rest. Every cut says how many were left out.
const (
	DetailedFlows    = 15
	maxFlowRows      = 300
	maxFlowSteps     = 60
	maxEntriesRepo   = 400
	maxEdges         = 300
	maxMachines      = 30
	maxUseCases      = 200
	detailedUseCases = 30
	maxTables        = 60
	erMaxTables      = 40
	maxRelations     = 300
	maxQueries       = 80
	maxDetailed      = 120
	maxCompact       = 400
	maxSurface       = 200
)

// Input is the loaded analysis, already restricted to the repos the user can
// see (the API filters it).
type Input struct {
	Workspace   string
	Name        string
	GeneratedAt time.Time
	AnalyzedAt  time.Time
	Version     string

	Repos     []model.RepoResult
	Topology  graph.Topology
	Flows     []flows.Flow
	UseCases  []flows.UseCase
	Theory    importance.Theory
	Code      metrics.CodeHealth
	DataModel datamodel.DataModel
	Security  inspect.Inspection
	Quality   inspect.Inspection
	// People is «Personas y contexto» (who to ask), visible repos only.
	People people.Workspace

	// RuleSentence is the deterministic summary of the system.
	RuleSentence string
	// AI texts (cached theory); empty when there is none.
	AISentence string
	AIProvider string
	FlowNames  map[string]string
	UseCaseAI  map[string]UseCaseText

	// Diagrams renders SVG and Mermaid (the API's exporters); nil = no diagrams.
	Diagrams Diagrammer
}

// UseCaseText is the AI wording of a use case.
type UseCaseText struct{ Name, Actor, Summary string }

// Diagrammer renders the diagrams of the views.
type Diagrammer interface {
	Topology(t graph.Topology) Diagram
	Sequence(f flows.Flow) Diagram
	States(sm model.StateMachine) Diagram
	ER(dm datamodel.DataModel) Diagram
}

// Build assembles the report. It never fails: missing data becomes «—» or a
// section that says «sin datos suficientes».
func Build(ctx context.Context, in Input) Report {
	_ = ctx
	if in.GeneratedAt.IsZero() {
		in.GeneratedAt = time.Now()
	}
	r := Report{Meta: buildMeta(in)}
	r.Sections = []Section{
		summarySection(in),
		topologySection(in),
		endpointsSection(in),
		flowsSection(in),
		statesSection(in),
		useCasesSection(in),
		dataSection(in),
		inspectionSection(in, in.Security, "seguridad", "Seguridad"),
		inspectionSection(in, in.Quality, "calidad", "Calidad"),
		metricsSection(in),
		monorepoSection(in),
		peopleSection(in),
		appendixSection(in),
	}
	return r
}

// ---------- helpers ----------

// Cite formats evidence as repo/path:line ("—" when there is none).
func Cite(e model.Evidence) string {
	if e.Path == "" {
		if e.Repo != "" {
			return e.Repo
		}
		return Dash
	}
	s := e.Path
	if e.Repo != "" {
		s = e.Repo + "/" + e.Path
	}
	if e.Line > 0 {
		s += fmt.Sprintf(":%d", e.Line)
	}
	return s
}

func citeCell(e model.Evidence) Cell {
	c := Cite(e)
	if c == Dash {
		return Cell{Text: Dash, Kind: CellMuted}
	}
	return Cell{Text: c, Kind: CellCite}
}

func citesCell(es []model.Evidence) Cell {
	if len(es) == 0 {
		return Cell{Text: Dash, Kind: CellMuted}
	}
	c := citeCell(es[0])
	if len(es) > 1 {
		c.Text += fmt.Sprintf(" (+%d)", len(es)-1)
	}
	return c
}

func txt(s string) Cell {
	if strings.TrimSpace(s) == "" {
		return Cell{Text: Dash, Kind: CellMuted}
	}
	return Cell{Text: s}
}

func code(s string) Cell {
	if strings.TrimSpace(s) == "" {
		return Cell{Text: Dash, Kind: CellMuted}
	}
	return Cell{Text: s, Kind: CellCode}
}

func num(n int) Cell { return Cell{Text: fmt.Sprintf("%d", n), Kind: CellNum} }

func numPtr(n *int) Cell {
	if n == nil {
		return Cell{Text: Dash, Kind: CellMuted}
	}
	return num(*n)
}

func fltPtr(f *float64, format string) Cell {
	if f == nil {
		return Cell{Text: Dash, Kind: CellMuted}
	}
	return Cell{Text: fmt.Sprintf(format, *f), Kind: CellNum}
}

func sev(s string) Cell  { return Cell{Text: orDash(s), Kind: CellSev} }
func conf(s string) Cell { return Cell{Text: orDash(s), Kind: CellConf} }

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return Dash
	}
	return s
}

func yesNo(b bool) Cell {
	if b {
		return Cell{Text: "sí"}
	}
	return Cell{Text: "no", Kind: CellMuted}
}

func heading(level int, text, tag string) Block {
	return Block{Kind: KindHeading, Level: level, Text: text, Tag: tag}
}

func para(text string) Block { return Block{Kind: KindPara, Text: text} }

func note(text string) Block { return Block{Kind: KindPara, Text: text, Tone: "muted"} }

func callout(tone, text string) Block { return Block{Kind: KindCallout, Tone: tone, Text: text} }

func table(t *Table) Block { return Block{Kind: KindTable, Table: t} }

func capNote(shown, total int, what string) string {
	if total <= shown {
		return ""
	}
	return fmt.Sprintf("Se muestran %d de %d %s.", shown, total, what)
}

func empty(id, title, lead, why string) Section {
	if why == "" {
		why = "Sin datos suficientes."
	}
	return Section{ID: id, Title: title, Lead: lead, Empty: why}
}

// ShortSHA strips the "content-" prefix of content hashes and keeps 7 chars.
func ShortSHA(sha string) (string, bool) {
	git := !strings.HasPrefix(sha, "content-")
	s := strings.TrimPrefix(sha, "content-")
	if len(s) > 7 {
		s = s[:7]
	}
	return s, git
}

func repoLanguages(r model.RepoResult) string {
	var parts []string
	for _, l := range r.Inventory.Languages {
		if l.Pct < 1 && len(parts) > 0 {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s %.0f %%", l.Name, l.Pct))
		if len(parts) == 4 {
			break
		}
	}
	return strings.Join(parts, " · ")
}

var kindLabel = map[string]string{
	model.KindMonorepo: "monorepo", model.KindService: "servicio", model.KindFrontend: "frontend",
	model.KindLibrary: "librería", model.KindApplication: "aplicación",
}

func buildMeta(in Input) Meta {
	m := Meta{Workspace: in.Workspace, Name: orDash(in.Name), GeneratedAt: in.GeneratedAt, AnalyzedAt: in.AnalyzedAt, Version: in.Version}
	if in.Name == "" {
		m.Name = in.Workspace
	}
	for _, r := range in.Repos {
		sha, git := ShortSHA(r.CommitSHA)
		k := kindLabel[r.Type.Kind]
		if k == "" {
			k = r.Type.Kind
		}
		m.Repos = append(m.Repos, RepoMeta{Name: r.Repo.Name, FullName: r.Repo.FullName, Kind: k, Languages: repoLanguages(r), Commit: sha, Git: git})
	}
	return m
}

func countEntries(in Input) int {
	n := 0
	for _, r := range in.Repos {
		n += len(r.Entries)
	}
	return n
}

func scoreStr(p *int) (string, string) {
	if p == nil {
		return Dash, ""
	}
	tone := "ok"
	switch {
	case *p < 50:
		tone = "danger"
	case *p < 75:
		tone = "warn"
	}
	return fmt.Sprintf("%d/100", *p), tone
}

func flowName(in Input, f flows.Flow) (string, bool) {
	if n := in.FlowNames[f.ID]; n != "" {
		return n, true
	}
	if f.Name != "" {
		return f.Name, false
	}
	return f.Trigger, false
}

func avgHealth(code metrics.CodeHealth) *int {
	if len(code.Repos) == 0 {
		return nil
	}
	s := 0
	for _, r := range code.Repos {
		s += r.Health
	}
	v := s / len(code.Repos)
	return &v
}

// ---------- 2. Resumen ejecutivo ----------

func summarySection(in Input) Section {
	s := Section{ID: "resumen", Title: "Resumen ejecutivo", Lead: "Qué es el sistema, cuánto mide y dónde están los riesgos."}
	if len(in.Repos) == 0 {
		s.Empty = "Sin datos suficientes: el workspace no tiene repositorios visibles analizados."
		return s
	}
	if in.AISentence != "" {
		tag := "IA"
		if in.AIProvider != "" {
			tag = "IA · " + in.AIProvider
		}
		s.Blocks = append(s.Blocks, Block{Kind: KindCallout, Tone: "info", Text: in.AISentence, Tag: tag})
	}
	if in.RuleSentence != "" {
		s.Blocks = append(s.Blocks, para(in.RuleSentence))
	}
	secScore, secTone := scoreStr(in.Security.Summary.Score)
	qualScore, qualTone := scoreStr(in.Quality.Summary.Score)
	findingsHint := func(x inspect.Summary) string {
		if x.Score == nil && x.Total == 0 {
			return NoData
		}
		return fmt.Sprintf("%d hallazgos · %d altos", x.Total, x.Alto)
	}
	health, healthTone := scoreStr(avgHealth(in.Code))
	s.Blocks = append(s.Blocks,
		Block{Kind: KindStats, Stats: []Stat{
			{Label: "Repositorios", Value: fmt.Sprint(len(in.Repos))},
			{Label: "Endpoints y entradas", Value: fmt.Sprint(countEntries(in))},
			{Label: "Flujos", Value: fmt.Sprint(len(in.Flows))},
			{Label: "Tablas", Value: fmt.Sprint(len(in.DataModel.Tables))},
		}},
		Block{Kind: KindStats, Stats: []Stat{
			{Label: "Seguridad", Value: secScore, Tone: secTone, Hint: findingsHint(in.Security.Summary)},
			{Label: "Calidad", Value: qualScore, Tone: qualTone, Hint: findingsHint(in.Quality.Summary)},
			{Label: "Salud del código (media)", Value: health, Tone: healthTone, Hint: "0–100, fórmula en el apéndice"},
			{Label: "Máquinas de estado", Value: fmt.Sprint(countMachines(in))},
		}},
	)
	if c := severityChart(in.Security.Summary, in.Quality.Summary); c != nil {
		s.Blocks = append(s.Blocks, Block{Kind: KindChart, Chart: c})
	}
	if len(in.Theory.CriticalChain) > 0 {
		var labels []string
		for _, p := range in.Theory.CriticalChain {
			labels = append(labels, p.Label)
		}
		t := "Flujo crítico: " + strings.Join(labels, " → ")
		if in.Theory.CriticalShare != nil {
			t += fmt.Sprintf(" (participa en el %d %% de los flujos).", *in.Theory.CriticalShare)
		} else {
			t += "."
		}
		s.Blocks = append(s.Blocks, para(t))
	}
	if kf := in.Theory.KeyFiles; len(kf) > 0 {
		s.Blocks = append(s.Blocks, heading(3, "Archivos clave", ""))
		t := &Table{Head: []string{"Archivo", "Rol", "Líneas", "Dependientes", "Flujo crítico"}}
		for i, f := range kf {
			if i == 10 {
				break
			}
			t.Rows = append(t.Rows, []Cell{citeCell(model.Evidence{Repo: f.Repo, Path: f.Path}), txt(f.Role), num(f.Lines), num(f.Dependents), yesNo(f.InCritical)})
		}
		t.Note = capNote(min(10, len(kf)), len(kf), "archivos")
		s.Blocks = append(s.Blocks, table(t))
	}
	if ds := in.Theory.Decisions; len(ds) > 0 {
		s.Blocks = append(s.Blocks, heading(3, "Decisiones implícitas", ""))
		var items []Item
		for i, d := range ds {
			if i == 10 {
				break
			}
			it := Item{Text: d.Title, Tag: d.Severity}
			if d.Detail != "" {
				it.Text += ": " + d.Detail
			}
			if len(d.Evidence) > 0 {
				it.Cite = Cite(d.Evidence[0])
			}
			items = append(items, it)
		}
		s.Blocks = append(s.Blocks, Block{Kind: KindList, Items: items})
	}
	return s
}

func countMachines(in Input) int {
	n := 0
	for _, r := range in.Repos {
		n += len(r.StateMachines)
	}
	return n
}

// ---------- 3. Topología ----------

func topologySection(in Input) Section {
	const id, title, lead = "topologia", "Topología", "Repositorios, infraestructura y cómo se conectan (llamadas síncronas, eventos y dependencias)."
	t := in.Topology
	if len(t.Nodes) == 0 {
		return empty(id, title, lead, "")
	}
	s := Section{ID: id, Title: title, Lead: lead}
	repos, infra := 0, 0
	for _, n := range t.Nodes {
		if n.Kind == "infra" {
			infra++
		} else {
			repos++
		}
	}
	s.Blocks = append(s.Blocks, Block{Kind: KindStats, Stats: []Stat{
		{Label: "Nodos de código", Value: fmt.Sprint(repos)},
		{Label: "Infraestructura", Value: fmt.Sprint(infra)},
		{Label: "Conexiones", Value: fmt.Sprint(len(t.Edges))},
		{Label: "Salidas sin destino", Value: fmt.Sprint(len(t.Unmatched)), Hint: "llamadas a sistemas fuera del workspace"},
	}})
	if in.Diagrams != nil {
		d := in.Diagrams.Topology(t)
		d.Title = "Mapa de arquitectura"
		s.Blocks = append(s.Blocks, Block{Kind: KindDiagram, Diagram: &d})
	}
	label := map[string]string{}
	for _, n := range t.Nodes {
		label[n.ID] = n.Label
	}
	kinds := map[string]string{graph.EdgeSync: "síncrona", graph.EdgeAsync: "asíncrona", graph.EdgeDep: "dependencia"}
	if len(t.Edges) == 0 {
		s.Blocks = append(s.Blocks, note("No se detectaron conexiones entre los nodos."))
		s.Blocks = append(s.Blocks, unitsBlocks(in)...)
		s.Blocks = append(s.Blocks, dataBlocks(t)...)
		return s
	}
	tb := &Table{Head: []string{"Desde → hacia", "Tipo", "Protocolo", "Detalle", "Confianza", "Evidencia"}, Compact: true}
	edges := append([]graph.Edge(nil), t.Edges...)
	sort.SliceStable(edges, func(i, j int) bool {
		if label[edges[i].From] != label[edges[j].From] {
			return label[edges[i].From] < label[edges[j].From]
		}
		return label[edges[i].To] < label[edges[j].To]
	})
	for i, e := range edges {
		if i == maxEdges {
			break
		}
		detail := e.Label
		if len(e.Topics) > 0 {
			detail = strings.TrimSpace(detail + " · " + strings.Join(e.Topics, ", "))
		}
		tb.Rows = append(tb.Rows, []Cell{txt(orDash(label[e.From]) + " → " + orDash(label[e.To])), txt(kinds[e.Kind]), txt(e.Protocol), txt(detail), conf(e.Confidence), citesCell(e.Evidence)})
	}
	tb.Note = capNote(min(maxEdges, len(edges)), len(edges), "conexiones")
	s.Blocks = append(s.Blocks, heading(3, "Conexiones", ""), table(tb))
	s.Blocks = append(s.Blocks, unitsBlocks(in)...)
	s.Blocks = append(s.Blocks, dataBlocks(t)...)
	return s
}

var unitKindLabel = map[string]string{model.UnitService: "servicio", model.UnitWorker: "worker", model.UnitCLI: "CLI", model.UnitWeb: "web", model.UnitApp: "aplicación"}

// unitsBlocks lists what each repo deploys (the containers of C4): a repo
// is often several programs.
func unitsBlocks(in Input) []Block {
	tb := &Table{Head: []string{"Programa", "Repositorio", "Tipo", "Cómo se ejecuta", "Entradas", "Usa", "Evidencia"}, Compact: true}
	total := 0
	for _, r := range in.Repos {
		for _, u := range r.Units {
			total++
			if len(tb.Rows) >= maxEdges {
				continue
			}
			var entries []string
			for _, k := range []string{model.EntryHTTP, model.EntryGRPC, model.EntryConsumer, model.EntryCron, model.EntryJob} {
				if n := u.Entries[k]; n > 0 {
					entries = append(entries, fmt.Sprintf("%d %s", n, entryKindLabel[k]))
				}
			}
			kind := unitKindLabel[u.Kind]
			if u.UI && u.Kind != model.UnitWeb {
				kind += " con interfaz"
			}
			ev := u.Evidence
			if ev.Repo == "" {
				ev.Repo = r.Repo.Name
			}
			tb.Rows = append(tb.Rows, []Cell{txt(u.Name), txt(r.Repo.Name), txt(kind), txt(u.Runs), txt(strings.Join(entries, ", ")), txt(strings.Join(u.Uses, ", ")), citeCell(ev)})
		}
	}
	if total < 2 {
		return nil // one program per repo at most: the map above already says it
	}
	tb.Note = capNote(len(tb.Rows), total, "programas")
	return []Block{heading(3, "Programas que se despliegan", ""),
		note("Lo que cada repositorio pone en marcha, leído de sus proyectos, manifiestos y archivos de despliegue (los contenedores de C4)."), table(tb)}
}

// dataBlocks says where the data is: one row per store with who reads and
// writes it, and what the code shows about data shared between programs.
func dataBlocks(t graph.Topology) []Block {
	if len(t.Stores) == 0 {
		return nil
	}
	label := map[string]string{}
	for _, n := range t.Nodes {
		label[n.ID] = n.Label
	}
	tb := &Table{Head: []string{"Almacén", "Motor", "Quién lo usa", "Acceso", "Tablas o colecciones", "Evidencia"}, Compact: true}
	rows := 0
	for _, st := range t.Stores {
		for _, u := range st.Users {
			rows++
			if len(tb.Rows) >= maxEdges {
				continue
			}
			seen := map[string]bool{}
			var names []string
			for _, n := range append(append([]string(nil), u.Writes...), u.Reads...) {
				if !seen[n] {
					seen[n] = true
					names = append(names, n)
				}
			}
			more := ""
			if len(names) > 8 {
				more = fmt.Sprintf(" y %d más", len(names)-8)
				names = names[:8]
			}
			name := st.Label
			if st.Shared {
				name += " (compartido)"
			}
			tb.Rows = append(tb.Rows, []Cell{txt(name), txt(st.Kind), txt(u.Repo), txt(u.Access), txt(strings.Join(names, ", ") + more), citeCell(u.Evidence)})
		}
	}
	tb.Note = capNote(len(tb.Rows), rows, "usos")
	out := []Block{heading(3, "Dónde están los datos", ""), table(tb)}
	if len(t.DataFindings) == 0 {
		return out
	}
	ft := &Table{Head: []string{"Hallazgo", "Severidad", "Repositorio", "Evidencia"}, Compact: true}
	for i, f := range t.DataFindings {
		if i == maxEdges {
			break
		}
		ft.Rows = append(ft.Rows, []Cell{txt(f.Title), sev(f.Severity), txt(f.Repo), citeCell(f.Evidence)})
	}
	ft.Note = capNote(len(ft.Rows), len(t.DataFindings), "hallazgos")
	return append(out, heading(3, "Datos compartidos", ""),
		note("Dos programas que leen o escriben la misma base o la misma tabla quedan acoplados por los datos: un cambio de esquema en uno rompe al otro sin que ninguna llamada lo delate."),
		table(ft))
}

// ---------- 4. Endpoints ----------

var entryKindLabel = map[string]string{model.EntryHTTP: "HTTP", model.EntryGRPC: "gRPC", model.EntryConsumer: "Consumidor", model.EntryCron: "Cron", model.EntryJob: "Tarea"}

func entryTrigger(e model.Entry) (method, route string) {
	switch e.Kind {
	case model.EntryHTTP:
		return e.Method, e.Route
	case model.EntryGRPC:
		return "rpc", strings.Trim(e.Service+"/"+e.RPC, "/")
	case model.EntryConsumer:
		return orDash(e.Broker), e.Topic
	case model.EntryCron:
		return "cron", e.Schedule
	case model.EntryJob:
		return "tarea", e.Schedule + " · " + e.Handler
	}
	return e.Method, e.Route
}

func endpointsSection(in Input) Section {
	const id, title, lead = "endpoints", "Catálogo de endpoints", "Todas las entradas detectadas por repositorio: rutas HTTP, servicios gRPC, consumidores de mensajes y tareas programadas."
	if countEntries(in) == 0 {
		return empty(id, title, lead, "")
	}
	s := Section{ID: id, Title: title, Lead: lead}
	if c := endpointsChart(in.Repos); c != nil {
		s.Blocks = append(s.Blocks, Block{Kind: KindChart, Chart: c})
	}
	for _, r := range in.Repos {
		if len(r.Entries) == 0 {
			continue
		}
		es := append([]model.Entry(nil), r.Entries...)
		sort.SliceStable(es, func(i, j int) bool {
			if es[i].Kind != es[j].Kind {
				return es[i].Kind < es[j].Kind
			}
			_, ri := entryTrigger(es[i])
			_, rj := entryTrigger(es[j])
			return ri < rj
		})
		s.Blocks = append(s.Blocks, heading(3, fmt.Sprintf("%s · %d entradas", r.Repo.Name, len(es)), ""))
		tb := &Table{Head: []string{"Tipo", "Método", "Ruta / disparador", "Handler", "Confianza", "Evidencia"}, Compact: true}
		for i, e := range es {
			if i == maxEntriesRepo {
				break
			}
			m, rt := entryTrigger(e)
			h := e.Handler
			if e.Framework != "" {
				h = strings.TrimSpace(h + " (" + e.Framework + ")")
			}
			tb.Rows = append(tb.Rows, []Cell{txt(entryKindLabel[e.Kind]), code(m), code(rt), txt(h), conf(orStr(e.Confidence, model.ConfHigh)), citeCell(e.Evidence)})
		}
		tb.Note = capNote(min(maxEntriesRepo, len(es)), len(es), "entradas")
		s.Blocks = append(s.Blocks, table(tb))
	}
	return s
}

// ---------- 5. Flujos ----------

func flowsSection(in Input) Section {
	const id, title, lead = "flujos", "Flujos y secuencias", "Recorridos end-to-end desde cada entrada pública. El flujo crítico es el que cruza más repositorios."
	if len(in.Flows) == 0 {
		return empty(id, title, lead, "")
	}
	s := Section{ID: id, Title: title, Lead: lead}
	ranked := append([]flows.Flow(nil), in.Flows...)
	sort.SliceStable(ranked, func(i, j int) bool {
		a, b := ranked[i], ranked[j]
		if a.Critical != b.Critical {
			return a.Critical
		}
		if len(a.Repos) != len(b.Repos) {
			return len(a.Repos) > len(b.Repos)
		}
		return len(a.Steps) > len(b.Steps)
	})
	detailed := min(DetailedFlows, len(ranked))
	for i := 0; i < detailed; i++ {
		s.Blocks = append(s.Blocks, flowDetail(in, ranked[i])...)
	}
	tb := &Table{Head: []string{"Flujo", "Disparador", "Tipo", "Repos", "Pasos", "Confianza"}, Compact: true}
	for i, f := range ranked {
		if i == maxFlowRows {
			break
		}
		name, ai := flowName(in, f)
		c := txt(name)
		if ai {
			c.Tag = "IA"
		}
		if f.Critical {
			c.Tag = strings.TrimSpace("crítico " + c.Tag)
		}
		tb.Rows = append(tb.Rows, []Cell{c, code(f.Trigger), txt(f.Kind), txt(strings.Join(f.Repos, ", ")), num(len(f.Steps)), conf(f.Confidence)})
	}
	tb.Note = capNote(min(maxFlowRows, len(ranked)), len(ranked), "flujos")
	s.Blocks = append(s.Blocks, heading(3, fmt.Sprintf("Todos los flujos (%d)", len(ranked)), ""), table(tb))
	if len(ranked) > detailed {
		s.Blocks = append(s.Blocks, note(fmt.Sprintf("Detalle completo para el flujo crítico y los %d más amplios; el resto, en la tabla.", detailed)))
	}
	return s
}

func flowDetail(in Input, f flows.Flow) []Block {
	name, ai := flowName(in, f)
	tag := ""
	if f.Critical {
		tag = "crítico"
	}
	if ai {
		tag = strings.TrimSpace(tag + " IA")
	}
	out := []Block{heading(3, name, tag)}
	meta := fmt.Sprintf("Disparador %s · %d pasos · repos: %s · confianza %s.", orDash(f.Trigger), len(f.Steps), orDash(strings.Join(f.Repos, ", ")), orDash(f.Confidence))
	if len(f.Infra) > 0 {
		meta += " Infraestructura: " + strings.Join(f.Infra, ", ") + "."
	}
	out = append(out, note(meta))
	if in.Diagrams != nil && len(f.Steps) > 0 && len(f.Steps) <= maxFlowSteps {
		d := in.Diagrams.Sequence(f)
		d.Title = "Diagrama de secuencia"
		out = append(out, Block{Kind: KindDiagram, Diagram: &d})
	}
	label := map[string]string{}
	for _, p := range f.Participants {
		label[p.ID] = p.Label
	}
	kinds := map[string]string{flows.StepCall: "llamada", flows.StepReturn: "respuesta", flows.StepEvent: "evento", flows.StepError: "error"}
	tb := &Table{Head: []string{"#", "Desde → hacia", "Acción", "Tipo", "Confianza", "Evidencia"}, Compact: true}
	for i, st := range f.Steps {
		if i == maxFlowSteps {
			break
		}
		tb.Rows = append(tb.Rows, []Cell{num(st.N), txt(orDash(label[st.From]) + " → " + orDash(label[st.To])), txt(st.Label), txt(kinds[st.Kind]), conf(st.Confidence), citeCell(st.Evidence)})
	}
	tb.Note = capNote(min(maxFlowSteps, len(f.Steps)), len(f.Steps), "pasos")
	if len(tb.Rows) > 0 {
		out = append(out, table(tb))
	}
	return out
}

// ---------- 6. Máquinas de estado ----------

func statesSection(in Input) Section {
	const id, title, lead = "estados", "Máquinas de estado", "Estados de las entidades inferidos de enums y asignaciones, con las transiciones observadas en el código."
	var sms []model.StateMachine
	for _, r := range in.Repos {
		sms = append(sms, r.StateMachines...)
	}
	if len(sms) == 0 {
		return empty(id, title, lead, "")
	}
	s := Section{ID: id, Title: title, Lead: lead}
	for i, sm := range sms {
		if i == maxMachines {
			s.Blocks = append(s.Blocks, note(capNote(maxMachines, len(sms), "máquinas de estado")))
			break
		}
		s.Blocks = append(s.Blocks, heading(3, fmt.Sprintf("%s · %s", sm.Name, sm.Repo), ""))
		s.Blocks = append(s.Blocks, note(fmt.Sprintf("Entidad %s · %d estados · %d transiciones · definida en %s.", orDash(sm.Entity), len(sm.States), len(sm.Transitions), Cite(sm.Evidence))))
		if in.Diagrams != nil && len(sm.States) > 0 {
			d := in.Diagrams.States(sm)
			d.Title = "Diagrama de estados"
			s.Blocks = append(s.Blocks, Block{Kind: KindDiagram, Diagram: &d})
		}
		if len(sm.Transitions) > 0 {
			tb := &Table{Head: []string{"Desde → hacia", "Disparador", "Con guarda", "Dominante", "Confianza", "Evidencia"}, Compact: true}
			for _, t := range sm.Transitions {
				tb.Rows = append(tb.Rows, []Cell{txt(t.From + " → " + t.To), code(t.Trigger), yesNo(t.Guarded), yesNo(t.Dominant), conf(t.Confidence), citeCell(t.Evidence)})
			}
			s.Blocks = append(s.Blocks, table(tb))
		}
		var untested []string
		for _, st := range sm.States {
			if !st.Tested {
				untested = append(untested, st.Name)
			}
		}
		if len(untested) > 0 {
			s.Blocks = append(s.Blocks, note("Estados sin tests que los mencionen: "+strings.Join(untested, ", ")+"."))
		}
		if len(sm.Alerts) > 0 {
			var items []Item
			for _, a := range sm.Alerts {
				items = append(items, Item{Text: a.Title, Cite: Cite(a.Evidence), Sev: a.Severity})
			}
			s.Blocks = append(s.Blocks, heading(4, "Transiciones sospechosas", ""), Block{Kind: KindList, Items: items})
		}
	}
	return s
}

// ---------- 7. Casos de uso ----------

func useCasesSection(in Input) Section {
	const id, title, lead = "casos-de-uso", "Casos de uso", "Lo que el sistema hace para sus actores, derivado de los flujos con éxito y errores observados."
	if len(in.UseCases) == 0 {
		return empty(id, title, lead, "")
	}
	s := Section{ID: id, Title: title, Lead: lead}
	tb := &Table{Head: []string{"Caso de uso", "Actor", "Disparador", "Repo", "Pasos", "Tests", "Evidencia"}, Compact: true}
	for i, u := range in.UseCases {
		if i == maxUseCases {
			break
		}
		name, actor := u.Name, ""
		c := txt(name)
		if x, ok := in.UseCaseAI[u.ID]; ok {
			c = txt(orDash(x.Name))
			if x.Name == "" {
				c = txt(name)
			}
			c.Tag, actor = "IA", x.Actor
		} else if n := in.FlowNames[u.FlowID]; n != "" {
			c = txt(n)
			c.Tag = "IA"
		}
		tb.Rows = append(tb.Rows, []Cell{c, txt(actor), code(u.Trigger), txt(u.Repo), num(len(u.Steps)), numPtr(u.Tests), citeCell(u.Evidence)})
	}
	tb.Note = capNote(min(maxUseCases, len(in.UseCases)), len(in.UseCases), "casos de uso")
	s.Blocks = append(s.Blocks, table(tb))
	for i, u := range in.UseCases {
		if i == detailedUseCases {
			s.Blocks = append(s.Blocks, note(fmt.Sprintf("Detalle de pasos para los primeros %d casos de uso.", detailedUseCases)))
			break
		}
		name := u.Name
		var summary string
		if x, ok := in.UseCaseAI[u.ID]; ok {
			name, summary = orStr(x.Name, name), x.Summary
		}
		s.Blocks = append(s.Blocks, heading(4, name, ""))
		if summary != "" {
			s.Blocks = append(s.Blocks, Block{Kind: KindPara, Text: summary, Tag: "IA"})
		}
		var items []Item
		for _, st := range u.Steps {
			t := fmt.Sprintf("%d. %s", st.N, orStr(st.Title, st.Label))
			if st.Participant != "" {
				t += " · " + st.Participant
			}
			it := Item{Text: t}
			if len(st.Failures) > 0 {
				it.Text += fmt.Sprintf(" (%d riesgos: %s)", len(st.Failures), st.Failures[0].Title)
				it.Cite = Cite(st.Failures[0].Evidence)
				it.Sev = st.Failures[0].Severity
			}
			items = append(items, it)
		}
		if len(items) > 0 {
			s.Blocks = append(s.Blocks, Block{Kind: KindList, Items: items})
		}
		if len(u.Errors) > 0 {
			s.Blocks = append(s.Blocks, note("Errores posibles: "+strings.Join(u.Errors, " · ")))
		}
	}
	return s
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// ---------- 8. Modelo de datos ----------

func dataSection(in Input) Section {
	const id, title, lead = "datos", "Modelo de datos", "Tablas, columnas y relaciones inferidas del DDL y los ORMs; consultas y puntos sensibles. Nunca se muestran valores, solo nombres y ubicaciones."
	dm := in.DataModel
	if len(dm.Tables) == 0 && len(dm.Queries) == 0 && len(dm.Sensitive) == 0 {
		return empty(id, title, lead, "")
	}
	s := Section{ID: id, Title: title, Lead: lead}
	s.Blocks = append(s.Blocks, Block{Kind: KindStats, Stats: []Stat{
		{Label: "Bases", Value: fmt.Sprint(len(dm.Databases))},
		{Label: "Tablas", Value: fmt.Sprint(len(dm.Tables))},
		{Label: "Relaciones", Value: fmt.Sprint(len(dm.Relations))},
		{Label: "Consultas", Value: fmt.Sprint(len(dm.Queries))},
		{Label: "Puntos sensibles", Value: fmt.Sprint(len(dm.Sensitive))},
	}})
	if dm.AI != nil {
		t := fmt.Sprintf("Modelo completado con IA: %d %% de los elementos (%d tablas, %d columnas, %d relaciones) vienen de la IA y se verificaron contra el código; se descartaron %d sin evidencia.", dm.AI.Pct, dm.AI.Tables, dm.AI.Columns, dm.AI.Relations, dm.AI.Dropped)
		if dm.AI.Provider != "" {
			t += " Proveedor: " + dm.AI.Provider
			if dm.AI.Model != "" {
				t += " (" + dm.AI.Model + ")"
			}
			t += "."
		}
		s.Blocks = append(s.Blocks, Block{Kind: KindCallout, Tone: "info", Text: t, Tag: "IA"})
	}
	if len(dm.Databases) > 0 {
		tb := &Table{Head: []string{"Base", "Tipo", "Repos", "Tablas"}}
		for _, d := range dm.Databases {
			tb.Rows = append(tb.Rows, []Cell{txt(d.Label), code(d.Kind), txt(strings.Join(d.Repos, ", ")), num(d.Tables)})
		}
		s.Blocks = append(s.Blocks, heading(3, "Bases de datos", ""), table(tb))
	}
	if in.Diagrams != nil && len(dm.Tables) > 0 {
		if len(dm.Tables) <= erMaxTables {
			d := in.Diagrams.ER(dm)
			d.Title = "Diagrama entidad-relación"
			s.Blocks = append(s.Blocks, Block{Kind: KindDiagram, Diagram: &d})
		} else {
			s.Blocks = append(s.Blocks, note(fmt.Sprintf("El diagrama entidad-relación se omite con más de %d tablas; ver la vista «Datos» o el export Mermaid.", erMaxTables)))
		}
	}
	if len(dm.Tables) > 0 {
		s.Blocks = append(s.Blocks, heading(3, "Tablas", ""))
		for i, t := range dm.Tables {
			if i == maxTables {
				s.Blocks = append(s.Blocks, note(capNote(maxTables, len(dm.Tables), "tablas")))
				break
			}
			tag := ""
			if t.AI {
				tag = "IA"
			}
			s.Blocks = append(s.Blocks, heading(4, t.Name, tag))
			meta := fmt.Sprintf("%s · fuentes: %s · entidad: %s · definida en: %s · lee: %s · escribe: %s.",
				strings.TrimPrefix(t.DB, "infra:"), orDash(strings.Join(t.Sources, ", ")), orDash(t.Entity), orDash(strings.Join(t.DefinedIn, ", ")),
				orDash(strings.Join(t.Readers, ", ")), orDash(strings.Join(t.Writers, ", ")))
			if len(t.Evidence) > 0 {
				meta += " Evidencia: " + Cite(t.Evidence[0]) + "."
			}
			s.Blocks = append(s.Blocks, note(meta))
			if len(t.Columns) == 0 {
				s.Blocks = append(s.Blocks, note("Sin columnas declaradas en el código."))
				continue
			}
			tb := &Table{Head: []string{"Columna", "Tipo", "Claves", "Nula", "Sensible", "Referencia"}, Compact: true}
			for _, c := range t.Columns {
				var keys []string
				if c.PK {
					keys = append(keys, "PK")
				}
				if c.FK != nil {
					keys = append(keys, "FK")
				}
				if c.Unique && !c.PK {
					keys = append(keys, "UK")
				}
				name := code(c.Name)
				if c.AI {
					name.Tag = "IA"
				}
				ref := Cell{Text: Dash, Kind: CellMuted}
				if c.FK != nil {
					ref = code(c.FK.Table + "." + c.FK.Column)
				}
				sens := Cell{Text: Dash, Kind: CellMuted}
				if c.Sensitive != "" {
					sens = Cell{Text: c.Sensitive, Kind: CellSev}
				}
				tb.Rows = append(tb.Rows, []Cell{name, code(c.Type), txt(strings.Join(keys, " ")), yesNo(c.Nullable), sens, ref})
			}
			s.Blocks = append(s.Blocks, table(tb))
		}
	}
	if len(dm.Relations) > 0 {
		tb := &Table{Head: []string{"Desde", "Hacia", "Tipo", "Cardinalidad", "Confianza", "Evidencia"}, Compact: true}
		for i, r := range dm.Relations {
			if i == maxRelations {
				break
			}
			from := code(r.From + "." + r.FromColumn)
			if r.AI {
				from.Tag = "IA"
			}
			tb.Rows = append(tb.Rows, []Cell{from, code(r.To + "." + r.ToColumn), txt(r.Kind), txt(r.Cardinality), conf(r.Confidence), citeCell(r.Evidence)})
		}
		tb.Note = capNote(min(maxRelations, len(dm.Relations)), len(dm.Relations), "relaciones")
		s.Blocks = append(s.Blocks, heading(3, "Relaciones", ""), table(tb))
	}
	if len(dm.Queries) > 0 {
		s.Blocks = append(s.Blocks, heading(3, "Consultas", ""))
		type key struct{ repo, op string }
		counts := map[key]int{}
		var repos []string
		ops := map[string]bool{}
		for _, q := range dm.Queries {
			k := key{q.Repo, orDash(q.Op)}
			if _, ok := counts[key{q.Repo, ""}]; !ok {
				counts[key{q.Repo, ""}] = 0
				repos = append(repos, q.Repo)
			}
			counts[k]++
			ops[k.op] = true
		}
		opList := sortedKeys(ops)
		tb := &Table{Head: append(append([]string{"Repo"}, opList...), "Total")}
		sort.Strings(repos)
		for _, r := range repos {
			row := []Cell{txt(r)}
			total := 0
			for _, op := range opList {
				row = append(row, num(counts[key{r, op}]))
				total += counts[key{r, op}]
			}
			tb.Rows = append(tb.Rows, append(row, num(total)))
		}
		s.Blocks = append(s.Blocks, table(tb))
		qt := &Table{Head: []string{"Repo", "Operación", "Tablas", "Función", "Evidencia"}, Compact: true}
		for i, q := range dm.Queries {
			if i == maxQueries {
				break
			}
			qt.Rows = append(qt.Rows, []Cell{txt(q.Repo), code(q.Op), code(strings.Join(q.TableIDs, ", ")), txt(q.Function), citeCell(q.Evidence)})
		}
		qt.Note = strings.TrimSpace(capNote(min(maxQueries, len(dm.Queries)), len(dm.Queries), "consultas") + " El texto SQL no se incluye en el informe.")
		s.Blocks = append(s.Blocks, table(qt))
	}
	if len(dm.Sensitive) > 0 {
		sens := append([]datamodel.Sensitive(nil), dm.Sensitive...)
		sort.SliceStable(sens, func(i, j int) bool { return sevRank(sens[i].Severity) < sevRank(sens[j].Severity) })
		tb := &Table{Head: []string{"Severidad", "Regla", "Punto", "Tabla / columna", "Evidencia"}, Compact: true}
		for _, x := range sens {
			where := strings.Trim(x.TableID+"."+x.Column, ".")
			tb.Rows = append(tb.Rows, []Cell{sev(x.Severity), code(x.Rule), txt(x.Title), code(where), citeCell(x.Evidence)})
		}
		s.Blocks = append(s.Blocks, heading(3, "Puntos sensibles", ""), table(tb))
	}
	return s
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sevRank(s string) int {
	switch s {
	case model.SevHigh:
		return 0
	case model.SevMedium:
		return 1
	case model.SevLow:
		return 2
	}
	return 3
}

// ---------- 9/10. Seguridad y Calidad ----------

func inspectionSection(in Input, x inspect.Inspection, id, title string) Section {
	lead := "Inspección estática de seguridad: reglas sintácticas por lenguaje, superficie de ataque y secretos (nunca su valor)."
	if id == "calidad" {
		lead = "Inspección estática de calidad: manejo de errores, recursos, concurrencia, rendimiento y mantenibilidad."
	}
	if len(x.AnalyzedRepos) == 0 && len(x.Findings) == 0 && x.Summary.Score == nil {
		return empty(id, title, lead, "Sin datos suficientes: este análisis no incluye la inspección (reanaliza el workspace para generarla).")
	}
	s := Section{ID: id, Title: title, Lead: lead}
	score, tone := scoreStr(x.Summary.Score)
	s.Blocks = append(s.Blocks, Block{Kind: KindStats, Stats: []Stat{
		{Label: "Puntaje", Value: score, Tone: tone, Hint: "100 − 8 por alto, 4 por medio, 1 por bajo"},
		{Label: "Altos", Value: fmt.Sprint(x.Summary.Alto), Tone: toneIf(x.Summary.Alto > 0, "danger")},
		{Label: "Medios", Value: fmt.Sprint(x.Summary.Medio), Tone: toneIf(x.Summary.Medio > 0, "warn")},
		{Label: "Bajos", Value: fmt.Sprint(x.Summary.Bajo)},
	}})
	if len(x.Findings) == 0 {
		s.Blocks = append(s.Blocks, callout("ok", "No se encontraron hallazgos en los repositorios analizados."))
	}
	if len(x.Summary.ByCategory) > 0 {
		tb := &Table{Head: []string{"Categoría", "Hallazgos"}}
		for _, c := range x.Summary.ByCategory {
			tb.Rows = append(tb.Rows, []Cell{txt(c.Label), num(c.Count)})
		}
		s.Blocks = append(s.Blocks, heading(3, "Por categoría", ""), table(tb))
	}
	if len(x.Summary.ByRepo) > 0 {
		tb := &Table{Head: []string{"Repo", "Hallazgos", "Altos"}}
		for _, r := range x.Summary.ByRepo {
			tb.Rows = append(tb.Rows, []Cell{txt(r.Repo), num(r.Count), num(r.Alto)})
		}
		s.Blocks = append(s.Blocks, heading(3, "Por repositorio", ""), table(tb))
	}
	if x.Kind == inspect.KindSecurity || id == "seguridad" {
		s.Blocks = append(s.Blocks, surfaceBlocks(x.AttackSurface)...)
	}
	labels := map[string]string{}
	for _, c := range x.Categories {
		labels[c.ID] = c.Label
	}
	fs := append([]inspect.Finding(nil), x.Findings...)
	sort.SliceStable(fs, func(i, j int) bool { return sevRank(fs[i].Severity) < sevRank(fs[j].Severity) })
	var detailed, compact []inspect.Finding
	for _, f := range fs {
		if f.Severity != model.SevLow && len(detailed) < maxDetailed {
			detailed = append(detailed, f)
		} else {
			compact = append(compact, f)
		}
	}
	for _, group := range []struct{ sev, title string }{{model.SevHigh, "Hallazgos de severidad alta"}, {model.SevMedium, "Hallazgos de severidad media"}} {
		first := true
		for _, f := range detailed {
			if f.Severity != group.sev {
				continue
			}
			if first {
				s.Blocks = append(s.Blocks, heading(3, group.title, ""))
				first = false
			}
			s.Blocks = append(s.Blocks, Block{Kind: KindFinding, Finding: findingBlock(f, labels)})
		}
	}
	if len(compact) > 0 {
		tb := &Table{Head: []string{"Severidad", "Hallazgo", "Regla", "Confianza", "Dónde"}, Compact: true}
		for i, f := range compact {
			if i == maxCompact {
				break
			}
			tb.Rows = append(tb.Rows, []Cell{sev(f.Severity), txt(f.Title), code(f.Rule), conf(f.Confidence), citeCell(f.Evidence)})
		}
		tb.Note = capNote(min(maxCompact, len(compact)), len(compact), "hallazgos")
		t := "Hallazgos de severidad baja"
		if len(detailed) == maxDetailed {
			t = "Resto de los hallazgos"
		}
		s.Blocks = append(s.Blocks, heading(3, t, ""), table(tb))
	}
	return s
}

func toneIf(b bool, tone string) string {
	if b {
		return tone
	}
	return ""
}

func findingBlock(f inspect.Finding, labels map[string]string) *Finding {
	meta := []string{f.Rule}
	if l := labels[f.Category]; l != "" {
		meta = append(meta, l)
	} else if f.Category != "" {
		meta = append(meta, f.Category)
	}
	meta = append(meta, "confianza "+orDash(f.Confidence))
	if f.CWE != "" {
		meta = append(meta, f.CWE)
	}
	if f.OWASP != "" {
		meta = append(meta, f.OWASP)
	}
	out := &Finding{Severity: f.Severity, Title: f.Title, Meta: meta, Where: Cite(f.Evidence), Function: f.Function, Entry: f.Entry,
		Description: f.Description, Attack: f.Attack, Fix: f.FixHint}
	// Secrets never show code, even redacted; the rest is redacted again
	// (defense in depth: the inspection already redacts snippets).
	if f.Category != "secrets" && f.Evidence.Snippet != "" {
		sn := inspect.RedactText(f.Evidence.Snippet)
		if r := []rune(sn); len(r) > 400 {
			sn = string(r[:400]) + "…"
		}
		out.Snippet = sn
	}
	return out
}

func surfaceBlocks(a inspect.AttackSurface) []Block {
	if len(a.PublicEntries)+len(a.Unauthenticated)+len(a.Secrets) == 0 {
		return nil
	}
	out := []Block{heading(3, "Superficie de ataque", "")}
	auth := map[string]int{}
	for _, p := range a.PublicEntries {
		auth[authLabel(p.Auth)]++
	}
	var parts []string
	for _, k := range sortedKeysInt(auth) {
		parts = append(parts, fmt.Sprintf("%s: %d", k, auth[k]))
	}
	out = append(out, Block{Kind: KindStats, Stats: []Stat{
		{Label: "Entradas públicas", Value: fmt.Sprint(len(a.PublicEntries))},
		{Label: "Sin autenticación", Value: fmt.Sprint(len(a.Unauthenticated)), Tone: toneIf(len(a.Unauthenticated) > 0, "danger")},
		{Label: "Secretos en el código", Value: fmt.Sprint(len(a.Secrets)), Tone: toneIf(len(a.Secrets) > 0, "danger")},
	}})
	if len(parts) > 0 {
		out = append(out, note("Autenticación detectada en las entradas públicas: "+strings.Join(parts, " · ")+"."))
	}
	if len(a.Unauthenticated) > 0 {
		tb := &Table{Head: []string{"Repo", "Entrada sin autenticación", "Evidencia"}, Compact: true}
		for i, u := range a.Unauthenticated {
			if i == maxSurface {
				break
			}
			tb.Rows = append(tb.Rows, []Cell{txt(u.Repo), code(u.Trigger), citeCell(u.Evidence)})
		}
		tb.Note = capNote(min(maxSurface, len(a.Unauthenticated)), len(a.Unauthenticated), "entradas")
		out = append(out, table(tb))
	}
	if len(a.Secrets) > 0 {
		tb := &Table{Head: []string{"Repo", "Tipo de secreto", "Ubicación"}, Compact: true, Note: "El valor nunca se muestra: solo el tipo y dónde está."}
		for _, sc := range a.Secrets {
			tb.Rows = append(tb.Rows, []Cell{txt(sc.Repo), code(sc.Kind), citeCell(model.Evidence{Repo: sc.Evidence.Repo, Path: sc.Evidence.Path, Line: sc.Evidence.Line})})
		}
		out = append(out, table(tb))
	}
	return out
}

func sortedKeysInt(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// ---------- 11. Métricas ----------

func metricsSection(in Input) Section {
	const id, title, lead = "metricas", "Métricas", "Tamaño, complejidad, duplicación, cambios y propiedad del código por repositorio. Solo lo que el análisis guardó."
	if len(in.Repos) == 0 {
		return empty(id, title, lead, "")
	}
	s := Section{ID: id, Title: title, Lead: lead}
	if len(in.Code.Repos) > 0 {
		tb := &Table{Head: []string{"Repo", "Lenguaje", "LOC", "Complejidad media", "Duplicación", "Cobertura", "Bus factor", "Fan-in / out", "Salud"}, Compact: true}
		for _, r := range in.Code.Repos {
			tb.Rows = append(tb.Rows, []Cell{txt(r.Repo), txt(r.Lang), num(r.LOC), fltPtr(r.AvgComplexity, "%.1f"), fltPtr(r.DuplicationPct, "%.1f %%"), fltPtr(r.Coverage, "%.0f %%"), numPtr(r.BusFactor), txt(fmt.Sprintf("%d / %d", r.FanIn, r.FanOut)), num(r.Health)})
		}
		s.Blocks = append(s.Blocks, heading(3, "Salud del código", ""), table(tb))
	}
	tb := &Table{Head: []string{"Repo", "Archivos", "Archivos de test", "Proporción de tests", "Commits", "Cambios 90 d", "Autores 90 d", "Dueños (CODEOWNERS)"}, Compact: true}
	for _, r := range in.Repos {
		files, tests := 0, 0
		for _, f := range r.Files {
			files++
			if f.Test {
				tests++
			}
		}
		ratio := Cell{Text: Dash, Kind: CellMuted}
		if files > 0 {
			ratio = Cell{Text: fmt.Sprintf("%.0f %%", 100*float64(tests)/float64(files)), Kind: CellNum}
		}
		commits, churn, authors := Cell{Text: Dash, Kind: CellMuted}, Cell{Text: Dash, Kind: CellMuted}, Cell{Text: Dash, Kind: CellMuted}
		if r.Git.Available {
			c := 0
			for _, n := range r.Git.Churn90 {
				c += n
			}
			commits, churn, authors = num(r.Git.Commits), num(c), num(len(r.Git.Authors90))
		}
		var owners []string
		seen := map[string]bool{}
		for _, o := range r.Inventory.CodeOwners {
			for _, t := range o.Owners {
				if !seen[t] {
					seen[t] = true
					owners = append(owners, t)
				}
			}
		}
		tb.Rows = append(tb.Rows, []Cell{txt(r.Repo.Name), num(files), num(tests), ratio, commits, churn, authors, txt(strings.Join(owners, ", "))})
	}
	s.Blocks = append(s.Blocks, heading(3, "Tests, cambios y propiedad", ""), table(tb))
	if c := languagesChart(in.Repos); c != nil {
		s.Blocks = append(s.Blocks, Block{Kind: KindChart, Chart: c})
	}
	if len(in.Code.Hotspots) > 0 {
		hs := append([]metrics.Hotspot(nil), in.Code.Hotspots...)
		sort.SliceStable(hs, func(i, j int) bool { return hs[i].Score > hs[j].Score })
		if len(hs) > 10 {
			hs = hs[:10]
		}
		if c := hotspotsChart(hs); c != nil {
			s.Blocks = append(s.Blocks, Block{Kind: KindChart, Chart: c})
		}
		ht := &Table{Head: []string{"Archivo", "Cambios", "Complejidad", "Puntaje"}, Compact: true}
		for _, h := range hs {
			ht.Rows = append(ht.Rows, []Cell{citeCell(model.Evidence{Repo: h.Repo, Path: h.Path}), num(h.Changes), num(h.Complexity), {Text: fmt.Sprintf("%.1f", h.Score), Kind: CellNum}})
		}
		s.Blocks = append(s.Blocks, heading(3, "Hotspots (cambios × complejidad)", ""), table(ht))
	} else {
		s.Blocks = append(s.Blocks, note("Hotspots: sin datos suficientes (requieren historial git)."))
	}
	return s
}

// ---------- 12. Monorepo ----------

func monorepoSection(in Input) Section {
	const id, title, lead = "monorepo", "Monorepo", "Paquetes internos, capas y violaciones de los límites entre paquetes."
	var monos []model.RepoResult
	for _, r := range in.Repos {
		if r.Monorepo != nil {
			monos = append(monos, r)
		}
	}
	if len(monos) == 0 {
		return empty(id, title, lead, "Sin datos suficientes: ningún repositorio del workspace es un monorepo.")
	}
	s := Section{ID: id, Title: title, Lead: lead}
	for _, r := range monos {
		m := r.Monorepo
		s.Blocks = append(s.Blocks, heading(3, r.Repo.Name, ""))
		s.Blocks = append(s.Blocks, note(fmt.Sprintf("Herramientas: %s · %d paquetes · %d dependencias internas · %d ciclos · %d huérfanos.", orDash(strings.Join(m.Tools, ", ")), len(m.Packages), len(m.Edges), len(m.Cycles), len(m.Orphans))))
		if len(m.Packages) > 0 {
			tb := &Table{Head: []string{"Paquete", "Directorio", "Lenguaje", "Capa", "Tipo", "Manifiesto"}, Compact: true}
			for _, p := range m.Packages {
				tb.Rows = append(tb.Rows, []Cell{txt(p.Name), code(p.Dir), txt(p.Lang), txt(p.Layer), txt(p.Kind), citeCell(model.Evidence{Repo: r.Repo.Name, Path: p.Manifest})})
			}
			s.Blocks = append(s.Blocks, table(tb))
		}
		if len(m.Violations) > 0 {
			tb := &Table{Head: []string{"Severidad", "Violación de límite", "Evidencia"}, Compact: true}
			for _, v := range m.Violations {
				tb.Rows = append(tb.Rows, []Cell{sev(v.Severity), txt(v.Title), citeCell(v.Evidence)})
			}
			s.Blocks = append(s.Blocks, heading(4, "Violaciones de límites", ""), table(tb))
		} else {
			s.Blocks = append(s.Blocks, note("No se detectaron violaciones de límites."))
		}
		if len(m.Cycles) > 0 {
			var items []Item
			for _, c := range m.Cycles {
				items = append(items, Item{Text: strings.Join(c, " → ")})
			}
			s.Blocks = append(s.Blocks, heading(4, "Ciclos", ""), Block{Kind: KindList, Items: items})
		}
	}
	return s
}

// ---------- 13. Apéndice ----------

func appendixSection(in Input) Section {
	s := Section{ID: "apendice", Title: "Apéndice: método y límites", Lead: "Cómo se obtuvo este informe y cómo leerlo."}
	s.Blocks = append(s.Blocks,
		para("Análisis estático, sin ejecutar código: RepoAtlas clona cada repositorio en modo solo lectura y analiza el texto (tree-sitter, parsers propios y reglas). No compila, no instala dependencias, no corre tests ni se conecta a las bases de datos."),
		para("Cada afirmación cita su evidencia como repo/ruta:línea. Lo que no se pudo medir aparece como «—» o «sin datos suficientes»: nunca se estima ni se inventa."),
		heading(3, "Confianza", ""),
		table(&Table{Head: []string{"Nivel", "Significado"}, Rows: [][]Cell{
			{conf("alta"), txt("Patrón inequívoco en el código (ruta declarada, FK explícita, InsecureSkipVerify: true…).")},
			{conf("media"), txt("Coincidencia por convención o resolución parcial (nombres, prefijos, ORM por defecto).")},
			{conf("baja"), txt("Inferencia por nombre o heurística: conviene confirmarla.")},
		}}),
		heading(3, "Severidad", ""),
		table(&Table{Head: []string{"Nivel", "Significado"}, Rows: [][]Cell{
			{sev("alto"), txt("Riesgo explotable o error probable en producción. Resta 8 puntos.")},
			{sev("medio"), txt("Debilidad que conviene corregir. Resta 4 puntos.")},
			{sev("bajo"), txt("Detalle o mejora. Resta 1 punto (máximo 20 en total).")},
		}}),
		heading(3, "IA y «no verificado»", ""),
		para("Los textos marcados «IA» (frase de la teoría, nombres de flujos y casos de uso, elementos del modelo de datos completados) provienen de un modelo de lenguaje y sus citas se validan contra el análisis guardado. Una respuesta sin citas válidas se marca «no verificado»: la cita no existe en el código analizado, no que el razonamiento sea incorrecto. Es un control mecánico."),
		heading(3, "Límites", ""),
		Block{Kind: KindList, Items: []Item{
			{Text: "La resolución de llamadas es sintáctica: puede haber falsos positivos (por eso la confianza) y falsos negativos (frameworks no reconocidos, configuración fuera del código)."},
			{Text: "Se omiten tests, vendor, código generado y directorios de ejemplo (testdata, examples, demo…)."},
			{Text: "Cobertura y DORA solo aparecen si hay artefactos o historial suficiente; hotspots, churn y bus factor requieren historial git."},
			{Text: "Los secretos nunca se muestran: solo su tipo y ubicación."},
			{Text: "Los catálogos largos se recortan con una nota que indica cuántos elementos se omitieron; la vista web muestra todo."},
		}},
		note(fmt.Sprintf("Versión del analizador: %s.", orDash(in.Version))),
	)
	return s
}

// authLabel names the auth bucket of a public entry in Spanish; results
// stored before session 7 used "—" for an undetermined auth.
func authLabel(a string) string {
	if a == "" || a == Dash {
		return inspect.AuthUnknown
	}
	return a
}
