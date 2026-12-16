package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
)

// AI completion of the «Datos» view. The model only receives a budget of
// data-related files the deterministic extraction did not understand (gap
// files from Coverage, call sites of tables seen only in queries), with
// numbered lines, plus the list of tables already known. Every item it
// proposes is verified against the stored sources (datamodel.VerifyAI).

// Budget of the completion prompt.
const (
	DataAIMaxFiles      = 12
	DataAIMaxFileLines  = 250
	DataAIMaxTotalLines = 2000
	DataAIMaxAnswer     = 2 << 20 // bytes of JSON accepted from the provider
)

// ErrNothingToComplete means the deterministic model has no gaps to send.
var ErrNothingToComplete = errors.New("el análisis determinista no dejó archivos de datos sin cubrir: no hay nada que completar con IA")

// DataModelAIKey caches the completion by pipeline version and analyzed SHAs.
func DataModelAIKey(w *Workspace) string {
	return CacheKey("datamodel-ai", &Workspace{Result: w.Result}, "datamodel-ai")
}

// LoadDataModelAI returns the cached completion, or nil.
func LoadDataModelAI(ctx context.Context, cache Cache, w *Workspace) *datamodel.AIPatch {
	if cache == nil || w == nil || w.Result == nil {
		return nil
	}
	b, ok := cache.Get(ctx, DataModelAIKey(w))
	if !ok {
		return nil
	}
	var p datamodel.AIPatch
	if json.Unmarshal(b, &p) != nil {
		return nil
	}
	return &p
}

// MergedDataModel is the whole-workspace model with the cached completion
// applied (callers filter by visible repos).
func MergedDataModel(ctx context.Context, cache Cache, w *Workspace) datamodel.DataModel {
	dm := w.Result.DataModel
	if p := LoadDataModelAI(ctx, cache, w); p != nil {
		return datamodel.ApplyAI(dm, p)
	}
	return dm
}

type dataFile struct {
	repo, path string
	from, to   int
	why        string
}

// selectDataFiles picks the most data-relevant gap files within the budget.
func selectDataFiles(w *Workspace) []dataFile {
	dm := w.Result.DataModel
	var out []dataFile
	total := 0
	seen := map[string]bool{}
	add := func(repo, path string, line int, why string) {
		key := repo + "/" + path
		src, ok := w.Result.Sources[repo][path]
		if seen[key] || !ok || len(out) >= DataAIMaxFiles || total >= DataAIMaxTotalLines {
			return
		}
		seen[key] = true
		n := strings.Count(string(src), "\n") + 1
		budget := min(DataAIMaxFileLines, DataAIMaxTotalLines-total)
		from := 1
		if n > budget && line > 20 {
			from = min(line-20, n-budget+1)
		}
		to := min(n, from+budget-1)
		total += to - from + 1
		out = append(out, dataFile{repo: repo, path: path, from: from, to: to, why: why})
	}
	if dm.Coverage != nil {
		for _, g := range dm.Coverage.Gaps {
			add(g.Repo, g.Path, g.Line, "señales: "+strings.Join(g.Signals, ", "))
		}
		queryOnly := map[string]bool{}
		for _, id := range dm.Coverage.QueryOnly {
			queryOnly[id] = true
		}
		for _, q := range dm.Queries {
			for _, id := range q.TableIDs {
				if queryOnly[id] {
					add(q.Evidence.Repo, q.Evidence.Path, q.Evidence.Line, "consulta a "+id)
					break
				}
			}
		}
	}
	return out
}

var aiRefSchema = map[string]any{"type": "object", "properties": map[string]any{"repo": map[string]any{"type": "string"}, "path": map[string]any{"type": "string"}, "line": map[string]any{"type": "integer"}}, "required": []string{"path", "line"}}

var dataModelSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"tables": map[string]any{"type": "array", "items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"name":   map[string]any{"type": "string"},
				"entity": map[string]any{"type": "string"},
				"columns": map[string]any{"type": "array", "items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"name": map[string]any{"type": "string"}, "type": map[string]any{"type": "string"},
						"pk": map[string]any{"type": "boolean"}, "nullable": map[string]any{"type": "boolean"}, "unique": map[string]any{"type": "boolean"},
						"fk":       map[string]any{"type": "object", "properties": map[string]any{"table": map[string]any{"type": "string"}, "column": map[string]any{"type": "string"}}, "required": []string{"table"}},
						"evidence": aiRefSchema,
					},
					"required": []string{"name", "evidence"},
				}},
				"evidence": aiRefSchema,
			},
			"required": []string{"name", "columns", "evidence"},
		}},
		"relations": map[string]any{"type": "array", "items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"from_table": map[string]any{"type": "string"}, "from_column": map[string]any{"type": "string"},
				"to_table": map[string]any{"type": "string"}, "to_column": map[string]any{"type": "string"},
				"cardinality": map[string]any{"type": "string", "enum": []string{"N:1", "1:1", "1:N", "N:M"}},
				"evidence":    aiRefSchema,
			},
			"required": []string{"from_table", "from_column", "to_table", "evidence"},
		}},
	},
	"required": []string{"tables", "relations"},
}

const dataModelSystem = `Eres un experto en modelos de datos y ORMs (SQLAlchemy, Entity Framework, Hibernate/JPA, Spring Data, GORM, sqlx, Sequelize, Mongoose, Prisma, Django, Rails…). Extraes tablas o colecciones, columnas o campos y relaciones SOLO a partir del código que se te da. Cada elemento debe citar {repo, path, line} con una línea que nombre ese elemento. Si algo no está en el código, no lo incluyas: nunca inventes tablas, columnas ni relaciones.`

func dataModelPrompt(w *Workspace, files []dataFile) string {
	var b strings.Builder
	dm := w.Result.DataModel
	b.WriteString("# Tablas ya detectadas de forma determinista (no las repitas salvo para agregar columnas que falten)\n")
	for _, t := range dm.Tables {
		var cs []string
		for _, c := range t.Columns {
			cs = append(cs, c.Name)
		}
		fmt.Fprintf(&b, "- %s (entidad %q): %s\n", t.Name, t.Entity, orDash(cs))
	}
	if len(dm.Tables) == 0 {
		b.WriteString("(ninguna)\n")
	}
	b.WriteString("\n# Archivos relacionados con datos que el análisis determinista no entendió (líneas numeradas)\n")
	for _, f := range files {
		lines := strings.Split(string(w.Result.Sources[f.repo][f.path]), "\n")
		fmt.Fprintf(&b, "\n## repo=%s path=%s (%s)\n", f.repo, f.path, f.why)
		var code strings.Builder
		for i := f.from; i <= f.to && i <= len(lines); i++ {
			fmt.Fprintf(&code, "%d| %s\n", i, lines[i-1])
		}
		b.WriteString(codeBlock(code.String()))
	}
	b.WriteString(`
# Tarea
Devuelve un objeto JSON con:
- tables: las tablas o colecciones que definen o usan estos archivos (nombre real de la tabla si el código lo dice; si no, el que usaría el ORM por convención), su entidad/clase, sus columnas (name, type, pk, nullable, unique, fk {table, column} si referencia otra tabla) y evidence {repo, path, line} de la definición. Cada columna con su evidence {repo, path, line}: la línea donde se declara.
- relations: relaciones entre tablas (from_table, from_column, to_table, to_column, cardinality N:1|1:1|1:N|N:M) con evidence en la línea que las declara.
Usa exactamente los valores repo y path de los encabezados y los números de línea de la izquierda.`)
	return b.String()
}

// CompleteDataModel asks the active provider to complete the data model and
// caches the verified patch. A cached completion is returned as is.
func CompleteDataModel(ctx context.Context, sel *Selector, cache Cache, w *Workspace) (*datamodel.AIPatch, error) {
	if p := LoadDataModelAI(ctx, cache, w); p != nil {
		return p, nil
	}
	p, err := sel.Get(ctx)
	if err != nil {
		return nil, err
	}
	files := selectDataFiles(w)
	if len(files) == 0 {
		return nil, ErrNothingToComplete
	}
	raw, err := p.JSON(ctx, dataModelSystem, dataModelPrompt(w, files), dataModelSchema)
	if err != nil {
		sel.Invalidate()
		return nil, fmt.Errorf("%s: %w", p.Name(), err)
	}
	if len(raw) > DataAIMaxAnswer {
		return nil, fmt.Errorf("%s devolvió una respuesta demasiado grande (%d bytes)", p.Name(), len(raw))
	}
	var prop datamodel.AIProposal
	if err := json.Unmarshal(raw, &prop); err != nil {
		return nil, fmt.Errorf("%s devolvió un JSON que no cumple el esquema: %w", p.Name(), err)
	}
	// Evidence may only point at what the model was shown.
	scope := datamodel.AIScope{}
	for _, f := range files {
		scope[f.repo+"/"+f.path] = [2]int{f.from, f.to}
	}
	patch := datamodel.VerifyAIWithin(w.Result.DataModel, prop, w.Result.Sources, scope)
	patch.Provider, patch.Model, patch.GeneratedAt = p.Name(), p.Model(), time.Now().UTC()
	if cache != nil {
		if b, err := json.Marshal(patch); err == nil {
			cache.Put(ctx, DataModelAIKey(w), "datamodel-ai", b)
		}
	}
	return &patch, nil
}
