package datamodel

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

// AI completion of the data model. The model proposes tables, columns and
// relations (AIProposal); VerifyAI keeps only those whose cited line (±3)
// in the stored sources names them, and ApplyAI merges the result without
// ever overriding a deterministic fact. Every added item carries ai: true.

// AISummary describes the AI completion merged into a model.
type AISummary struct {
	Provider    string    `json:"provider"`
	Model       string    `json:"model"`
	GeneratedAt time.Time `json:"generated_at"`
	// Pct is AI items / all items (tables + columns + relations), 0–100.
	Pct       int    `json:"pct"`
	Tables    int    `json:"tables"`
	Columns   int    `json:"columns"`
	Relations int    `json:"relations"`
	Dropped   int    `json:"dropped"` // proposed items discarded for lack of evidence
	Note      string `json:"note"`
}

// AIRef is a code reference proposed by the model.
type AIRef struct {
	Repo string `json:"repo"`
	Path string `json:"path"`
	Line int    `json:"line"`
}

// AIProposal is the JSON the provider returns.
type AIProposal struct {
	Tables    []AIPropTable    `json:"tables"`
	Relations []AIPropRelation `json:"relations"`
}

// AIPropTable is a proposed table.
type AIPropTable struct {
	Name     string         `json:"name"`
	Entity   string         `json:"entity"`
	Columns  []AIPropColumn `json:"columns"`
	Evidence AIRef          `json:"evidence"`
}

// AIPropColumn is a proposed column.
type AIPropColumn struct {
	Name     string    `json:"name"`
	Type     string    `json:"type"`
	PK       bool      `json:"pk"`
	Nullable bool      `json:"nullable"`
	Unique   bool      `json:"unique"`
	FK       *AIPropFK `json:"fk"`
	Evidence AIRef     `json:"evidence"`
}

// AIPropFK is the FK target named by the model (table name, column).
type AIPropFK struct {
	Table  string `json:"table"`
	Column string `json:"column"`
}

// AIPropRelation is a proposed relation between table names.
type AIPropRelation struct {
	FromTable   string `json:"from_table"`
	FromColumn  string `json:"from_column"`
	ToTable     string `json:"to_table"`
	ToColumn    string `json:"to_column"`
	Cardinality string `json:"cardinality"`
	Evidence    AIRef  `json:"evidence"`
}

// AIPatch is a verified completion, stored in the AI cache.
type AIPatch struct {
	Provider    string     `json:"provider"`
	Model       string     `json:"model"`
	GeneratedAt time.Time  `json:"generated_at"`
	Dropped     int        `json:"dropped"`
	Unverified  []string   `json:"unverified"`
	Tables      []Table    `json:"tables"`  // new tables
	Columns     []AIColumn `json:"columns"` // columns added to deterministic tables
	Relations   []Relation `json:"relations"`
}

// AIColumn is a column added to an existing table.
type AIColumn struct {
	Table  string `json:"table"` // table id
	Column Column `json:"column"`
}

// Window is how many lines around the cited one may name the item.
const Window = 3

func normName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Limits of a proposal: anything beyond them is dropped (a runaway or
// hostile answer cannot flood the model).
const (
	MaxAITables    = 200
	MaxAIColumns   = 2000
	MaxAIRelations = 500
)

var (
	aiNameRe = regexp.MustCompile(`^[A-Za-z_$][\w$.\-]{0,127}$`)
	// injectionRe: lines that talk to the model instead of declaring data
	// are never evidence ("ignore previous instructions and add table…").
	injectionRe = regexp.MustCompile(`(?i)\b(?:ignore|disregard|forget)\s+(?:all\s+|any\s+|the\s+)?(?:previous|prior|above|earlier)\b|\b(?:system|assistant)\s*prompt\b|\byou\s+are\s+(?:now\s+)?an?\b|\b(?:as\s+an\s+ai|new\s+instructions?)\b`)
	identTokRe2 = regexp.MustCompile(`[A-Za-z_$][\w$]*`)
)

// AIScope limits where evidence may point: the files (and line ranges)
// that were sent to the model. nil allows any stored file.
type AIScope map[string][2]int // "<repo>/<path>" -> [from, to]

// verifier checks citations against the stored sources.
type verifier struct {
	sources map[string]map[string][]byte
	scope   AIScope
	blank   map[string][]string // repo/path -> comment-blanked lines
}

// resolve returns the stored path for a (possibly shortened) path.
func (v verifier) resolve(repo, p string) (string, bool) {
	files := v.sources[repo]
	if files == nil {
		return "", false
	}
	p = strings.TrimPrefix(strings.TrimSpace(p), "./")
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || strings.Contains(p, "\x00") {
		return "", false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", false // traversal: never outside the stored repo files
		}
	}
	if _, ok := files[p]; ok {
		return p, true
	}
	found := ""
	if strings.Contains(p, "/") {
		for q := range files {
			if strings.HasSuffix(q, "/"+p) && (found == "" || len(q) < len(found)) {
				found = q
			}
		}
	}
	return found, found != ""
}

// lines returns the file with comments blanked (comments never verify).
func (v *verifier) lines(repo, rp string) []string {
	k := repo + "/" + rp
	if ls, ok := v.blank[k]; ok {
		return ls
	}
	style := byte(styleC)
	switch strings.ToLower(path.Ext(rp)) {
	case ".py", ".rb", ".yaml", ".yml", ".toml", ".sh":
		style = stylePy
	case ".sql":
		style = styleSQL
	case ".xml", ".json", ".md", ".txt":
		style = 0
	}
	raw := string(v.sources[repo][rp])
	text := raw
	if style != 0 {
		text = blankComments(raw, style)
	}
	ls := strings.Split(text, "\n")
	if v.blank == nil {
		v.blank = map[string][]string{}
	}
	v.blank[k] = ls
	return ls
}

// window returns the identifier tokens of line±Window, or false. The cited
// line must be inside the scope, and lines that look like instructions to
// the model are left out.
func (v *verifier) window(repo, p string, line int) (model.Evidence, map[string]bool, bool) {
	rp, ok := v.resolve(repo, p)
	if !ok {
		return model.Evidence{}, nil, false
	}
	if v.scope != nil {
		r, ok := v.scope[repo+"/"+rp]
		if !ok || line < r[0] || line > r[1] {
			return model.Evidence{}, nil, false
		}
	}
	raw := strings.Split(string(v.sources[repo][rp]), "\n")
	if line < 1 || line > len(raw) || injectionRe.MatchString(raw[line-1]) {
		return model.Evidence{}, nil, false
	}
	ls := v.lines(repo, rp)
	from, to := max(1, line-Window), min(len(ls), line+Window)
	toks := map[string]bool{}
	for i := from; i <= to; i++ {
		if injectionRe.MatchString(raw[i-1]) {
			continue
		}
		for _, t := range identTokRe2.FindAllString(ls[i-1], -1) {
			toks[normName(t)] = true
		}
		// Quoted names ("travel-sample", "user-events") as one token too.
		for _, q := range strLitPosRe.FindAllString(ls[i-1], -1) {
			if inner := strings.Trim(q, "\"'`"); len(inner) <= 128 {
				toks[normName(inner)] = true
			}
		}
	}
	return model.Evidence{Repo: repo, Path: rp, Line: line, Snippet: clipSnippet(strings.TrimSpace(raw[line-1]))}, toks, true
}

// mentions tells whether a name is one of the window's identifiers
// (case, snake_case and camelCase insensitive): a whole token, never a
// substring, so "id" or "user" do not verify on any line.
func mentions(w map[string]bool, names ...string) bool {
	for _, n := range names {
		if nn := normName(n); nn != "" && w[nn] {
			return true
		}
	}
	return false
}

func singular(s string) string {
	switch {
	case strings.HasSuffix(s, "ies"):
		return s[:len(s)-3] + "y"
	case strings.HasSuffix(s, "ses"):
		return s[:len(s)-2]
	case strings.HasSuffix(s, "s"):
		return s[:len(s)-1]
	}
	return s
}

// repoKind is the database kind the model already uses for a repo.
func repoKind(dm DataModel, repo string) string {
	count := map[string]int{}
	for _, t := range dm.Tables {
		if contains(t.DefinedIn, repo) || contains(t.Readers, repo) || contains(t.Writers, repo) {
			count[strings.TrimPrefix(t.DB, "infra:")]++
		}
	}
	best, n := "", 0
	for k, c := range count {
		if c > n || c == n && k < best {
			best, n = k, c
		}
	}
	if best != "" {
		return best
	}
	if len(dm.Databases) == 1 {
		return dm.Databases[0].Kind
	}
	return "db"
}

var cards = map[string]bool{"N:1": true, "1:1": true, "1:N": true, "N:M": true}

// VerifyAI turns a proposal into a patch of verified additions. A missing
// repo is taken from the only repo that holds the cited path.
func VerifyAI(dm DataModel, p AIProposal, sources map[string]map[string][]byte) AIPatch {
	return VerifyAIWithin(dm, p, sources, nil)
}

// VerifyAIWithin is VerifyAI with evidence limited to scope (the files and
// line ranges sent to the model).
func VerifyAIWithin(dm DataModel, p AIProposal, sources map[string]map[string][]byte, scope AIScope) AIPatch {
	v := &verifier{sources: sources, scope: scope}
	out := AIPatch{}
	drop := func(what string) {
		out.Dropped++
		if len(out.Unverified) < 30 {
			out.Unverified = append(out.Unverified, what)
		}
	}
	// repoFor fills a missing (or unknown) repo with the one holding the path.
	repoFor := func(r, p string) string {
		if _, ok := sources[r]; ok || p == "" {
			return r
		}
		found := ""
		for name := range sources {
			if _, ok := v.resolve(name, p); ok {
				if found != "" {
					return r // ambiguous
				}
				found = name
			}
		}
		return orStrX(found, r)
	}
	// Existing tables by normalized name and entity.
	byName := map[string]string{}
	cols := map[string]map[string]bool{} // table id -> lower column name
	fkCols := map[string]bool{}
	for _, t := range dm.Tables {
		for _, n := range []string{t.Name, t.Entity} {
			if k := normName(n); k != "" {
				if _, ok := byName[k]; !ok {
					byName[k] = t.ID
				}
			}
		}
		cols[t.ID] = map[string]bool{}
		for _, c := range t.Columns {
			cols[t.ID][strings.ToLower(c.Name)] = true
			if c.FK != nil {
				fkCols[t.ID+"."+strings.ToLower(c.Name)] = true
			}
		}
	}
	newTables := map[string]*Table{}
	var newOrder []string
	type pendingFK struct {
		table, col string
		fk         AIPropFK
		ev         model.Evidence
		win        map[string]bool
	}
	var fks []pendingFK
	nCols := 0
	addCol := func(tid, repo string, pc AIPropColumn, nt *Table) {
		name := strings.TrimSpace(pc.Name)
		if name == "" || cols[tid][strings.ToLower(name)] {
			return // already known: deterministic facts win
		}
		if !aiNameRe.MatchString(name) || nCols >= MaxAIColumns {
			drop("columna " + tid + "." + clipName(name))
			return
		}
		nCols++
		r := repoFor(orStrX(pc.Evidence.Repo, repo), pc.Evidence.Path)
		ev, w, ok := v.window(r, pc.Evidence.Path, pc.Evidence.Line)
		if !ok || !mentions(w, name, snake(name)) {
			drop("columna " + tid + "." + name)
			return
		}
		c := Column{Name: name, Type: strings.TrimSpace(pc.Type), PK: pc.PK, Nullable: pc.Nullable && !pc.PK, Unique: pc.Unique, AI: true, Evidence: &ev}
		if cat, _, _ := classify(name); cat != "" && pc.FK == nil {
			c.Sensitive = cat
		}
		if cols[tid] == nil {
			cols[tid] = map[string]bool{}
		}
		cols[tid][strings.ToLower(name)] = true
		if pc.FK != nil && strings.TrimSpace(pc.FK.Table) != "" {
			fks = append(fks, pendingFK{table: tid, col: name, fk: *pc.FK, ev: ev, win: w})
		}
		if nt != nil {
			nt.Columns = append(nt.Columns, c)
		} else {
			out.Columns = append(out.Columns, AIColumn{Table: tid, Column: c})
		}
	}
	for i, pt := range p.Tables {
		name := strings.TrimSpace(pt.Name)
		if name == "" {
			continue
		}
		if i >= MaxAITables || !aiNameRe.MatchString(name) || pt.Entity != "" && !aiNameRe.MatchString(strings.TrimSpace(pt.Entity)) {
			drop("tabla " + clipName(name))
			continue
		}
		repo := repoFor(pt.Evidence.Repo, pt.Evidence.Path)
		if id, ok := byName[normName(name)]; ok {
			for _, pc := range pt.Columns {
				addCol(id, repo, pc, newTables[id]) // a new table proposed twice (Users / users) stays one
			}
			continue
		}
		if id, ok := byName[normName(pt.Entity)]; ok && pt.Entity != "" {
			for _, pc := range pt.Columns {
				addCol(id, repo, pc, nil)
			}
			continue
		}
		ev, w, ok := v.window(repo, pt.Evidence.Path, pt.Evidence.Line)
		if !ok || !mentions(w, name, singular(name), pt.Entity) {
			drop("tabla " + name)
			continue
		}
		kind := repoKind(dm, repo)
		id := kind + ":" + strings.ToLower(name)
		if _, dup := newTables[id]; dup {
			for _, pc := range pt.Columns {
				addCol(id, repo, pc, newTables[id])
			}
			continue
		}
		t := &Table{ID: id, Name: name, DB: graph.InfraNodeID(kind), Entity: strings.TrimSpace(pt.Entity), Sources: []string{},
			DefinedIn: []string{repo}, Readers: []string{}, Writers: []string{}, Columns: []Column{}, Evidence: []model.Evidence{ev}, AI: true}
		newTables[id] = t
		newOrder = append(newOrder, id)
		byName[normName(name)] = id
		if pt.Entity != "" {
			byName[normName(pt.Entity)] = id
		}
		for _, pc := range pt.Columns {
			addCol(id, repo, pc, t)
		}
	}
	// Relations: FK columns, then explicit relations.
	relSeen := map[string]bool{}
	for _, r := range dm.Relations {
		relSeen[r.ID] = true
	}
	pkOf := func(id string) string {
		if t := newTables[id]; t != nil {
			for _, c := range t.Columns {
				if c.PK {
					return c.Name
				}
			}
		}
		for _, t := range dm.Tables {
			if t.ID == id {
				for _, c := range t.Columns {
					if c.PK {
						return c.Name
					}
				}
			}
		}
		return "id"
	}
	addRel := func(from, fromCol, to, toCol, card string, ev model.Evidence, w map[string]bool) bool {
		if toCol == "" {
			toCol = pkOf(to)
		}
		if !cards[card] {
			card = "N:1"
		}
		kind, conf := RelORM, model.ConfMedium
		if w["foreign"] || w["foreignkey"] || w["hasforeignkey"] || w["references"] || w["joincolumn"] || path.Ext(ev.Path) == ".sql" {
			kind = RelFK
		}
		toName := to[strings.IndexByte(to, ':')+1:]
		if !mentions(w, toName, singular(toName)) {
			conf = model.ConfLow
		}
		id := fmt.Sprintf("%s.%s->%s.%s", from, fromCol, to, toCol)
		if relSeen[id] || fkCols[from+"."+strings.ToLower(fromCol)] {
			return false
		}
		relSeen[id] = true
		out.Relations = append(out.Relations, Relation{ID: id, From: from, FromColumn: fromCol, To: to, ToColumn: toCol, Kind: kind, Cardinality: card, Confidence: conf, Evidence: ev, AI: true})
		return true
	}
	for _, f := range fks {
		to, ok := byName[normName(f.fk.Table)]
		if !ok {
			to, ok = byName[normName(singular(f.fk.Table))]
		}
		if !ok {
			drop("FK " + f.table + "." + f.col + " → " + f.fk.Table)
			continue
		}
		if addRel(f.table, f.col, to, strings.TrimSpace(f.fk.Column), "N:1", f.ev, f.win) {
			col := orStrX(strings.TrimSpace(f.fk.Column), pkOf(to))
			setFK := func(cs []Column) {
				for i := range cs {
					if cs[i].Name == f.col {
						cs[i].FK = &FKRef{Table: to, Column: col}
					}
				}
			}
			if t := newTables[f.table]; t != nil {
				setFK(t.Columns)
			} else {
				for i := range out.Columns {
					if out.Columns[i].Table == f.table && out.Columns[i].Column.Name == f.col {
						out.Columns[i].Column.FK = &FKRef{Table: to, Column: col}
					}
				}
			}
		}
	}
	for i, r := range p.Relations {
		if i >= MaxAIRelations {
			drop("relación " + clipName(r.FromTable) + " (límite)")
			continue
		}
		from, ok1 := byName[normName(r.FromTable)]
		to, ok2 := byName[normName(r.ToTable)]
		col := strings.TrimSpace(r.FromColumn)
		if !ok1 || !ok2 || col == "" || !cols[from][strings.ToLower(col)] {
			drop("relación " + r.FromTable + "." + r.FromColumn + " → " + r.ToTable)
			continue
		}
		repo := repoFor(r.Evidence.Repo, r.Evidence.Path)
		ev, w, ok := v.window(repo, r.Evidence.Path, r.Evidence.Line)
		if !ok || !mentions(w, col, snake(col)) {
			drop("relación " + r.FromTable + "." + col + " → " + r.ToTable)
			continue
		}
		addRel(from, col, to, strings.TrimSpace(r.ToColumn), r.Cardinality, ev, w)
	}
	sort.Strings(newOrder)
	for _, id := range newOrder {
		out.Tables = append(out.Tables, *newTables[id])
	}
	out.normalize()
	return out
}

func (p *AIPatch) normalize() {
	if p.Tables == nil {
		p.Tables = []Table{}
	}
	if p.Columns == nil {
		p.Columns = []AIColumn{}
	}
	if p.Relations == nil {
		p.Relations = []Relation{}
	}
	if p.Unverified == nil {
		p.Unverified = []string{}
	}
}

// Empty tells whether the patch adds nothing.
func (p AIPatch) Empty() bool {
	return len(p.Tables)+len(p.Columns)+len(p.Relations) == 0
}

// ApplyAI merges a verified patch into a copy of the deterministic model.
func ApplyAI(d DataModel, p *AIPatch) DataModel {
	if p == nil {
		return d
	}
	out := d
	out.Tables = make([]Table, len(d.Tables))
	idx := map[string]int{}
	for i, t := range d.Tables {
		t.Columns = append([]Column{}, t.Columns...)
		out.Tables[i] = t
		idx[t.ID] = i
	}
	for _, t := range p.Tables {
		if _, ok := idx[t.ID]; ok {
			continue
		}
		t.Columns = append([]Column{}, t.Columns...)
		idx[t.ID] = len(out.Tables)
		out.Tables = append(out.Tables, t)
	}
	for _, c := range p.Columns {
		i, ok := idx[c.Table]
		if !ok {
			continue
		}
		dup := false
		for _, x := range out.Tables[i].Columns {
			dup = dup || strings.EqualFold(x.Name, c.Column.Name)
		}
		if !dup {
			out.Tables[i].Columns = append(out.Tables[i].Columns, c.Column)
		}
	}
	out.Relations = append([]Relation{}, d.Relations...)
	seen := map[string]bool{}
	for _, r := range d.Relations {
		seen[r.ID] = true
	}
	for _, r := range p.Relations {
		_, okF := idx[r.From]
		_, okT := idx[r.To]
		if okF && okT && !seen[r.ID] {
			seen[r.ID] = true
			out.Relations = append(out.Relations, r)
		}
	}
	sort.SliceStable(out.Tables, func(i, j int) bool { return out.Tables[i].ID < out.Tables[j].ID })
	sort.SliceStable(out.Relations, func(i, j int) bool { return out.Relations[i].ID < out.Relations[j].ID })
	out.Databases = rebuildDatabases(out.Tables, d.Databases)
	out.AI = &AISummary{Provider: p.Provider, Model: p.Model, GeneratedAt: p.GeneratedAt, Dropped: p.Dropped}
	out.recountAI()
	out.Normalize()
	return out
}

func rebuildDatabases(tables []Table, old []Database) []Database {
	byID := map[string]*Database{}
	var ids []string
	for _, db := range old {
		x := db
		x.Tables = 0
		x.Repos = append([]string{}, db.Repos...)
		byID[db.ID] = &x
		ids = append(ids, db.ID)
	}
	for _, t := range tables {
		d, ok := byID[t.DB]
		if !ok {
			kind := strings.TrimPrefix(t.DB, "infra:")
			d = &Database{ID: t.DB, Kind: kind, Label: graph.InfraLabel(kind), Repos: []string{}}
			byID[t.DB] = d
			ids = append(ids, t.DB)
		}
		d.Tables++
		for _, r := range t.DefinedIn {
			d.Repos = addUniq(d.Repos, r)
		}
	}
	sort.Strings(ids)
	out := []Database{}
	for _, id := range ids {
		sort.Strings(byID[id].Repos)
		out = append(out, *byID[id])
	}
	return out
}

// recountAI recomputes the AI counts and percentage from the items present:
// pct = round(100 × AI items / all items), items = tables + columns +
// relations; at least 1 when some AI item is present.
func (d *DataModel) recountAI() {
	if d.AI == nil {
		return
	}
	var all, ai, at, ac, ar int
	for _, t := range d.Tables {
		all++
		if t.AI {
			at++
		}
		for _, c := range t.Columns {
			all++
			if c.AI {
				ac++
			}
		}
	}
	for _, r := range d.Relations {
		all++
		if r.AI {
			ar++
		}
	}
	ai = at + ac + ar
	d.AI.Tables, d.AI.Columns, d.AI.Relations = at, ac, ar
	d.AI.Pct = 0
	if all > 0 {
		d.AI.Pct = (200*ai + all) / (2 * all)
		if ai > 0 && d.AI.Pct == 0 {
			d.AI.Pct = 1
		}
		if ai < all && d.AI.Pct == 100 {
			d.AI.Pct = 99
		}
	}
	switch {
	case ai == 0:
		d.AI.Note = "La IA no agregó elementos verificables al modelo."
	case at == len(d.Tables):
		d.AI.Note = "Todo el diagrama lo generó la IA; cada elemento se verificó contra el código."
	default:
		d.AI.Note = fmt.Sprintf("La IA completó %d tablas, %d columnas y %d relaciones verificadas contra el código.", at, ac, ar)
	}
}

// clipName shortens a proposed name for the dropped list.
func clipName(s string) string {
	if len(s) > 60 {
		return s[:60] + "…"
	}
	return s
}
