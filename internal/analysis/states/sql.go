package states

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// State machines kept in the database: most services do not declare an enum
// for a lifecycle, they write it as text in SQL. A transition is an UPDATE
// that sets a state column to a literal; the WHERE clause on the same column,
// when present, is its origin (the guard). CREATE TABLE gives the initial
// state (DEFAULT) and the declared set (CHECK … IN); INSERT gives the states
// rows are created in. Nothing is inferred beyond what the statements say.

// AnyState is the origin of a transition with no guard on the state: the
// code changes the state whatever it was.
const AnyState = "*"

var (
	stateColRe = `(?:[a-z_][a-z0-9_]*_)?(?:status|state|phase|stage|estado|fase)`
	updateRe   = regexp.MustCompile(`(?is)\bUPDATE\s+(?:ONLY\s+)?"?([a-z_][a-z0-9_.]*)"?(?:\s+(?:AS\s+)?([a-z_][a-z0-9_]*))?\s+SET\s`)
	setColRe   = regexp.MustCompile(`(?i)(?:\b[a-z_][a-z0-9_]*\.)?\b(` + stateColRe + `)\s*=\s*('([^'\n]{1,40})'|\$\d+|\?|:[a-z_]+|@[a-z_]+)`)
	// The qualifier (alias or table) is captured: «s.status» in the WHERE of
	// «UPDATE tenants t … FROM subscriptions s» is another table's column.
	eqRe        = `(?i)(?:\b([a-z_][a-z0-9_]*)\.)?\b%s\s*(=|<>|!=)\s*'([^'\n]{1,40})'`
	inRe        = `(?i)(?:\b([a-z_][a-z0-9_]*)\.)?\b%s\s+(NOT\s+)?IN\s*\(([^)]*)\)`
	whereRe     = regexp.MustCompile(`(?i)\bWHERE\b`)
	fromRe      = regexp.MustCompile(`(?i)\bFROM\b`)
	createRe    = regexp.MustCompile(`(?is)\bCREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?"?([a-z_][a-z0-9_.]*)"?\s*\(`)
	insertRe    = regexp.MustCompile(`(?is)\bINSERT\s+INTO\s+"?([a-z_][a-z0-9_.]*)"?\s*\(([^)]*)\)\s*VALUES\s*\(`)
	litRe       = regexp.MustCompile(`'([^'\n]{1,40})'`)
	testLitRe   = regexp.MustCompile("'([^'\\n]{1,40})'|\"([^\"\\n]{1,40})\"|`([^`\\n]{1,40})`")
	stateNameRe = regexp.MustCompile(`(?i)^` + stateColRe + `$`)
)

type sqlKey struct{ table, col string }

type sqlMachine struct {
	key         sqlKey
	states      []string
	stateSet    map[string]bool
	initial     []string
	declared    *model.Evidence // CREATE TABLE line of the column
	transitions []model.Transition
	seen        map[string]bool
	dynamic     []model.Evidence // SET col = $n: target not in the statement
}

func (m *sqlMachine) addState(s string) {
	if s == "" || m.stateSet[s] {
		return
	}
	m.stateSet[s] = true
	m.states = append(m.states, s)
}

// statementAt is the SQL text that starts at i: up to the end of the string
// literal holding it (backtick, triple or double quote) or the first «;».
func statementAt(text string, i int) string {
	end := len(text)
	if j := strings.IndexAny(text[i:], "`;\""); j >= 0 {
		end = i + j
	}
	if end-i > 1500 {
		end = i + 1500
	}
	return text[i:end]
}

func lineOf(text string, off int) int { return strings.Count(text[:off], "\n") + 1 }

// splitTop splits by commas outside parentheses and quotes.
func splitTop(s string) []string {
	var out []string
	depth, q, start := 0, false, 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '\'':
			q = !q
		case q:
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == ',' && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

func bareTable(t string) string {
	t = strings.ToLower(strings.Trim(t, `"`))
	if i := strings.LastIndexByte(t, '.'); i >= 0 {
		t = t[i+1:]
	}
	return t
}

// SQL detects state machines written as SQL in one repo's sources.
func SQL(repo string, facts model.Facts, src map[string][]byte) []model.StateMachine {
	funcsByFile := map[string][]model.Function{}
	funcName := map[string]string{}
	for _, f := range facts.Functions {
		funcsByFile[f.Path] = append(funcsByFile[f.Path], f)
		funcName[f.ID] = f.Name
	}
	paths := make([]string, 0, len(src))
	for p := range src {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	machines := map[sqlKey]*sqlMachine{}
	get := func(k sqlKey) *sqlMachine {
		m := machines[k]
		if m == nil {
			m = &sqlMachine{key: k, stateSet: map[string]bool{}, seen: map[string]bool{}}
			machines[k] = m
		}
		return m
	}
	tested := map[string]bool{}
	var testFiles []string

	for _, p := range paths {
		text := string(src[p])
		if symbols.IsTestPath(p) {
			for _, l := range testLitRe.FindAllStringSubmatch(text, -1) {
				tested[l[1]+l[2]+l[3]] = true // a test writes the state as a string: 'x', "x" or `x`
			}
			testFiles = append(testFiles, p)
			continue
		}
		if lower := strings.ToLower(text); !strings.Contains(lower, "update") && !strings.Contains(lower, "create table") && !strings.Contains(lower, "insert") {
			continue
		}
		// UPDATE … SET col = 'x' [WHERE col = 'y' | IN (…) | <> 'z']
		for _, loc := range updateRe.FindAllStringSubmatchIndex(text, -1) {
			table := bareTable(text[loc[2]:loc[3]])
			stmt := statementAt(text, loc[0])
			setStart := loc[1] - loc[0]
			body := stmt[setStart:]
			where := ""
			if w := whereRe.FindStringIndex(body); w != nil {
				where, body = body[w[1]:], body[:w[0]]
			}
			if f := fromRe.FindStringIndex(body); f != nil { // UPDATE … SET … FROM other WHERE …
				body = body[:f[0]]
			}
			alias := ""
			if loc[4] >= 0 {
				alias = strings.ToLower(text[loc[4]:loc[5]])
			}
			ours := func(q string) bool {
				q = strings.ToLower(q)
				return q == "" || q == alias || q == table
			}
			for _, sm := range setColRe.FindAllStringSubmatchIndex(body, -1) {
				col := strings.ToLower(body[sm[2]:sm[3]])
				k := sqlKey{table, col}
				off := loc[0] + setStart + sm[0]
				ln := lineOf(text, off)
				ev := model.Evidence{Repo: repo, Path: p, Line: ln, Snippet: strings.TrimSpace(lineAt(src[p], ln))}
				m := get(k)
				if sm[6] < 0 { // parameter: the new state comes from the caller
					m.dynamic = append(m.dynamic, ev)
					continue
				}
				to := body[sm[6]:sm[7]]
				m.addState(to)
				trigger := funcName[enclosing(funcsByFile[p], ln)]
				if trigger == "" {
					trigger = path.Base(p)
				}
				var from []string
				guarded := false
				for _, g := range regexp.MustCompile(fmt.Sprintf(eqRe, regexp.QuoteMeta(col))).FindAllStringSubmatch(where, -1) {
					if !ours(g[1]) {
						continue
					}
					guarded = true
					if g[2] == "=" {
						from = append(from, g[3])
					}
					m.addState(g[3])
				}
				for _, g := range regexp.MustCompile(fmt.Sprintf(inRe, regexp.QuoteMeta(col))).FindAllStringSubmatch(where, -1) {
					if !ours(g[1]) {
						continue
					}
					guarded = true
					for _, l := range litRe.FindAllStringSubmatch(g[3], -1) {
						m.addState(l[1])
						if g[2] == "" {
							from = append(from, l[1])
						}
					}
				}
				if len(from) == 0 {
					from = []string{AnyState} // no guard, or only «<> x» / «NOT IN»
				}
				for _, f := range from {
					if f == to {
						continue
					}
					conf := model.ConfHigh
					if f == AnyState {
						conf = model.ConfMedium
					}
					key := f + ">" + to + ">" + trigger
					if m.seen[key] {
						continue
					}
					m.seen[key] = true
					m.transitions = append(m.transitions, model.Transition{From: f, To: to, Trigger: trigger, Guarded: guarded, Confidence: conf, Evidence: ev})
				}
			}
		}
		// CREATE TABLE t ( col TEXT DEFAULT 'x' CHECK (col IN ('x','y')) …
		for _, loc := range createRe.FindAllStringSubmatchIndex(text, -1) {
			table := bareTable(text[loc[2]:loc[3]])
			open := loc[1] - 1
			depth, end := 0, len(text)
			for i := open; i < len(text); i++ {
				if text[i] == '(' {
					depth++
				} else if text[i] == ')' {
					depth--
					if depth == 0 {
						end = i
						break
					}
				}
			}
			off := open + 1
			for _, def := range splitTop(text[open+1 : end]) {
				f := strings.Fields(strings.TrimSpace(def))
				defOff := off + strings.Index(def, strings.TrimLeft(def, " \t\r\n"))
				off += len(def) + 1
				if len(f) < 2 || !stateNameRe.MatchString(strings.Trim(f[0], `"`)) {
					continue
				}
				col := strings.ToLower(strings.Trim(f[0], `"`))
				m := get(sqlKey{table, col})
				ln := lineOf(text, defOff)
				m.declared = &model.Evidence{Repo: repo, Path: p, Line: ln, Snippet: strings.TrimSpace(lineAt(src[p], ln))}
				if d := regexp.MustCompile(`(?i)\bDEFAULT\s+'([^']{1,40})'`).FindStringSubmatch(def); d != nil {
					m.addState(d[1])
					m.initial = append(m.initial, d[1])
				}
				if c := regexp.MustCompile(`(?i)\bCHECK\s*\(\s*"?` + regexp.QuoteMeta(col) + `"?\s+IN\s*\(([^)]*)\)`).FindStringSubmatch(def); c != nil {
					for _, l := range litRe.FindAllStringSubmatch(c[1], -1) {
						m.addState(l[1])
					}
				}
			}
		}
		// INSERT INTO t (…, col, …) VALUES (…, 'x', …): rows are born in 'x'.
		for _, loc := range insertRe.FindAllStringSubmatchIndex(text, -1) {
			table := bareTable(text[loc[2]:loc[3]])
			cols := splitTop(text[loc[4]:loc[5]])
			rest := text[loc[1]:]
			depth, end := 1, len(rest)
			for i := 0; i < len(rest) && i < 4000; i++ {
				if rest[i] == '(' {
					depth++
				} else if rest[i] == ')' {
					depth--
					if depth == 0 {
						end = i
						break
					}
				}
			}
			vals := splitTop(rest[:min(end, len(rest))])
			for i, c := range cols {
				c = strings.ToLower(strings.Trim(strings.TrimSpace(c), `"`))
				if i >= len(vals) || !stateNameRe.MatchString(c) {
					continue
				}
				if l := litRe.FindStringSubmatch(strings.TrimSpace(vals[i])); l != nil && strings.HasPrefix(strings.TrimSpace(vals[i]), "'") {
					m := get(sqlKey{table, c})
					m.addState(l[1])
					m.initial = append(m.initial, l[1])
				}
			}
		}
	}

	keys := make([]sqlKey, 0, len(machines))
	for k, m := range machines {
		if len(m.transitions) > 0 {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].table != keys[j].table {
			return keys[i].table < keys[j].table
		}
		return keys[i].col < keys[j].col
	})
	testFile := ""
	if len(testFiles) > 0 {
		testFile = testFiles[0]
	}
	var out []model.StateMachine
	for _, k := range keys {
		m := machines[k]
		ev := m.transitions[0].Evidence
		if m.declared != nil {
			ev = *m.declared
		}
		ev.Snippet = ""
		sm := model.StateMachine{
			ID: fmt.Sprintf("%s:sm:sql:%s.%s", repo, k.table, k.col), Name: k.table + "." + k.col, Entity: k.table, Repo: repo,
			Source: "sql", Evidence: ev, Transitions: m.transitions,
		}
		sm.Dynamic = append(sm.Dynamic, m.dynamic...)
		initial := map[string]bool{}
		for _, s := range m.initial {
			initial[s] = true
		}
		finish(&sm, repo, m.states, initial, tested, testFile)
		out = append(out, sm)
	}
	return out
}
