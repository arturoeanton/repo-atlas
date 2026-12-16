// Package sqlexplain describes a SQL statement in one sentence, from the
// statement alone (no AI, no database): what it reads or changes, under
// which conditions, in what order and how many rows. It also says when a
// statement is complex enough to deserve an AI explanation, and flags the
// risky shapes (UPDATE/DELETE without WHERE, SELECT *, no tenant filter).
package sqlexplain

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Warning is a risky shape of a statement.
type Warning struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"` // alto | medio | bajo
	Text     string `json:"text"`
}

// Explanation of one statement.
type Explanation struct {
	Sentence   string    `json:"sentence"`
	Op         string    `json:"op"`
	Tables     []string  `json:"tables"`
	Params     []string  `json:"params,omitempty"`
	Complex    bool      `json:"complex"`
	ComplexWhy []string  `json:"complex_why,omitempty"`
	Warnings   []Warning `json:"warnings,omitempty"`
}

// Options carry what the statement alone cannot say.
type Options struct {
	// TenantColumn per table («appointments» → «tenant_id») in a multi-tenant
	// schema: a read or write of that table that never mentions it is flagged.
	TenantColumn map[string]string
	// Concat: the SQL text is built by concatenating strings (from the detector).
	Concat bool
}

type token struct {
	s     string // original text
	u     string // upper case (keywords)
	depth int
}

var (
	lineComment  = regexp.MustCompile(`--[^\n]*`)
	blockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	tokenRe      = regexp.MustCompile(`'(?:[^']|'')*'|"[^"]*"|` + "`[^`]*`" + `|\$\d+|:[A-Za-z_]\w*|@[A-Za-z_]\w*|\{\d+\}|[A-Za-z_][\w$]*(?:\.[A-Za-z_*][\w$]*)*|\d+(?:\.\d+)?|<>|!=|<=|>=|::|\|\||[(),;=<>*+\-/%?.]`)
	identRe      = regexp.MustCompile(`^[A-Za-z_][\w$.]*$`)
	simpleColRe  = regexp.MustCompile(`^[A-Za-z_]\w*\.[A-Za-z_]\w*$`)
	castRe       = regexp.MustCompile(`::\w+(\[\])?`)
	coalesceRe   = regexp.MustCompile(`(?i)^coalesce\(\s*([A-Za-z_][\w.]*)\s*,.*\)$`)
	aggRe        = regexp.MustCompile(`(?i)^(count|sum|avg|min|max|bool_or|bool_and)\s*\(`)
	paramRe      = regexp.MustCompile(`^(\$\d+|\?|:[A-Za-z_]\w*|@[A-Za-z_]\w*|\{\d+\})$`)
)

func tokenize(sql string) []token {
	sql = blockComment.ReplaceAllString(lineComment.ReplaceAllString(sql, " "), " ")
	var out []token
	depth := 0
	for _, t := range tokenRe.FindAllString(sql, -1) {
		if t == ")" {
			depth--
		}
		out = append(out, token{s: t, u: strings.ToUpper(t), depth: depth})
		if t == "(" {
			depth++
		}
	}
	return out
}

// clause boundaries at the statement's top level.
var clauseKW = map[string]bool{
	"SELECT": true, "FROM": true, "WHERE": true, "GROUP": true, "ORDER": true, "LIMIT": true, "OFFSET": true,
	"HAVING": true, "SET": true, "VALUES": true, "RETURNING": true, "ON": true, "UNION": true, "INTO": true, "FETCH": true,
}

type stmt struct {
	toks    []token
	base    int // depth of the main statement
	op      string
	alias   map[string]string // alias -> table
	tables  []string
	depths  []int
	clauses map[string][]token
}

func (s *stmt) addTable(name, alias string, depth int) {
	name = strings.Trim(name, "`\"")
	if i := strings.LastIndexByte(name, '.'); i >= 0 && !strings.Contains(name[i:], "*") {
		name = name[i+1:]
	}
	if name == "" || isKeyword(strings.ToUpper(name)) {
		return
	}
	low := strings.ToLower(name)
	if !contains(s.tables, low) {
		s.tables = append(s.tables, low)
		s.depths = append(s.depths, depth)
	}
	s.alias[low] = low
	if alias != "" && !isKeyword(strings.ToUpper(alias)) {
		s.alias[strings.ToLower(alias)] = low
	}
}

var keywords = map[string]bool{
	"SELECT": true, "FROM": true, "WHERE": true, "AND": true, "OR": true, "NOT": true, "IN": true, "IS": true, "NULL": true, "ON": true,
	"JOIN": true, "LEFT": true, "RIGHT": true, "INNER": true, "OUTER": true, "FULL": true, "CROSS": true, "GROUP": true, "BY": true,
	"ORDER": true, "LIMIT": true, "OFFSET": true, "AS": true, "SET": true, "VALUES": true, "INTO": true, "UPDATE": true, "DELETE": true,
	"INSERT": true, "RETURNING": true, "HAVING": true, "DESC": true, "ASC": true, "DISTINCT": true, "LIKE": true, "ILIKE": true,
	"BETWEEN": true, "EXISTS": true, "CASE": true, "WHEN": true, "THEN": true, "ELSE": true, "END": true, "WITH": true, "UNION": true,
	"ALL": true, "CONFLICT": true, "DO": true, "NOTHING": true, "USING": true, "LATERAL": true, "OVER": true, "PARTITION": true,
	"FILTER": true, "TRUE": true, "FALSE": true, "ANY": true, "FOR": true, "SKIP": true, "LOCKED": true, "OF": true, "NOW": true,
}

func isKeyword(u string) bool { return keywords[u] }

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

// parse finds the main statement (after a WITH … AS (…) prefix) and its clauses.
func parse(sql string) *stmt {
	toks := tokenize(sql)
	s := &stmt{toks: toks, alias: map[string]string{}, clauses: map[string][]token{}}
	start := 0
	// Skip CTEs: WITH name AS ( … ) [, name AS ( … )] then the main verb.
	if len(toks) > 0 && toks[0].u == "WITH" {
		for i, t := range toks {
			if t.depth == 0 && i > 0 && (t.u == "SELECT" || t.u == "UPDATE" || t.u == "INSERT" || t.u == "DELETE") {
				start = i
				break
			}
		}
		// CTE bodies still name tables the statement reads.
		for i := 1; i < start; i++ {
			if (toks[i].u == "FROM" || toks[i].u == "JOIN") && i+1 < start {
				s.addTable(toks[i+1].s, "", 99)
			}
		}
	}
	if start >= len(toks) {
		return s
	}
	s.op = toks[start].u
	s.base = toks[start].depth
	cur := ""
	for i := start; i < len(toks); i++ {
		t := toks[i]
		// «SELECT DISTINCT ON (expr)» (PostgreSQL): that ON belongs to the
		// select list, it does not start a join condition.
		distinctOn := t.u == "ON" && i > 0 && toks[i-1].u == "DISTINCT"
		if t.depth == s.base && clauseKW[t.u] && !distinctOn {
			cur = t.u
			if t.u == "ON" && i+1 < len(toks) && toks[i+1].u == "CONFLICT" {
				cur = "CONFLICT"
			}
			continue
		}
		if t.depth == s.base && (t.u == "JOIN") {
			cur = "JOIN"
		}
		if cur != "" {
			s.clauses[cur] = append(s.clauses[cur], t)
		}
		// Tables: after FROM / JOIN / INTO / UPDATE / DELETE FROM, at any depth.
		prev := ""
		if i > 0 {
			prev = toks[i-1].u
		}
		if (prev == "FROM" || prev == "JOIN" || prev == "INTO" || prev == "UPDATE" || prev == "USING") && t.s != "(" && !isKeyword(t.u) && !paramRe.MatchString(t.s) {
			alias := ""
			if i+1 < len(toks) {
				n := toks[i+1]
				if n.u == "AS" && i+2 < len(toks) {
					alias = toks[i+2].s
				} else if !isKeyword(n.u) && !strings.ContainsAny(n.s, "(),;=") {
					alias = n.s
				}
			}
			s.addTable(t.s, alias, t.depth)
		}
	}
	// The main table is the first one at the statement's own level.
	for i, d := range s.depths {
		if d == s.base {
			if i == 0 {
				break
			}
			t := s.tables[i]
			copy(s.tables[1:i+1], s.tables[:i])
			s.tables[0] = t
			break
		}
	}
	return s
}

func joinText(ts []token) string {
	var b strings.Builder
	for i, t := range ts {
		fn := t.s == "(" && i > 0 && identRe.MatchString(ts[i-1].s) && (!keywords[ts[i-1].u] || ts[i-1].u == "NOW" || ts[i-1].u == "ANY")
		if i > 0 && !fn && t.s != ")" && t.s != "," && t.s != "." && ts[i-1].s != "(" && ts[i-1].s != "." && t.s != "::" && ts[i-1].s != "::" {
			b.WriteByte(' ')
		}
		b.WriteString(t.s)
	}
	return b.String()
}

// splitTop splits tokens by a separator at the clause's own depth.
func splitTop(ts []token, sep ...string) [][]token {
	if len(ts) == 0 {
		return nil
	}
	d := ts[0].depth
	var out [][]token
	var cur []token
	for _, t := range ts {
		if t.depth == d && contains(sep, t.u) {
			out = append(out, cur)
			cur = nil
			continue
		}
		cur = append(cur, t)
	}
	return append(out, cur)
}

func unquote(s string) string {
	if len(s) >= 2 && s[0] == '\'' {
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
	}
	return s
}

// col renders «t.status» as «subscriptions.status» when t is another table
// of the statement, and as «status» when it is the main one.
func (s *stmt) col(name string, main string) string {
	name = castRe.ReplaceAllString(name, "")
	if m := coalesceRe.FindStringSubmatch(name); m != nil {
		name = m[1]
	}
	if strings.Contains(strings.ToUpper(name), "SELECT") {
		return "(subconsulta)"
	}
	if !simpleColRe.MatchString(name) {
		return name
	}
	if i := strings.IndexByte(name, '.'); i > 0 {
		tbl := s.alias[strings.ToLower(name[:i])]
		c := name[i+1:]
		if tbl == "" || tbl == main {
			return c
		}
		return tbl + "." + c
	}
	return name
}

func value(t string) string {
	switch {
	case strings.HasPrefix(t, "'"):
		return "«" + unquote(t) + "»"
	case paramRe.MatchString(t):
		return "el parámetro " + t
	case strings.EqualFold(t, "now()") || strings.EqualFold(t, "now") || strings.EqualFold(t, "current_timestamp") || strings.EqualFold(t, "current_date"):
		return "la fecha actual"
	}
	return t
}

// condition renders one comparison in Spanish; unknown shapes stay as SQL.
func (s *stmt) condition(ts []token, main string) string {
	if len(ts) == 0 {
		return ""
	}
	txt := joinText(ts)
	// Parenthesized group or subquery: keep it short.
	if ts[0].s == "(" || ts[0].u == "EXISTS" || ts[0].u == "NOT" && len(ts) > 1 && ts[1].u == "EXISTS" {
		if strings.Contains(strings.ToUpper(txt), "SELECT") {
			neg := ""
			if ts[0].u == "NOT" {
				neg = "no "
			}
			return neg + "existe una fila relacionada (subconsulta)"
		}
		return "(" + strings.TrimSuffix(strings.TrimPrefix(txt, "("), ")") + ")"
	}
	if len(ts) >= 3 {
		left := s.col(ts[0].s, main)
		op := ts[1].u
		rest := ts[2:]
		rv := joinText(rest)
		if len(rest) == 1 || strings.EqualFold(rv, "now()") {
			rv = value(rv)
		}
		switch {
		case op == "=":
			return left + " es " + rv
		case op == "<>" || op == "!=":
			return left + " no es " + rv
		case op == "<" || op == "<=" || op == ">" || op == ">=":
			return left + " " + map[string]string{"<": "<", "<=": "≤", ">": ">", ">=": "≥"}[op] + " " + rv
		case op == "IS" && len(rest) == 1 && rest[0].u == "NULL":
			return left + " está vacío"
		case op == "IS" && len(rest) == 2 && rest[0].u == "NOT" && rest[1].u == "NULL":
			return left + " tiene valor"
		case op == "IN" || (op == "NOT" && len(rest) > 0 && rest[0].u == "IN"):
			vals := rest
			neg := ""
			if op == "NOT" {
				vals, neg = rest[1:], "no "
			}
			var vs []string
			for _, v := range vals {
				if strings.HasPrefix(v.s, "'") || paramRe.MatchString(v.s) {
					vs = append(vs, value(v.s))
				}
			}
			if strings.Contains(strings.ToUpper(joinText(vals)), "SELECT") {
				return left + " " + neg + "está en una subconsulta"
			}
			if len(vs) > 0 {
				return left + " " + neg + "es " + joinOr(vs)
			}
		case op == "LIKE" || op == "ILIKE":
			return left + " coincide con " + rv
		case op == "BETWEEN":
			return left + " entre " + rv
		case op == "=" && false:
		}
		if len(ts) >= 4 && ts[1].s == "=" && ts[2].u == "ANY" {
			return left + " está en la lista " + value(strings.Trim(joinText(ts[3:]), "()"))
		}
	}
	return txt
}

func joinOr(xs []string) string {
	if len(xs) == 0 {
		return ""
	}
	if len(xs) == 1 {
		return xs[0]
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " o " + xs[len(xs)-1]
}

func joinAnd(xs []string) string {
	if len(xs) == 0 {
		return ""
	}
	if len(xs) == 1 {
		return xs[0]
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " y " + xs[len(xs)-1]
}

func (s *stmt) conditions(ts []token, main string) string {
	var parts []string
	for _, or := range splitTop(ts, "OR") {
		var ands []string
		for _, c := range splitTop(or, "AND") {
			if r := s.condition(c, main); r != "" {
				ands = append(ands, r)
			}
		}
		if len(ands) > 0 {
			parts = append(parts, joinAnd(ands))
		}
	}
	return strings.Join(parts, "; o bien ")
}

func (s *stmt) columnsOf(clause string, main string) []string {
	var out []string
	for _, part := range splitTop(s.clauses[clause], ",") {
		if len(part) == 0 {
			continue
		}
		// «expr AS name» → name; «t.col» → col
		if n := len(part); n >= 3 && part[n-2].u == "AS" {
			out = append(out, part[n-1].s)
			continue
		}
		out = append(out, s.col(joinText(part), main))
	}
	return out
}

func (s *stmt) params() []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range s.toks {
		if paramRe.MatchString(t.s) && t.s != "?" && !seen[t.s] {
			seen[t.s] = true
			out = append(out, t.s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) && out[i][0] == '$' && out[j][0] == '$' {
			return len(out[i]) < len(out[j])
		}
		return out[i] < out[j]
	})
	return out
}

func (s *stmt) orderLimit(main string) string {
	var b []string
	if o := s.clauses["ORDER"]; len(o) > 0 {
		o = o[1:] // BY
		var keys []string
		for _, k := range splitTop(o, ",") {
			if len(k) == 0 {
				continue
			}
			dir := ""
			last := k[len(k)-1].u
			switch last {
			case "DESC":
				dir, k = " (de mayor a menor)", k[:len(k)-1]
			case "ASC":
				k = k[:len(k)-1]
			}
			keys = append(keys, s.col(joinText(k), main)+dir)
		}
		b = append(b, "ordena por "+joinAnd(keys))
	}
	if g := s.clauses["GROUP"]; len(g) > 1 {
		b = append(b, "agrupa por "+joinAnd(s.colsList(g[1:], main)))
	}
	if l := s.clauses["LIMIT"]; len(l) > 0 {
		n := strings.TrimPrefix(value(joinText(l)), "el parámetro ")
		if n == "1" {
			b = append(b, "solo la primera fila")
		} else {
			b = append(b, "máximo "+n+" filas")
		}
	}
	return strings.Join(b, ", ")
}

func (s *stmt) colsList(ts []token, main string) []string {
	var out []string
	for _, p := range splitTop(ts, ",") {
		if len(p) > 0 {
			out = append(out, s.col(joinText(p), main))
		}
	}
	return out
}

// Explain describes a statement; an empty sentence means it is not SQL the
// explainer understands (it is then shown as is).
//
// SQL the explainer trips on is still SQL: it comes back without a sentence
// (shown as is) instead of taking the data model of the repo down with it.
func Explain(sql string, o Options) (e Explanation) {
	s := parse(sql)
	e = Explanation{Op: s.op, Tables: s.tables, Params: s.params()}
	defer func() {
		if recover() != nil {
			e = Explanation{Op: s.op, Tables: s.tables, Params: s.params()}
		}
	}()
	if s.op == "" || len(s.tables) == 0 {
		return e
	}
	main := s.tables[0]
	upper := strings.ToUpper(sql)
	where := s.clauses["WHERE"]
	cond := s.conditions(where, main)

	// Complexity: what a sentence cannot carry well.
	joins := 0
	for _, t := range s.toks {
		if t.u == "JOIN" {
			joins++
		}
	}
	if joins >= 2 {
		e.ComplexWhy = append(e.ComplexWhy, fmt.Sprintf("%d JOINs", joins))
	}
	if strings.HasPrefix(strings.TrimSpace(upper), "WITH") {
		e.ComplexWhy = append(e.ComplexWhy, "CTE (WITH)")
	}
	if strings.Count(upper, "SELECT") > 1 && !strings.HasPrefix(strings.TrimSpace(upper), "WITH") || strings.Count(upper, "SELECT") > 2 {
		e.ComplexWhy = append(e.ComplexWhy, "subconsultas")
	}
	if regexp.MustCompile(`\bOVER\s*\(`).MatchString(upper) {
		e.ComplexWhy = append(e.ComplexWhy, "funciones de ventana")
	}
	if regexp.MustCompile(`\bFILTER\s*\(\s*WHERE`).MatchString(upper) {
		e.ComplexWhy = append(e.ComplexWhy, "agregados con FILTER")
	}
	if strings.Contains(upper, " UNION ") {
		e.ComplexWhy = append(e.ComplexWhy, "UNION")
	}
	if strings.Count(upper, "CASE ") >= 2 {
		e.ComplexWhy = append(e.ComplexWhy, "varios CASE")
	}
	e.Complex = len(e.ComplexWhy) > 0

	others := ""
	if len(s.tables) > 1 {
		others = " junto con " + joinAnd(s.tables[1:])
	}
	switch s.op {
	case "SELECT":
		cols := s.columnsOf("SELECT", main)
		what := "todas las columnas"
		if len(cols) > 1 || len(cols) == 1 && !strings.HasSuffix(cols[0], "*") {
			if len(cols) > 4 {
				what = joinAnd(cols[:4]) + fmt.Sprintf(" (y %d más)", len(cols)-4)
			} else {
				what = joinAnd(cols)
			}
		}
		sel := s.clauses["SELECT"]
		distinct := len(sel) > 0 && sel[0].u == "DISTINCT"
		perKey := ""
		if distinct && len(sel) > 1 && sel[1].u == "ON" {
			// DISTINCT ON (k1, k2) cols: one row per key, the first one in
			// the ORDER BY. The keys are between the parentheses after ON.
			distinct = false
			rest := sel[2:]
			if len(rest) > 0 && rest[0].s == "(" {
				end := len(rest)
				for j := 1; j < len(rest); j++ {
					if rest[j].s == ")" && rest[j].depth == rest[0].depth {
						end = j
						break
					}
				}
				perKey = joinAnd(s.colsList(rest[1:end], main))
				if end < len(rest) {
					rest = rest[end+1:]
				} else {
					rest = nil
				}
			}
			cols = s.colsList(rest, main)
			what = "todas las columnas"
			if len(cols) > 1 || len(cols) == 1 && !strings.HasSuffix(cols[0], "*") {
				if len(cols) > 4 {
					what = joinAnd(cols[:4]) + fmt.Sprintf(" (y %d más)", len(cols)-4)
				} else {
					what = joinAnd(cols)
				}
			}
		}
		if distinct {
			cols = s.colsList(sel[1:], main)
			what = "los valores distintos de " + joinAnd(cols)
		}
		e.Sentence = "Lee " + what + " de " + main + others
		if perKey != "" {
			e.Sentence += ", una sola fila por cada " + perKey + " (la primera según el orden)"
		}
		aggs, filtered := 0, 0
		for _, c := range cols {
			if aggRe.MatchString(c) {
				aggs++
				if strings.Contains(strings.ToUpper(c), "FILTER") {
					filtered++
				}
			}
		}
		switch {
		case len(cols) == 1 && regexp.MustCompile(`(?i)^count\s*\(`).MatchString(cols[0]) && filtered == 0:
			e.Sentence = "Cuenta las filas de " + main + others
		case aggs == len(cols) && aggs > 1:
			e.Sentence = fmt.Sprintf("Calcula %d totales (COUNT, SUM…) sobre %s%s", aggs, main, others)
			if filtered > 0 {
				e.Sentence += fmt.Sprintf(", %d de ellos con su propio filtro (FILTER)", filtered)
			}
		}
		if cond != "" {
			e.Sentence += " cuando " + cond
		}
		if ol := s.orderLimit(main); ol != "" {
			e.Sentence += "; " + ol
		}
	case "UPDATE":
		var sets []string
		for _, a := range splitTop(s.clauses["SET"], ",") {
			if len(a) >= 3 && a[1].s == "=" {
				v := joinText(a[2:])
				if len(a) == 3 || strings.EqualFold(v, "now()") {
					v = value(v)
				}
				to := " a " + v
				if strings.HasPrefix(v, "el parámetro") {
					to = " al" + strings.TrimPrefix(v, "el") // «a el parámetro» → «al parámetro»
				}
				sets = append(sets, s.col(a[0].s, main)+to)
			}
		}
		e.Sentence = "Cambia " + main
		if len(sets) > 0 {
			if len(sets) > 4 {
				sets = append(sets[:4], fmt.Sprintf("%d columnas más", len(sets)-4))
			}
			e.Sentence = "Cambia en " + main + " " + joinAnd(sets)
		}
		if cond != "" {
			e.Sentence += " cuando " + cond
		}
		if len(s.tables) > 1 {
			e.Sentence += " (cruzando con " + joinAnd(s.tables[1:]) + ")"
		}
	case "INSERT":
		e.Sentence = "Inserta una fila en " + main
		var cols []string
		// INSERT INTO t (a, b) VALUES …: the column list follows the table.
		for i, t := range s.toks {
			if t.u == "INTO" && i+2 < len(s.toks) && s.toks[i+2].s == "(" {
				d := s.toks[i+2].depth + 1
				for j := i + 3; j < len(s.toks) && s.toks[j].depth >= d; j++ {
					if s.toks[j].depth == d && s.toks[j].s != "," && s.toks[j].s != ")" {
						cols = append(cols, s.toks[j].s)
					}
				}
				break
			}
		}
		if len(cols) > 0 {
			if len(cols) > 5 {
				e.Sentence += " (" + strings.Join(cols[:5], ", ") + fmt.Sprintf(" y %d más)", len(cols)-5)
			} else {
				e.Sentence += " (" + strings.Join(cols, ", ") + ")"
			}
		}
		if strings.Contains(upper, "SELECT") && len(s.tables) > 1 {
			e.Sentence = "Copia en " + main + " filas leídas de " + joinAnd(s.tables[1:])
		}
		if c := s.clauses["CONFLICT"]; len(c) > 0 {
			if strings.Contains(strings.ToUpper(joinText(c)), "NOTHING") {
				e.Sentence += "; si ya existe, no hace nada"
			} else {
				e.Sentence += "; si ya existe, la actualiza"
			}
		}
	case "DELETE":
		e.Sentence = "Borra filas de " + main
		if cond != "" {
			e.Sentence += " cuando " + cond
		}
	default:
		return e
	}
	if len(e.Params) > 0 {
		e.Sentence += " (parámetros: " + strings.Join(e.Params, ", ") + ")"
	}
	e.Sentence += "."

	// Risky shapes.
	if (s.op == "UPDATE" || s.op == "DELETE") && len(where) == 0 {
		e.Warnings = append(e.Warnings, Warning{Rule: "no-where", Severity: "alto", Text: "Sin WHERE: afecta todas las filas de " + main + "."})
	}
	if s.op == "SELECT" {
		if cols := s.clauses["SELECT"]; len(cols) > 0 && (cols[0].s == "*" || len(cols) == 1 && strings.HasSuffix(cols[0].s, ".*")) {
			e.Warnings = append(e.Warnings, Warning{Rule: "select-star", Severity: "bajo", Text: "SELECT *: trae todas las columnas, también las que no usa y las que se agreguen después."})
		}
		if len(where) == 0 && len(s.clauses["LIMIT"]) == 0 && !regexp.MustCompile(`(?i)^\s*SELECT\s+COUNT\(`).MatchString(sql) && len(s.clauses["GROUP"]) == 0 {
			e.Warnings = append(e.Warnings, Warning{Rule: "full-scan", Severity: "bajo", Text: "Lee la tabla entera: sin WHERE ni LIMIT."})
		}
	}
	if o.Concat {
		e.Warnings = append(e.Warnings, Warning{Rule: "sql-concat", Severity: "alto", Text: "El SQL se arma concatenando texto: riesgo de inyección si entra un valor del usuario."})
	}
	if tc := o.TenantColumn[main]; tc != "" && s.op != "INSERT" {
		mentioned := false
		// Only filters count: «SELECT a.tenant_id … WHERE a.id = $1» does
		// not isolate tenants.
		var filters []token
		for _, c := range []string{"WHERE", "ON", "JOIN", "HAVING", "USING", "FROM"} {
			filters = append(filters, s.clauses[c]...)
		}
		for _, t := range s.toks {
			if t.depth > s.base { // subqueries and CTE bodies filter too
				filters = append(filters, t)
			}
		}
		for _, t := range filters {
			l := strings.ToLower(t.s)
			if l == tc || strings.HasSuffix(l, "."+tc) {
				mentioned = true
				break
			}
		}
		if !mentioned {
			// By primary key: isolation rests on the caller having checked
			// the id. Otherwise the statement spans every tenant's rows.
			byID := false
			for _, and := range splitTop(where, "AND") {
				if len(and) == 3 && and[1].s == "=" && paramRe.MatchString(and[2].s) && (strings.EqualFold(and[0].s, "id") || strings.HasSuffix(strings.ToLower(and[0].s), ".id")) {
					byID = true
				}
			}
			if byID {
				e.Warnings = append(e.Warnings, Warning{Rule: "no-tenant", Severity: "bajo", Text: fmt.Sprintf("No filtra por %s: busca por id, así que el aislamiento entre tenants depende de que quien la llama haya validado ese id.", tc)})
			} else {
				e.Warnings = append(e.Warnings, Warning{Rule: "no-tenant", Severity: "medio", Text: fmt.Sprintf("No filtra por %s: abarca filas de todos los tenants (correcto en tareas globales; revisar si la llama un usuario).", tc)})
			}
		}
	}
	return e
}

// Identifiers returns the lower-case names a statement mentions (tables,
// aliases, columns, functions): what an AI explanation may refer to.
func Identifiers(sql string) map[string]bool {
	out := map[string]bool{}
	for _, t := range tokenize(sql) {
		if t.s == "" || strings.HasPrefix(t.s, "'") || paramRe.MatchString(t.s) {
			continue
		}
		c := t.s[0]
		if c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '"' || c == '`' {
			name := strings.ToLower(strings.Trim(t.s, "`\""))
			out[name] = true
			for _, p := range strings.Split(name, ".") {
				out[p] = true
			}
		}
	}
	return out
}
