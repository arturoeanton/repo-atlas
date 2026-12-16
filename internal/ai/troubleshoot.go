package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/flows"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Hypothesis is one possible cause of a symptom.
type Hypothesis struct {
	Title       string `json:"title"`
	Probability string `json:"probability"` // alta | media | baja
	Why         string `json:"why"`
	Verify      string `json:"verify"`
	Code        *Ref   `json:"code"`
	Link        *Link  `json:"link,omitempty"`
}

// Link points to a view of the app.
type Link struct {
	View  string `json:"view"` // sequence | states | theory | topology | use-cases
	ID    string `json:"id,omitempty"`
	Label string `json:"label"`
}

// Diagnosis is the troubleshooting answer.
type Diagnosis struct {
	Symptom      string       `json:"symptom"`
	FlowID       string       `json:"flow_id,omitempty"`
	FlowName     string       `json:"flow_name,omitempty"`
	Steps        []int        `json:"steps"`
	Hypotheses   []Hypothesis `json:"hypotheses"`
	WhereToLook  WhereToLook  `json:"where_to_look"`
	GeneratedBy  string       `json:"generated_by"` // provider name or "reglas"
	Verified     bool         `json:"verified"`
	ProviderNote string       `json:"provider_note,omitempty"`
}

// WhereToLook lists signals to inspect.
type WhereToLook struct {
	Logs   string `json:"logs,omitempty"`
	Metric string `json:"metric,omitempty"`
	Config string `json:"config,omitempty"`
}

type candidate struct {
	flow  flows.Flow
	score int
}

func tokens(s string) []string {
	f := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		word := r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' || r > 127
		return !word
	})
	var out []string
	for _, t := range f {
		if len(t) >= 3 {
			out = append(out, t)
		}
	}
	return out
}

// stems maps Spanish symptom words to code vocabulary.
var stems = map[string][]string{
	"factura": {"invoice"}, "facturas": {"invoice"}, "cobro": {"charge", "payment", "billing"}, "cobran": {"charge", "payment", "billing"},
	"cobra": {"charge", "payment", "billing"}, "pago": {"payment"}, "pagos": {"payment"}, "emitida": {"issued", "emitida", "issue"},
	"anular": {"void"}, "anulada": {"void", "anulada"}, "cartera": {"portfolio"}, "score": {"score"}, "usuario": {"user"},
	"login": {"auth"}, "sesión": {"auth"}, "lento": {"timeout"}, "timeout": {"timeout"}, "tarda": {"timeout"},
}

func expand(toks []string, names map[string]string) []string {
	out := append([]string{}, toks...)
	for _, t := range toks {
		out = append(out, stems[t]...)
	}
	return out
}

// rankFlows scores flows by keyword overlap with the symptom.
func rankFlows(w *Workspace, symptom string, names map[string]string) []candidate {
	toks := expand(tokens(symptom), names)
	var out []candidate
	for _, f := range w.Result.Flows {
		var hay strings.Builder
		hay.WriteString(strings.ToLower(f.ID + " " + f.Trigger + " " + names[f.ID] + " " + strings.Join(f.Repos, " ")))
		for _, s := range f.Steps {
			hay.WriteString(" " + strings.ToLower(s.Label+" "+s.Evidence.Path))
		}
		h := hay.String()
		score := 0
		for _, t := range toks {
			if strings.Contains(h, t) {
				score++
			}
		}
		if f.Critical {
			score++ // ties go to the critical flow
		}
		out = append(out, candidate{f, score})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].score > out[j].score })
	return out
}

// Troubleshoot diagnoses a symptom with the active provider, falling back to
// rules over the analysis when no AI is available.
func Troubleshoot(ctx context.Context, sel *Selector, cache Cache, w *Workspace, symptom string, names map[string]string) Diagnosis {
	key := CacheKey("troubleshoot", w, symptom)
	if cache != nil {
		if b, ok := cache.Get(ctx, key); ok {
			var d Diagnosis
			if json.Unmarshal(b, &d) == nil {
				return d
			}
		}
	}
	cands := rankFlows(w, symptom, names)
	rules := ruleDiagnosis(w, symptom, cands, names)
	p, err := sel.Get(ctx)
	if err != nil {
		rules.ProviderNote = err.Error()
		return rules
	}
	raw, err := p.JSON(ctx, troubleSystem, troublePrompt(w, symptom, cands, rules), troubleSchema)
	if err != nil {
		sel.Invalidate()
		rules.ProviderNote = fmt.Sprintf("%s falló (%v); se muestran hipótesis por reglas", p.Name(), err)
		return rules
	}
	var d Diagnosis
	if err := json.Unmarshal(raw, &d); err != nil || len(d.Hypotheses) == 0 {
		rules.ProviderNote = p.Name() + " devolvió un JSON inválido; se muestran hipótesis por reglas"
		return rules
	}
	d.Symptom, d.GeneratedBy = symptom, p.Name()
	if !flowExists(w, d.FlowID) { // only flows of the analysis (the model may invent one)
		d.FlowID = ""
	}
	if d.FlowID == "" {
		d.FlowID, d.FlowName, d.Steps = rules.FlowID, rules.FlowName, rules.Steps
	}
	if d.Steps == nil {
		d.Steps = []int{}
	}
	if len(d.Hypotheses) > 3 {
		d.Hypotheses = d.Hypotheses[:3]
	}
	for i := range d.Hypotheses {
		h := &d.Hypotheses[i]
		if h.Code != nil && !validRef(w, h.Code) {
			h.Code = nil
		}
		if h.Code != nil {
			d.Verified = true
		}
		switch h.Probability {
		case "alta", "media", "baja":
		default:
			h.Probability = "media"
		}
	}
	if cache != nil {
		if b, err := json.Marshal(d); err == nil {
			cache.Put(ctx, key, "troubleshoot", b)
		}
	}
	return d
}

const troubleSystem = `Eres un SRE que diagnostica fallas en un sistema distribuido usando solo el análisis estático que se te da (grafo, flujos, puntos de falla, historial de cambios). Escribes en español. No inventes servicios, tópicos, archivos ni líneas: usa solo los que aparecen en los datos.`

var troubleSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"flow_id": map[string]any{"type": "string"},
		"steps":   map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
		"hypotheses": map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{
			"title": map[string]any{"type": "string"}, "probability": map[string]any{"type": "string", "enum": []string{"alta", "media", "baja"}},
			"why": map[string]any{"type": "string"}, "verify": map[string]any{"type": "string"}, "code": refSchema,
			"link": map[string]any{"type": "object", "properties": map[string]any{"view": map[string]any{"type": "string"}, "id": map[string]any{"type": "string"}, "label": map[string]any{"type": "string"}}},
		}, "required": []string{"title", "probability", "why", "verify", "code"}}},
		"where_to_look": map[string]any{"type": "object", "properties": map[string]any{"logs": map[string]any{"type": "string"}, "metric": map[string]any{"type": "string"}, "config": map[string]any{"type": "string"}}},
	},
	"required": []string{"hypotheses"},
}

func troublePrompt(w *Workspace, symptom string, cands []candidate, rules Diagnosis) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Síntoma: %s\n\n", symptom)
	b.WriteString(Summary(w))
	for i, c := range cands {
		if i >= 2 {
			break
		}
		fmt.Fprintf(&b, "\n## Flujo candidato %s (%s)\n", c.flow.ID, c.flow.Trigger)
		for _, s := range c.flow.Steps {
			fmt.Fprintf(&b, "%d. %s %s→%s %s [%s/%s:%d]\n", s.N, s.Kind, s.From, s.To, s.Label, s.Evidence.Repo, s.Evidence.Path, s.Evidence.Line)
		}
		b.WriteString("Puntos de falla conocidos:\n")
		for _, f := range flowFindings(w, c.flow) {
			fmt.Fprintf(&b, "- [%s] %s [%s/%s:%d]\n", f.Severity, f.Title, f.Evidence.Repo, f.Evidence.Path, f.Evidence.Line)
		}
		b.WriteString("Cambios recientes en archivos del flujo:\n")
		for _, line := range recentChanges(w, c.flow, 8) {
			b.WriteString("- " + line + "\n")
		}
	}
	b.WriteString("\n## Hipótesis por reglas (punto de partida)\n")
	for _, h := range rules.Hypotheses {
		fmt.Fprintf(&b, "- %s (%s): %s\n", h.Title, h.Probability, h.Why)
	}
	b.WriteString(`
# Tarea
Devuelve JSON con flow_id (el flujo afectado), steps (números de paso afectados), exactamente 3 hipótesis ordenadas por probabilidad (cada una con title, probability alta|media|baja, why, verify = un comando concreto para verificar, code = {repo, path, line} del código implicado, link = {view: sequence|states|theory|topology, id, label}) y where_to_look {logs, metric, config}. Prioriza cambios recientes en piezas del flujo.`)
	return b.String()
}

func flowFindings(w *Workspace, f flows.Flow) []model.Finding {
	funcs := map[string]bool{}
	for _, ids := range f.Functions {
		for _, id := range ids {
			funcs[id] = true
		}
	}
	inFlow := map[string]bool{}
	for _, r := range f.Repos {
		inFlow[r] = true
	}
	var out []model.Finding
	for _, r := range w.repos() {
		if !inFlow[r.Repo.Name] {
			continue
		}
		for _, x := range r.Findings {
			if funcs[x.FuncID] || x.Rule == "consumer-no-dlq" || x.Rule == "contract-unversioned" {
				out = append(out, x)
			}
		}
	}
	// Contracts used by the flow live in other repos.
	for _, r := range w.repos() {
		if inFlow[r.Repo.Name] {
			continue
		}
		for _, x := range r.Findings {
			if x.Rule == "contract-unversioned" {
				out = append(out, x)
			}
		}
	}
	return out
}

func recentChanges(w *Workspace, f flows.Flow, max int) []string {
	files := map[string]bool{}
	for _, s := range f.Steps {
		files[s.Evidence.Repo+"|"+s.Evidence.Path] = true
	}
	var out []string
	for _, r := range w.repos() {
		for _, c := range r.Git.Recent {
			for _, p := range c.Files {
				if files[r.Repo.Name+"|"+p] {
					out = append(out, fmt.Sprintf("%s %s %s: %s (%s)", r.Repo.Name, shortSHA(c.SHA), c.Date[:min(10, len(c.Date))], c.Subject, p))
					break
				}
			}
			if len(out) >= max {
				return out
			}
		}
	}
	if len(out) == 0 {
		out = append(out, "sin historial de git disponible para estos archivos")
	}
	return out
}

// ruleDiagnosis builds hypotheses from the known failure points of the flow.
func ruleDiagnosis(w *Workspace, symptom string, cands []candidate, names map[string]string) Diagnosis {
	d := Diagnosis{Symptom: symptom, GeneratedBy: "reglas", Hypotheses: []Hypothesis{}, Steps: []int{}}
	if len(cands) == 0 {
		return d
	}
	f := cands[0].flow
	d.FlowID, d.FlowName = f.ID, orDefault(names[f.ID], f.Trigger)
	stepOf := func(path string) int {
		for _, s := range f.Steps {
			if s.Evidence.Path == path {
				return s.N
			}
		}
		return 0
	}
	ref := func(e model.Evidence) *Ref { return &Ref{Repo: e.Repo, Path: e.Path, Line: e.Line} }
	consumerGroup := func(repo string) string {
		if r := w.repo(repo); r != nil {
			for k, v := range r.Config.Env {
				if strings.Contains(strings.ToLower(k), "groupid") || strings.Contains(strings.ToLower(k), "group_id") || strings.Contains(strings.ToLower(k), "group-id") {
					return v
				}
			}
		}
		return repo
	}
	add := func(h Hypothesis, step int) {
		d.Hypotheses = append(d.Hypotheses, h)
		if step > 0 {
			d.Steps = append(d.Steps, step)
		}
	}
	for _, x := range flowFindings(w, f) {
		switch x.Rule {
		case "consumer-no-dlq":
			topic := ""
			for _, s := range f.Steps {
				if s.Kind == flows.StepEvent && strings.HasPrefix(s.Label, "consume ") && s.Evidence.Repo == x.Repo {
					topic = strings.TrimPrefix(s.Label, "consume ")
				}
			}
			if topic == "" {
				continue
			}
			g := consumerGroup(x.Repo)
			add(Hypothesis{Title: fmt.Sprintf("%s no está consumiendo %s", x.Repo, topic), Probability: "alta",
				Why:    fmt.Sprintf("Es el consumidor de %s en este flujo y no tiene DLQ ni reintentos visibles: si un mensaje falla, el consumo se detiene o se pierde.", topic),
				Verify: fmt.Sprintf("kafka-consumer-groups --bootstrap-server <broker> --describe --group %s", g), Code: ref(x.Evidence),
				Link: &Link{View: "sequence", ID: f.ID, Label: fmt.Sprintf("Ver paso %d en la secuencia", stepOf(x.Evidence.Path))}}, stepOf(x.Evidence.Path))
			d.WhereToLook = WhereToLook{Logs: fmt.Sprintf(`service="%s" level=error`, x.Repo), Metric: fmt.Sprintf(`kafka_consumergroup_lag{group="%s"}`, g)}
		case "dual-write":
			add(Hypothesis{Title: "El evento nunca se publicó", Probability: "media",
				Why:    "Se guarda en la base de datos y luego se publica sin outbox: si el broker falla en ese instante, el estado queda guardado sin evento.",
				Verify: fmt.Sprintf("grep -i \"exception\" logs/%s-*.log", x.Repo), Code: ref(x.Evidence),
				Link: &Link{View: "theory", Label: "Ver decisión: BD y broker no fallan a la vez"}}, stepOf(x.Evidence.Path))
		case "no-timeout":
			add(Hypothesis{Title: "Una llamada sin timeout queda colgada", Probability: "media", Why: x.Title + " Si el servicio destino está lento, la petición espera indefinidamente.",
				Verify: fmt.Sprintf("revisar latencias p99 de %s hacia sus dependencias", x.Repo), Code: ref(x.Evidence),
				Link: &Link{View: "sequence", ID: f.ID, Label: "Ver la llamada en la secuencia"}}, stepOf(x.Evidence.Path))
		case "contract-unversioned":
			add(Hypothesis{Title: "Cambio de contrato incompatible", Probability: "media", Why: x.Title,
				Verify: fmt.Sprintf("git log -p --since=14.days -- %s", x.Evidence.Path), Code: ref(x.Evidence),
				Link: &Link{View: "theory", Label: "Ver decisión: contratos sin versionar"}}, 0)
		}
	}
	rank := map[string]int{"alta": 0, "media": 1, "baja": 2}
	sort.SliceStable(d.Hypotheses, func(i, j int) bool { return rank[d.Hypotheses[i].Probability] < rank[d.Hypotheses[j].Probability] })
	if len(d.Hypotheses) > 3 {
		d.Hypotheses = d.Hypotheses[:3]
	}
	d.Verified = len(d.Hypotheses) > 0
	return d
}

func flowExists(w *Workspace, id string) bool {
	for _, f := range w.Result.Flows {
		if f.ID == id {
			return true
		}
	}
	return false
}
