package inspect

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Quality thresholds.
const (
	LongFunction     = 80
	VeryLongFunction = 150
	MaxNesting       = 4
	MaxParams        = 6
	GodFileLines     = 1000
)

// Quality inspects every repo for probable bugs and code smells.
func Quality(repos []model.RepoResult, sources map[string]map[string][]byte) Inspection {
	out := Inspection{Kind: KindQuality, Categories: categoriesFor(KindQuality)}
	for i := range repos {
		r := &repos[i]
		c := newRepoCtx(KindQuality, r, sources[r.Repo.Name])
		if !c.hasCode() {
			continue
		}
		out.AnalyzedRepos = append(out.AnalyzedRepos, c.name)
		goOld := goModBefore122(sources[r.Repo.Name])
		dbFuncs := c.dbFuncNames()
		for _, f := range c.files {
			if f.Lang == langConf {
				continue
			}
			c.errorHandling(f)
			c.resources(f)
			c.concurrency(f, goOld)
			c.performance(f, dbFuncs)
			c.bugs(f)
			c.smells(f)
		}
		c.functionSmells()
		c.complexityRefs()
		out.Findings = append(out.Findings, c.finish()...)
	}
	sortFindings(out.Findings)
	out.Summary = summarize(KindQuality, out.Findings, len(out.AnalyzedRepos) > 0)
	out.Normalize(KindQuality)
	return out
}

var goVersionRe = regexp.MustCompile(`(?m)^go\s+1\.(\d+)`)

// goModBefore122 tells whether some go.mod of the repo declares go < 1.22
// (loop variables shared between iterations).
func goModBefore122(src map[string][]byte) bool {
	for p, b := range src {
		if p == "go.mod" || strings.HasSuffix(p, "/go.mod") {
			if m := goVersionRe.FindSubmatch(b); m != nil {
				if n, _ := strconv.Atoi(string(m[1])); n < 22 {
					return true
				}
			}
		}
	}
	return false
}

// ---- error handling ----

var (
	goErrFuncs     = `(?:json\.Unmarshal|json\.NewDecoder\([^)]*\)\.Decode|xml\.Unmarshal|yaml\.Unmarshal|strconv\.(?:Atoi|Parse\w+)|os\.(?:Open|OpenFile|Create|ReadFile|WriteFile|Remove|RemoveAll|Mkdir|MkdirAll|Rename|Setenv|Chdir|Stat|ReadDir)|io\.(?:ReadAll|Copy)|ioutil\.\w+|http\.NewRequest\w*|url\.Parse|time\.Parse\w*|filepath\.(?:Abs|Rel)|\w+\.(?:Exec|ExecContext|Query|QueryContext|Scan|Commit|Begin|BeginTx|Marshal))`
	goIgnTupleRe   = regexp.MustCompile(`^\s*[\w.]+\s*,\s*_\s*:?=\s*` + goErrFuncs + `\(`)
	goIgnBlankRe   = regexp.MustCompile(`^\s*_\s*=\s*` + goErrFuncs + `\(`)
	goBareCallRe   = regexp.MustCompile(`^\s*` + `(?:json\.Unmarshal|xml\.Unmarshal|yaml\.Unmarshal|os\.(?:Remove|RemoveAll|Mkdir|MkdirAll|Rename|Setenv|WriteFile)|\w+\.(?:Exec|ExecContext|Commit))` + `\(`)
	goEmptyErrRe   = regexp.MustCompile(`if\s+err\s*!=\s*nil\s*\{\s*\}`)
	emptyCatchRe   = regexp.MustCompile(`\bcatch\s*(?:\([^)]*\))?\s*\{\s*\}`)
	pyExceptPassRe = regexp.MustCompile(`(?m)^(\s*)except\b[^:\n]*:\s*(?:pass\b|\.\.\.)?\s*\n(?:\s*\n)*\s*(?:pass|\.\.\.)\s*$|(?m)^\s*except\b[^:\n]*:\s*(?:pass|\.\.\.)\s*$`)
	pyBareExceptRe = regexp.MustCompile(`(?m)^\s*except\s*:`)
	goPkgMainRe    = regexp.MustCompile(`(?m)^package\s+main\b`)
	goPanicRe      = regexp.MustCompile(`(?:^|[^\w.])panic\(`)
)

func (c *repoCtx) errorHandling(f *file) {
	switch f.Lang {
	case langGo:
		for i, l := range f.Lines {
			ln := i + 1
			if raw := f.rawLine(ln); strings.Contains(raw, "nolint") || strings.Contains(raw, "//") && goIgnBlankRe.MatchString(l) {
				continue // acknowledged: //nolint:errcheck or an explicit _ = with a reason
			}
			switch {
			case goIgnTupleRe.MatchString(l), goIgnBlankRe.MatchString(l):
				// An explicit _ is a visible decision (often a default value):
				// worth reviewing, not an alarm like a call whose error vanishes.
				c.add("ignored-error", f, ln, opt{sev: lo, title: "Error descartado con _"})
			case goBareCallRe.MatchString(l):
				c.add("ignored-error", f, ln, opt{title: "Error de la llamada no se comprueba"})
			}
		}
		for _, m := range goEmptyErrRe.FindAllStringIndex(f.Code, -1) {
			c.add("empty-catch", f, f.line(m[0]), opt{title: "if err != nil vacío"})
		}
		if !goPkgMainRe.MatchString(f.Code) {
			for _, m := range goPanicRe.FindAllStringIndex(f.Code, -1) {
				ln := f.line(m[0])
				if fn, ok := c.funcAt(f.Path, ln); ok && (strings.HasPrefix(fn.Name, "Must") || fn.Name == "init") {
					continue
				}
				c.add("panic-in-library", f, ln, opt{})
			}
		}
	case langJava, langCS, langJS:
		for _, m := range emptyCatchRe.FindAllStringIndex(f.Code, -1) {
			o := opt{}
			if f.Lang == langJS && !strings.Contains(f.Code[m[0]:m[1]], "(") {
				o.sev = lo // `catch {}` without a binding: an explicit, deliberate ignore
			}
			c.add("empty-catch", f, f.line(m[0]), o)
		}
	case langPy:
		for _, m := range pyExceptPassRe.FindAllStringIndex(f.Code, -1) {
			start := m[0]
			if j := strings.Index(f.Code[start:m[1]], "except"); j >= 0 {
				start += j
			}
			c.add("empty-catch", f, f.line(start), opt{title: "except que solo hace pass"})
		}
		for _, m := range pyBareExceptRe.FindAllStringIndex(f.Code, -1) {
			start := m[0] + strings.Index(f.Code[m[0]:m[1]], "except")
			c.add("bare-except", f, f.line(start), opt{})
		}
	}
}

// ---- resources ----

var (
	goRespRe    = regexp.MustCompile(`(\w+)\s*,\s*\w+\s*:?=\s*(?:http\.(?:Get|Post|Head|PostForm)|[\w.]+\.Do)\(`)
	goOpenRe    = regexp.MustCompile(`(\w+)\s*,\s*\w+\s*:?=\s*os\.(?:Open|Create|OpenFile)\(`)
	pyOpenRe    = regexp.MustCompile(`(?m)^\s*(\w+)\s*=\s*open\(`)
	javaOpenRe  = regexp.MustCompile(`(?:[\w<>]+\s+)?(\w+)\s*=\s*(?:new\s+(?:FileInputStream|FileOutputStream|FileReader|FileWriter|BufferedReader|BufferedWriter|Scanner|PrintWriter|ZipFile|RandomAccessFile)\(|[\w.]+\.getConnection\(|[\w.]+\.(?:prepareStatement|createStatement)\()`)
	csOpenRe    = regexp.MustCompile(`(?:var|[\w<>]+)\s+(\w+)\s*=\s*new\s+(?:SqlConnection|NpgsqlConnection|MySqlConnection|FileStream|StreamReader|StreamWriter|SqlCommand|NpgsqlCommand|BinaryReader|BinaryWriter)\(`)
	tryWithRes  = regexp.MustCompile(`^\s*try\s*\(`)
	usingPrefix = regexp.MustCompile(`^\s*(?:await\s+)?using\b`)
)

func (c *repoCtx) resources(f *file) {
	check := func(re *regexp.Regexp, closeFmt []string, what string, skipLine func(string) bool) {
		for _, m := range re.FindAllStringSubmatchIndex(f.Code, -1) {
			v := f.Code[m[2]:m[3]]
			if v == "_" {
				continue
			}
			ln := f.line(m[0])
			if skipLine != nil && skipLine(f.codeLine(ln)) {
				continue
			}
			fn, ok := c.funcAt(f.Path, ln)
			if !ok {
				continue
			}
			body := f.span(ln, fn.End)
			closed := false
			for _, cf := range closeFmt {
				if strings.Contains(body, fmt.Sprintf(cf, v)) {
					closed = true
				}
			}
			if closed || regexp.MustCompile(`(?m)\breturn\s+&?`+regexp.QuoteMeta(v)+`\s*(?:,|;|\)|$)`).MatchString(body) {
				continue
			}
			c.add("unclosed-resource", f, ln, opt{title: what + " «" + v + "» sin cerrar en la función"})
		}
	}
	switch f.Lang {
	case langGo:
		check(goRespRe, []string{"%s.Body.Close()"}, "Respuesta HTTP", nil)
		check(goOpenRe, []string{"%s.Close()"}, "Archivo", nil)
	case langPy:
		check(pyOpenRe, []string{"%s.close()"}, "Archivo", nil)
	case langJava:
		check(javaOpenRe, []string{"%s.close()"}, "Recurso", func(l string) bool { return tryWithRes.MatchString(l) })
	case langCS:
		check(csOpenRe, []string{"%s.Dispose()", "%s.Close()"}, "Recurso", func(l string) bool { return usingPrefix.MatchString(l) })
	}
}

// ---- concurrency ----

var (
	goDeferRe   = regexp.MustCompile(`(?m)^\s*defer\b`)
	goStmtRe    = regexp.MustCompile(`(?m)^\s*go\s+(func\s*\(|[\w.]+\()`)
	lifecycleRe = regexp.MustCompile(`\bctx\b|context\.|\bwg\b|WaitGroup|errgroup|\.Done\(\)|\bdone\b|<-|chan\b|\bsem\b|\.Go\(|stop|quit|cancel`)
	goRangeRe   = regexp.MustCompile(`^\s*for\s+(\w+)(?:\s*,\s*(\w+))?\s*:=\s*range\b`)
	mapWriteRe  = regexp.MustCompile(`\b(\w+)\[[^\]]+\]\s*(?:=|\+\+|\+=|-=)`)
	lockRe      = regexp.MustCompile(`\.Lock\(\)|sync\.Map|\.Store\(|atomic\.|<-|chan\b`)
)

func (c *repoCtx) concurrency(f *file, goOld bool) {
	if f.Lang != langGo {
		return
	}
	for _, m := range goDeferRe.FindAllStringIndex(f.Code, -1) {
		ln := f.line(m[1])
		if in, _ := c.inLoop(f, ln); in {
			c.add("defer-in-loop", f, ln, opt{})
		}
	}
	for _, m := range goStmtRe.FindAllStringSubmatchIndex(f.Code, -1) {
		ln := f.line(m[1])
		start := m[2]
		var body string
		if strings.HasPrefix(f.Code[start:m[3]], "func") {
			open := strings.IndexByte(f.Code[start:], '{')
			if open < 0 {
				continue
			}
			end := matchClose(f.Code, start+open)
			if end < 0 {
				continue
			}
			// include the call arguments after the closure: go func(x){…}(x)
			tail := f.Code[end+1 : min(len(f.Code), end+200)]
			if i := strings.IndexByte(tail, '\n'); i >= 0 {
				tail = tail[:i]
			}
			body = f.Code[start:end+1] + tail
		} else {
			open := m[3] - 1
			end := matchClose(f.Code, open)
			if end < 0 {
				continue
			}
			body = f.Code[start : end+1]
		}
		if !lifecycleRe.MatchString(body) {
			c.add("goroutine-leak", f, ln, opt{})
		}
		if strings.HasPrefix(f.Code[start:m[3]], "func") {
			if mw := mapWriteRe.FindStringSubmatch(body); mw != nil && !lockRe.MatchString(body) {
				c.add("goroutine-map-write", f, ln, opt{title: "Escritura en «" + mw[1] + "» desde una goroutine sin lock visible"})
			}
			if goOld {
				if in, loopLine := c.inLoop(f, ln); in {
					if rm := goRangeRe.FindStringSubmatch(f.codeLine(loopLine)); rm != nil {
						closureHead := body[:strings.IndexByte(body, '{')+1]
						inner := body[len(closureHead):]
						for _, v := range rm[1:] {
							if v == "" || v == "_" || strings.Contains(closureHead, v) {
								continue
							}
							if regexp.MustCompile(`\b`+v+`\b`).MatchString(inner) && !regexp.MustCompile(`\}\s*\([^)]*\b`+v+`\b`).MatchString(body) {
								c.add("loop-var-capture", f, ln, opt{title: "La goroutine captura «" + v + "», variable del bucle (go.mod < 1.22)"})
								break
							}
						}
					}
				}
			}
		}
	}
}

// ---- performance ----

// dbFuncNames returns names of functions that query the database, directly
// or through other functions of the repo (by name, up to three levels).
func (c *repoCtx) dbFuncNames() map[string]bool {
	direct := map[string]bool{}
	for _, o := range c.r.Outbounds {
		if o.Kind == model.OutDB && o.FromFunc != "" {
			if fn, ok := c.byID[o.FromFunc]; ok {
				direct[fn.Name] = true
			}
		}
	}
	names := map[string]bool{}
	for n := range direct {
		names[n] = true
	}
	for depth := 0; depth < 2; depth++ {
		for _, cl := range c.r.Facts.Calls {
			if names[cl.Name] {
				if fn, ok := c.byID[cl.Func]; ok && len(fn.Name) > 2 && !names[fn.Name] {
					names[fn.Name] = true
				}
			}
		}
	}
	return names
}

var (
	regexCompileRe = regexp.MustCompile(`\bregexp\.(?:MustCompile|Compile)\(|\bPattern\.compile\(|\bnew\s+Regex\(|\bre\.compile\(|\bnew\s+RegExp\(`)
	strDeclRe      = regexp.MustCompile(`\b(?:String|string|var)\s+(\w+)\s*=\s*(?:""|"[^"]*"|string\.Empty)\s*;`)
)

// eventLoopRe matches endless/service loops (consumers, workers): a query per
// message there is the work itself, not an N+1.
var eventLoopRe = regexp.MustCompile(`^\s*for\s*\{|^\s*for\s+!|while\s*\(\s*(?:true|1|!\s*[\w.]*(?:[Cc]ancel|stop|[Ss]topping|done|[Dd]isposed)[\w.]*)\s*\)|while\s+(?:True|1)\s*:|while\s+not\s+[\w.]*(?:stop|done|cancel)`)

var (
	stmtLoopRe = regexp.MustCompile(`(?i)range\s+[\w.]*(?:stmts|statements|pragmas|migrations|queries|ddl|schema\w*)\b|for\s*\(?\s*(?:const|var|let)?\s*\w+\s+(?:in|of)\s+[\w.]*(?:stmts|statements|migrations|queries)\b`)
	dbWriteRe  = regexp.MustCompile(`(?i)\.(?:Exec\w*|Insert\w*|Update\w*|Delete\w*|Save\w*|Create\w*|Upsert\w*|Remove\w*|persist|merge)\(|\b(?:INSERT|UPDATE|DELETE)\b`)
)

func (c *repoCtx) loopForN1(f *file, line int) (bool, int) {
	in, loop := c.inLoop(f, line)
	if !in || eventLoopRe.MatchString(f.codeLine(loop)) {
		return false, 0
	}
	return true, loop
}

func (c *repoCtx) performance(f *file, dbNames map[string]bool) {
	seen := map[int]bool{}
	for _, o := range c.r.Outbounds {
		if o.Kind != model.OutDB || o.Evidence.Path != f.Path {
			continue
		}
		if in, loop := c.loopForN1(f, o.Evidence.Line); in && !seen[o.Evidence.Line] {
			seen[o.Evidence.Line] = true
			if stmtLoopRe.MatchString(f.codeLine(loop)) {
				continue // running a list of statements (migrations, pragmas), not one query per row
			}
			op := opt{conf: ca, related: []model.Evidence{{Repo: c.name, Path: f.Path, Line: loop}}}
			if dbWriteRe.MatchString(f.span(o.Evidence.Line, o.Evidence.Line+1)) {
				op.sev, op.title = lo, "Escritura a la base por cada vuelta del bucle"
			}
			c.add("n-plus-one", f, o.Evidence.Line, op)
		}
	}
	for _, cl := range c.r.Facts.Calls {
		if cl.Path != f.Path || !dbNames[cl.Name] || seen[cl.Line] {
			continue
		}
		if fn, ok := c.byID[cl.Func]; ok && fn.Name == cl.Name {
			continue // recursion
		}
		if in, loop := c.loopForN1(f, cl.Line); in {
			seen[cl.Line] = true
			c.add("n-plus-one", f, cl.Line, opt{conf: cb, title: "Llamada que consulta la base (" + cl.Name + ") dentro de un bucle",
				related: []model.Evidence{{Repo: c.name, Path: f.Path, Line: loop}}})
		}
	}
	for _, m := range regexCompileRe.FindAllStringIndex(f.Code, -1) {
		ln := f.line(m[0])
		if in, _ := c.inLoop(f, ln); in {
			c.add("regex-in-loop", f, ln, opt{})
		}
	}
	if f.Lang == langJava || f.Lang == langCS {
		vars := map[string]bool{}
		for _, m := range strDeclRe.FindAllStringSubmatch(f.Code, -1) {
			vars[m[1]] = true
		}
		for v := range vars {
			re := regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(v) + `\s*\+=`)
			for _, m := range re.FindAllStringIndex(f.Code, -1) {
				ln := f.line(m[1])
				if in, _ := c.inLoop(f, ln); in {
					c.add("string-concat-loop", f, ln, opt{})
				}
			}
		}
	}
}

// ---- probable bugs ----

var (
	jsLooseRe2    = regexp.MustCompile(`[^=!<>](?:==|!=)\s*(?:null|0|''|""|undefined)(?:[^\w=]|$)`)
	pyMutableRe   = regexp.MustCompile(`(?m)^\s*(?:async\s+)?def\s+\w+\([^)]*=\s*(?:\[\]|\{\}|set\(\)|list\(\)|dict\(\))`)
	pyIsLitRe     = regexp.MustCompile(`\bis\s+(?:not\s+)?(?:-?\d+|["'][^"']*["'])`)
	pyEqNoneRe    = regexp.MustCompile(`[=!]=\s*None\b`)
	floatEqRe     = regexp.MustCompile(`[^=!<>](?:==|!=)\s*-?\d+\.\d+\b|\b\d+\.\d+\s*(?:==|!=)[^=]`)
	jsAssignIfRe  = regexp.MustCompile(`\b(?:if|while)\s*\(\s*[\w.]+\s*=\s*[^=>]`)
	goAssertRe    = regexp.MustCompile(`^\s*\w+\s*:?=\s*[^=,\n]+\.\(\s*\*?[\w.\[\]]+\s*\)\s*$`)
	terminalRe    = regexp.MustCompile(`^\s*(?:return\b|throw\b|panic\(|break\s*;?\s*$|continue\s*;?\s*$|raise\b)`)
	unreachSkipRe = regexp.MustCompile(`^\s*(?:\}|\)|\]|case\b|default\b|else\b|elif\b|except\b|finally\b|catch\b|#|//|/\*|\*|\w+:\s*$)`)
)

func (c *repoCtx) bugs(f *file) {
	switch f.Lang {
	case langJS:
		for i, l := range f.Lines {
			s := stripStringsKeepEmpty(l)
			if jsLooseRe2.MatchString(strings.NewReplacer("===", " # ", "!==", " # ").Replace(s)) {
				c.add("loose-equality", f, i+1, opt{})
			}
			if jsAssignIfRe.MatchString(s) {
				c.add("assign-in-condition", f, i+1, opt{})
			}
		}
	case langPy:
		for _, m := range pyMutableRe.FindAllStringIndex(f.Code, -1) {
			c.add("mutable-default", f, f.line(m[0]+indentBytes(f.Code[m[0]:m[1]])), opt{})
		}
		for i, l := range f.Lines {
			if pyIsLitRe.MatchString(l) {
				c.add("is-literal", f, i+1, opt{})
			}
			if pyEqNoneRe.MatchString(stripStrings(l)) {
				c.add("eq-none", f, i+1, opt{})
			}
		}
	case langGo:
		for i, l := range f.Lines {
			if goAssertRe.MatchString(l) && !strings.Contains(l, ".(type)") {
				if fn, ok := c.funcAt(f.Path, i+1); ok && c.isHandler(fn) {
					c.add("unchecked-type-assertion", f, i+1, opt{})
				}
			}
		}
	}
	for i, l := range f.Lines {
		if floatEqRe.MatchString(stripStrings(l)) {
			c.add("float-equality", f, i+1, opt{})
		}
	}
	c.unreachable(f)
}

// stripStringsKeepEmpty removes string contents but keeps ” / "" markers.
func stripStringsKeepEmpty(l string) string {
	return regexp.MustCompile(`"(?:[^"\\]|\\.)+"|'(?:[^'\\]|\\.)+'`).ReplaceAllString(l, "s")
}

func balanced(s string) bool {
	d := 0
	for _, ch := range stripStrings(s) {
		switch ch {
		case '(', '[', '{':
			d++
		case ')', ']', '}':
			d--
		}
	}
	return d == 0
}

// unreachable flags a statement right after return/throw/break at the same
// indentation and in the same block.
func (c *repoCtx) unreachable(f *file) {
	for i := 0; i < len(f.Lines)-1; i++ {
		l := f.Lines[i]
		if !terminalRe.MatchString(l) {
			continue
		}
		t := strings.TrimSpace(l)
		if !balanced(t) || strings.HasSuffix(t, ",") || strings.HasSuffix(t, "(") || strings.HasSuffix(t, "{") || strings.HasSuffix(t, "[") ||
			strings.HasSuffix(t, "+") || strings.HasSuffix(t, "&&") || strings.HasSuffix(t, "||") || strings.HasSuffix(t, "?") || strings.HasSuffix(t, ":") || strings.HasSuffix(t, "\\") ||
			strings.HasSuffix(t, "=") || strings.HasSuffix(t, ".") {
			continue
		}
		if f.Lang != langPy && f.Lang != langGo && !strings.HasSuffix(t, ";") && !strings.HasSuffix(t, ")") && t != "return" && t != "break" && t != "continue" {
			continue
		}
		if strings.Contains(t, "}") || strings.HasPrefix(t, "return func") {
			continue // single-line block or closure
		}
		ind := indentOf(l)
		for j := i + 1; j < len(f.Lines); j++ {
			n := f.Lines[j]
			ni := indentOf(n)
			if ni < 0 {
				continue
			}
			if ni == ind && !unreachSkipRe.MatchString(n) && strings.TrimSpace(n) != "" {
				c.add("unreachable-code", f, j+1, opt{})
			}
			break
		}
	}
}

// ---- smells ----

var (
	todoRe     = regexp.MustCompile(`(?://|#|/\*|\*)\s*.*?\b(TODO|FIXME|HACK|XXX)\b`)
	printRe    = map[string]*regexp.Regexp{langJS: regexp.MustCompile(`\bconsole\.(?:log|debug)\(`), langPy: regexp.MustCompile(`(?m)^\s*print\(`), langGo: regexp.MustCompile(`\bfmt\.Print(?:ln|f)?\(`), langJava: regexp.MustCompile(`\bSystem\.(?:out|err)\.print(?:ln|f)?\(|\.printStackTrace\(\)`), langCS: regexp.MustCompile(`\bConsole\.Write(?:Line)?\(`)}
	cliMarkers = regexp.MustCompile(`argparse|import click|import typer|cobra\.Command|flag\.Parse\(\)|__name__\s*==\s*["']__main__["']|yargs|commander|process\.argv|static void Main\(|public static void main\(`)
)

func isCLIPath(p string) bool {
	lp := strings.ToLower(p)
	return strings.HasPrefix(lp, "cmd/") || strings.Contains(lp, "/cmd/") || strings.HasPrefix(lp, "scripts/") || strings.Contains(lp, "/scripts/") ||
		strings.HasPrefix(lp, "tools/") || strings.Contains(lp, "/cli/") || strings.HasPrefix(lp, "cli/") || strings.HasPrefix(lp, "bin/") || strings.Contains(lp, "/migrations/")
}

func (c *repoCtx) smells(f *file) {
	for i, l := range f.Rawl {
		if m := todoRe.FindStringSubmatch(l); m != nil {
			// only in real comments: the marker must be blanked in Code
			if strings.Contains(f.codeLine(i+1), m[1]) {
				continue
			}
			c.add("todo-comment", f, i+1, opt{title: m[1] + " pendiente en el código"})
		}
	}
	if n := len(f.Lines); n > GodFileLines {
		c.add("god-file", f, 1, opt{title: fmt.Sprintf("Archivo de %d líneas", n), lineEnd: n})
	}
	if re := printRe[f.Lang]; re != nil && !isCLIPath(f.Path) {
		ms := re.FindAllStringIndex(f.Code, -1)
		if len(ms) == 0 || cliMarkers.MatchString(f.Code) || f.Lang == langGo && goPkgMainRe.MatchString(f.Code) {
			ms = nil
		}
		for _, m := range ms {
			c.add("debug-print", f, f.line(m[0]), opt{})
		}
	}
}

var ctrlLineRe = regexp.MustCompile(`^\s*(?:\}\s*)?(?:if|else|for|foreach|while|do|switch|select|try|catch|finally|case|default|with|elif|except|using|lock)\b`)

// functionSmells: long functions, deep nesting and long parameter lists.
func (c *repoCtx) functionSmells() {
	var fns []model.Function
	for _, fs := range c.funcs {
		fns = append(fns, fs...)
	}
	sort.Slice(fns, func(i, j int) bool { return fns[i].ID < fns[j].ID })
	for _, fn := range fns {
		f := c.byPath[fn.Path]
		if f == nil || f.Lang == langConf {
			continue
		}
		n := fn.End - fn.Start + 1
		if n > LongFunction {
			o := opt{title: fmt.Sprintf("%s tiene %d líneas", funcLabel(fn), n), lineEnd: fn.End}
			c.add("long-function", f, fn.Start, o)
		}
		if depth, at := c.nesting(f, fn); depth > MaxNesting {
			o := opt{title: fmt.Sprintf("%s anida %d niveles de control", funcLabel(fn), depth)}
			if depth > MaxNesting+2 {
				o.sev = me
			}
			c.add("deep-nesting", f, at, o)
		}
		if ps := paramNames(c.signature(fn), f.Lang); len(ps) > MaxParams {
			c.add("too-many-params", f, fn.Start, opt{title: fmt.Sprintf("%s recibe %d parámetros", funcLabel(fn), len(ps))})
		}
	}
}

// nesting returns the deepest control-flow nesting inside a function (only
// its own body: nested functions are measured on their own) and its line.
func (c *repoCtx) nesting(f *file, fn model.Function) (int, int) {
	best, at := 0, fn.Start
	if f.Lang == langPy {
		base := indentOf(f.codeLine(fn.Start))
		var stack []int
		for l := fn.Start + 1; l <= fn.End; l++ {
			t := f.codeLine(l)
			ind := indentOf(t)
			if ind < 0 {
				continue
			}
			for len(stack) > 0 && ind <= stack[len(stack)-1] {
				stack = stack[:len(stack)-1]
			}
			if pyDefRe.MatchString(t) && ind > base {
				return best, at // nested def: stop at a reasonable approximation
			}
			if ctrlLineRe.MatchString(t) && strings.HasSuffix(strings.TrimSpace(t), ":") {
				stack = append(stack, ind)
				if len(stack) > best {
					best, at = len(stack), l
				}
			}
		}
		return best, at
	}
	from, to := f.lineStart(fn.Start), f.lineStart(fn.End+1)
	// One pass over the function's blocks with a stack of the enclosing
	// ones; each entry carries its control depth (a nested function resets
	// it), so the walk is linear in the blocks of the function.
	type open struct {
		close, depth int
	}
	var stack []open
	bs := c.blocksOf(f)
	first := sort.Search(len(bs), func(i int) bool { return bs[i].open >= from })
	for i := first; i < len(bs) && bs[i].open < to; i++ {
		b := bs[i]
		for len(stack) > 0 && stack[len(stack)-1].close < b.open {
			stack = stack[:len(stack)-1]
		}
		parent := 0
		if len(stack) > 0 {
			parent = stack[len(stack)-1].depth
		}
		d := parent
		switch {
		case ctrlLineRe.MatchString(b.header):
			d = parent + 1
			if d > best {
				best, at = d, f.line(b.open)
			}
		case isFuncHeader(b.header):
			d = 0
		}
		stack = append(stack, open{b.close, d})
	}
	return best, at
}

// complexityRefs reuses the «complexity» finding of the metrics view.
func (c *repoCtx) complexityRefs() {
	for _, x := range c.r.Findings {
		if x.Rule != "complexity" {
			continue
		}
		f := c.byPath[x.Evidence.Path]
		if f == nil {
			continue
		}
		c.add("high-complexity", f, x.Evidence.Line, opt{title: x.Title, lineEnd: x.Evidence.LineEnd, related: []model.Evidence{{Repo: x.Repo, Path: x.Evidence.Path, Line: x.Evidence.Line}}})
	}
}
