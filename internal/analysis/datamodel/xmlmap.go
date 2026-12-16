package datamodel

import (
	"encoding/xml"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// XML/YAML mappings: Hibernate *.hbm.xml and Liquibase changelogs. Both are
// read with real parsers (encoding/xml, yaml.v3) that keep line numbers.

func xmlAttr(e xml.StartElement, name string) string {
	for _, a := range e.Attr {
		if a.Name.Local == name {
			return strings.TrimSpace(a.Value)
		}
	}
	return ""
}

// xmlWalk streams the elements of a document, with the line of each start tag.
func xmlWalk(raw string, start func(e xml.StartElement, line int), end func(name string)) {
	dec := xml.NewDecoder(strings.NewReader(raw))
	dec.Strict = false
	for {
		tok, err := dec.Token()
		if err != nil {
			return
		}
		switch t := tok.(type) {
		case xml.StartElement:
			line, _ := dec.InputPos()
			start(t, line)
		case xml.EndElement:
			if end != nil {
				end(t.Name.Local)
			}
		}
	}
}

func (x *extractor) evLine(s *src, line int) model.Evidence {
	return model.Evidence{Repo: x.repo, Path: s.Path, Line: line, Snippet: clipSnippet(s.lineText(line))}
}

// ---- Hibernate *.hbm.xml (source "jpa") ----

// parseHBM reads <class name table>, <id>, <property>, <many-to-one>,
// <composite-id>/<key-property> and many-to-many join tables of <set>/<bag>.
func (x *extractor) parseHBM(p, raw string) {
	s := newSrc(p, raw, styleC)
	type frame struct {
		name  string
		table *rawTable
		col   *rawCol // property waiting for a nested <column>
		join  *rawTable
		owner string // entity of the class that owns a <set>
	}
	var stack []frame
	top := func() *frame {
		if len(stack) == 0 {
			return nil
		}
		return &stack[len(stack)-1]
	}
	cur := func() *rawTable {
		for i := len(stack) - 1; i >= 0; i-- {
			if stack[i].table != nil {
				return stack[i].table
			}
		}
		return nil
	}
	curEntity := ""
	short := func(n string) string { return lastDotSeg(n) }
	xmlWalk(raw, func(e xml.StartElement, line int) {
		f := frame{name: e.Name.Local}
		ev := x.evLine(s, line)
		t := cur()
		switch e.Name.Local {
		case "class", "joined-subclass", "union-subclass", "subclass":
			name := xmlAttr(e, "name")
			if name == "" {
				name = xmlAttr(e, "entity-name")
			}
			table := xmlAttr(e, "table")
			if table == "" && e.Name.Local == "subclass" && t != nil {
				f.table = t // single-table inheritance: same table
				x.entities[short(name)] = t
				break
			}
			if table == "" {
				table = short(name)
			}
			nt := &rawTable{Name: table, Entity: short(name), Source: "jpa", PKKnown: true, Ev: ev}
			x.entities[short(name)] = nt
			x.tables = append(x.tables, nt)
			f.table, curEntity = nt, short(name)
			if e.Name.Local == "joined-subclass" && t != nil {
				f.owner = t.Entity // <key column> links to the parent table
			}
		case "id", "key-property":
			if t == nil {
				break
			}
			c := t.col(orStrX(xmlAttr(e, "column"), xmlAttr(e, "name")))
			c.PK, c.Nullable, c.Ev = true, false, ev
			c.Type = xmlAttr(e, "type")
			f.col = c
		case "property":
			if t == nil {
				break
			}
			c := t.col(orStrX(xmlAttr(e, "column"), xmlAttr(e, "name")))
			c.Ev, c.Type = ev, xmlAttr(e, "type")
			hbmFlags(c, e)
			f.col = c
		case "many-to-one", "one-to-one":
			if t == nil {
				break
			}
			if e.Name.Local == "one-to-one" && xmlAttr(e, "property-ref") == "" && xmlAttr(e, "constrained") != "true" {
				break // shared primary key without a column of its own
			}
			c := t.col(orStrX(xmlAttr(e, "column"), xmlAttr(e, "name")))
			c.Ev = ev
			hbmFlags(c, e)
			c.FKEntity, c.RelKind, c.Conf, c.Card = short(xmlAttr(e, "class")), RelORM, model.ConfHigh, "N:1"
			if e.Name.Local == "one-to-one" || xmlAttr(e, "unique") == "true" {
				c.Card = "1:1"
			}
			if c.FKEntity == "" {
				c.RelKind = ""
			}
			f.col = c
		case "set", "bag", "list", "idbag", "map":
			if jt := xmlAttr(e, "table"); jt != "" {
				f.join = &rawTable{Name: jt, Source: "jpa", Ev: ev}
				f.owner = curEntity
			}
		case "key":
			if pf := top(); pf != nil && pf.join != nil {
				c := pf.join.col(xmlAttr(e, "column"))
				c.PK, c.Nullable, c.Ev = true, false, ev
				c.FKEntity, c.RelKind, c.Conf, c.Card = pf.owner, RelORM, model.ConfHigh, "N:1"
				f.col = c
			} else if pf != nil && pf.name == "joined-subclass" && pf.table != nil && pf.owner != "" {
				c := pf.table.col(xmlAttr(e, "column"))
				c.PK, c.Nullable, c.Ev = true, false, ev
				c.FKEntity, c.RelKind, c.Conf, c.Card = pf.owner, RelORM, model.ConfHigh, "1:1"
				f.col = c
			}
		case "many-to-many":
			if pf := top(); pf != nil && pf.join != nil {
				c := pf.join.col(xmlAttr(e, "column"))
				c.PK, c.Nullable, c.Ev = true, false, ev
				c.FKEntity, c.RelKind, c.Conf, c.Card = short(xmlAttr(e, "class")), RelORM, model.ConfHigh, "N:1"
			}
		case "column":
			if pf := top(); pf != nil && pf.col != nil {
				if n := xmlAttr(e, "name"); n != "" {
					pf.col.Name = n
				}
				if v := xmlAttr(e, "sql-type"); v != "" {
					pf.col.Type = v
				}
				hbmFlags(pf.col, e)
			}
		}
		stack = append(stack, f)
	}, func(string) {
		if len(stack) == 0 {
			return
		}
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if f.join != nil && len(f.join.Columns) >= 2 {
			x.tables = append(x.tables, f.join)
		}
	})
}

func hbmFlags(c *rawCol, e xml.StartElement) {
	if xmlAttr(e, "not-null") == "true" {
		c.Nullable = false
	}
	if xmlAttr(e, "unique") == "true" {
		c.Unique = true
	}
}

func orStrX(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// ---- Liquibase changelogs (source "ddl") ----

func (x *extractor) lqTable(name string, ev model.Evidence) *rawTable {
	key := strings.ToLower(name)
	if key == "" {
		return &rawTable{} // not kept
	}
	if t, ok := x.lq[key]; ok {
		return t
	}
	if x.lq == nil {
		x.lq = map[string]*rawTable{}
	}
	t := &rawTable{Name: name, Source: "ddl", PKKnown: true, Ev: ev}
	x.lq[key] = t
	x.tables = append(x.tables, t)
	return t
}

// lqRef parses references="other(id)".
func lqRef(v string) (table, col string) {
	table, col, _ = strings.Cut(v, "(")
	return strings.TrimSpace(table), strings.TrimSpace(strings.TrimSuffix(col, ")"))
}

type lqColumn struct {
	name, typ           string
	pk, notNull, unique bool
	refTable, refCol    string
	line                int
}

func (x *extractor) lqAddColumn(s *src, t *rawTable, lc lqColumn) {
	if lc.name == "" {
		return
	}
	c := t.col(lc.name)
	c.Ev = x.evLine(s, lc.line)
	if lc.typ != "" {
		c.Type = lc.typ
	}
	c.PK = c.PK || lc.pk
	c.Unique = c.Unique || lc.unique
	c.Nullable = !lc.pk && !lc.notNull
	if lc.refTable != "" {
		c.FKTable, c.FKColumn, c.RelKind, c.Conf, c.Card = lc.refTable, lc.refCol, RelFK, model.ConfHigh, "N:1"
	}
}

func (x *extractor) lqForeignKey(s *src, base, cols, ref, refCols string, line int) {
	bc, rc := identList(cols), identList(refCols)
	if base == "" || ref == "" || len(bc) != 1 {
		return
	}
	ev := x.evLine(s, line)
	c := x.lqTable(base, ev).col(bc[0])
	c.FKTable, c.RelKind, c.Conf, c.Card, c.Ev = ref, RelFK, model.ConfHigh, "N:1", ev
	if len(rc) == 1 {
		c.FKColumn = rc[0]
	}
}

func (x *extractor) parseLiquibaseXML(p, raw string) {
	s := newSrc(p, raw, styleC)
	var table *rawTable
	var col *lqColumn
	flush := func() {
		if table != nil && col != nil {
			x.lqAddColumn(s, table, *col)
		}
		col = nil
	}
	xmlWalk(raw, func(e xml.StartElement, line int) {
		switch e.Name.Local {
		case "createTable", "addColumn":
			table = x.lqTable(xmlAttr(e, "tableName"), x.evLine(s, line))
		case "column":
			if table != nil {
				flush()
				col = &lqColumn{name: xmlAttr(e, "name"), typ: xmlAttr(e, "type"), line: line}
			}
		case "constraints":
			if col != nil {
				col.pk = xmlAttr(e, "primaryKey") == "true"
				col.notNull = xmlAttr(e, "nullable") == "false"
				col.unique = xmlAttr(e, "unique") == "true"
				if r := xmlAttr(e, "references"); r != "" {
					col.refTable, col.refCol = lqRef(r)
				}
				if r := xmlAttr(e, "referencedTableName"); r != "" {
					col.refTable, col.refCol = r, xmlAttr(e, "referencedColumnNames")
				}
			}
		case "addForeignKeyConstraint":
			x.lqForeignKey(s, xmlAttr(e, "baseTableName"), xmlAttr(e, "baseColumnNames"), xmlAttr(e, "referencedTableName"), xmlAttr(e, "referencedColumnNames"), line)
		case "addPrimaryKey":
			if cs := identList(xmlAttr(e, "columnNames")); len(cs) > 0 {
				t := x.lqTable(xmlAttr(e, "tableName"), x.evLine(s, line))
				for _, n := range cs {
					c := t.col(n)
					c.PK, c.Nullable = true, false
				}
			}
		}
	}, func(name string) {
		switch name {
		case "column":
			flush()
		case "createTable", "addColumn":
			flush()
			table = nil
		}
	})
}

func (x *extractor) parseLiquibaseYAML(p, raw string) {
	var root yaml.Node
	if yaml.Unmarshal([]byte(raw), &root) != nil {
		return
	}
	s := newSrc(p, raw, stylePy)
	get := func(n *yaml.Node, key string) *yaml.Node {
		if n == nil || n.Kind != yaml.MappingNode {
			return nil
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == key {
				return n.Content[i+1]
			}
		}
		return nil
	}
	str := func(n *yaml.Node, key string) string {
		if v := get(n, key); v != nil && v.Kind == yaml.ScalarNode {
			return v.Value
		}
		return ""
	}
	var walk func(n *yaml.Node)
	walk = func(n *yaml.Node) {
		if n == nil {
			return
		}
		if n.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(n.Content); i += 2 {
				k, v := n.Content[i], n.Content[i+1]
				switch k.Value {
				case "createTable", "addColumn":
					t := x.lqTable(str(v, "tableName"), x.evLine(s, k.Line))
					if cols := get(v, "columns"); cols != nil {
						for _, item := range cols.Content {
							cn := get(item, "column")
							if cn == nil {
								continue
							}
							lc := lqColumn{name: str(cn, "name"), typ: str(cn, "type"), line: cn.Line}
							if cons := get(cn, "constraints"); cons != nil {
								lc.pk = str(cons, "primaryKey") == "true"
								lc.notNull = str(cons, "nullable") == "false"
								lc.unique = str(cons, "unique") == "true"
								if r := str(cons, "references"); r != "" {
									lc.refTable, lc.refCol = lqRef(r)
								}
								if r := str(cons, "referencedTableName"); r != "" {
									lc.refTable, lc.refCol = r, str(cons, "referencedColumnNames")
								}
							}
							x.lqAddColumn(s, t, lc)
						}
					}
					continue
				case "addForeignKeyConstraint":
					x.lqForeignKey(s, str(v, "baseTableName"), str(v, "baseColumnNames"), str(v, "referencedTableName"), str(v, "referencedColumnNames"), k.Line)
					continue
				}
				walk(v)
			}
			return
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(&root)
}
