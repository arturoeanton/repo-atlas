package datamodel

import (
	"path"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Django models. A class is a model when it extends models.Model or another
// model of the same file. Abstract bases (Meta.abstract = True) have no
// table: their fields are repeated in each child. A concrete parent gives
// multi-table inheritance: the child's key is <parent>_ptr_id, referencing
// the parent. A ManyToManyField without through= creates the join table
// <table>_<field> (id, <model>_id, <target>_id).

type djClass struct {
	name, bases string
	at          int
	body        []pyStmt
	abstract    bool
	dbTable     string
}

type djPending struct {
	t     *rawTable
	col   string
	model string
}

type djM2M struct {
	owner  *rawTable
	field  string
	target string
	ev     model.Evidence
}

// parents returns the base classes that are classes of the same file.
func (c *djClass) parents(all map[string]*djClass) []*djClass {
	var out []*djClass
	for _, b := range strings.Split(c.bases, ",") {
		if p := all[strings.TrimSpace(b)]; p != nil && p != c {
			out = append(out, p)
		}
	}
	return out
}

func (c *djClass) isModel(all map[string]*djClass, depth int) bool {
	if strings.Contains(c.bases, "models.Model") {
		return true
	}
	if depth > 10 {
		return false
	}
	for _, p := range c.parents(all) {
		if p.isModel(all, depth+1) {
			return true
		}
	}
	return false
}

func djLabel(p string) string {
	label := path.Base(path.Dir(p))
	if path.Base(p) != "models.py" && path.Base(path.Dir(p)) == "models" {
		label = path.Base(path.Dir(path.Dir(p)))
	}
	return label
}

func djTableName(s *src, c *djClass) string {
	if c.dbTable != "" {
		return c.dbTable
	}
	return djLabel(s.Path) + "_" + strings.ToLower(c.name)
}

func (x *extractor) djangoModel(s *src, c *djClass, all map[string]*djClass, fks *[]djPending, m2m *[]djM2M) {
	t := &rawTable{Name: djTableName(s, c), Entity: c.name, Source: "django", Ev: x.ev(s, c.at)}
	hasPK := false
	// Multi-table inheritance: the first concrete model parent.
	for _, p := range c.parents(all) {
		if p.isModel(all, 0) && !p.abstract {
			col := strings.ToLower(p.name) + "_ptr_id"
			k := t.col(col)
			k.PK, k.Nullable, k.Type, k.Ev = true, false, "OneToOneField", t.Ev
			k.RelKind, k.Conf, k.Card = RelORM, model.ConfHigh, "1:1"
			*fks = append(*fks, djPending{t: t, col: col, model: p.name})
			hasPK = true
			break
		}
	}
	// Abstract ancestors' fields first (outermost first), then the class's.
	var chain []*djClass
	var walk func(k *djClass, depth int)
	walk = func(k *djClass, depth int) {
		if depth > 10 {
			return
		}
		for _, p := range k.parents(all) {
			if p.abstract {
				walk(p, depth+1)
				chain = append(chain, p)
			}
		}
	}
	walk(c, 0)
	chain = append(chain, c)
	for _, k := range chain {
		if x.djangoFields(s, t, k.body, fks, m2m) {
			hasPK = true
		}
	}
	if !hasPK {
		col := t.col("id")
		col.PK, col.Nullable, col.Type, col.Ev = true, false, "AutoField", t.Ev
		// id first, as Django creates it.
		t.Columns = append([]*rawCol{col}, t.Columns[:len(t.Columns)-1]...)
	}
	x.entities[c.name] = t
	x.tables = append(x.tables, t)
}

// djangoFields adds the fields of a class body; it reports a primary key.
func (x *extractor) djangoFields(s *src, t *rawTable, body []pyStmt, fks *[]djPending, m2m *[]djM2M) bool {
	hasPK := false
	for _, st := range body {
		am := pyAssignRe.FindStringSubmatch(st.text)
		if am == nil {
			continue
		}
		cm := pyCallRe.FindStringSubmatch(am[3])
		if cm == nil || !djangoFields.MatchString(cm[1]) {
			continue
		}
		fn := lastDotSeg(cm[1])
		args := am[3][len(cm[0]):]
		if e := strings.LastIndexByte(args, ')'); e >= 0 {
			args = args[:e]
		}
		target := ""
		if ps := posArgs(args); len(ps) > 0 {
			target = ps[0]
			if sv, ok := strValue(target); ok {
				target = sv
			}
			target = lastDotSeg(target)
		}
		if v, ok := kwArg(args, "to"); ok {
			target = lastDotSeg(v)
		}
		if target == "self" {
			target = t.Entity
		}
		if fn == "ManyToManyField" {
			if _, through := kwArg(args, "through"); !through && target != "" {
				*m2m = append(*m2m, djM2M{owner: t, field: am[1], target: target, ev: x.ev(s, st.off)})
			}
			continue
		}
		col := am[1]
		if fn == "ForeignKey" || fn == "OneToOneField" {
			col += "_id"
		}
		if v, ok := kwArg(args, "db_column"); ok && v != "" {
			col = v
		}
		c := t.col(col)
		c.Ev, c.Type = x.ev(s, st.off), fn
		v, _ := kwArg(args, "null")
		c.Nullable = isTrue(v)
		if v, ok := kwArg(args, "unique"); ok && v == "True" {
			c.Unique = true
		}
		if v, ok := kwArg(args, "primary_key"); ok && v == "True" {
			c.PK, c.Nullable, hasPK = true, false, true
		}
		if fn == "ForeignKey" || fn == "OneToOneField" {
			c.RelKind, c.Conf, c.Card = RelORM, model.ConfHigh, "N:1"
			if fn == "OneToOneField" {
				c.Card, c.Unique = "1:1", true
			}
			*fks = append(*fks, djPending{t: t, col: col, model: target})
		}
	}
	return hasPK
}

// djangoJoinTable creates the implicit table of a ManyToManyField.
func (x *extractor) djangoJoinTable(m djM2M) {
	j := &rawTable{Name: m.owner.Name + "_" + m.field, Source: "django", Ev: m.ev}
	id := j.col("id")
	id.PK, id.Nullable, id.Type, id.Ev = true, false, "AutoField", m.ev
	from, to := strings.ToLower(m.owner.Entity)+"_id", strings.ToLower(m.target)+"_id"
	if strings.EqualFold(m.owner.Entity, m.target) {
		from, to = "from_"+from, "to_"+to
	}
	for _, p := range [][2]string{{from, m.owner.Entity}, {to, m.target}} {
		c := j.col(p[0])
		c.Nullable, c.Type, c.FKEntity, c.RelKind, c.Conf, c.Card, c.Ev = false, "ForeignKey", p[1], RelORM, model.ConfHigh, "N:1", m.ev
	}
	x.tables = append(x.tables, j)
}
