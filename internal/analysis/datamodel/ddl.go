package datamodel

import (
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// rawTable is a table as one source (a DDL file or an ORM class) declares it.
type rawTable struct {
	Name    string
	Entity  string
	Source  string // ddl | jpa | ef | gorm | prisma | sqlalchemy | typeorm | django | mongodb | couchbase | dynamodb | elasticsearch
	Engine  string // NoSQL engine (overrides the per-file database kind)
	Kind    string // NoSQL entity kind: collection | bucket | keyspace | index | table
	Columns []*rawCol
	// PKKnown: the source declares primary keys explicitly (DDL), so a table
	// without one is a finding.
	PKKnown bool
	Ev      model.Evidence
}

// rawCol is a column of a rawTable. FKEntity is set when the target is an ORM
// class to be resolved to its table later.
type rawCol struct {
	Name     string
	Type     string
	PK       bool
	Unique   bool
	Nullable bool
	FKTable  string
	FKEntity string
	FKColumn string
	RelKind  string // fk | orm
	Conf     string
	Card     string // N:1 | 1:1
	Ev       model.Evidence
	prop     string // source property name when it differs from the column (EF snapshot)
}

// find returns the column named name (case-insensitive), or nil.
func (t *rawTable) find(name string) *rawCol {
	for _, c := range t.Columns {
		if strings.EqualFold(c.Name, name) {
			return c
		}
	}
	return nil
}

// dropCol removes a column (ALTER TABLE … DROP COLUMN).
func (t *rawTable) dropCol(name string) {
	for i, c := range t.Columns {
		if strings.EqualFold(c.Name, name) {
			t.Columns = append(t.Columns[:i], t.Columns[i+1:]...)
			return
		}
	}
}

func (t *rawTable) col(name string) *rawCol {
	for _, c := range t.Columns {
		if strings.EqualFold(c.Name, name) {
			return c
		}
	}
	c := &rawCol{Name: name, Nullable: true}
	t.Columns = append(t.Columns, c)
	return c
}

const sqlIdentPat = `((?:[\w$]+|"[^"]+"|` + "`[^`]+`" + `|\[[^\]]+\])(?:\s*\.\s*(?:[\w$]+|"[^"]+"|` + "`[^`]+`" + `|\[[^\]]+\]))*)`

var (
	createTableRe = regexp.MustCompile(`(?i)\bCREATE\s+(?:OR\s+REPLACE\s+)?(?:(?:GLOBAL|LOCAL)\s+)?(?:(?:TEMP|TEMPORARY|UNLOGGED)\s+)?TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?` + sqlIdentPat + `\s*\(`)
	alterTableRe  = regexp.MustCompile(`(?i)\bALTER\s+TABLE\s+(?:IF\s+EXISTS\s+)?(?:ONLY\s+)?` + sqlIdentPat + `\s+`)
	refRe         = regexp.MustCompile(`(?i)\bREFERENCES\s+` + sqlIdentPat + `\s*(?:\(\s*([^)]*)\))?`)
	notNullRe     = regexp.MustCompile(`(?i)\bNOT\s+NULL\b`)
	pkRe          = regexp.MustCompile(`(?i)\bPRIMARY\s+KEY\b`)
	uniqueRe      = regexp.MustCompile(`(?i)\bUNIQUE\b`)
	colKwRe       = regexp.MustCompile(`(?i)\b(?:NOT|NULL|PRIMARY|UNIQUE|REFERENCES|DEFAULT|CHECK|CONSTRAINT|GENERATED|AUTO_INCREMENT|AUTOINCREMENT|IDENTITY|COLLATE|COMMENT|ON)\b`)
	tblConsRe     = regexp.MustCompile(`(?i)^(?:CONSTRAINT\s+\S+\s+)?(PRIMARY\s+KEY|FOREIGN\s+KEY|UNIQUE|CHECK|EXCLUDE|INDEX|KEY|FULLTEXT|SPATIAL|LIKE)\b`)
	consColsRe    = regexp.MustCompile(`\(([^)]*)\)`)
	addColRe      = regexp.MustCompile(`(?i)^ADD\s+(?:COLUMN\s+)?(?:IF\s+NOT\s+EXISTS\s+)?`)
	strLitPosRe   = regexp.MustCompile("(?s)\"\"\"(.*?)\"\"\"|'''(.*?)'''|`([^`]*)`|\"((?:[^\"\\\\\\n]|\\\\.)*)\"|'((?:[^'\\\\\\n]|\\\\.)*)'")
	dropTableRe   = regexp.MustCompile(`(?i)\bDROP\s+TABLE\s+(?:IF\s+EXISTS\s+)?(` + sqlIdentPat[1:len(sqlIdentPat)-1] + `(?:\s*,\s*` + sqlIdentPat[1:len(sqlIdentPat)-1] + `)*)`)
	renameTableRe = regexp.MustCompile(`(?i)\bRENAME\s+TABLE\s+` + sqlIdentPat + `\s+TO\s+` + sqlIdentPat)
	dropColRe     = regexp.MustCompile(`(?i)^DROP\s+(?:COLUMN\s+)?(?:IF\s+EXISTS\s+)?([\w$]+|"[^"]+"|` + "`[^`]+`" + `|\[[^\]]+\])\s*(?:CASCADE|RESTRICT)?\s*$`)
	renameColRe   = regexp.MustCompile(`(?i)^RENAME\s+(?:COLUMN\s+)?([\w$]+|"[^"]+"|` + "`[^`]+`" + `)\s+TO\s+([\w$]+|"[^"]+"|` + "`[^`]+`" + `)\s*$`)
	renameToRe    = regexp.MustCompile(`(?i)^RENAME\s+TO\s+` + sqlIdentPat + `\s*$`)
	nullChangeRe  = regexp.MustCompile(`(?i)^(?:ALTER|MODIFY)\s+(?:COLUMN\s+)?([\w$]+|"[^"]+"|` + "`[^`]+`" + `)\s+(SET|DROP)\s+NOT\s+NULL\b`)
	ddlHintRe     = regexp.MustCompile(`(?i)\b(?:CREATE|ALTER|DROP|RENAME)\s+TABLE\b`)
)

// ddlParser accumulates the tables a repo's DDL declares (ALTER statements
// may target tables created in an earlier migration).
type ddlParser struct {
	repo   string
	tables map[string]*rawTable // lowercased name
	order  []string
}

func newDDLParser(repo string) *ddlParser {
	return &ddlParser{repo: repo, tables: map[string]*rawTable{}}
}

func (p *ddlParser) table(name string, ev model.Evidence) *rawTable {
	k := strings.ToLower(name)
	if t, ok := p.tables[k]; ok {
		return t
	}
	t := &rawTable{Name: name, Source: "ddl", PKKnown: true, Ev: ev}
	p.tables[k] = t
	p.order = append(p.order, k)
	return t
}

func (p *ddlParser) result() []*rawTable {
	out := make([]*rawTable, 0, len(p.order))
	for _, k := range p.order {
		out = append(out, p.tables[k])
	}
	return out
}

func (p *ddlParser) ev(s *src, off int) model.Evidence {
	l := s.line(off)
	return model.Evidence{Repo: p.repo, Path: s.Path, Line: l, Snippet: clipSnippet(s.lineText(l))}
}

// downMarkers start the rollback section of a migration file (goose, dbmate,
// sql-migrate): what follows undoes the file and is not the schema.
var downMarkers = []string{"-- +goose Down", "-- migrate:down", "-- +migrate Down"}

// parseFile parses a .sql file.
func (p *ddlParser) parseFile(s *src) {
	text := s.Text
	for _, mk := range downMarkers {
		if i := strings.Index(s.Raw, mk); i >= 0 && i < len(text) {
			text = text[:i] + strings.Repeat(" ", len(text)-i)
		}
	}
	p.parse(s, text, 0)
}

// IsDownMigration tells whether a .sql file only undoes a migration
// (golang-migrate *.down.sql, Flyway U<version>__ undo scripts).
func IsDownMigration(p string) bool {
	base := strings.ToLower(path.Base(p))
	return strings.HasSuffix(base, ".down.sql") || len(base) > 1 && base[0] == 'u' && base[1] >= '0' && base[1] <= '9' && strings.Contains(base, "__")
}

// parseEmbedded parses DDL written inside string literals of a code file
// (migrations as Go/Python/JS strings).
func (p *ddlParser) parseEmbedded(s *src) {
	if !ddlHintRe.MatchString(s.Text) {
		return
	}
	for _, m := range strLitPosRe.FindAllStringSubmatchIndex(s.Text, -1) {
		for g := 2; g+1 < len(m); g += 2 {
			if m[g] < 0 {
				continue
			}
			body := s.Raw[m[g]:m[g+1]]
			if ddlHintRe.MatchString(body) {
				p.parse(s, body, m[g])
			}
		}
	}
}

// parse reads the CREATE TABLE, ALTER TABLE, DROP TABLE and RENAME TABLE
// statements in text (whose offset 0 is at base in the file) in order, so a
// migration history ends in its latest state.
func (p *ddlParser) parse(s *src, text string, base int) {
	type stmt struct {
		off  int
		kind byte // c(reate) a(lter) d(rop) r(ename)
		m    []int
	}
	var stmts []stmt
	for _, m := range createTableRe.FindAllStringSubmatchIndex(text, -1) {
		stmts = append(stmts, stmt{m[0], 'c', m})
	}
	for _, m := range alterTableRe.FindAllStringSubmatchIndex(text, -1) {
		stmts = append(stmts, stmt{m[0], 'a', m})
	}
	for _, m := range dropTableRe.FindAllStringSubmatchIndex(text, -1) {
		stmts = append(stmts, stmt{m[0], 'd', m})
	}
	for _, m := range renameTableRe.FindAllStringSubmatchIndex(text, -1) {
		stmts = append(stmts, stmt{m[0], 'r', m})
	}
	sort.Slice(stmts, func(i, j int) bool { return stmts[i].off < stmts[j].off })
	for _, st := range stmts {
		m := st.m
		switch st.kind {
		case 'c':
			p.create(s, text, base, m)
		case 'a':
			p.alter(s, text, base, m)
		case 'd':
			for _, n := range identList(text[m[2]:m[3]]) {
				p.drop(n)
			}
		case 'r':
			p.rename(unquoteIdent(text[m[2]:m[3]]), unquoteIdent(text[m[4]:m[5]]))
		}
	}
}

func (p *ddlParser) create(s *src, text string, base int, m []int) {
	open := m[1] - 1
	closeIdx := matchClose(text, open)
	if closeIdx < 0 {
		return
	}
	name := unquoteIdent(text[m[2]:m[3]])
	if name == "" {
		return
	}
	t := p.table(name, p.ev(s, base+m[2]))
	body := text[open+1 : closeIdx]
	items, offs := splitTop(body, ',')
	for i, it := range items {
		lead := len(it) - len(strings.TrimLeft(it, " \t\r\n"))
		p.item(t, strings.TrimSpace(it), p.ev(s, base+open+1+offs[i]+lead))
	}
}

func (p *ddlParser) drop(name string) {
	k := strings.ToLower(name)
	if _, ok := p.tables[k]; !ok {
		return
	}
	delete(p.tables, k)
	for i, o := range p.order {
		if o == k {
			p.order = append(p.order[:i], p.order[i+1:]...)
			break
		}
	}
}

func (p *ddlParser) rename(from, to string) {
	k, nk := strings.ToLower(from), strings.ToLower(to)
	t, ok := p.tables[k]
	if !ok || to == "" || k == nk {
		return
	}
	p.drop(to)
	delete(p.tables, k)
	t.Name = to
	p.tables[nk] = t
	for i, o := range p.order {
		if o == k {
			p.order[i] = nk
		}
	}
}

func (p *ddlParser) alter(s *src, text string, base int, m []int) {
	name := unquoteIdent(text[m[2]:m[3]])
	rest := text[m[1]:]
	end := strings.IndexByte(rest, ';')
	if end < 0 {
		end = len(rest)
	}
	stmt := rest[:end]
	actions, offs := splitTop(stmt, ',')
	var t *rawTable
	for i, a := range actions {
		lead := len(a) - len(strings.TrimLeft(a, " \t\r\n"))
		a = strings.TrimSpace(a)
		ev := p.ev(s, base+m[1]+offs[i]+lead)
		up := strings.ToUpper(a)
		switch {
		case strings.HasPrefix(up, "ADD"):
			if t == nil {
				t = p.table(name, p.ev(s, base+m[2]))
			}
			if loc := addColRe.FindStringIndex(a); loc != nil && !tblConsRe.MatchString(a[loc[1]:]) {
				p.item(t, a[loc[1]:], ev)
				continue
			}
			p.item(t, strings.TrimSpace(a[3:]), ev)
		case strings.HasPrefix(up, "DROP"):
			if dm := dropColRe.FindStringSubmatch(a); dm != nil {
				if tt, ok := p.tables[strings.ToLower(name)]; ok {
					tt.dropCol(unquoteIdent(dm[1]))
				}
			}
		case strings.HasPrefix(up, "RENAME"):
			if rm := renameColRe.FindStringSubmatch(a); rm != nil {
				if tt, ok := p.tables[strings.ToLower(name)]; ok {
					if c := tt.find(unquoteIdent(rm[1])); c != nil {
						c.Name, c.Ev = unquoteIdent(rm[2]), ev
					}
				}
			} else if rm := renameToRe.FindStringSubmatch(a); rm != nil {
				p.rename(name, unquoteIdent(rm[1]))
				name = unquoteIdent(rm[1])
			}
		case strings.HasPrefix(up, "ALTER") || strings.HasPrefix(up, "MODIFY"):
			if nm := nullChangeRe.FindStringSubmatch(a); nm != nil {
				if tt, ok := p.tables[strings.ToLower(name)]; ok {
					if c := tt.find(unquoteIdent(nm[1])); c != nil {
						c.Nullable = strings.EqualFold(nm[2], "DROP")
					}
				}
			}
		}
	}
}

// item applies one element of a CREATE TABLE body (a column or a table
// constraint) to t.
func (p *ddlParser) item(t *rawTable, it string, ev model.Evidence) {
	if it == "" {
		return
	}
	if cm := tblConsRe.FindStringSubmatch(it); cm != nil {
		kind := strings.ToUpper(strings.Join(strings.Fields(cm[1]), " "))
		cols := consColsRe.FindStringSubmatch(it)
		if cols == nil {
			return
		}
		names := identList(cols[1])
		switch kind {
		case "PRIMARY KEY":
			for _, n := range names {
				c := t.col(n)
				c.PK, c.Nullable = true, false
				if c.Ev.Path == "" {
					c.Ev = ev
				}
			}
		case "UNIQUE":
			if len(names) == 1 {
				t.col(names[0]).Unique = true
			}
		case "FOREIGN KEY":
			rm := refRe.FindStringSubmatch(it)
			if rm == nil {
				return
			}
			target := unquoteIdent(rm[1])
			tcols := identList(rm[2])
			for i, n := range names {
				c := t.col(n)
				c.FKTable, c.RelKind, c.Conf, c.Card = target, RelFK, model.ConfHigh, "N:1"
				if i < len(tcols) {
					c.FKColumn = tcols[i]
				}
				c.Ev = ev
			}
		}
		return
	}
	fields := strings.Fields(it)
	name := unquoteIdent(fields[0])
	if name == "" {
		return
	}
	rest := strings.TrimSpace(it[len(fields[0]):])
	c := t.col(name)
	c.Ev = ev
	typ := rest
	if loc := colKwRe.FindStringIndex(rest); loc != nil {
		typ = rest[:loc[0]]
	}
	c.Type = strings.ToLower(strings.Join(strings.Fields(typ), " "))
	if notNullRe.MatchString(rest) {
		c.Nullable = false
	}
	if pkRe.MatchString(rest) {
		c.PK, c.Nullable = true, false
	}
	if uniqueRe.MatchString(rest) {
		c.Unique = true
	}
	if rm := refRe.FindStringSubmatch(rest); rm != nil {
		c.FKTable, c.RelKind, c.Conf, c.Card = unquoteIdent(rm[1]), RelFK, model.ConfHigh, "N:1"
		if cols := identList(rm[2]); len(cols) > 0 {
			c.FKColumn = cols[0]
		}
	}
}

func identList(s string) []string {
	var out []string
	for _, x := range strings.Split(s, ",") {
		x = strings.TrimSpace(x)
		if f := strings.Fields(x); len(f) > 0 {
			x = f[0] // "id ASC"
		}
		if x = unquoteIdent(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func clipSnippet(s string) string {
	if len(s) > 160 {
		return s[:160] + "…"
	}
	return s
}
