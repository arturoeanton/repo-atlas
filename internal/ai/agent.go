package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/arturoeanton/repo-atlas/internal/analysis/pipeline"
)

// MaxSteps caps model turns with tools per question.
const MaxSteps = 8

// Agent budgets: a prompt injection (or a confused model) cannot make the
// agent run tools without end or grow the prompt without limit.
const (
	MaxToolCallsPerTurn = 4      // tool calls executed per model turn (the rest are refused)
	MaxToolCalls        = 16     // tool calls per question
	MaxToolResult       = 12_000 // bytes of one tool result sent to the model
	MaxToolBytes        = 80_000 // bytes of tool results per question
	MaxHistoryMsgs      = 12     // previous turns kept
	MaxHistoryBytes     = 24_000 // bytes of previous turns kept
	MaxHistoryMsg       = 4_000  // bytes of one previous turn
	MaxAnswer           = 24_000 // bytes of the final answer
)

// Cache stores AI answers by key.
type Cache interface {
	Get(ctx context.Context, key string) ([]byte, bool)
	Put(ctx context.Context, key, kind string, value []byte)
}

// ScreenContext is what the user is looking at.
type ScreenContext struct {
	View    string `json:"view"`
	Node    string `json:"node,omitempty"`
	Flow    string `json:"flow,omitempty"`
	Machine string `json:"machine,omitempty"`
	Commit  string `json:"commit,omitempty"`
}

// AgentRequest is a chat message from the UI.
type AgentRequest struct {
	Message string        `json:"message"`
	Context ScreenContext `json:"context"`
	History []Message     `json:"history,omitempty"` // previous user/assistant turns (text only)
	// Mentions are the references picked with «@» (exact ids).
	Mentions []MentionRef `json:"mentions,omitempty"`
}

// Step is a folded tool call shown in the UI.
type Step struct {
	Tool    string `json:"tool"`
	Summary string `json:"summary"`
}

// Event is streamed to the UI over SSE.
type Event struct {
	Type       string      `json:"type"` // status | step | highlight | delta | done | error
	Provider   string      `json:"provider,omitempty"`
	Model      string      `json:"model,omitempty"`
	Step       *Step       `json:"step,omitempty"`
	Highlight  *Highlight  `json:"highlight,omitempty"`
	Text       string      `json:"text,omitempty"`
	Answer     string      `json:"answer,omitempty"`
	Citations  []Citation  `json:"citations,omitempty"`
	Verified   *bool       `json:"verified,omitempty"`
	Steps      []Step      `json:"steps,omitempty"`
	Highlights []Highlight `json:"highlights,omitempty"`
	Cached     bool        `json:"cached,omitempty"`
	Message    string      `json:"message,omitempty"`
}

// Agent answers questions with read-only tools.
type Agent struct {
	Sel   *Selector
	Cache Cache
}

const agentSystem = `Eres el agente de arquitectura de RepoAtlas. Respondes preguntas sobre un conjunto de repositorios ya analizados, en español, de forma breve y concreta.

Reglas:
- Solo puedes usar las herramientas de solo lectura que se te dan. No ejecutas código ni modificas nada.
- Basa cada afirmación en datos de las herramientas o del resumen. Cita archivo y línea con el formato [repo/ruta/del/archivo:línea] o [repo/ruta:inicio-fin], usando el nombre del repo tal cual. Para nodos del diagrama usa [node:repo:nombre] o [node:infra:kafka].
- Si el análisis no tiene un dato, dilo ("no lo encuentro en el análisis") en lugar de suponer una conexión. Nunca inventes aristas, archivos ni líneas.
- Cuando la pregunta trate de impacto o de qué nodos intervienen, llama a highlight_nodes con los nodos (role=source para el origen del cambio, affected para los afectados).
- Para preguntas generales sobre qué hace un repo, para qué sirve o por dónde empezar usa get_repo_summary.
- Para preguntas sobre tablas, datos personales o sensibles y consultas a la base usa get_data_model.
- Para preguntas de seguridad (inyección, secretos, TLS, rutas sin autenticación, superficie de ataque) usa get_security_findings; para bugs, errores ignorados, rendimiento o code smells usa get_quality_findings. Nunca muestres valores de secretos.
- Para «¿a quién le pregunto por X?» o «quién conoce / quién trajo X» usa who_knows (archivo, área, endpoint, función o tabla). Preséntalo como a quién preguntar y contexto, nunca como culpa o auditoría; no muestres emails.
- Usa como máximo %d herramientas. Luego responde.`

// Summary is the compact graph context given to the model up front.
func Summary(w *Workspace) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Workspace %s con %d repos.\nNodos:\n", w.Slug, len(w.repos()))
	for _, n := range w.Result.Topology.Nodes {
		if n.Repo != "" && w.Allowed != nil && !w.Allowed[n.Repo] {
			continue
		}
		fmt.Fprintf(&b, "- %s: %s (%s)\n", n.ID, n.Label, n.Subtitle)
	}
	b.WriteString("Aristas:\n")
	t := Tools{W: w}
	for _, e := range w.Result.Topology.Edges {
		if t.edgeVisible(e) {
			b.WriteString("- " + edgeLine(e) + "\n")
		}
	}
	b.WriteString("Flujos: ")
	var fl []string
	for _, f := range w.Result.Flows {
		fl = append(fl, fmt.Sprintf("%s (%s)", f.ID, f.Trigger))
	}
	b.WriteString(strings.Join(fl, ", ") + "\n")
	return b.String()
}

func contextLine(c ScreenContext) string {
	parts := []string{"vista " + orDefault(c.View, "desconocida")}
	if c.Node != "" {
		parts = append(parts, "nodo seleccionado "+c.Node)
	}
	if c.Flow != "" {
		parts = append(parts, "flujo "+c.Flow)
	}
	if c.Machine != "" {
		parts = append(parts, "máquina de estados "+c.Machine)
	}
	if c.Commit != "" {
		parts = append(parts, "commit "+c.Commit)
	}
	return "Contexto de pantalla: " + strings.Join(parts, ", ") + "."
}

// CacheKey is (normalized question, screen context, SHAs, visible repos).
func CacheKey(kind string, w *Workspace, question string, extra ...string) string {
	norm := strings.Join(strings.Fields(strings.ToLower(strings.TrimRight(strings.TrimSpace(question), "?¿!. "))), " ")
	var allowed []string
	for r := range w.Allowed {
		allowed = append(allowed, r)
	}
	h := sha256.Sum256([]byte(pipeline.Version + "\x00" + PromptVersion + "\x00" + kind + "\x00" + norm + "\x00" + strings.Join(extra, "\x00") + "\x00" + w.SHAs() + "\x00" + strings.Join(sortStrings(allowed), ",")))
	return kind + ":" + hex.EncodeToString(h[:])
}

// Run answers one message, emitting events. It never returns partial
// answers as final: errors are emitted as an error event.
func (a *Agent) Run(ctx context.Context, w *Workspace, req AgentRequest, emit func(Event)) {
	w.LoadCompletions(ctx, a.Cache)
	key := ""
	resolved, refs := ResolveMentions(w, req.Mentions)
	if len(req.History) == 0 && a.Cache != nil {
		var ids []string
		for _, m := range resolved {
			ids = append(ids, m.Kind+":"+m.ID)
		}
		key = CacheKey("agent", w, req.Message, req.Context.View, req.Context.Node, req.Context.Flow, req.Context.Machine, strings.Join(ids, "|"))
		if b, ok := a.Cache.Get(ctx, key); ok {
			var done Event
			if json.Unmarshal(b, &done) == nil {
				for i := range done.Steps {
					emit(Event{Type: "step", Step: &done.Steps[i]})
				}
				for i := range done.Highlights {
					emit(Event{Type: "highlight", Highlight: &done.Highlights[i]})
				}
				streamText(done.Answer, emit)
				done.Cached = true
				emit(done)
				return
			}
		}
	}
	p, err := a.Sel.Get(ctx)
	if err != nil {
		emit(Event{Type: "error", Message: err.Error()})
		return
	}
	emit(Event{Type: "status", Provider: p.Name(), Model: p.Model()})
	if w.DataModelAI == nil {
		w.DataModelAI = LoadDataModelAI(ctx, a.Cache, w)
	}
	tools := &Tools{W: w, Cache: a.Cache}
	system := fmt.Sprintf(agentSystem, MaxSteps) + "\n\n## Resumen del análisis\n" + toolEnvelope("resumen", trunc(Summary(w), 3*MaxToolResult))
	msgs := SanitizeHistory(req.History)
	user := contextLine(req.Context) + "\n\n" + req.Message
	if refs != "" {
		user += "\n\n" + refs
	}
	msgs = append(msgs, Message{Role: "user", Content: user})
	var steps []Step
	answer := ""
	calls, used := 0, 0
	for i := 0; ; i++ {
		toolDefs := ToolDefs
		last := i >= MaxSteps || calls >= MaxToolCalls || used >= MaxToolBytes
		if last {
			toolDefs = nil
			msgs = append(msgs, Message{Role: "user", Content: "Llegaste al máximo de consultas. Responde ahora con lo que tienes, con citas."})
		}
		r, err := p.Chat(ctx, system, msgs, toolDefs)
		if err != nil {
			a.Sel.Invalidate()
			emit(Event{Type: "error", Message: "El proveedor de IA (" + p.Name() + ") falló: " + err.Error()})
			return
		}
		if len(r.ToolCalls) == 0 || last {
			answer = strings.TrimSpace(r.Text)
			break
		}
		msgs = append(msgs, Message{Role: "assistant", Content: r.Text, ToolCalls: r.ToolCalls})
		for j, tc := range r.ToolCalls {
			// Every call gets a result (providers require one per id), but
			// only the first MaxToolCallsPerTurn run, within the budget.
			if j >= MaxToolCallsPerTurn || calls >= MaxToolCalls || used >= MaxToolBytes {
				msgs = append(msgs, Message{Role: "tool", ToolCallID: tc.ID, Name: tc.Name, Content: "no ejecutada: límite de consultas alcanzado"})
				continue
			}
			calls++
			res, sum := tools.Run(tc.Name, tc.Args)
			res = trunc(res, MaxToolResult)
			used += len(res)
			st := Step{Tool: tc.Name, Summary: sum}
			steps = append(steps, st)
			emit(Event{Type: "step", Step: &st})
			if tc.Name == "highlight_nodes" && len(tools.Highlights) > 0 {
				h := tools.Highlights[len(tools.Highlights)-1]
				emit(Event{Type: "highlight", Highlight: &h})
			}
			msgs = append(msgs, Message{Role: "tool", ToolCallID: tc.ID, Name: tc.Name, Content: toolEnvelope(tc.Name, res)})
		}
	}
	if answer == "" {
		answer = "No lo encuentro en el análisis."
	}
	answer = trunc(answer, MaxAnswer)
	cites, invalid := CheckCitations(w, answer)
	verified := Verified(cites, invalid)
	streamText(answer, emit)
	done := Event{Type: "done", Answer: answer, Citations: cites, Verified: &verified, Steps: orSteps(steps), Highlights: orHighlights(tools.Highlights), Provider: p.Name(), Model: p.Model()}
	if key != "" {
		if b, err := json.Marshal(done); err == nil {
			a.Cache.Put(ctx, key, "agent", b)
		}
	}
	emit(done)
}

// SanitizeHistory keeps only plain user/assistant text (no tool calls or
// tool results a client could forge), the last MaxHistoryMsgs turns and at
// most MaxHistoryBytes, dropping the oldest first.
func SanitizeHistory(h []Message) []Message {
	var out []Message
	total := 0
	for i := len(h) - 1; i >= 0 && len(out) < MaxHistoryMsgs; i-- {
		m := h[i]
		if (m.Role != "user" && m.Role != "assistant") || strings.TrimSpace(m.Content) == "" {
			continue
		}
		c := trunc(m.Content, MaxHistoryMsg)
		if total+len(c) > MaxHistoryBytes {
			break
		}
		total += len(c)
		out = append(out, Message{Role: m.Role, Content: c})
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func orSteps(s []Step) []Step {
	if s == nil {
		return []Step{}
	}
	return s
}

func orHighlights(h []Highlight) []Highlight {
	if h == nil {
		return []Highlight{}
	}
	return h
}

// streamText emits the answer in small chunks (providers answer whole turns).
func streamText(s string, emit func(Event)) {
	const chunk = 48
	for len(s) > 0 {
		n := chunk
		if n > len(s) {
			n = len(s)
		}
		for n < len(s) && !utf8.RuneStart(s[n]) {
			n++
		}
		emit(Event{Type: "delta", Text: s[:n]})
		s = s[n:]
	}
}

func sortStrings(xs []string) []string {
	out := append([]string{}, xs...)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}
