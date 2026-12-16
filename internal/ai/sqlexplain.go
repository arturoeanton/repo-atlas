package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
	"github.com/arturoeanton/repo-atlas/internal/analysis/sqlexplain"
)

// SQL explanations with AI (layer 2): only for statements the deterministic
// explainer marks as complex (JOINs, CTEs, subqueries, window functions…).
// The provider receives that statement and the function that runs it, never
// the repo; every table or column the answer names must appear in the SQL,
// or the sentence is dropped.

// ErrSQLNotComplex: the deterministic sentence already says it all.
var ErrSQLNotComplex = errors.New("la consulta es simple: la explicación determinista ya la cubre")

// ErrSQLUnverified: the answer named something the SQL does not contain.
var ErrSQLUnverified = errors.New("se descartó la explicación de la IA")

// SQLExplainMaxAnswer caps the provider's answer.
const SQLExplainMaxAnswer = 16 << 10

// SQLExplainAI is a verified AI explanation of one statement.
type SQLExplainAI struct {
	Summary     string    `json:"summary"`
	Steps       []string  `json:"steps"`
	Dropped     int       `json:"dropped"` // sentences that named something not in the SQL
	Provider    string    `json:"provider"`
	Model       string    `json:"model"`
	GeneratedAt time.Time `json:"generated_at"`
}

const sqlExplainSystem = `Eres un experto en SQL que explica consultas a desarrolladores que llegan nuevos a un sistema. Explicas SOLO la consulta que se te da, en español claro y concreto, sin inventar nada: no supones el esquema, ni índices, ni datos que no estén en el texto. Cada tabla, columna, alias o función SQL que nombres va entre acentos graves (` + "`" + `así` + "`" + `) y tiene que aparecer literalmente en la consulta.`

var sqlExplainSchema = map[string]any{
	"type":                 "object",
	"additionalProperties": false,
	"required":             []string{"summary", "steps"},
	"properties": map[string]any{
		"summary": map[string]any{"type": "string", "maxLength": 400},
		"steps":   map[string]any{"type": "array", "maxItems": 8, "items": map[string]any{"type": "string", "maxLength": 300}},
	},
}

// sqlFuncContext is the function that runs the statement, numbered, capped.
func sqlFuncContext(w *Workspace, q datamodel.Query) (string, string) {
	src, ok := w.Result.Sources[q.Evidence.Repo][q.Evidence.Path]
	if !ok || q.Evidence.Line == 0 {
		return "", ""
	}
	from, to, name := max(1, q.Evidence.Line-15), q.Evidence.Line+15, ""
	for _, r := range w.Result.Repos {
		if r.Repo.Name != q.Evidence.Repo {
			continue
		}
		for _, f := range r.Facts.Functions {
			if f.Path == q.Evidence.Path && f.Start <= q.Evidence.Line && q.Evidence.Line <= f.End && (name == "" || f.End-f.Start < to-from) {
				from, to, name = f.Start, f.End, f.Name
			}
		}
	}
	if to-from > 80 { // keep the call site in the middle
		from, to = max(from, q.Evidence.Line-40), min(to, q.Evidence.Line+40)
	}
	return numberedLines(string(src), from, to), name
}

func sqlExplainPrompt(q datamodel.Query, fn, fnName string, e *sqlexplain.Explanation) string {
	var b strings.Builder
	b.WriteString("# Consulta\n")
	b.WriteString(toolEnvelope("sql", q.SQL))
	if fn != "" {
		fmt.Fprintf(&b, "\n\n# Función que la ejecuta (%s en %s)\n", orStrDash(fnName), q.Evidence.Path)
		b.WriteString(toolEnvelope("codigo", fn))
	}
	if e != nil && len(e.Params) > 0 {
		fmt.Fprintf(&b, "\n\nParámetros de la consulta: %s. Si la función muestra qué valor recibe cada uno, dilo.", strings.Join(e.Params, ", "))
	}
	b.WriteString(`

# Tarea
Devuelve JSON con:
- summary: una o dos oraciones con QUÉ hace la consulta y PARA QUÉ (qué filas devuelve o cambia).
- steps: cómo lo hace, en el orden en que la base lo evalúa (CTE, JOINs, filtros, agregados, ventanas, orden, límite), una oración por paso, como máximo 8.
Nombra tablas y columnas entre acentos graves simples y solo si están en la consulta; nunca uses bloques con tres acentos graves dentro de los textos.`)
	return b.String()
}

func orStrDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

var (
	identPartRe  = regexp.MustCompile(`[A-Za-z_]\w*`)
	sqlLiteralRe = regexp.MustCompile(`'([^']{1,80})'`)
	backtickRe   = regexp.MustCompile("`([^`]{1,120})`")
	// snake_case words outside backticks look like identifiers too.
	snakeRe = regexp.MustCompile(`\b[a-z][a-z0-9]*(?:_[a-z0-9]+)+\b`)
)

// sqlSentenceOK: every identifier the sentence names is in the statement.
func sqlSentenceOK(s, sql string, ids map[string]bool) bool { return sqlUnknown(s, sql, ids) == "" }

// sqlUnknown returns the first name the sentence uses that the statement
// does not contain ("" = none).
func sqlUnknown(s, sql string, ids map[string]bool) string {
	lowSQL := strings.Join(strings.Fields(strings.ToLower(sql)), " ")
	for _, m := range backtickRe.FindAllStringSubmatch(s, -1) {
		name := strings.ToLower(strings.TrimSpace(m[1]))
		name = strings.TrimSuffix(strings.TrimSuffix(name, "()"), "(")
		// Quoted as written in the SQL («'America/Argentina/Buenos_Aires'», «a.id = $1»).
		if ids[name] || ids[strings.Trim(name, `'"`)] || strings.Contains(lowSQL, strings.Join(strings.Fields(name), " ")) {
			continue
		}
		// «u.email», «COUNT(*)», «tenant_id = $1»: each identifier inside must be known.
		ok := false
		// «judges.status» names table and column: each segment must be known.
		for _, part := range identPartRe.FindAllString(name, -1) {
			ok = true
			if !ids[part] && !sqlWords[part] {
				return m[1]
			}
		}
		if !ok {
			continue // «$1», «*», literal punctuation
		}
	}
	for _, w := range snakeRe.FindAllString(backtickRe.ReplaceAllString(s, ""), -1) {
		if !ids[w] {
			return w
		}
	}
	return ""
}

// SQL keywords and common functions the answer may name without them being
// identifiers of the statement.
var sqlWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`select from where join left right inner outer full cross on and or not in is null
		group by order limit offset having with as union all distinct case when then else end exists any
		count sum avg min max coalesce over partition row_number rank dense_rank lag lead filter
		now current_date current_timestamp interval date_trunc extract lower upper true false asc desc
		update set insert into values delete returning conflict do nothing lateral using cast like ilike between
		string_agg array_agg json_agg jsonb_agg bool_or bool_and nullif greatest least for skip locked`) {
		m[w] = true
	}
	return m
}()

// VerifySQLExplain keeps the sentences that only name what the SQL contains.
// An unverifiable summary rejects the whole answer.
func VerifySQLExplain(sql string, raw SQLExplainAI) (SQLExplainAI, error) {
	ids := sqlexplain.Identifiers(sql)
	// Literal values may be named too: «pasa a `running`».
	for _, m := range sqlLiteralRe.FindAllStringSubmatch(sql, -1) {
		ids[strings.ToLower(m[1])] = true
	}
	out := SQLExplainAI{}
	if strings.TrimSpace(raw.Summary) == "" {
		return out, fmt.Errorf("%w: vino vacía", ErrSQLUnverified)
	}
	if bad := sqlUnknown(raw.Summary, sql, ids); bad != "" {
		return out, fmt.Errorf("%w: el resumen nombra «%s», que no está en el SQL", ErrSQLUnverified, bad)
	}
	out.Summary = strings.TrimSpace(raw.Summary)
	for _, s := range raw.Steps {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if !sqlSentenceOK(s, sql, ids) {
			out.Dropped++
			continue
		}
		out.Steps = append(out.Steps, s)
	}
	return out, nil
}

// SQLExplainKey caches by the statement and its calling function: the same
// query in the same code gets the same explanation, in any workspace.
func SQLExplainKey(sql, fn string) string {
	h := sha256.Sum256([]byte(PromptVersion + "\x00sql1\x00" + sql + "\x00" + fn))
	return "sql-explain:" + hex.EncodeToString(h[:])
}

// LoadSQLExplain returns the cached explanation of a query, if any.
func LoadSQLExplain(ctx context.Context, cache Cache, w *Workspace, q datamodel.Query) *SQLExplainAI {
	if cache == nil {
		return nil
	}
	fn, _ := sqlFuncContext(w, q)
	b, ok := cache.Get(ctx, SQLExplainKey(q.SQL, fn))
	if !ok {
		return nil
	}
	var x SQLExplainAI
	if json.Unmarshal(b, &x) != nil {
		return nil
	}
	return &x
}

// ExplainSQL asks the active provider to explain one complex statement.
// With regenerate the cached explanation is ignored and replaced.
func ExplainSQL(ctx context.Context, sel *Selector, cache Cache, w *Workspace, q datamodel.Query, regenerate bool) (*SQLExplainAI, error) {
	if q.Explain == nil || !q.Explain.Complex || q.SQL == "" || strings.HasSuffix(q.SQL, "…") {
		return nil, ErrSQLNotComplex
	}
	if !regenerate {
		if x := LoadSQLExplain(ctx, cache, w, q); x != nil {
			return x, nil
		}
	}
	fn, fnName := sqlFuncContext(w, q)
	p, err := sel.Get(ctx)
	if err != nil {
		return nil, err
	}
	prompt := sqlExplainPrompt(q, fn, fnName, q.Explain)
	raw, err := p.JSON(ctx, sqlExplainSystem, prompt, sqlExplainSchema)
	if err != nil && ctx.Err() == nil {
		// One retry: CLI providers sometimes answer prose or a broken JSON.
		raw, err = p.JSON(ctx, sqlExplainSystem, prompt+"\n\nResponde SOLO con el objeto JSON, sin texto antes ni después y sin bloques de código dentro de los textos.", sqlExplainSchema)
	}
	if err != nil {
		sel.Invalidate()
		return nil, fmt.Errorf("%s: %w", p.Name(), err)
	}
	if len(raw) > SQLExplainMaxAnswer {
		return nil, fmt.Errorf("%s devolvió una respuesta demasiado grande (%d bytes)", p.Name(), len(raw))
	}
	var ans SQLExplainAI
	if err := json.Unmarshal(raw, &ans); err != nil {
		return nil, fmt.Errorf("%s devolvió un JSON que no cumple el esquema: %w", p.Name(), err)
	}
	x, err := VerifySQLExplain(q.SQL, ans)
	if err != nil {
		return nil, err
	}
	x.Provider, x.Model, x.GeneratedAt = p.Name(), p.Model(), time.Now().UTC()
	if cache != nil {
		if b, err := json.Marshal(x); err == nil {
			cache.Put(ctx, SQLExplainKey(q.SQL, fn), "sql-explain", b)
		}
	}
	return &x, nil
}
