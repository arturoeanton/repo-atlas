package datamodel

import (
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Annotation-driven ORMs: JPA/Hibernate (Java), EF Core (C#) and TypeORM (TS).

var (
	javaModsRe   = regexp.MustCompile(`^(?:(?:private|protected|public|final|volatile|transient|static)\s+)*`)
	javaFieldRe  = regexp.MustCompile(`^([\w.]+(?:\s*<[\w.<>,\s?]*>)?(?:\[\])*)\s+(\w+)$`)
	javaJoinColR = regexp.MustCompile(`(joinColumns|inverseJoinColumns)\s*=\s*\{?\s*@(?:[\w.]+\.)?JoinColumn\s*\(([^)]*)\)`)
	javaSkipRe   = regexp.MustCompile(`\b(static|transient|class|interface|enum)\b`)
	primitives   = map[string]bool{"int": true, "long": true, "short": true, "byte": true, "boolean": true, "double": true, "float": true, "char": true}
)

// regionBefore returns the text between the previous declaration and off,
// where class-level annotations live.
func regionBefore(text string, off int) (string, int) {
	start := strings.LastIndexAny(text[:off], ";}") + 1
	return text[start:off], start
}

func (x *extractor) jpaField(s *src, t *rawTable, m member) {
	decl := strings.TrimSpace(m.Decl)
	if decl == "" || strings.Contains(decl, "{") || m.has("Transient") || m.has("OneToMany") || m.has("ElementCollection") {
		return
	}
	if i := strings.IndexByte(decl, '='); i >= 0 {
		decl = strings.TrimSpace(decl[:i])
	}
	if strings.Contains(decl, "(") || javaSkipRe.MatchString(decl) {
		return
	}
	fm := javaFieldRe.FindStringSubmatch(javaModsRe.ReplaceAllString(decl, ""))
	if fm == nil {
		return
	}
	typ, field := fm[1], fm[2]
	ev := x.ev(s, m.Off+strings.Index(m.Decl, field))
	if a, ok := m.ann("ManyToMany"); ok {
		if _, inverse := kwArg(a.Args, "mappedBy"); inverse {
			return
		}
		target := genericArg(typ)
		jt := &rawTable{Name: t.Name + "_" + snake(field), Source: "jpa", Ev: ev}
		own, inv := snake(t.Entity)+"_id", snake(field)+"_id"
		conf := model.ConfMedium
		if j, ok := m.ann("JoinTable"); ok {
			if v, ok := kwArg(j.Args, "name"); ok && v != "" {
				jt.Name, conf = v, model.ConfHigh
			}
			for _, jc := range javaJoinColR.FindAllStringSubmatch(j.Args, -1) {
				if v, ok := kwArg(jc[2], "name"); ok && v != "" {
					if jc[1] == "joinColumns" {
						own = v
					} else {
						inv = v
					}
				}
			}
		}
		for _, p := range [][2]string{{own, t.Entity}, {inv, target}} {
			c := jt.col(p[0])
			c.PK, c.Nullable, c.FKEntity, c.RelKind, c.Conf, c.Card, c.Ev = true, false, p[1], RelORM, conf, "N:1", ev
		}
		x.tables = append(x.tables, jt)
		return
	}
	if a, ok := m.ann("ManyToOne", "OneToOne"); ok {
		if _, inverse := kwArg(a.Args, "mappedBy"); inverse {
			return
		}
		name, conf, ref := snake(field)+"_id", model.ConfMedium, ""
		nullable := true
		if v, ok := kwArg(a.Args, "optional"); ok && !isTrue(v) {
			nullable = false
		}
		if j, ok := m.ann("JoinColumn"); ok {
			if v, ok := kwArg(j.Args, "name"); ok && v != "" {
				name, conf = v, model.ConfHigh
			}
			if v, ok := kwArg(j.Args, "referencedColumnName"); ok {
				ref = v
			}
			if v, ok := kwArg(j.Args, "nullable"); ok && !isTrue(v) {
				nullable = false
			}
		}
		c := t.col(name)
		c.FKEntity, c.FKColumn, c.RelKind, c.Conf, c.Card, c.Ev, c.Nullable = lastDotSeg(typ), ref, RelORM, conf, "N:1", ev, nullable
		if a.Name == "OneToOne" {
			c.Card, c.Unique = "1:1", true
		}
		return
	}
	name := snake(field)
	c := &rawCol{Nullable: !primitives[typ], Type: typ, Ev: ev}
	if a, ok := m.ann("Column"); ok {
		if v, ok := kwArg(a.Args, "name"); ok && v != "" {
			name = v
		}
		if v, ok := kwArg(a.Args, "nullable"); ok && !isTrue(v) {
			c.Nullable = false
		}
		if v, ok := kwArg(a.Args, "unique"); ok && isTrue(v) {
			c.Unique = true
		}
	}
	if m.has("Id") || m.has("EmbeddedId") {
		c.PK, c.Nullable = true, false
	}
	if m.has("NotNull") || m.has("NonNull") {
		c.Nullable = false
	}
	cc := t.col(name)
	cc.Type, cc.PK, cc.Nullable, cc.Unique, cc.Ev = c.Type, c.PK, c.Nullable, c.Unique, c.Ev
}

// ---- EF Core ----

var (
	efDbSetRe   = regexp.MustCompile(`DbSet<\s*([\w.]+)\s*>\s+(\w+)`)
	efToTableRe = regexp.MustCompile(`Entity<\s*(\w+)\s*>\s*\(\s*\)\s*\.\s*ToTable\(\s*"([^"]+)"`)
	efHasOneRe  = regexp.MustCompile(`Entity<\s*(\w+)\s*>\s*\(\s*\)[^;]*?\.HasOne\(\s*\w+\s*=>\s*\w+\.(\w+)\s*\)[^;]*?\.HasForeignKey(?:<\w+>)?\(\s*\w+\s*=>\s*\w+\.(\w+)\s*\)`)
	csPropRe    = regexp.MustCompile(`^(?:(?:public|internal|protected|virtual|required|override|new)\s+)+([\w.<>,?\[\] ]+?)\s+(\w+)\s*(?:\{|=>)`)
	csCollRe    = regexp.MustCompile(`^(?:I?Collection|I?List|IEnumerable|HashSet|ISet|IReadOnlyCollection|IReadOnlyList)\s*<`)
)

func (x *extractor) parseEF(files []*src) {
	dbSets := map[string]string{} // entity -> DbSet property
	toTable := map[string]string{}
	fluentFK := map[string]map[string]string{} // entity -> nav -> fk prop
	for _, s := range files {
		for _, m := range efDbSetRe.FindAllStringSubmatch(s.Text, -1) {
			if _, ok := dbSets[lastDotSeg(m[1])]; !ok {
				dbSets[lastDotSeg(m[1])] = m[2]
			}
		}
		for _, m := range efToTableRe.FindAllStringSubmatch(s.Text, -1) {
			toTable[m[1]] = m[2]
		}
		for _, m := range efHasOneRe.FindAllStringSubmatch(s.Text, -1) {
			if fluentFK[m[1]] == nil {
				fluentFK[m[1]] = map[string]string{}
			}
			fluentFK[m[1]][m[2]] = m[3]
		}
	}
	if len(dbSets) == 0 {
		return
	}
	for _, s := range files {
		for ent := range dbSets {
			re := regexp.MustCompile(`\bclass\s+` + regexp.QuoteMeta(ent) + `\b`)
			loc := re.FindStringIndex(s.Text)
			if loc == nil {
				continue
			}
			if _, done := x.entities[ent]; done {
				continue
			}
			_, open, closeIdx, ok := classAt(s.Text, loc[0])
			if !ok {
				continue
			}
			x.efEntity(s, ent, loc[0], open, closeIdx, dbSets, toTable, fluentFK[ent])
		}
	}
	// Queries name the DbSet property (_db.Orders): resolve it to the
	// entity's table, which ToTable or the snapshot may have renamed.
	for ent, prop := range dbSets {
		if t := x.entities[ent]; t != nil {
			if _, taken := x.entities[prop]; !taken {
				x.entities[prop] = t
			}
		}
	}
}

type csProp struct {
	m        member
	typ      string
	name     string
	nullable bool
}

func (x *extractor) efEntity(s *src, ent string, at, open, closeIdx int, dbSets, toTable map[string]string, fluent map[string]string) {
	table := dbSets[ent]
	if v := toTable[ent]; v != "" {
		table = v
	}
	header, _ := regionBefore(s.Text, at)
	for _, m := range members(header, 0, len(header), langCS) {
		if a, ok := m.ann("Table"); ok {
			if ps := posArgs(a.Args); len(ps) > 0 {
				if v, ok := strValue(ps[0]); ok && v != "" {
					table = v
				}
			}
		}
	}
	t := &rawTable{Name: table, Entity: ent, Source: "ef", Ev: x.ev(s, at)}
	x.entities[ent] = t
	var props []csProp
	names := map[string]bool{}
	for _, m := range members(s.Text, open+1, closeIdx, langCS) {
		pm := csPropRe.FindStringSubmatch(strings.TrimSpace(m.Decl))
		if pm == nil || m.has("NotMapped") || strings.Contains(m.Decl, " static ") {
			continue
		}
		typ := strings.TrimSpace(pm[1])
		p := csProp{m: m, typ: strings.TrimSuffix(typ, "?"), name: pm[2], nullable: strings.HasSuffix(typ, "?")}
		props = append(props, p)
		names[p.name] = true
	}
	fkOf := map[string]string{} // nav -> fk prop
	for nav, fk := range fluent {
		fkOf[nav] = fk
	}
	for _, p := range props {
		if a, ok := p.m.ann("ForeignKey"); ok {
			if ps := posArgs(a.Args); len(ps) > 0 {
				v := strings.TrimSpace(ps[0])
				if sv, ok := strValue(v); ok {
					v = sv
				} else if strings.HasPrefix(v, "nameof(") {
					v = strings.TrimSuffix(strings.TrimPrefix(v, "nameof("), ")")
				}
				if _, isEnt := dbSets[p.typ]; isEnt {
					fkOf[p.name] = v // on the navigation: names the FK property
				} else {
					fkOf[v] = p.name // on the FK property: names the navigation
				}
			}
		}
	}
	navFK := map[string]string{} // fk prop -> target entity
	navConf := map[string]string{}
	for _, p := range props {
		if _, isEnt := dbSets[p.typ]; !isEnt || csCollRe.MatchString(p.typ) {
			continue
		}
		fk, conf := fkOf[p.name], model.ConfHigh
		if fk == "" {
			fk = p.name + "Id"
			if !names[fk] {
				conf = model.ConfMedium // shadow property created by EF
			}
		}
		navFK[fk], navConf[fk] = p.typ, conf
		if !names[fk] {
			c := t.col(fk)
			c.FKEntity, c.RelKind, c.Conf, c.Card, c.Ev = p.typ, RelORM, conf, "N:1", x.ev(s, p.m.Off)
		}
	}
	for _, p := range props {
		if _, isEnt := dbSets[p.typ]; isEnt || csCollRe.MatchString(p.typ) || strings.HasSuffix(p.typ, "[]") && p.typ != "byte[]" {
			continue
		}
		name := p.name
		if a, ok := p.m.ann("Column"); ok {
			if ps := posArgs(a.Args); len(ps) > 0 {
				if v, ok := strValue(ps[0]); ok && v != "" {
					name = v
				}
			}
		}
		c := t.col(name)
		c.Type, c.Ev = p.typ, x.ev(s, p.m.Off+strings.Index(p.m.Decl, p.name))
		c.Nullable = p.nullable && !p.m.has("Required")
		if p.m.has("Key") || p.name == "Id" || p.name == ent+"Id" {
			c.PK, c.Nullable = true, false
		}
		if target, ok := navFK[p.name]; ok {
			c.FKEntity, c.RelKind, c.Conf, c.Card = target, RelORM, navConf[p.name], "N:1"
		}
	}
	x.tables = append(x.tables, t)
}

// ---- TypeORM ----

var (
	typeormEntityRe = regexp.MustCompile(`@Entity\s*\(`)
	tsPropRe        = regexp.MustCompile(`^(?:(?:public|private|protected|readonly|declare)\s+)*(\w+)\s*([?!])?\s*:\s*([^=;]+?)\s*(?:=.*)?;?$`)
	arrowTypeRe     = regexp.MustCompile(`=>\s*(\w+)`)
)

func (x *extractor) parseTypeORM(s *src) {
	text := s.Text
	for _, loc := range typeormEntityRe.FindAllStringIndex(text, -1) {
		pe := matchClose(text, loc[1]-1)
		if pe < 0 {
			continue
		}
		args := text[loc[1]:pe]
		name, open, closeIdx, ok := classAt(text, pe)
		if !ok {
			continue
		}
		table := snake(name)
		if ps := posArgs(args); len(ps) > 0 {
			if v, ok := strValue(ps[0]); ok && v != "" {
				table = v
			}
		}
		if v, ok := kwArg(strings.Trim(strings.TrimSpace(args), "{}"), "name"); ok && v != "" {
			table = v
		}
		t := &rawTable{Name: table, Entity: name, Source: "typeorm", Ev: x.ev(s, loc[0])}
		x.entities[name] = t
		for _, m := range members(text, open+1, closeIdx, langTS) {
			x.typeormField(s, t, m)
		}
		x.tables = append(x.tables, t)
	}
}

func (x *extractor) typeormField(s *src, t *rawTable, m member) {
	pm := tsPropRe.FindStringSubmatch(strings.TrimSpace(m.Decl))
	if pm == nil || len(m.Anns) == 0 {
		return
	}
	prop, typ := pm[1], strings.TrimSpace(pm[3])
	ev := x.ev(s, m.Off+strings.Index(m.Decl, prop))
	if a, ok := m.ann("ManyToOne", "OneToOne"); ok {
		j, hasJoin := m.ann("JoinColumn")
		if a.Name == "OneToOne" && !hasJoin {
			return // inverse side
		}
		target := typ
		if am := arrowTypeRe.FindStringSubmatch(a.Args); am != nil {
			target = am[1]
		}
		name, ref, conf := prop+"Id", "", model.ConfMedium
		if hasJoin {
			inner := strings.Trim(strings.TrimSpace(j.Args), "{}")
			if v, ok := kwArg(inner, "name"); ok && v != "" {
				name, conf = v, model.ConfHigh
			}
			if v, ok := kwArg(inner, "referencedColumnName"); ok {
				ref = v
			}
		}
		c := t.col(name)
		c.FKEntity, c.FKColumn, c.RelKind, c.Conf, c.Card, c.Ev = target, ref, RelORM, conf, "N:1", ev
		for _, p := range posArgs(a.Args) { // @ManyToOne(() => User, u => u.photos, { nullable: false })
			if strings.HasPrefix(p, "{") {
				if v, ok := kwArg(strings.Trim(p, "{}"), "nullable"); ok && !isTrue(v) {
					c.Nullable = false
				}
			}
		}
		if a.Name == "OneToOne" {
			c.Card, c.Unique = "1:1", true
		}
		return
	}
	if a, ok := m.ann("ManyToMany"); ok {
		j, owner := m.ann("JoinTable")
		if !owner {
			return // inverse side: the owner declares the join table
		}
		target := strings.TrimSuffix(typ, "[]")
		if am := arrowTypeRe.FindStringSubmatch(a.Args); am != nil {
			target = am[1]
		}
		inner := strings.Trim(strings.TrimSpace(j.Args), "{}")
		pm := typeormM2M{owner: t, prop: prop, target: target, ev: ev}
		pm.name, _ = kwArg(inner, "name")
		if v, ok := kwArg(inner, "joinColumn"); ok {
			pm.joinCol, _ = kwArg(strings.Trim(v, "{}"), "name")
		}
		if v, ok := kwArg(inner, "inverseJoinColumn"); ok {
			pm.invCol, _ = kwArg(strings.Trim(v, "{}"), "name")
		}
		x.typeormM2M = append(x.typeormM2M, pm)
		return
	}
	a, ok := m.ann("PrimaryGeneratedColumn", "PrimaryColumn", "Column", "CreateDateColumn", "UpdateDateColumn", "DeleteDateColumn", "VersionColumn", "ObjectIdColumn")
	if !ok {
		return
	}
	name := prop
	c := &rawCol{Type: typ, Ev: ev}
	var opts string
	for _, p := range posArgs(a.Args) {
		if v, ok := strValue(p); ok {
			c.Type = v
		} else if strings.HasPrefix(p, "{") {
			opts = strings.Trim(p, "{}")
		}
	}
	if v, ok := kwArg(opts, "name"); ok && v != "" {
		name = v
	}
	if v, ok := kwArg(opts, "type"); ok && v != "" {
		c.Type = v
	}
	c.Nullable = false
	if v, ok := kwArg(opts, "nullable"); ok && isTrue(v) {
		c.Nullable = true
	}
	if v, ok := kwArg(opts, "unique"); ok && isTrue(v) {
		c.Unique = true
	}
	if strings.HasPrefix(a.Name, "Primary") {
		c.PK = true
	}
	if v, ok := kwArg(opts, "primary"); ok && isTrue(v) {
		c.PK = true
	}
	cc := t.col(name)
	cc.Type, cc.PK, cc.Nullable, cc.Unique, cc.Ev = c.Type, c.PK, c.Nullable, c.Unique, c.Ev
}

// typeormM2M is a @ManyToMany with @JoinTable, resolved once every entity
// is known (the target's table names the join table and its column).
type typeormM2M struct {
	owner                 *rawTable
	prop, target          string
	name, joinCol, invCol string
	ev                    model.Evidence
}

// tsCamel is TypeORM's camelCase: users_id → usersId.
func tsCamel(s string) string {
	var b strings.Builder
	up := false
	for i, r := range s {
		switch {
		case r == '_' || r == '-' || r == ' ':
			up = true
		case up:
			b.WriteString(strings.ToUpper(string(r)))
			up = false
		case i == 0:
			b.WriteString(strings.ToLower(string(r)))
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// finishTypeORM creates the join tables (DefaultNamingStrategy names).
func (x *extractor) finishTypeORM() {
	for _, m := range x.typeormM2M {
		tt := x.entities[m.target]
		if tt == nil {
			continue
		}
		name := m.name
		if name == "" {
			name = snake(m.owner.Name + "_" + m.prop + "_" + tt.Name)
		}
		own, inv := m.joinCol, m.invCol
		if own == "" {
			own = tsCamel(m.owner.Name + "_id")
		}
		if inv == "" {
			inv = tsCamel(tt.Name + "_id")
		}
		j := &rawTable{Name: name, Source: "typeorm", Ev: m.ev}
		for _, p := range [][2]string{{own, m.owner.Entity}, {inv, m.target}} {
			c := j.col(p[0])
			c.PK, c.Nullable, c.FKEntity, c.RelKind, c.Conf, c.Card, c.Ev = true, false, p[1], RelORM, model.ConfHigh, "N:1", m.ev
		}
		x.tables = append(x.tables, j)
	}
}
