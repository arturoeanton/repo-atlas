package datamodel

import (
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// ---- EF Core migrations model snapshot ----
//
// `dotnet ef migrations add` writes the whole model as fluent calls with
// string names (`modelBuilder.Entity("Ns.Payment", b => { b.Property<int>("Id")…;
// b.HasKey("Id"); b.ToTable("Payments"); })`). It is what the database really
// looks like, so it wins over the class-convention inference of parseEF.

var (
	efSnapEntityRe = regexp.MustCompile(`\.Entity\(\s*"([^"]+)"\s*,\s*(\w+)\s*=>\s*\{`)
	efSnapPropRe   = regexp.MustCompile(`^(\w+)\.Property<([^>]+)>\(\s*"(\w+)"\s*\)`)
	efSnapKeyRe    = regexp.MustCompile(`^(\w+)\.HasKey\(([^)]*)\)`)
	efSnapIndexRe  = regexp.MustCompile(`^(\w+)\.HasIndex\(([^)]*)\)`)
	efSnapTableRe  = regexp.MustCompile(`^(\w+)\.ToTable\(\s*"([^"]+)"`)
	efSnapHasOneRe = regexp.MustCompile(`^(\w+)\.HasOne\(\s*"([^"]+)"`)
	efSnapFKRe     = regexp.MustCompile(`\.HasForeignKey\(([^)]*)\)`)
	efSnapColName  = regexp.MustCompile(`\.HasColumnName\(\s*"([^"]+)"`)
	efSnapColType  = regexp.MustCompile(`\.HasColumnType\(\s*"([^"]+)"`)
	efSnapStrRe    = regexp.MustCompile(`"([^"]*)"`)
	efSnapOwnsRe   = regexp.MustCompile(`^(\w+)\.Owns(?:One|Many)\(\s*"([^"]+)"\s*,\s*"(\w+)"\s*,\s*(\w+)\s*=>\s*\{`)
	efSnapProvRe   = regexp.MustCompile(`\b(Npgsql|SqlServer|MySql|Sqlite|Oracle)ModelBuilderExtensions\b|"(Npgsql|SqlServer|MySql|Sqlite|Oracle):`)
)

// isEFSnapshot tells whether a C# file is a migrations model snapshot or a
// migration designer file (both describe the model with string names).
func isEFSnapshot(p, text string) bool {
	base := path.Base(p)
	if !strings.HasSuffix(base, "ModelSnapshot.cs") && !strings.HasSuffix(base, ".Designer.cs") {
		return false
	}
	return efSnapEntityRe.MatchString(text)
}

// efSnapshots picks the files to parse: every *ModelSnapshot.cs, or else the
// newest migration designer (they are cumulative: older ones are history).
func efSnapshots(files []*src) []*src {
	var snaps, designers []*src
	for _, s := range files {
		if !isEFSnapshot(s.Path, s.Text) {
			continue
		}
		if strings.HasSuffix(s.Path, "ModelSnapshot.cs") {
			snaps = append(snaps, s)
		} else {
			designers = append(designers, s)
		}
	}
	if len(snaps) > 0 || len(designers) == 0 {
		return snaps
	}
	sort.Slice(designers, func(i, j int) bool { return path.Base(designers[i].Path) < path.Base(designers[j].Path) })
	return designers[len(designers)-1:]
}

type efSnapRel struct {
	owner, target string // full entity names
	args          []string
	oneToOne      bool
	ev            model.Evidence
}

// parseEFSnapshot extracts tables from snapshot files. Entities are
// registered by short class name so queries resolve to the snapshot tables.
func (x *extractor) parseEFSnapshot(files []*src) {
	byFull := map[string]*rawTable{}
	var order []string
	var rels []efSnapRel
	for _, s := range files {
		if m := efSnapProvRe.FindStringSubmatch(s.Text); m != nil && x.hint == "" {
			x.hint = efProvider[m[1]+m[2]]
		}
		for _, m := range efSnapEntityRe.FindAllStringSubmatchIndex(s.Text, -1) {
			full, v := s.Text[m[2]:m[3]], s.Text[m[4]:m[5]]
			open := m[1] - 1
			end := matchClose(s.Text, open)
			if end < 0 {
				continue
			}
			t, ok := byFull[full]
			if !ok {
				t = &rawTable{Name: lastDotSeg(full), Entity: lastDotSeg(full), Source: "ef", PKKnown: true, Ev: x.ev(s, m[0])}
				byFull[full] = t
				order = append(order, full)
			}
			body := s.Text[open+1 : end]
			parts, offs := splitTop(body, ';')
			for i, st := range parts {
				lead := len(st) - len(strings.TrimLeft(st, " \t\r\n"))
				st = strings.TrimSpace(st)
				off := open + 1 + offs[i] + lead
				if !strings.HasPrefix(st, v+".") {
					continue
				}
				x.efSnapStmt(s, t, full, st, off, &rels)
			}
		}
	}
	tableOf := map[string]string{}
	for _, full := range order {
		tableOf[full] = byFull[full].Name
	}
	for _, r := range rels {
		owner, target := r.owner, r.target
		col := ""
		switch len(r.args) {
		case 1:
			col = r.args[0]
		case 2: // one-to-one: HasForeignKey("Ns.Dependent", "PrincipalId")
			if r.args[0] != owner {
				owner, target = target, owner
			}
			col = r.args[1]
		default:
			continue // composite or shadow keys: not drawn
		}
		t := byFull[owner]
		if t == nil {
			continue
		}
		c := t.col(efSnapColumn(t, col))
		if tt, ok := tableOf[target]; ok {
			c.FKTable = tt
		} else {
			c.FKEntity = lastDotSeg(target)
		}
		c.RelKind, c.Conf, c.Card = RelFK, model.ConfHigh, "N:1"
		if r.oneToOne {
			c.Card = "1:1"
		}
		c.Ev = r.ev
	}
	for _, full := range order {
		t := byFull[full]
		x.entities[lastDotSeg(full)] = t
		x.tables = append(x.tables, t)
	}
}

// efSnapColumn maps a property name to its column (HasColumnName).
func efSnapColumn(t *rawTable, prop string) string {
	for _, c := range t.Columns {
		if c.prop == prop {
			return c.Name
		}
	}
	return prop
}

func (x *extractor) efSnapStmt(s *src, t *rawTable, full, st string, off int, rels *[]efSnapRel) {
	ev := x.ev(s, off)
	switch {
	case efSnapOwnsRe.MatchString(st):
		x.efSnapOwned(s, t, st, off)
	case efSnapPropRe.MatchString(st):
		m := efSnapPropRe.FindStringSubmatch(st)
		clr, prop := strings.TrimSpace(m[2]), m[3]
		name := prop
		if cm := efSnapColName.FindStringSubmatch(st); cm != nil {
			name = cm[1]
		}
		c := t.col(name)
		c.prop, c.Ev = prop, ev
		c.Type = strings.TrimSuffix(clr, "?")
		if tm := efSnapColType.FindStringSubmatch(st); tm != nil {
			c.Type = tm[1]
		}
		required := strings.Contains(st, ".IsRequired()") && !strings.Contains(st, ".IsRequired(false)")
		refType := clr == "string" || clr == "byte[]"
		c.Nullable = !c.PK && !required && (strings.HasSuffix(clr, "?") || refType)
	case efSnapKeyRe.MatchString(st):
		m := efSnapKeyRe.FindStringSubmatch(st)
		for _, k := range efSnapStrRe.FindAllStringSubmatch(m[2], -1) {
			c := t.col(efSnapColumn(t, k[1]))
			c.PK, c.Nullable = true, false
			if c.Ev.Path == "" {
				c.Ev = ev
			}
		}
	case efSnapIndexRe.MatchString(st):
		m := efSnapIndexRe.FindStringSubmatch(st)
		keys := efSnapStrRe.FindAllStringSubmatch(m[2], -1)
		if len(keys) == 1 && strings.Contains(st, ".IsUnique()") {
			t.col(efSnapColumn(t, keys[0][1])).Unique = true
		}
	case efSnapTableRe.MatchString(st):
		t.Name = efSnapTableRe.FindStringSubmatch(st)[2]
	case efSnapHasOneRe.MatchString(st):
		m := efSnapHasOneRe.FindStringSubmatch(st)
		fk := efSnapFKRe.FindStringSubmatch(st)
		if fk == nil {
			return
		}
		var args []string
		for _, a := range efSnapStrRe.FindAllStringSubmatch(fk[1], -1) {
			args = append(args, a[1])
		}
		*rels = append(*rels, efSnapRel{owner: full, target: m[2], args: args, oneToOne: strings.Contains(st, ".WithOne("), ev: ev})
	}
}

// efSnapOwned reads an owned type (OwnsOne / OwnsMany). Stored in the
// owner's table (the default for OwnsOne), its properties become columns
// named <Navigation>_<Property>; the owner key it repeats is not a new
// column. With its own ToTable it is a table keyed by (and referencing) the
// owner.
func (x *extractor) efSnapOwned(s *src, owner *rawTable, st string, off int) {
	m := efSnapOwnsRe.FindStringSubmatchIndex(st)
	nav, v := st[m[6]:m[7]], st[m[8]:m[9]]
	open := m[1] - 1
	end := matchClose(st, open)
	if end < 0 {
		return
	}
	tmp := &rawTable{Name: owner.Name}
	var rels []efSnapRel
	parts, offs := splitTop(st[open+1:end], ';')
	keys := map[string]bool{}
	for i, p := range parts {
		lead := len(p) - len(strings.TrimLeft(p, " \t\r\n"))
		p = strings.TrimSpace(p)
		if !strings.HasPrefix(p, v+".") {
			continue
		}
		if km := efSnapKeyRe.FindStringSubmatch(p); km != nil {
			for _, k := range efSnapStrRe.FindAllStringSubmatch(km[2], -1) {
				keys[k[1]] = true
			}
		}
		x.efSnapStmt(s, tmp, "", p, off+open+1+offs[i]+lead, &rels)
	}
	if tmp.Name != owner.Name {
		// Own table: key columns reference the owner.
		tmp.Source, tmp.Entity, tmp.PKKnown, tmp.Ev = "ef", lastDotSeg(st[m[4]:m[5]]), true, x.ev(s, off)
		for _, c := range tmp.Columns {
			if keys[c.prop] && len(keys) == 1 {
				c.FKTable, c.RelKind, c.Conf, c.Card = owner.Name, RelFK, model.ConfHigh, "1:1"
			}
		}
		x.tables = append(x.tables, tmp)
		return
	}
	for _, c := range tmp.Columns {
		if keys[c.prop] {
			continue
		}
		name := c.Name
		if name == c.prop {
			name = nav + "_" + c.prop
		}
		oc := owner.col(name)
		oc.Type, oc.Nullable, oc.Unique, oc.Ev, oc.prop = c.Type, c.Nullable, c.Unique, c.Ev, nav+"."+c.prop
	}
}
