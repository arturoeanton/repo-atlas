package datamodel

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/detect"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// JPA / Hibernate. Classes are collected from every Java/Kotlin file first
// (an entity's @MappedSuperclass, @Embeddable or parent entity usually lives
// in another file) and resolved afterwards:
//   - @MappedSuperclass fields are copied into each entity below it;
//   - @Embedded / @EmbeddedId fields expand into the embeddable's columns
//     (the EmbeddedId ones are the primary key);
//   - entity inheritance follows the root's @Inheritance strategy:
//     SINGLE_TABLE (default) puts every subclass column in the root's table,
//     plus the discriminator; JOINED gives the subclass its own table whose id
//     references the parent's; TABLE_PER_CLASS repeats the inherited columns.

var (
	javaClassRe   = regexp.MustCompile(`\bclass\s+(\w+)(?:\s*<[^>{]*>)?(?:\s+extends\s+([\w.]+))?[^{;]*\{`)
	jpaInheritRe  = regexp.MustCompile(`InheritanceType\.(\w+)`)
	springRepoRe  = regexp.MustCompile(`\binterface\s+(\w+)\s+extends\s+[^{]*\b\w*(?:Repository|Dao)\w*\s*<`)
	jpqlPathJoin  = regexp.MustCompile(`(?i)\bJOIN\s+(?:FETCH\s+)?\w+\.\w+(?:\s+(?:AS\s+)?\w+)?`)
	jpaMethodName = regexp.MustCompile(`(\w+)\s*\(`)
)

type jpaClass struct {
	s                          *src
	name, parent               string
	hdr                        member
	at, open, closeIdx         int
	entity, mapped, embeddable bool
	table                      *rawTable
	resolved                   bool
}

// collectJPA records the classes of one file (called for every .java/.kt).
func (x *extractor) collectJPA(s *src) {
	if x.jpa == nil {
		x.jpa = map[string]*jpaClass{}
	}
	text := s.Text
	for _, m := range javaClassRe.FindAllStringSubmatchIndex(text, -1) {
		open := m[1] - 1
		closeIdx := matchClose(text, open)
		if closeIdx < 0 {
			continue
		}
		c := &jpaClass{s: s, name: text[m[2]:m[3]], at: m[0], open: open, closeIdx: closeIdx}
		if m[4] >= 0 {
			c.parent = lastDotSeg(text[m[4]:m[5]])
		}
		header, _ := regionBefore(text, m[0])
		header += "class" // annotations then the declaration, even without modifiers
		if hm := members(header, 0, len(header), langJava); len(hm) > 0 {
			c.hdr = hm[len(hm)-1]
		}
		c.entity = c.hdr.has("Entity")
		c.mapped = c.hdr.has("MappedSuperclass")
		c.embeddable = c.hdr.has("Embeddable")
		if !c.entity && !c.mapped && !c.embeddable {
			continue
		}
		if _, dup := x.jpa[c.name]; !dup {
			x.jpa[c.name] = c
			x.jpaOrder = append(x.jpaOrder, c.name)
		}
	}
	x.springQueries(s)
}

// jpaRoot returns the topmost entity of c's hierarchy (c itself if none).
func (x *extractor) jpaRoot(c *jpaClass) *jpaClass {
	root := c
	for p, n := x.jpa[c.parent], 0; p != nil && n < 20; p, n = x.jpa[p.parent], n+1 {
		if p.entity {
			root = p
		}
	}
	return root
}

func (x *extractor) jpaStrategy(root *jpaClass) string {
	if a, ok := root.hdr.ann("Inheritance"); ok {
		if m := jpaInheritRe.FindStringSubmatch(a.Args); m != nil {
			return m[1]
		}
	}
	return "SINGLE_TABLE"
}

func (x *extractor) jpaTableName(c *jpaClass) string {
	table := snake(c.name)
	if a, ok := c.hdr.ann("Entity"); ok {
		if v, ok := kwArg(a.Args, "name"); ok && v != "" {
			table = snake(v)
		}
	}
	if a, ok := c.hdr.ann("Table"); ok {
		if v, ok := kwArg(a.Args, "name"); ok && v != "" {
			table = strings.Trim(v, `"\`+"`")
		} else if ps := posArgs(a.Args); len(ps) > 0 {
			if v, ok := strValue(ps[0]); ok && v != "" {
				table = v
			}
		}
	}
	return table
}

// finishJPA builds the tables of the collected entities.
func (x *extractor) finishJPA() {
	for _, n := range x.jpaOrder {
		if c := x.jpa[n]; c.entity {
			x.jpaEntity(c)
		}
	}
}

func (x *extractor) jpaEntity(c *jpaClass) *rawTable {
	if c.resolved {
		return c.table
	}
	c.resolved = true
	root := x.jpaRoot(c)
	strategy := x.jpaStrategy(root)
	var t *rawTable
	if root != c && strategy == "SINGLE_TABLE" {
		t = x.jpaEntity(root)
		c.table = t
		x.entities[c.name] = t
		x.jpaAliases(c, t)
		x.jpaMembers(c, t, false)
		return t
	}
	t = &rawTable{Name: x.jpaTableName(c), Entity: c.name, Source: "jpa", Ev: x.ev(c.s, c.at)}
	c.table = t
	x.entities[c.name] = t
	x.jpaAliases(c, t)
	x.tables = append(x.tables, t)
	inherited := root != c && strategy == "TABLE_PER_CLASS"
	if root != c && strategy == "JOINED" {
		// The subclass table shares the parent's key and references it.
		parent := x.jpaEntity(x.nearestEntity(c))
		for _, pc := range parent.Columns {
			if !pc.PK {
				continue
			}
			col := t.col(pc.Name)
			col.Type, col.PK, col.Nullable, col.Ev = pc.Type, true, false, t.Ev
			col.FKTable, col.FKColumn, col.RelKind, col.Conf, col.Card = parent.Name, pc.Name, RelFK, model.ConfHigh, "1:1"
		}
	}
	// Ancestors first: mapped superclasses always, entities only per class.
	var chain []*jpaClass
	for p, n := x.jpa[c.parent], 0; p != nil && n < 20; p, n = x.jpa[p.parent], n+1 {
		chain = append([]*jpaClass{p}, chain...)
	}
	for _, p := range chain {
		if p.mapped || (p.entity && inherited) {
			x.jpaMembers(p, t, false)
		}
	}
	x.jpaMembers(c, t, false)
	if root == c && strategy == "SINGLE_TABLE" {
		hasSub := false
		for _, o := range x.jpa {
			if o != c && o.entity && x.jpaRoot(o) == c {
				hasSub = true
			}
		}
		name := ""
		if a, ok := c.hdr.ann("DiscriminatorColumn"); ok {
			if v, ok := kwArg(a.Args, "name"); ok && v != "" {
				name = v
			}
		}
		if name == "" && hasSub {
			name = "dtype"
		}
		if name != "" {
			col := t.col(name)
			col.Type, col.Ev = "discriminator", t.Ev
		}
	}
	return t
}

func (x *extractor) jpaAliases(c *jpaClass, t *rawTable) {
	if a, ok := c.hdr.ann("Entity"); ok {
		if v, ok := kwArg(a.Args, "name"); ok && v != "" {
			x.entities[v] = t
		}
	}
}

func (x *extractor) nearestEntity(c *jpaClass) *jpaClass {
	for p, n := x.jpa[c.parent], 0; p != nil && n < 20; p, n = x.jpa[p.parent], n+1 {
		if p.entity {
			return p
		}
	}
	return c
}

// jpaMembers adds the fields of class c to t, expanding embedded values.
func (x *extractor) jpaMembers(c *jpaClass, t *rawTable, pk bool) {
	for _, m := range members(c.s.Text, c.open+1, c.closeIdx, langJava) {
		if emb := x.jpaEmbedded(m); emb != nil && emb != c {
			before := len(t.Columns)
			x.jpaMembers(emb, t, pk || m.has("EmbeddedId"))
			if m.has("EmbeddedId") {
				for _, col := range t.Columns[before:] {
					col.PK, col.Nullable = true, false
				}
			}
			continue
		}
		before := len(t.Columns)
		x.jpaField(c.s, t, m)
		if pk {
			for _, col := range t.Columns[before:] {
				col.PK, col.Nullable = true, false
			}
		}
	}
}

// jpaEmbedded returns the embeddable class of an @Embedded / @EmbeddedId
// field (or of a field whose type is an @Embeddable class).
func (x *extractor) jpaEmbedded(m member) *jpaClass {
	decl := strings.TrimSpace(m.Decl)
	if i := strings.IndexByte(decl, '='); i >= 0 {
		decl = strings.TrimSpace(decl[:i])
	}
	if strings.Contains(decl, "(") || m.has("Transient") {
		return nil
	}
	fm := javaFieldRe.FindStringSubmatch(javaModsRe.ReplaceAllString(decl, ""))
	if fm == nil {
		return nil
	}
	c := x.jpa[lastDotSeg(fm[1])]
	if c == nil || !c.embeddable {
		return nil
	}
	return c
}

// springQueries reads the @Query annotations of Spring Data repositories:
// JPQL names entities (mapped to tables when the model is built), native
// queries name tables.
func (x *extractor) springQueries(s *src) {
	text := s.Text
	for _, rm := range springRepoRe.FindAllStringSubmatchIndex(text, -1) {
		iface := text[rm[2]:rm[3]]
		open := strings.IndexByte(text[rm[0]:], '{') + rm[0]
		end := matchClose(text, open)
		if end < 0 {
			continue
		}
		for _, m := range members(text, open+1, end, langJava) {
			a, ok := m.ann("Query")
			if !ok {
				continue
			}
			val := ""
			if v, ok := kwArg(a.Args, "value"); ok {
				val = v
			} else if ps := posArgs(a.Args); len(ps) > 0 {
				val = ps[0]
			}
			if sv, ok := strValue(val); ok {
				val = sv
			} else if strings.ContainsAny(val, `"'`) {
				val, _ = literals(val) // "SELECT … " + "WHERE …"
			}
			sql := strings.Join(strings.Fields(val), " ")
			if sql == "" {
				continue
			}
			native := false
			if v, ok := kwArg(a.Args, "nativeQuery"); ok && isTrue(v) {
				native = true
			}
			parse := sql
			if !native {
				parse = jpqlPathJoin.ReplaceAllString(sql, " ")
			}
			reads, writes := detect.SQLTables(parse)
			q := rawQuery{Names: append(writes, reads...)}
			q.Op = sqlOp(sql)
			q.Access = "read"
			if len(writes) > 0 || q.Op != "SELECT" {
				q.Access = "write"
			}
			q.ORM = "jpa"
			if native {
				q.ORM = "raw"
			}
			q.SQL = sql
			if len(q.SQL) > MaxSQL {
				q.SQL = q.SQL[:MaxSQL] + "…"
			}
			name := ""
			if mm := jpaMethodName.FindStringSubmatch(m.Decl); mm != nil {
				name = mm[1]
			}
			q.Function = iface + "." + name
			ev := x.ev(s, m.Off)
			// The annotation is the evidence: find its line above the method.
			if i := strings.LastIndex(text[:m.Off], "@Query"); i >= 0 {
				ev = x.ev(s, i)
			}
			q.Evidence = ev
			q.Repo = x.repo
			q.ID = fmt.Sprintf("q:%s/%s:%d:Query", x.repo, s.Path, ev.Line)
			x.ormQueries = append(x.ormQueries, q)
		}
	}
}
