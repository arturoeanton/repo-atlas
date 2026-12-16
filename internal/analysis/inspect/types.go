// Package inspect builds the «Seguridad» and «Calidad» views: a dry, static
// inspection of the analyzed code. Every finding is a syntactic match over
// source text (comments blanked, offsets kept) plus the tree-sitter facts of
// the pipeline (functions, calls, annotations), the detected entries and
// outbounds and the data model. Nothing from the analyzed repos is executed,
// secret values are never returned (only where and which kind) and every
// finding carries evidence repo/path:line.
//
// The JSON shape is the contract in docs/INSPECTIONS_CONTRACT.md.
package inspect

import (
	"sort"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Inspection kinds.
const (
	KindSecurity = "security"
	KindQuality  = "quality"
)

// Inspection is the result of one view (security or quality) for a workspace.
type Inspection struct {
	Kind          string        `json:"kind"`
	Summary       Summary       `json:"summary"`
	Categories    []Category    `json:"categories"`
	Findings      []Finding     `json:"findings"`
	AttackSurface AttackSurface `json:"attack_surface"`
	// AnalyzedRepos are the repos with code (the score is null without them).
	AnalyzedRepos []string `json:"analyzed_repos,omitempty"`
}

// Summary counts findings and scores the workspace.
type Summary struct {
	Total      int             `json:"total"`
	Alto       int             `json:"alto"`
	Medio      int             `json:"medio"`
	Bajo       int             `json:"bajo"`
	ByCategory []CategoryCount `json:"by_category"`
	ByRepo     []RepoCount     `json:"by_repo"`
	Score      *int            `json:"score"`
}

// CategoryCount is the number of findings of one category.
type CategoryCount struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

// RepoCount is the number of findings of one repo.
type RepoCount struct {
	Repo  string `json:"repo"`
	Count int    `json:"count"`
	Alto  int    `json:"alto"`
}

// Category describes a finding category in Spanish.
type Category struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

// Finding is one rule match with its evidence.
type Finding struct {
	ID          string           `json:"id"`
	Rule        string           `json:"rule"`
	Category    string           `json:"category"`
	Severity    string           `json:"severity"`
	Confidence  string           `json:"confidence"`
	Title       string           `json:"title"`
	Description string           `json:"description"`
	Attack      string           `json:"attack,omitempty"`
	CWE         string           `json:"cwe,omitempty"`
	OWASP       string           `json:"owasp,omitempty"`
	FixHint     string           `json:"fix_hint"`
	Repo        string           `json:"repo"`
	Function    string           `json:"function,omitempty"`
	Evidence    model.Evidence   `json:"evidence"`
	Related     []model.Evidence `json:"related"`
	Entry       string           `json:"entry,omitempty"`
}

// AttackSurface lists what an attacker can reach (security only).
type AttackSurface struct {
	PublicEntries   []PublicEntry `json:"public_entries"`
	Unauthenticated []SurfaceItem `json:"unauthenticated"`
	Secrets         []SecretRef   `json:"secrets"`
}

// PublicEntry is a public HTTP or gRPC entry with its detected auth.
type PublicEntry struct {
	Repo     string         `json:"repo"`
	Trigger  string         `json:"trigger"`
	Auth     string         `json:"auth"` // jwt | api-key | session | oauth | sin autenticación | sin determinar
	Evidence model.Evidence `json:"evidence"`
}

// SurfaceItem is an entry without authentication.
type SurfaceItem struct {
	Repo     string         `json:"repo"`
	Trigger  string         `json:"trigger"`
	Evidence model.Evidence `json:"evidence"`
}

// SecretRef says where a hardcoded secret is; never its value.
type SecretRef struct {
	Repo     string         `json:"repo"`
	Kind     string         `json:"kind"`
	Evidence model.Evidence `json:"evidence"`
}

// Auth kinds of a public entry.
const (
	AuthNone    = "sin autenticación"
	AuthUnknown = "sin determinar"
)

var sevRank = map[string]int{model.SevHigh: 0, model.SevMedium: 1, model.SevLow: 2}

// Normalize replaces nil lists with empty ones (the API never sends null)
// and fills the kind and categories of results stored without them.
func (in *Inspection) Normalize(kind string) {
	if in.Kind == "" {
		in.Kind = kind
	}
	if in.Categories == nil {
		in.Categories = categoriesFor(in.Kind)
	}
	if in.Findings == nil {
		in.Findings = []Finding{}
	}
	for i := range in.Findings {
		if in.Findings[i].Related == nil {
			in.Findings[i].Related = []model.Evidence{}
		}
	}
	a := &in.AttackSurface
	for i := range a.PublicEntries {
		if a.PublicEntries[i].Auth == "—" || a.PublicEntries[i].Auth == "" {
			a.PublicEntries[i].Auth = AuthUnknown // results stored before session 7
		}
	}
	if a.PublicEntries == nil {
		a.PublicEntries = []PublicEntry{}
	}
	if a.Unauthenticated == nil {
		a.Unauthenticated = []SurfaceItem{}
	}
	if a.Secrets == nil {
		a.Secrets = []SecretRef{}
	}
	if in.Summary.ByCategory == nil {
		in.Summary.ByCategory = []CategoryCount{}
	}
	if in.Summary.ByRepo == nil {
		in.Summary.ByRepo = []RepoCount{}
	}
}

// Filter keeps only what the visible repos justify and recomputes the summary.
func (in Inspection) Filter(visible func(repo string) bool) Inspection {
	out := Inspection{Kind: in.Kind, Categories: in.Categories}
	for _, f := range in.Findings {
		if !visible(f.Repo) {
			continue
		}
		rel := []model.Evidence{}
		for _, r := range f.Related {
			if visible(r.Repo) {
				rel = append(rel, r)
			}
		}
		f.Related = rel
		out.Findings = append(out.Findings, f)
	}
	for _, p := range in.AttackSurface.PublicEntries {
		if visible(p.Repo) {
			out.AttackSurface.PublicEntries = append(out.AttackSurface.PublicEntries, p)
		}
	}
	for _, p := range in.AttackSurface.Unauthenticated {
		if visible(p.Repo) {
			out.AttackSurface.Unauthenticated = append(out.AttackSurface.Unauthenticated, p)
		}
	}
	for _, p := range in.AttackSurface.Secrets {
		if visible(p.Repo) {
			out.AttackSurface.Secrets = append(out.AttackSurface.Secrets, p)
		}
	}
	for _, r := range in.AnalyzedRepos {
		if visible(r) {
			out.AnalyzedRepos = append(out.AnalyzedRepos, r)
		}
	}
	out.Summary = summarize(out.Kind, out.Findings, len(out.AnalyzedRepos) > 0)
	out.Normalize(in.Kind)
	return out
}

// Find returns the finding with the given id.
func (in Inspection) Find(id string) (Finding, bool) {
	for _, f := range in.Findings {
		if f.ID == id {
			return f, true
		}
	}
	return Finding{}, false
}

// Score penalties (see docs/DECISIONS.md «Seguridad y calidad»): start at
// 100 and subtract per finding (alto 8, medio 4, bajo 1; half when the
// confidence is low, since the rule is guessing). Each rule subtracts at
// most RuleCap times the penalty of its worst finding, so one repeated
// pattern (25 copies of the same missing middleware) counts as one problem
// with weight, not as 25; and low findings subtract at most LowCap in total
// so a long tail of minor issues does not hide the important ones.
const (
	PenaltyHigh   = 8
	PenaltyMedium = 4
	PenaltyLow    = 1
	LowCap        = 20
	RuleCap       = 3
)

func penalty(sev string) float64 {
	switch sev {
	case model.SevHigh:
		return PenaltyHigh
	case model.SevMedium:
		return PenaltyMedium
	case model.SevLow:
		return PenaltyLow
	}
	return 0
}

// Score computes the 0-100 score of a list of findings.
func Score(fs []Finding) int {
	type acc struct{ sum, worst float64 }
	byRule := map[string]*acc{}
	for _, f := range fs {
		w := penalty(f.Severity)
		if f.Confidence == model.ConfLow {
			w /= 2
		}
		a := byRule[f.Rule]
		if a == nil {
			a = &acc{}
			byRule[f.Rule] = a
		}
		a.sum += w
		a.worst = max(a.worst, penalty(f.Severity))
	}
	main, low := 0.0, 0.0
	for _, a := range byRule {
		v := min(a.sum, RuleCap*a.worst)
		if a.worst <= PenaltyLow {
			low += v
		} else {
			main += v
		}
	}
	score := 100 - main - min(low, LowCap)
	return max(int(score+0.5), 0)
}

func summarize(kind string, fs []Finding, hasCode bool) Summary {
	s := Summary{ByCategory: []CategoryCount{}, ByRepo: []RepoCount{}}
	byCat := map[string]int{}
	byRepo := map[string]*RepoCount{}
	for _, f := range fs {
		s.Total++
		switch f.Severity {
		case model.SevHigh:
			s.Alto++
		case model.SevMedium:
			s.Medio++
		default:
			s.Bajo++
		}
		byCat[f.Category]++
		rc := byRepo[f.Repo]
		if rc == nil {
			rc = &RepoCount{Repo: f.Repo}
			byRepo[f.Repo] = rc
		}
		rc.Count++
		if f.Severity == model.SevHigh {
			rc.Alto++
		}
	}
	for _, c := range categoriesFor(kind) {
		if n := byCat[c.ID]; n > 0 {
			s.ByCategory = append(s.ByCategory, CategoryCount{ID: c.ID, Label: c.Label, Count: n})
		}
	}
	for _, rc := range byRepo {
		s.ByRepo = append(s.ByRepo, *rc)
	}
	sort.Slice(s.ByRepo, func(i, j int) bool {
		a, b := s.ByRepo[i], s.ByRepo[j]
		if a.Alto != b.Alto {
			return a.Alto > b.Alto
		}
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Repo < b.Repo
	})
	if hasCode {
		sc := Score(fs)
		s.Score = &sc
	}
	return s
}

func categoriesFor(kind string) []Category {
	if kind == KindQuality {
		return append([]Category{}, qualityCategories...)
	}
	return append([]Category{}, securityCategories...)
}

var securityCategories = []Category{
	{"injection", "Inyección", "Entrada externa que termina en SQL, comandos del sistema o código evaluado sin parámetros ni validación."},
	{"auth", "Autenticación", "Entradas públicas sin autenticación visible, verificación de tokens desactivada o accesos anónimos a operaciones que modifican datos."},
	{"secrets", "Secretos", "Credenciales, claves de API o claves privadas escritas en el código o la configuración."},
	{"crypto", "Criptografía", "Algoritmos débiles (MD5, SHA-1, DES, RC4, ECB), aleatoriedad predecible para tokens, IV o sal fijos y costos de bcrypt bajos."},
	{"transport", "Transporte", "Validación TLS desactivada o tráfico entre servicios en texto plano."},
	{"xss", "XSS", "HTML armado con datos que no se escapan antes de llegar al navegador."},
	{"ssrf", "SSRF", "Llamadas salientes cuya URL se arma con la entrada del usuario."},
	{"path", "Rutas de archivo", "Archivos abiertos con rutas que vienen de la petición, sin normalizar ni limitar a un directorio."},
	{"deserialization", "Deserialización", "Deserializadores que pueden construir objetos arbitrarios a partir de datos externos."},
	{"config", "Configuración", "CORS abierto con credenciales, modo debug activo y páginas de error de desarrollo."},
	{"exposure", "Exposición de datos", "Errores internos devueltos al cliente y secretos escritos en los logs."},
}

var qualityCategories = []Category{
	{"bug", "Bugs probables", "Construcciones que casi siempre son un error: comparaciones dudosas, argumentos mutables por defecto, código inalcanzable."},
	{"error-handling", "Manejo de errores", "Errores ignorados, catch vacíos y panics en librerías."},
	{"resource", "Recursos", "Respuestas, archivos o conexiones que no se cierran."},
	{"concurrency", "Concurrencia", "Goroutines sin forma de terminar, defer dentro de bucles y escrituras compartidas sin sincronización."},
	{"performance", "Rendimiento", "Consultas dentro de bucles (N+1), expresiones regulares compiladas en bucles y concatenación de strings en bucles."},
	{"smell", "Code smells", "Funciones largas, muy anidadas o con muchos parámetros; prints de depuración."},
	{"maintainability", "Mantenibilidad", "Complejidad alta, archivos enormes y deuda marcada con TODO/FIXME."},
}
