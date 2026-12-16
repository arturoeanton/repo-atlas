// Package datamodel infers the data model of a workspace: tables and columns
// (from SQL DDL and ORM mappings), relations between tables, every query the
// code runs and the sensitive points (personal data, secrets, SQL built by
// concatenation…). Everything is static parsing of source text: nothing from
// the analyzed repos is executed, and every item carries evidence.
//
// The JSON shape is the contract in docs/DATA_MODEL_CONTRACT.md.
package datamodel

import (
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/sqlexplain"
)

// DataModel is the inferred data model of a workspace.
type DataModel struct {
	Databases []Database  `json:"databases"`
	Tables    []Table     `json:"tables"`
	Relations []Relation  `json:"relations"`
	Queries   []Query     `json:"queries"`
	Sensitive []Sensitive `json:"sensitive"`
	// KeyPatterns are the Redis key patterns (shown as a list, not ER boxes).
	KeyPatterns []KeyPattern `json:"key_patterns"`
	// Coverage says how much of the data-related code the deterministic
	// extraction understood (optional; absent in older results).
	Coverage *Coverage `json:"coverage,omitempty"`
	// AI summarizes the items added by an AI completion (absent without one).
	AI *AISummary `json:"ai,omitempty"`
	// Notes are the repos whose extraction failed: the model has the rest.
	Notes []string `json:"-"`
}

// Database summarizes one database kind of the workspace.
type Database struct {
	ID     string   `json:"id"` // infra:<kind>
	Kind   string   `json:"kind"`
	Label  string   `json:"label"`
	Repos  []string `json:"repos"`
	Tables int      `json:"tables"`
}

// Table is a table merged across the repos that declare or use it.
type Table struct {
	ID        string           `json:"id"` // <db kind>:<lowercased name>
	Name      string           `json:"name"`
	DB        string           `json:"db"`             // infra:<kind>
	Kind      string           `json:"kind,omitempty"` // "" (table) | table | collection | keyspace | bucket | index
	Entity    string           `json:"entity"`
	Sources   []string         `json:"sources"` // ddl | jpa | ef | gorm | prisma | sqlalchemy | typeorm | django | sql
	DefinedIn []string         `json:"defined_in"`
	Readers   []string         `json:"readers"`
	Writers   []string         `json:"writers"`
	Columns   []Column         `json:"columns"`
	Evidence  []model.Evidence `json:"evidence"`
	AI        bool             `json:"ai,omitempty"` // added by the AI completion (verified against the code)
}

// Column is a table column.
type Column struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	PK        bool   `json:"pk"`
	Nullable  bool   `json:"nullable"`
	Unique    bool   `json:"unique"`
	FK        *FKRef `json:"fk"`
	Sensitive string `json:"sensitive"` // "" | pii | secret | financial | credential
	AI        bool   `json:"ai,omitempty"`
	// Evidence is set for AI columns only (where the column was verified).
	Evidence *model.Evidence `json:"evidence,omitempty"`
}

// FKRef is the target of a foreign key.
type FKRef struct {
	Table  string `json:"table"` // table id
	Column string `json:"column"`
}

// Relation kinds and cardinalities.
const (
	RelFK       = "fk"
	RelORM      = "orm"
	RelInferred = "inferred"
)

// Relation links a column of one table to a column of another.
type Relation struct {
	ID          string         `json:"id"`
	From        string         `json:"from"`
	FromColumn  string         `json:"from_column"`
	To          string         `json:"to"`
	ToColumn    string         `json:"to_column"`
	Kind        string         `json:"kind"`
	Cardinality string         `json:"cardinality"` // N:1 | 1:1 | 1:N | N:M
	Confidence  string         `json:"confidence"`
	Evidence    model.Evidence `json:"evidence"`
	AI          bool           `json:"ai,omitempty"`
}

// Query is one database access found in the code.
type Query struct {
	ID       string   `json:"id"`
	Repo     string   `json:"repo"`
	TableIDs []string `json:"table_ids"`
	Access   string   `json:"access"` // read | write
	Op       string   `json:"op"`     // SELECT | INSERT | UPDATE | DELETE | MERGE | ORM
	ORM      string   `json:"orm"`    // raw | jpa | ef | gorm | prisma | sqlalchemy | typeorm | django | jdbc
	SQL      string   `json:"sql"`
	Function string   `json:"function"`
	// Via: the repo builds this SQL but hands it to its own wrapper (a data
	// gateway client) that sends it elsewhere to run.
	Via      string         `json:"via,omitempty"`
	Evidence model.Evidence `json:"evidence"`
	// Explain: what the SQL does in one sentence, read from the statement
	// itself (no AI), with its risky shapes and whether it is complex.
	Explain *sqlexplain.Explanation `json:"explain,omitempty"`
}

// MaxSQL caps the stored SQL text (the UI folds long statements).
const MaxSQL = 4000

// Sensitive rules.
const (
	RulePII       = "pii-column"
	RuleSecret    = "secret-column"
	RulePlaintext = "plaintext-secret"
	RuleConcat    = "sql-concat"
	RuleShared    = "shared-write"
	RuleUnbounded = "unbounded-write"
	RuleSelectAll = "select-star"
	RuleNoPK      = "no-pk"
)

// Sensitive is a sensitive point of the data model.
type Sensitive struct {
	ID       string         `json:"id"`
	Rule     string         `json:"rule"`
	Severity string         `json:"severity"`
	Title    string         `json:"title"`
	TableID  string         `json:"table_id,omitempty"`
	Column   string         `json:"column,omitempty"`
	Evidence model.Evidence `json:"evidence"`
}

// Normalize replaces nil lists with empty ones (the API never sends null).
func (d *DataModel) Normalize() {
	if d.Databases == nil {
		d.Databases = []Database{}
	}
	if d.Tables == nil {
		d.Tables = []Table{}
	}
	if d.Relations == nil {
		d.Relations = []Relation{}
	}
	if d.Queries == nil {
		d.Queries = []Query{}
	}
	if d.Sensitive == nil {
		d.Sensitive = []Sensitive{}
	}
	if d.KeyPatterns == nil {
		d.KeyPatterns = []KeyPattern{}
	}
	for i := range d.KeyPatterns {
		d.KeyPatterns[i].normalize()
	}
	for i := range d.Databases {
		x := &d.Databases[i]
		if x.Repos == nil {
			x.Repos = []string{}
		}
	}
	for i := range d.Tables {
		t := &d.Tables[i]
		for _, p := range []*[]string{&t.Sources, &t.DefinedIn, &t.Readers, &t.Writers} {
			if *p == nil {
				*p = []string{}
			}
		}
		if t.Columns == nil {
			t.Columns = []Column{}
		}
		if t.Evidence == nil {
			t.Evidence = []model.Evidence{}
		}
	}
	for i := range d.Queries {
		if d.Queries[i].TableIDs == nil {
			d.Queries[i].TableIDs = []string{}
		}
	}
}

// Filter keeps only what the visible repos justify: queries and sensitive
// points of visible repos, tables some visible repo declares or uses (with
// the other repos removed) and relations between kept tables.
func (d DataModel) Filter(visible func(repo string) bool) DataModel {
	out := DataModel{}
	keep := func(xs []string) []string {
		res := []string{}
		for _, x := range xs {
			if visible(x) {
				res = append(res, x)
			}
		}
		return res
	}
	kept := map[string]bool{}
	for _, t := range d.Tables {
		t.DefinedIn, t.Readers, t.Writers = keep(t.DefinedIn), keep(t.Readers), keep(t.Writers)
		if len(t.DefinedIn)+len(t.Readers)+len(t.Writers) == 0 {
			continue
		}
		ev := []model.Evidence{}
		for _, e := range t.Evidence {
			if visible(e.Repo) {
				ev = append(ev, e)
			}
		}
		t.Evidence = ev
		cols := make([]Column, 0, len(t.Columns))
		for _, c := range t.Columns {
			if !c.AI || c.Evidence == nil || visible(c.Evidence.Repo) {
				cols = append(cols, c)
			}
		}
		t.Columns = cols
		kept[t.ID] = true
		out.Tables = append(out.Tables, t)
	}
	for i := range out.Tables {
		for j := range out.Tables[i].Columns {
			if fk := out.Tables[i].Columns[j].FK; fk != nil && !kept[fk.Table] {
				out.Tables[i].Columns[j].FK = nil
			}
		}
	}
	for _, r := range d.Relations {
		if kept[r.From] && kept[r.To] && visible(r.Evidence.Repo) {
			out.Relations = append(out.Relations, r)
		}
	}
	for _, q := range d.Queries {
		if visible(q.Repo) {
			ids := []string{}
			for _, id := range q.TableIDs {
				if kept[id] {
					ids = append(ids, id)
				}
			}
			q.TableIDs = ids
			out.Queries = append(out.Queries, q)
		}
	}
	for _, s := range d.Sensitive {
		if visible(s.Evidence.Repo) && (s.TableID == "" || kept[s.TableID]) {
			out.Sensitive = append(out.Sensitive, s)
		}
	}
	for _, db := range d.Databases {
		db.Repos = keep(db.Repos)
		db.Tables = 0
		for _, t := range out.Tables {
			if t.DB == db.ID {
				db.Tables++
			}
		}
		if db.Tables > 0 || len(db.Repos) > 0 {
			out.Databases = append(out.Databases, db)
		}
	}
	for _, k := range d.KeyPatterns {
		k.Readers, k.Writers = keep(k.Readers), keep(k.Writers)
		if len(k.Readers)+len(k.Writers) == 0 {
			continue
		}
		ev := []model.Evidence{}
		for _, e := range k.Evidence {
			if visible(e.Repo) {
				ev = append(ev, e)
			}
		}
		k.Evidence = ev
		out.KeyPatterns = append(out.KeyPatterns, k)
	}
	out.Coverage = d.Coverage.filter(visible, kept)
	if d.AI != nil {
		ai := *d.AI
		out.AI = &ai
		out.recountAI()
	}
	out.Normalize()
	return out
}
