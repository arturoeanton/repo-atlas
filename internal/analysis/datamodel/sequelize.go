package datamodel

import (
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Sequelize models: sequelize.define('User', {…}, {…}) and
// class X extends Model + X.init({…}, {…}). Defaults follow Sequelize v6:
// table = plural of the model name (tableName / freezeTableName override),
// an `id` primary key when no attribute is one, createdAt/updatedAt unless
// timestamps: false (deletedAt when paranoid), snake_case with underscored.
// Associations (belongsTo, hasOne, hasMany, belongsToMany) are applied once
// every file was read, since they usually live in models/index.js.

var (
	seqDefineRe = regexp.MustCompile(`(?:(?:const|let|var)\s+(\w+)\s*=\s*)?\b\w+\.define\(\s*['"](\w+)['"]\s*,\s*\{`)
	seqInitRe   = regexp.MustCompile(`\b(\w+)\.init\(\s*\{`)
	seqAssocRe  = regexp.MustCompile(`\b(\w+)\.(belongsTo|hasOne|hasMany|belongsToMany)\(\s*(\w+)\s*(?:,\s*\{)?`)
	seqClassRe  = regexp.MustCompile(`\bclass\s+(\w+)\s+extends\s+(?:\w+\.)?Model\b`)
)

type seqModel struct {
	name       string // model name
	t          *rawTable
	underscore bool
}

type seqAssoc struct {
	from, kind, to string
	opts           string
	ev             model.Evidence
}

// parseSequelize reads the models and associations of a JS/TS file.
func (x *extractor) parseSequelize(s *src) {
	text := s.Text
	if !strings.Contains(text, "sequelize") && !strings.Contains(text, "Sequelize") {
		return
	}
	if x.seqModels == nil {
		x.seqModels = map[string]*seqModel{}
	}
	for _, m := range seqDefineRe.FindAllStringSubmatchIndex(text, -1) {
		name := text[m[4]:m[5]]
		attrsOpen := m[1] - 1
		attrs, end := callArgs(text, attrsOpen)
		if end < 0 {
			continue
		}
		opts := seqOpts(text, end)
		sm := x.seqModel(s, name, attrs, attrsOpen, opts, m[0])
		if m[2] >= 0 {
			x.seqModels[text[m[2]:m[3]]] = sm
		}
	}
	classes := map[string]bool{}
	for _, m := range seqClassRe.FindAllStringSubmatch(text, -1) {
		classes[m[1]] = true
	}
	for _, m := range seqInitRe.FindAllStringSubmatchIndex(text, -1) {
		cls := text[m[2]:m[3]]
		if !classes[cls] {
			continue
		}
		attrsOpen := m[1] - 1
		attrs, end := callArgs(text, attrsOpen)
		if end < 0 {
			continue
		}
		opts := seqOpts(text, end)
		name := cls
		if v, ok := kwArgColon(opts, "modelName"); ok {
			if sv, ok := strValue(v); ok && sv != "" {
				name = sv
			}
		}
		x.seqModels[cls] = x.seqModel(s, name, attrs, attrsOpen, opts, m[0])
	}
	for _, m := range seqAssocRe.FindAllStringSubmatchIndex(text, -1) {
		a := seqAssoc{from: text[m[2]:m[3]], kind: text[m[4]:m[5]], to: text[m[6]:m[7]], ev: x.ev(s, m[0])}
		if strings.HasSuffix(text[m[0]:m[1]], "{") {
			if body, end := callArgs(text, m[1]-1); end >= 0 {
				a.opts = body
			}
		}
		x.seqAssocs = append(x.seqAssocs, a)
	}
}

// seqOpts returns the options object after the attributes ("" if none).
func seqOpts(text string, attrsEnd int) string {
	rest := text[attrsEnd+1:]
	trim := strings.TrimLeft(rest, " \t\r\n")
	if !strings.HasPrefix(trim, ",") {
		return ""
	}
	trim = strings.TrimLeft(trim[1:], " \t\r\n")
	if !strings.HasPrefix(trim, "{") {
		return ""
	}
	open := attrsEnd + 1 + (len(rest) - len(trim))
	body, end := callArgs(text, open)
	if end < 0 {
		return ""
	}
	return body
}

func (x *extractor) seqModel(s *src, name, attrs string, attrsOpen int, opts string, at int) *seqModel {
	if sm, ok := x.seqModels[name]; ok {
		return sm
	}
	optBool := func(k string) (bool, bool) {
		v, ok := kwArgColon(opts, k)
		return ok && strings.HasPrefix(v, "true"), ok
	}
	underscored, _ := optBool("underscored")
	table := plural(name)
	if freeze, _ := optBool("freezeTableName"); freeze {
		table = name
	}
	if v, ok := kwArgColon(opts, "tableName"); ok {
		if sv, ok := strValue(v); ok && sv != "" {
			table = sv
		}
	}
	t := &rawTable{Name: table, Entity: name, Source: "sequelize", Ev: x.ev(s, at)}
	sm := &seqModel{name: name, t: t, underscore: underscored}
	parts, offs := splitTop(attrs, ',')
	hasPK := false
	for i, p := range parts {
		k, v, ok := strings.Cut(p, ":")
		if !ok {
			continue
		}
		key := strings.Trim(strings.TrimSpace(k), `'"`)
		if !identRe.MatchString(key) {
			continue
		}
		v = strings.TrimSpace(v)
		lead := len(p) - len(strings.TrimLeft(p, " \t\r\n"))
		col, typ := key, v
		nullable, pk, unique := true, false, false
		var refModel, refKey string
		if strings.HasPrefix(v, "{") {
			inner := strings.TrimSuffix(strings.TrimPrefix(v, "{"), "}")
			typ, _ = kwArgColon(inner, "type")
			if f, ok := kwArgColon(inner, "field"); ok {
				if sv, ok := strValue(f); ok && sv != "" {
					col = sv
				}
			}
			if an, ok := kwArgColon(inner, "allowNull"); ok && strings.HasPrefix(an, "false") {
				nullable = false
			}
			if pv, ok := kwArgColon(inner, "primaryKey"); ok && strings.HasPrefix(pv, "true") {
				pk = true
			}
			if uv, ok := kwArgColon(inner, "unique"); ok && !strings.HasPrefix(uv, "false") {
				unique = true
			}
			if rv, ok := kwArgColon(inner, "references"); ok && strings.HasPrefix(rv, "{") {
				rin := strings.TrimSuffix(strings.TrimPrefix(rv, "{"), "}")
				if mv, ok := kwArgColon(rin, "model"); ok {
					refModel, _ = strValue(mv)
				}
				if kv, ok := kwArgColon(rin, "key"); ok {
					refKey, _ = strValue(kv)
				}
			}
		}
		if col == key && underscored {
			col = snake(key)
		}
		c := t.col(col)
		c.Type, c.Nullable, c.PK, c.Unique, c.Ev = strings.TrimPrefix(typ, "DataTypes."), nullable && !pk, pk, unique, x.ev(s, attrsOpen+1+offs[i]+lead)
		hasPK = hasPK || pk
		if refModel != "" {
			c.FKTable, c.FKColumn, c.RelKind, c.Conf, c.Card = refModel, refKey, RelFK, model.ConfHigh, "N:1"
		}
	}
	if !hasPK {
		id := t.col("id")
		id.PK, id.Nullable, id.Type, id.Ev = true, false, "INTEGER", t.Ev
		t.Columns = append([]*rawCol{id}, t.Columns[:len(t.Columns)-1]...)
	}
	ts, set := optBool("timestamps")
	if ts || !set {
		names := []string{"createdAt", "updatedAt"}
		if p, _ := optBool("paranoid"); p {
			names = append(names, "deletedAt")
		}
		for _, n := range names {
			if underscored {
				n = snake(n)
			}
			c := t.col(n)
			c.Type, c.Nullable, c.Ev = "DATE", strings.HasPrefix(n, "deleted"), t.Ev
		}
	}
	x.seqModels[name] = sm
	x.entities[name] = t
	x.tables = append(x.tables, t)
	return sm
}

// finishSequelize applies the associations.
func (x *extractor) finishSequelize() {
	fkName := func(sm *seqModel, base string) string {
		n := strings.ToLower(base[:1]) + base[1:] + "Id"
		if strings.ToUpper(base[:1]) == base[:1] && !strings.Contains(base, "_") {
			n = base + "Id" // model names keep their case: UserId
		}
		if sm.underscore {
			return snake(n)
		}
		return n
	}
	optStr := func(opts, key string) string {
		v, ok := kwArgColon(opts, key)
		if !ok {
			return ""
		}
		if sv, ok := strValue(v); ok {
			return sv
		}
		if strings.HasPrefix(v, "{") { // foreignKey: { name: 'x' }
			if nv, ok := kwArgColon(strings.Trim(v, "{}"), "name"); ok {
				sv, _ := strValue(nv)
				return sv
			}
		}
		return ""
	}
	for _, a := range x.seqAssocs {
		from, to := x.seqModels[a.from], x.seqModels[a.to]
		if from == nil || to == nil {
			continue
		}
		fk := optStr(a.opts, "foreignKey")
		switch a.kind {
		case "belongsTo":
			if fk == "" {
				base := to.name
				if as := optStr(a.opts, "as"); as != "" {
					base = as
				}
				fk = fkName(from, base)
			}
			x.seqFK(from.t, fk, to, a)
		case "hasOne", "hasMany":
			if fk == "" {
				fk = fkName(to, from.name)
			}
			c := x.seqFK(to.t, fk, from, a)
			if a.kind == "hasOne" && c != nil && c.RelKind == RelORM {
				c.Card = "1:1"
			}
		case "belongsToMany":
			through := optStr(a.opts, "through")
			if through == "" {
				if v, ok := kwArgColon(a.opts, "through"); ok && identRe.MatchString(v) {
					if tm := x.seqModels[v]; tm != nil {
						through = tm.t.Name
					}
				}
			}
			if through == "" {
				continue
			}
			if x.seqJoins == nil {
				x.seqJoins = map[string]*rawTable{}
			}
			jt := x.seqJoins[strings.ToLower(through)]
			if jt == nil {
				jt = &rawTable{Name: through, Source: "sequelize", Ev: a.ev}
				x.seqJoins[strings.ToLower(through)] = jt
				x.tables = append(x.tables, jt)
			}
			if fk == "" {
				fk = fkName(from, from.name)
			}
			other := optStr(a.opts, "otherKey")
			if other == "" {
				other = fkName(to, to.name)
			}
			for _, p := range []struct {
				col string
				m   *seqModel
			}{{fk, from}, {other, to}} {
				c := jt.col(p.col)
				c.PK, c.Nullable, c.Type = true, false, "INTEGER"
				if c.FKEntity == "" {
					c.FKEntity, c.RelKind, c.Conf, c.Card, c.Ev = p.m.name, RelORM, model.ConfHigh, "N:1", a.ev
				}
			}
		}
	}
}

func (x *extractor) seqFK(t *rawTable, col string, target *seqModel, a seqAssoc) *rawCol {
	c := t.col(col)
	if c.FKTable != "" || c.FKEntity != "" {
		return c
	}
	if c.Ev.Path == "" {
		c.Ev, c.Type = a.ev, "INTEGER"
	}
	c.FKEntity, c.RelKind, c.Conf, c.Card = target.name, RelORM, model.ConfHigh, "N:1"
	return c
}
