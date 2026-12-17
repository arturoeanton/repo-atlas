package detect

import (
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// SQL table extraction for database outbounds.
//
// Tables come from SQL string literals passed to (or written inside) the
// call, from ORM conventions (Prisma model accessors, GORM .Table("x"), EF
// DbSet properties, Spring Data repositories and their @Table entity) and are
// attached to the outbound together with the access kind (read | write).

var (
	sqlStartRe  = regexp.MustCompile(`(?is)^[\s(]*(?:WITH\b.*\bSELECT|SELECT|INSERT|UPDATE|DELETE|MERGE|REPLACE|UPSERT|TRUNCATE)\b`)
	sqlIdent    = `((?:[\w$]+|"[^"]+"|` + "`[^`]+`" + `|\[[^\]]+\])(?:\.(?:[\w$]+|"[^"]+"|` + "`[^`]+`" + `|\[[^\]]+\]))*)`
	sqlWriteRe  = regexp.MustCompile(`(?i)\b(INSERT\s+(?:IGNORE\s+)?INTO|REPLACE\s+INTO|UPSERT\s+INTO|MERGE\s+INTO|DELETE\s+FROM|TRUNCATE\s+(?:TABLE\s+)?|UPDATE(?:\s+ONLY)?)\s+` + sqlIdent)
	sqlReadRe   = regexp.MustCompile(`(?i)\b(FROM|JOIN)\s+` + sqlIdent)
	sqlSetRe    = regexp.MustCompile(`(?i)^\s*(?:(?:AS\s+)?\w+\s+)?SET\b`)
	sqlNoise    = map[string]bool{"select": true, "where": true, "set": true, "values": true, "lateral": true, "unnest": true, "dual": true, "only": true, "table": true, "the": true, "a": true}
	strLitRe    = regexp.MustCompile("(?s)\"\"\"(.*?)\"\"\"|'''(.*?)'''|`([^`]*)`|\"((?:[^\"\\\\\\n]|\\\\.)*)\"|'((?:[^'\\\\\\n]|\\\\.)*)'")
	gormTableRe = regexp.MustCompile(`\.Table\(\s*"([\w.]+)"`)
	efDbSetRe   = regexp.MustCompile(`DbSet<\s*([\w.]+)\s*>\s+(\w+)`)
	jpaRepoRe   = regexp.MustCompile(`(?:interface|class)\s+(\w+)\s+extends\s+\w*(?:Repository|Dao)\w*\s*<\s*(\w+)`)
	selectRe    = regexp.MustCompile(`(?i)\bSELECT\b`)
	cteRe       = regexp.MustCompile(`(?i)(?:\bWITH(?:\s+RECURSIVE)?|,)\s+(\w+)\s+AS\s*\(`)
	prismaRe    = regexp.MustCompile(`(?:^|\.)prisma\.(\w+)\.\w+$`)
)

// SQLTables returns the tables read and written by a SQL statement. Text that
// does not look like SQL yields nothing.
func SQLTables(sql string) (reads, writes []string) {
	if !sqlStartRe.MatchString(sql) {
		return nil, nil
	}
	seenR, seenW := map[string]bool{}, map[string]bool{}
	for _, m := range cteRe.FindAllStringSubmatch(sql, -1) {
		seenR[m[1]] = true // CTE names are not tables
	}
	for _, m := range sqlWriteRe.FindAllStringSubmatchIndex(sql, -1) {
		kw := strings.ToUpper(strings.Fields(sql[m[2]:m[3]])[0])
		if kw == "UPDATE" && !sqlSetRe.MatchString(sql[m[5]:min(len(sql), m[5]+60)]) {
			continue
		}
		if t := normTable(sql[m[4]:m[5]]); t != "" && !seenW[t] {
			seenW[t] = true
			writes = append(writes, t)
		}
	}
	if !selectRe.MatchString(sql) {
		return reads, writes
	}
	for _, m := range sqlReadRe.FindAllStringSubmatchIndex(sql, -1) {
		before := strings.ToUpper(strings.TrimSpace(sql[max(0, m[0]-12):m[0]]))
		if strings.HasSuffix(before, "DELETE") || strings.HasSuffix(before, "DISTINCT") {
			continue
		}
		if strings.HasPrefix(strings.TrimLeft(sql[m[5]:], " \t\n"), "(") {
			continue // FROM generate_series(…), unnest(…), json_each(…): functions, not tables
		}
		if t := normTable(sql[m[4]:m[5]]); t != "" && !seenR[t] && !seenW[t] {
			seenR[t] = true
			reads = append(reads, t)
		}
	}
	return reads, writes
}

// systemSchemas are the engines' own catalogs: a DB inspector reading
// information_schema.COLUMNS doesn't make COLUMNS part of the data model.
var systemSchemas = map[string]bool{"information_schema": true, "pg_catalog": true, "sys": true, "mysql": true,
	"performance_schema": true, "sqlite_master": true, "sqlite_schema": true, "all_tables": true, "user_tables": true}

// IsSystemTable reports whether a (possibly schema-qualified) name is a
// catalog of the database engine itself.
func IsSystemTable(t string) bool {
	t = strings.ToLower(strings.Trim(t, "\"`[] "))
	if i := strings.Index(t, "."); i >= 0 && systemSchemas[strings.Trim(t[:i], "\"`[]")] {
		return true
	}
	return systemSchemas[t] || strings.HasPrefix(t, "pg_") || strings.HasPrefix(t, "sqlite_")
}

func normTable(t string) string {
	if IsSystemTable(t) {
		return ""
	}
	if i := strings.LastIndex(t, "."); i >= 0 {
		t = t[i+1:]
	}
	t = strings.Trim(t, "\"`[]")
	if len(t) < 2 || sqlNoise[strings.ToLower(t)] || strings.ContainsAny(t, "$?:@{}") || (t[0] >= '0' && t[0] <= '9') {
		return ""
	}
	return t
}

// dbIndex holds the ORM facts needed to name tables.
type dbIndex struct {
	dbSets   map[string]string // DbSet property -> entity
	entities map[string]string // entity class -> table (@Table / [Table])
	repos    map[string]string // repository type -> entity
	fieldRe  map[string]*regexp.Regexp
	pyModels map[string]string // Python ORM model class -> table
	// repoQueries: repository type -> method -> the text of its @Query.
	repoQueries map[string]map[string]string
}

func (d *detector) buildDBIndex() *dbIndex {
	x := &dbIndex{dbSets: map[string]string{}, entities: map[string]string{}, repos: map[string]string{}, fieldRe: map[string]*regexp.Regexp{}, pyModels: map[string]string{}}
	paths := make([]string, 0, len(d.in.Sources))
	for p := range d.in.Sources {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		src := string(d.in.Sources[p])
		if strings.HasSuffix(p, ".cs") && strings.Contains(src, "DbSet<") {
			for _, m := range efDbSetRe.FindAllStringSubmatch(src, -1) {
				x.dbSets[m[2]] = lastSeg(m[1])
			}
		}
		if strings.HasSuffix(p, ".py") && (strings.Contains(src, "table=True") || strings.Contains(src, "__tablename__")) {
			pyModelTables(src, x.pyModels)
		}
		if strings.HasSuffix(p, ".java") || strings.HasSuffix(p, ".kt") {
			for _, m := range jpaRepoRe.FindAllStringSubmatch(src, -1) {
				x.repos[m[1]] = m[2]
				for _, q := range jpaQueryRe.FindAllStringSubmatch(src, -1) {
					if x.repoQueries == nil {
						x.repoQueries = map[string]map[string]string{}
					}
					if x.repoQueries[m[1]] == nil {
						x.repoQueries[m[1]] = map[string]string{}
					}
					x.repoQueries[m[1]][q[2]] = joinLiterals(q[1])
				}
			}
		}
	}
	for _, a := range d.in.Facts.Annotations {
		if a.TargetKind != "class" || (lastSeg(a.Name) != "Table" && lastSeg(a.Name) != "Entity") {
			continue
		}
		if v, _ := firstString(d.res, a.Args, "", "name", ""); v != "" {
			if _, ok := x.entities[a.Target]; !ok || lastSeg(a.Name) == "Table" {
				x.entities[a.Target] = v
			}
		}
	}
	return x
}

// jpaQueryRe: «@Query("…") [@Modifying] ReturnType method(» in a Spring
// Data repository.
var jpaQueryRe = regexp.MustCompile(`@Query\(((?:[^()]|\([^()]*\))*)\)\s*(?:@\w+(?:\([^)]*\))?\s*)*[\w<>\[\],.? ]+?\s+(\w+)\s*\(`)

var jpaWritePrefixRe = regexp.MustCompile(`^(?:save|delete|remove|insert|update|persist|merge|flush)`)

// javaRepoAccess is a call on a field whose declared type is a Spring Data
// repository of the repo: the tables of the method's @Query (entity names
// of a JPQL query become their tables), or the repository's entity for a
// derived query («findByOwner», «save»).
func (d *detector) javaRepoAccess(c model.Call, recv string) (tables []string, access, sql string, ok bool) {
	if recv == "" || !isJVMPath(c.Path) {
		return nil, "", "", false
	}
	typ := d.fieldType(c.Path, recv)
	ent, isRepo := d.db.repos[typ]
	if !isRepo {
		return nil, "", "", false
	}
	access = "read"
	if jpaWritePrefixRe.MatchString(c.Name) {
		access = "write"
	}
	if q := d.db.repoQueries[typ][c.Name]; q != "" {
		r, w := SQLTables(q)
		if len(w) > 0 {
			access = "write"
		}
		for _, t := range append(w, r...) {
			t = d.db.entityTable(t) // JPQL names the entity
			if !containsStr(tables, t) {
				tables = append(tables, t)
			}
		}
		sql = strings.Join(strings.Fields(q), " ")
	}
	if len(tables) == 0 {
		tables = []string{d.db.entityTable(ent)}
	}
	return tables, access, sql, true
}

func isJVMPath(p string) bool { return strings.HasSuffix(p, ".java") || strings.HasSuffix(p, ".kt") }

func (x *dbIndex) entityTable(entity string) string {
	if t, ok := x.entities[entity]; ok {
		return t
	}
	return entity
}

// dbTables names the tables a database call touches and whether it writes.
func (d *detector) dbTables(c model.Call, recv string) (tables []string, access, sql string) {
	var reads, writes []string
	for _, s := range d.sqlStrings(c) {
		r, w := SQLTables(s)
		if sql == "" && len(r)+len(w) > 0 {
			sql = strings.Join(strings.Fields(s), " ")
		}
		reads, writes = append(reads, r...), append(writes, w...)
	}
	if len(reads)+len(writes) > 0 {
		access = "read"
		if len(writes) > 0 {
			access = "write"
		}
		return uniq(append(writes, reads...)), access, sql
	}
	byName := func() string {
		switch {
		case dbWriteNames[c.Name]:
			return "write"
		case dbReadNames[c.Name]:
			return "read"
		}
		return ""
	}
	if m := prismaRe.FindStringSubmatch(c.Callee); m != nil && !strings.HasPrefix(m[1], "$") {
		return []string{m[1]}, byName(), ""
	}
	if m := gormTableRe.FindStringSubmatch(c.Callee); m != nil {
		return []string{normTable(m[1])}, byName(), ""
	}
	if strings.HasSuffix(c.Path, ".cs") {
		for _, seg := range strings.Split(c.Callee, ".") {
			if ent, ok := d.db.dbSets[seg]; ok {
				if t, ok := d.db.entities[ent]; ok {
					return []string{t}, byName(), ""
				}
				return []string{seg}, byName(), ""
			}
		}
	}
	if strings.HasSuffix(c.Path, ".py") && len(d.db.pyModels) > 0 {
		// SQLAlchemy / SQLModel: the models the call names («select(Item)»,
		// «session.get(User, id)», «delete(Item).where(…)»).
		var ts []string
		text := d.callText(c)
		// «statement = select(User).where(…)» and then «session.exec(statement)»:
		// the statement is the one assigned to that variable in the function.
		for _, v := range pyVarRe.FindAllString(text, -1) {
			text += " " + d.pyAssigned(c, v)
		}
		for _, id := range pyIdentRe.FindAllString(text, -1) {
			if t, ok := d.db.pyModels[id]; ok && !containsStr(ts, t) {
				ts = append(ts, t)
			}
		}
		if len(ts) > 0 {
			return ts, pyAccess(c.Name, text), ""
		}
	}
	if strings.HasSuffix(c.Path, ".java") && recv != "" {
		if typ := d.fieldType(c.Path, recv); typ != "" {
			ent, ok := d.db.repos[typ]
			if !ok {
				for _, suf := range []string{"Repository", "Repo", "Dao", "DAO"} {
					if strings.HasSuffix(typ, suf) && len(typ) > len(suf) {
						ent, ok = strings.TrimSuffix(typ, suf), true
					}
				}
			}
			if ok {
				return []string{d.db.entityTable(ent)}, byName(), ""
			}
		}
	}
	return nil, "", ""
}

var (
	pyModelRe     = regexp.MustCompile(`(?m)^class\s+(\w+)\(([^)]*)\)\s*:`)
	pyTablenameRe = regexp.MustCompile(`(?m)^\s+__tablename__\s*=\s*["']([\w.]+)["']`)
	pyIdentRe     = regexp.MustCompile(`\b[A-Z]\w*\b`)
	pyWriteStmtRe = regexp.MustCompile(`\b(?:insert|update|delete)\s*\(`)
)

var pyVarRe = regexp.MustCompile(`\b[a-z_]\w*\b`)

// pyAssigned is the expression assigned to a variable in the function of a
// call, before the call: the last «name = …» above it, with its
// continuation lines.
func (d *detector) pyAssigned(c model.Call, name string) string {
	f, ok := d.funcs[c.Func]
	if !ok || f.Start <= 0 {
		return ""
	}
	lines := strings.Split(string(d.in.Sources[c.Path]), "\n")
	re, ok := d.db.fieldRe["py="+name]
	if !ok {
		re = regexp.MustCompile(`^\s*` + regexp.QuoteMeta(name) + `\s*(?::[^=]+)?=[^=]`)
		d.db.fieldRe["py="+name] = re
	}
	for i := min(c.Line-1, len(lines)) - 1; i >= f.Start-1 && i >= 0; i-- {
		if !re.MatchString(lines[i]) {
			continue
		}
		out, depth := "", 0
		for j := i; j < len(lines) && j < i+12 && j < c.Line-1; j++ {
			out += lines[j] + " "
			depth += strings.Count(lines[j], "(") - strings.Count(lines[j], ")")
			if depth <= 0 && !strings.HasSuffix(strings.TrimSpace(lines[j]), "\\") {
				break
			}
		}
		return out
	}
	return ""
}

// pyModelTables reads the ORM models of a Python file and their tables:
// __tablename__ when the class sets it, else the class name in lower case
// for a SQLModel table («class Item(ItemBase, table=True)» → item).
func pyModelTables(src string, out map[string]string) {
	ms := pyModelRe.FindAllStringSubmatchIndex(src, -1)
	for i, m := range ms {
		name, bases := src[m[2]:m[3]], src[m[4]:m[5]]
		end := len(src)
		if i+1 < len(ms) {
			end = ms[i+1][0]
		}
		if t := pyTablenameRe.FindStringSubmatch(src[m[1]:end]); t != nil {
			out[name] = t[1]
		} else if strings.Contains(strings.ReplaceAll(bases, " ", ""), "table=True") {
			out[name] = strings.ToLower(name)
		}
	}
}

// pyAccess: what a session call does, by its method and the statement it runs.
func pyAccess(name, text string) string {
	switch name {
	case "add", "add_all", "delete", "merge", "bulk_save_objects", "bulk_insert_mappings":
		return "write"
	}
	if pyWriteStmtRe.MatchString(text) {
		return "write"
	}
	return "read"
}

// fieldType finds the declared type of a field or variable in a Java file.
func (d *detector) fieldType(path, name string) string {
	re, ok := d.db.fieldRe[name]
	if !ok {
		re = regexp.MustCompile(`\b([A-Z]\w*)(?:<[^;=()]*>)?\s+` + regexp.QuoteMeta(name) + `\s*[;=,)]`)
		d.db.fieldRe[name] = re
	}
	if m := re.FindStringSubmatch(string(d.in.Sources[path])); m != nil {
		return m[1]
	}
	return ""
}

// sqlStrings collects the string literals a call passes: resolved arguments
// (constants included) and, when arguments were clipped or wrapped, the
// literals written between the call's parentheses in the source.
func (d *detector) sqlStrings(c model.Call) []string {
	var out []string
	for _, a := range c.Args {
		switch a.Kind {
		case "string", "template", "concat", "ident":
			if v, _ := d.res.Arg(a, c.Func); v != "" && sqlStartRe.MatchString(v) {
				out = append(out, v)
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	text := d.callText(c)
	// Prefer the literals of the first argument that has any (the SQL), so
	// parameter dicts like {"c": c} do not end up in the text.
	for _, arg := range topLevelArgs(text) {
		if s := joinLiterals(arg); s != "" {
			if sqlStartRe.MatchString(s) {
				return []string{s}
			}
			break
		}
	}
	if s := joinLiterals(text); sqlStartRe.MatchString(s) {
		out = append(out, s)
	}
	return out
}

func joinLiterals(text string) string {
	var b strings.Builder
	for _, m := range strLitRe.FindAllStringSubmatch(text, -1) {
		for _, g := range m[1:] {
			if g != "" {
				b.WriteString(g)
				b.WriteByte(' ')
			}
		}
	}
	return strings.TrimSpace(b.String())
}

// topLevelArgs splits call arguments at commas outside brackets and quotes.
func topLevelArgs(s string) []string {
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			switch ch {
			case '\\':
				i++
			case quote:
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'', '`':
			quote = ch
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

// callText returns the source between the parentheses of a call.
func (d *detector) callText(c model.Call) string {
	return CallText(d.in.Sources[c.Path], c.Line, c.Name)
}

// CallText returns the source between the parentheses of the call to name
// that starts at line (bounded, so a missing parenthesis cannot run away).
func CallText(src []byte, line int, name string) string {
	if src == nil {
		return ""
	}
	start := 0
	for l := 1; l < line && start < len(src); l++ {
		i := strings.IndexByte(string(src[start:]), '\n')
		if i < 0 {
			return ""
		}
		start += i + 1
	}
	s := string(src[start:min(len(src), start+4000)])
	i := strings.Index(s, name+"(")
	if i < 0 {
		i = strings.Index(s, name)
		if i < 0 {
			return ""
		}
	}
	s = s[i:]
	open := strings.IndexByte(s, '(')
	if open < 0 {
		return ""
	}
	depth := 0
	var quote byte
	for j := open; j < len(s); j++ {
		ch := s[j]
		switch {
		case quote != 0:
			switch ch {
			case '\\':
				j++
			case quote:
				quote = 0
			}
		case ch == '"' || ch == '\'' || ch == '`':
			quote = ch
		case ch == '(':
			depth++
		case ch == ')':
			depth--
			if depth == 0 {
				return s[open+1 : j]
			}
		}
	}
	return ""
}

func uniq(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if x != "" && !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}
