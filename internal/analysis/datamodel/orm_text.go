package datamodel

import (
	"go/ast"
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Text-parsed ORMs: GORM (Go structs), Prisma schemas, SQLAlchemy and Django.

// ---- GORM ----

var (
	goStructRe    = regexp.MustCompile(`\btype\s+(\w+)\s+struct\s*\{`)
	goTableNameRe = regexp.MustCompile(`func\s*\(\s*(?:\w+\s+)?\*?(\w+)\s*\)\s*TableName\(\s*\)\s*string\s*\{\s*return\s*"([^"]+)"`)
	goFieldRe     = regexp.MustCompile("^(\\w+)\\s+([\\w.*\\[\\]]+)\\s*(?:`([^`]*)`)?")
	goEmbedRe     = regexp.MustCompile(`^\*?gorm\.Model\b`)
	goGormTagRe   = regexp.MustCompile(`gorm:"([^"]*)"`)
	autoMigrateRe = regexp.MustCompile(`AutoMigrate\(([^)]*)\)`)
	amTypeRe      = regexp.MustCompile(`&(\w+)\{`)
)

type goStruct struct {
	s      *src
	name   string
	off    int
	fields []goField
	model  bool
}

type goField struct {
	name, typ, tag string
	raw            string // whole struct tag (bson, db, json…)
	off            int
}

func (x *extractor) parseGORM(files []*src) {
	tableNames := map[string]string{}
	migrated := map[string]bool{}
	var structs []*goStruct
	byName := map[string]*goStruct{}
	for _, s := range files {
		for _, m := range goTableNameRe.FindAllStringSubmatch(s.Text, -1) {
			tableNames[m[1]] = m[2]
		}
		for _, m := range autoMigrateRe.FindAllStringSubmatch(s.Text, -1) {
			for _, t := range amTypeRe.FindAllStringSubmatch(m[1], -1) {
				migrated[t[1]] = true
			}
		}
		for _, m := range goStructRe.FindAllStringSubmatchIndex(s.Text, -1) {
			open := m[1] - 1
			end := matchClose(s.Text, open)
			if end < 0 {
				continue
			}
			st := &goStruct{s: s, name: s.Text[m[2]:m[3]], off: m[0]}
			off := open + 1
			for _, ln := range strings.Split(s.Text[open+1:end], "\n") {
				t := strings.TrimSpace(ln)
				lead := strings.Index(ln, t)
				if goEmbedRe.MatchString(t) {
					st.model = true
					st.fields = append(st.fields, goField{name: "gorm.Model", off: off + lead})
				} else if fm := goFieldRe.FindStringSubmatch(t); fm != nil {
					f := goField{name: fm[1], typ: fm[2], raw: fm[3], off: off + lead}
					if tm := goGormTagRe.FindStringSubmatch(fm[3]); tm != nil {
						f.tag, st.model = tm[1], true
					}
					st.fields = append(st.fields, f)
				}
				off += len(ln) + 1
			}
			structs = append(structs, st)
			byName[st.name] = st
		}
	}
	x.goStructs = byName
	for _, st := range structs {
		if migrated[st.name] || tableNames[st.name] != "" {
			st.model = true
		}
	}
	tableOf := func(name string) string {
		if t := tableNames[name]; t != "" {
			return t
		}
		return plural(snake(name))
	}
	type hasOne struct {
		target *goStruct
		fk     string
		owner  string
		ev     model.Evidence
	}
	var hasOnes []hasOne
	fieldOf := func(st *goStruct, name string) bool {
		for _, f := range st.fields {
			if f.name == name {
				return true
			}
		}
		return false
	}
	for _, st := range structs {
		if !st.model {
			continue
		}
		t := &rawTable{Name: tableOf(st.name), Entity: st.name, Source: "gorm", Ev: x.ev(st.s, st.off)}
		x.entities[st.name] = t
		has := map[string]bool{}
		for _, f := range st.fields {
			has[f.name] = true
		}
		for _, f := range st.fields {
			ev := x.ev(st.s, f.off)
			if f.name == "gorm.Model" {
				for _, n := range []string{"id", "created_at", "updated_at", "deleted_at"} {
					c := t.col(n)
					c.Ev, c.Type = ev, "gorm.Model"
					if n == "id" {
						c.PK, c.Nullable, c.Type = true, false, "uint"
					}
				}
				continue
			}
			tags := gormTags(f.tag)
			if _, skip := tags["-"]; skip || !ast.IsExported(f.name) {
				continue // ignored or unexported: GORM does not map it
			}
			base := strings.TrimLeft(f.typ, "*")
			if target, ok := byName[strings.TrimLeft(strings.TrimPrefix(base, "[]"), "*")]; ok && target.model {
				if jt, ok := tags["many2many"]; ok && jt != "" {
					j := &rawTable{Name: jt, Source: "gorm", Ev: ev}
					for _, e := range []string{st.name, target.name} {
						c := j.col(snake(e) + "_id")
						c.PK, c.Nullable, c.FKEntity, c.RelKind, c.Conf, c.Card, c.Ev = true, false, e, RelORM, model.ConfHigh, "N:1", ev
					}
					x.tables = append(x.tables, j)
					continue
				}
				if strings.HasPrefix(base, "[]") {
					continue // has-many: the FK lives in the other struct
				}
				fk := tags["foreignKey"]
				if fk == "" {
					fk = f.name + "ID"
					if !has[fk] && target.name != st.name && fieldOf(target, st.name+"ID") {
						// has-one: Profile.UserID references users; no column here.
						hasOnes = append(hasOnes, hasOne{target: target, fk: st.name + "ID", owner: st.name, ev: ev})
						continue
					}
				} else if !has[fk] && fieldOf(target, fk) {
					hasOnes = append(hasOnes, hasOne{target: target, fk: fk, owner: st.name, ev: ev})
					continue
				}
				conf := model.ConfMedium
				if has[fk] || tags["foreignKey"] != "" {
					conf = model.ConfHigh
				}
				c := t.col(gormColName(st, fk))
				c.FKEntity, c.FKColumn, c.RelKind, c.Conf, c.Card = target.name, snakeOr(tags["references"]), RelORM, conf, "N:1"
				if c.Ev.Path == "" {
					c.Ev = ev
				}
				continue
			}
			c := t.col(gormColName(st, f.name))
			c.Ev = ev
			c.Type = f.typ
			if v := tags["type"]; v != "" {
				c.Type = v
			}
			_, pk := tags["primaryKey"]
			_, pk2 := tags["primary_key"]
			_, nn := tags["not null"]
			_, uq := tags["unique"]
			_, uqi := tags["uniqueIndex"]
			c.PK = pk || pk2 || f.name == "ID"
			c.Nullable = !c.PK && !nn
			c.Unique = c.Unique || uq || uqi
		}
		x.tables = append(x.tables, t)
	}
	for _, h := range hasOnes {
		t := x.entities[h.target.name]
		if t == nil {
			continue
		}
		c := t.col(gormColName(h.target, h.fk))
		if c.FKEntity == "" && c.FKTable == "" {
			c.FKEntity, c.RelKind, c.Conf, c.Card = h.owner, RelORM, model.ConfHigh, "N:1"
		}
	}
}

func snakeOr(s string) string {
	if s == "" {
		return ""
	}
	return snake(s)
}

// gormColName names the column of a struct field (column: tag or snake_case).
func gormColName(st *goStruct, field string) string {
	for _, f := range st.fields {
		if f.name == field {
			if v := gormTags(f.tag)["column"]; v != "" {
				return v
			}
		}
	}
	return snake(field)
}

func gormTags(tag string) map[string]string {
	out := map[string]string{}
	for _, p := range strings.Split(tag, ";") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		k, v, _ := strings.Cut(p, ":")
		k = strings.TrimSpace(k)
		switch strings.ToLower(k) {
		case "primarykey":
			k = "primaryKey"
		case "foreignkey":
			k = "foreignKey"
		case "uniqueindex":
			k = "uniqueIndex"
		case "not null":
			k = "not null"
		}
		out[k] = strings.TrimSpace(v)
	}
	return out
}

// ---- Prisma ----

var (
	prismaBlockRe   = regexp.MustCompile(`(?m)^\s*model\s+(\w+)\s*\{`)
	prismaProvider  = regexp.MustCompile(`(?s)datasource\s+\w+\s*\{[^}]*provider\s*=\s*"(\w+)"`)
	prismaMapRe     = regexp.MustCompile(`@map\(\s*(?:name\s*:\s*)?"([^"]+)"`)
	prismaMMapRe    = regexp.MustCompile(`@@map\(\s*(?:name\s*:\s*)?"([^"]+)"`)
	prismaRelRe     = regexp.MustCompile(`@relation\(([^)]*)\)`)
	prismaListArgRe = regexp.MustCompile(`(fields|references)\s*:\s*\[([^\]]*)\]`)
	prismaUniqueRe  = regexp.MustCompile(`@unique\b`)
	prismaIDRe      = regexp.MustCompile(`@id\b`)
	prismaCompIDRe  = regexp.MustCompile(`@@id\(\s*(?:fields\s*:\s*)?\[([^\]]*)\]`)
)

type prismaField struct {
	name, typ, attrs string
	off              int
}

func (x *extractor) parsePrisma(s *src) {
	if m := prismaProvider.FindStringSubmatch(s.Text); m != nil && x.hint == "" {
		x.hint = map[string]string{"postgresql": "postgres", "postgres": "postgres", "mysql": "mysql", "sqlserver": "sqlserver", "sqlite": "sqlite", "mongodb": "mongodb", "cockroachdb": "postgres"}[m[1]]
	}
	type pmodel struct {
		name, table string
		off         int
		fields      []prismaField
		block       string
	}
	var models []*pmodel
	byName := map[string]*pmodel{}
	for _, m := range prismaBlockRe.FindAllStringSubmatchIndex(s.Text, -1) {
		open := m[1] - 1
		end := matchClose(s.Text, open)
		if end < 0 {
			continue
		}
		pm := &pmodel{name: s.Text[m[2]:m[3]], off: m[2], block: s.Text[open+1 : end]}
		pm.table = pm.name
		if mm := prismaMMapRe.FindStringSubmatch(pm.block); mm != nil {
			pm.table = mm[1]
		}
		off := open + 1
		for _, ln := range strings.Split(pm.block, "\n") {
			t := strings.TrimSpace(ln)
			if f := strings.Fields(t); len(f) >= 2 && !strings.HasPrefix(t, "@@") && identRe.MatchString(f[0]) {
				pm.fields = append(pm.fields, prismaField{name: f[0], typ: f[1], attrs: strings.TrimSpace(t[len(f[0]):])[len(f[1]):], off: off + strings.Index(ln, t)})
			}
			off += len(ln) + 1
		}
		models = append(models, pm)
		byName[pm.name] = pm
	}
	colName := func(pm *pmodel, field string) string {
		for _, f := range pm.fields {
			if f.name == field {
				if mm := prismaMapRe.FindStringSubmatch(f.attrs); mm != nil {
					return mm[1]
				}
			}
		}
		return field
	}
	for _, pm := range models {
		t := &rawTable{Name: pm.table, Entity: pm.name, Source: "prisma", Ev: x.ev(s, pm.off)}
		x.entities[pm.name] = t
		x.entities[strings.ToLower(pm.name[:1])+pm.name[1:]] = t // prisma.user accessor
		var rels []prismaField
		for _, f := range pm.fields {
			base := strings.TrimRight(f.typ, "?[]")
			if _, isModel := byName[base]; isModel {
				rels = append(rels, f)
				continue
			}
			c := t.col(colName(pm, f.name))
			c.Type, c.Ev = strings.ToLower(base), x.ev(s, f.off)
			c.Nullable = strings.HasSuffix(f.typ, "?")
			c.PK = prismaIDRe.MatchString(f.attrs)
			c.Unique = prismaUniqueRe.MatchString(f.attrs)
			if c.PK {
				c.Nullable = false
			}
		}
		if cm := prismaCompIDRe.FindStringSubmatch(pm.block); cm != nil {
			for _, n := range strings.Split(cm[1], ",") {
				if n = strings.TrimSpace(n); n != "" {
					t.col(colName(pm, n)).PK = true
				}
			}
		}
		for _, f := range rels {
			rm := prismaRelRe.FindStringSubmatch(f.attrs)
			if rm == nil {
				continue
			}
			var fields, refs []string
			for _, lm := range prismaListArgRe.FindAllStringSubmatch(rm[1], -1) {
				var xs []string
				for _, v := range strings.Split(lm[2], ",") {
					if v = strings.TrimSpace(v); v != "" {
						xs = append(xs, v)
					}
				}
				if lm[1] == "fields" {
					fields = xs
				} else {
					refs = xs
				}
			}
			target := byName[strings.TrimRight(f.typ, "?[]")]
			for i, fld := range fields {
				c := t.col(colName(pm, fld))
				c.FKEntity, c.RelKind, c.Conf, c.Card, c.Ev = target.name, RelFK, model.ConfHigh, "N:1", x.ev(s, f.off)
				if i < len(refs) {
					c.FKColumn = colName(target, refs[i])
				}
				if c.Unique {
					c.Card = "1:1"
				}
			}
		}
		x.tables = append(x.tables, t)
	}
	// Implicit many-to-many: both sides are lists (Post.categories Category[],
	// Category.posts Post[]) without fields:. Prisma creates _<A>To<B> (models
	// in alphabetical order, or _<relation name>) with columns A and B.
	done := map[string]bool{}
	for _, pm := range models {
		for _, f := range pm.fields {
			if !strings.HasSuffix(f.typ, "[]") {
				continue
			}
			other := byName[strings.TrimSuffix(f.typ, "[]")]
			if other == nil || other == pm || prismaListArgRe.MatchString(f.attrs) {
				continue
			}
			relName := prismaRelName(f.attrs)
			back := false
			for _, g := range other.fields {
				if g.typ == pm.name+"[]" && prismaRelName(g.attrs) == relName {
					back = true
				}
			}
			if !back {
				continue
			}
			a, b := pm, other
			if b.name < a.name {
				a, b = b, a
			}
			name := "_" + a.name + "To" + b.name
			if relName != "" {
				name = "_" + relName
			}
			if done[name] {
				continue
			}
			done[name] = true
			j := &rawTable{Name: name, Source: "prisma", Ev: x.ev(s, f.off)}
			for _, p := range []struct {
				col string
				m   *pmodel
			}{{"A", a}, {"B", b}} {
				c := j.col(p.col)
				c.Nullable, c.FKEntity, c.RelKind, c.Conf, c.Card, c.Ev = false, p.m.name, RelFK, model.ConfHigh, "N:1", x.ev(s, f.off)
			}
			x.tables = append(x.tables, j)
		}
	}
}

var prismaRelNameRe = regexp.MustCompile(`@relation\(\s*(?:name\s*:\s*)?"(\w+)"`)

func prismaRelName(attrs string) string {
	if m := prismaRelNameRe.FindStringSubmatch(attrs); m != nil {
		return m[1]
	}
	return ""
}

// ---- SQLAlchemy and Django ----

var (
	pyClassRe      = regexp.MustCompile(`(?m)^([ \t]*)class\s+(\w+)\s*\(([^)]*)\)\s*:`)
	pyAssignRe     = regexp.MustCompile(`^(\w+)\s*(?::\s*([^=]+?))?\s*=\s*(.+)$`)
	pyCallRe       = regexp.MustCompile(`^([\w.]+)\s*\(`)
	pyTableCallRe  = regexp.MustCompile(`(?:\bop\.create_table|(?:^|[^\w.])(?:sa\.|sqlalchemy\.|db\.)?Table)\(\s*["'](\w+)["']`)
	pyFKRe         = regexp.MustCompile(`ForeignKey\(\s*["']([\w.]+)["']`)
	pyMappedOnlyRe = regexp.MustCompile(`^(\w+)\s*:\s*(?:\w+\.)?Mapped\[(.+)\]\s*$`)
	pyCollRe       = regexp.MustCompile(`^\s*(?:typing\.)?(?:List|list|Set|set|Dict|dict)\[`)
	pyOptionalRe   = regexp.MustCompile(`Optional\[|\|\s*None`)
	djangoFields   = regexp.MustCompile(`^(?:models\.)?(\w+Field|ForeignKey|OneToOneField|ManyToManyField)$`)
)

// pyStmt is a logical line of a class body (continuations joined).
type pyStmt struct {
	text string
	off  int
}

// pyBody returns the statements of the class whose header ends at hdrEnd,
// indented deeper than indent (only the first level).
func pyBody(text string, hdrEnd int, indent string) []pyStmt {
	var out []pyStmt
	lines := strings.SplitAfter(text[hdrEnd:], "\n")
	off := hdrEnd
	bodyIndent := -1
	var cur *pyStmt
	depth := 0
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		ind := len(ln) - len(strings.TrimLeft(ln, " \t"))
		if cur != nil {
			cur.text += " " + t
			depth += parenDelta(t)
			if depth <= 0 {
				out = append(out, *cur)
				cur, depth = nil, 0
			}
			off += len(ln)
			continue
		}
		if t == "" {
			off += len(ln)
			continue
		}
		if ind <= len(indent) {
			break
		}
		if bodyIndent < 0 {
			bodyIndent = ind
		}
		if ind == bodyIndent {
			st := pyStmt{text: t, off: off + ind}
			if d := parenDelta(t); d > 0 {
				cur, depth = &st, d
			} else {
				out = append(out, st)
			}
		}
		off += len(ln)
	}
	if cur != nil {
		out = append(out, *cur)
	}
	return out
}

func parenDelta(s string) int {
	d := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			switch c {
			case '\\':
				i++
			case quote:
				quote = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			quote = c
		case '(', '[', '{':
			d++
		case ')', ']', '}':
			d--
		}
	}
	return d
}

func (x *extractor) parsePython(s *src) {
	text := s.Text
	isDjango := strings.Contains(text, "models.Model")
	var djangoFKs []djPending
	var djangoM2M []djM2M
	djClasses := map[string]*djClass{}
	if isDjango {
		for _, m := range pyClassRe.FindAllStringSubmatchIndex(text, -1) {
			c := &djClass{name: text[m[4]:m[5]], bases: text[m[6]:m[7]], at: m[0] + len(text[m[2]:m[3]]), body: pyBody(text, m[1], text[m[2]:m[3]])}
			for _, st := range c.body {
				if strings.HasPrefix(st.text, "class Meta") {
					hdr := strings.Index(text[st.off:], ":") + st.off + 1
					for _, ms := range pyBody(text, hdr, strings.Repeat(" ", max(0, st.off-strings.LastIndexByte(text[:st.off], '\n')-1))) {
						if am := pyAssignRe.FindStringSubmatch(ms.text); am != nil {
							switch am[1] {
							case "abstract":
								c.abstract = strings.TrimSpace(am[3]) == "True"
							case "db_table":
								c.dbTable, _ = strValue(strings.TrimSpace(am[3]))
							}
						}
					}
				}
			}
			if _, dup := djClasses[c.name]; !dup {
				djClasses[c.name] = c
			}
		}
	}
	for _, m := range pyClassRe.FindAllStringSubmatchIndex(text, -1) {
		indent, name, bases := text[m[2]:m[3]], text[m[4]:m[5]], text[m[6]:m[7]]
		body := pyBody(text, m[1], indent)
		var tablename string
		for _, st := range body {
			if am := pyAssignRe.FindStringSubmatch(st.text); am != nil && am[1] == "__tablename__" {
				tablename, _ = strValue(am[3])
			}
		}
		if tablename == "" && flaskModel(bases, body) {
			// Flask-SQLAlchemy names the table after the class: OrderHeader → order_header.
			tablename = snake(name)
		}
		switch {
		case tablename != "":
			t := &rawTable{Name: tablename, Entity: name, Source: "sqlalchemy", Ev: x.ev(s, m[0]+len(indent))}
			for _, st := range body {
				am := pyAssignRe.FindStringSubmatch(st.text)
				if am == nil {
					// SQLAlchemy 2.0: an annotation alone is a column
					// (nickname: Mapped[Optional[str]]).
					if mm := pyMappedOnlyRe.FindStringSubmatch(st.text); mm != nil && !pyCollRe.MatchString(mm[2]) {
						c := t.col(mm[1])
						c.Ev, c.Type = x.ev(s, st.off), strings.TrimSpace(mm[2])
						c.Nullable = pyOptionalRe.MatchString(mm[2])
					}
					continue
				}
				cm := pyCallRe.FindStringSubmatch(am[3])
				if cm == nil {
					continue
				}
				fn := lastDotSeg(cm[1])
				if fn != "Column" && fn != "mapped_column" {
					continue
				}
				args := am[3][len(cm[0]):]
				if e := strings.LastIndexByte(args, ')'); e >= 0 {
					args = args[:e]
				}
				x.saColumn(s, t, am[1], am[2], args, st.off)
			}
			x.entities[name] = t
			x.tables = append(x.tables, t)
		case isDjango && djClasses[name] != nil && djClasses[name].isModel(djClasses, 0) && !djClasses[name].abstract:
			x.djangoModel(s, djClasses[name], djClasses, &djangoFKs, &djangoM2M)
		}
	}
	for _, p := range djangoFKs {
		if p.model == "self" {
			p.model = p.t.Entity
		}
		p.t.col(p.col).FKEntity = p.model
	}
	for _, m := range djangoM2M {
		x.djangoJoinTable(m)
	}
	// Core tables and Alembic migrations: Table("x", metadata, Column(...)) /
	// op.create_table("x", sa.Column(...)).
	for _, m := range pyTableCallRe.FindAllStringSubmatchIndex(text, -1) {
		open := strings.IndexByte(text[m[0]:], '(') + m[0]
		end := matchClose(text, open)
		if end < 0 {
			continue
		}
		t := &rawTable{Name: text[m[2]:m[3]], Source: "sqlalchemy", PKKnown: true, Ev: x.ev(s, m[2])}
		parts, offs := splitTop(text[open+1:end], ',')
		for i, p := range parts {
			tp := strings.TrimSpace(p)
			cm := pyCallRe.FindStringSubmatch(tp)
			if cm == nil {
				continue
			}
			args := tp[len(cm[0]):]
			if e := strings.LastIndexByte(args, ')'); e >= 0 {
				args = args[:e]
			}
			poff := open + 1 + offs[i] + (len(p) - len(strings.TrimLeft(p, " \t\r\n")))
			switch lastDotSeg(cm[1]) {
			case "Column":
				x.saColumn(s, t, "", "", args, poff)
			case "PrimaryKeyConstraint":
				for _, a := range posArgs(args) {
					if v, ok := strValue(a); ok {
						c := t.col(v)
						c.PK, c.Nullable = true, false
					}
				}
			case "ForeignKeyConstraint":
				ps := posArgs(args)
				if len(ps) >= 2 {
					local, remote := pyStrList(ps[0]), pyStrList(ps[1])
					for j, l := range local {
						if j < len(remote) {
							tbl, col, _ := strings.Cut(remote[j], ".")
							c := t.col(l)
							c.FKTable, c.FKColumn, c.RelKind, c.Conf, c.Card, c.Ev = tbl, col, RelFK, model.ConfHigh, "N:1", x.ev(s, poff)
						}
					}
				}
			}
		}
		x.tables = append(x.tables, t)
	}
}

// flaskModel reports a Flask-SQLAlchemy declarative model: a class extending
// db.Model (directly or next to mixins) that declares at least one Column.
func flaskModel(bases string, body []pyStmt) bool {
	if !regexp.MustCompile(`(?:^|[\s,(])(?:\w+\.)?Model\b`).MatchString(bases) || strings.Contains(bases, "models.Model") {
		return false
	}
	for _, st := range body {
		if strings.HasPrefix(strings.TrimSpace(st.text), "__abstract__") {
			return false
		}
	}
	for _, st := range body {
		if regexp.MustCompile(`=\s*(?:\w+\.)?(?:Column|mapped_column)\(`).MatchString(st.text) {
			return true
		}
	}
	return false
}

func pyStrList(s string) []string {
	var out []string
	for _, p := range strings.Split(strings.Trim(strings.TrimSpace(s), "[]()"), ",") {
		if v, ok := strValue(strings.TrimSpace(p)); ok && v != "" {
			out = append(out, v)
		}
	}
	return out
}

// saColumn adds a Column(...) / mapped_column(...) to t.
func (x *extractor) saColumn(s *src, t *rawTable, attr, annot, args string, off int) {
	name := attr
	pos := posArgs(args)
	typ := ""
	for _, p := range pos {
		if v, ok := strValue(p); ok {
			name = v
			continue
		}
		if pyFKRe.MatchString(p) || typ != "" {
			continue
		}
		typ = lastDotSeg(strings.SplitN(p, "(", 2)[0])
	}
	if name == "" {
		return
	}
	c := t.col(name)
	c.Ev, c.Type = x.ev(s, off), typ
	if typ == "" && annot != "" {
		c.Type = strings.TrimSpace(annot)
	}
	c.Nullable = true
	if annot != "" && strings.Contains(annot, "Mapped[") && !pyOptionalRe.MatchString(annot) {
		c.Nullable = false
	}
	if v, ok := kwArg(args, "nullable"); ok {
		c.Nullable = v == "True"
	}
	if v, ok := kwArg(args, "primary_key"); ok && v == "True" {
		c.PK, c.Nullable = true, false
	}
	if v, ok := kwArg(args, "unique"); ok && v == "True" {
		c.Unique = true
	}
	if fm := pyFKRe.FindStringSubmatch(args); fm != nil {
		tbl, col, _ := strings.Cut(fm[1], ".")
		c.FKTable, c.FKColumn, c.RelKind, c.Conf, c.Card = tbl, col, RelFK, model.ConfHigh, "N:1"
		if c.Unique {
			c.Card = "1:1"
		}
	}
}
