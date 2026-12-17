package inspect

import (
	"fmt"
	"github.com/arturoeanton/repo-atlas/internal/analysis/gotypes"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/inventory"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// MaxPerRule caps the findings of one rule in one repo (worst first).
const MaxPerRule = 25

// repoCtx is one repo prepared for the rules.
type repoCtx struct {
	kind   string // security | quality
	r      *model.RepoResult
	name   string
	files  []*file // analyzable, non-test, non-generated, sorted by path
	byPath map[string]*file
	funcs  map[string][]model.Function // path -> functions sorted by start
	byID   map[string]model.Function
	byName map[string][]model.Function
	// entries reached by each function id (direct handler entries)
	handlerOf map[string][]model.Entry
	callers   map[string][]string // callee name -> caller function ids
	blocks    map[string][]block
	taints    map[string]map[string]bool
	callIdx   map[string][]model.Call // path -> calls (lazy)
	lineFn    map[string][]int32      // path -> line -> index in funcs[path] (lazy)
	out       []Finding
	seen      map[string]bool
	src       map[string][]byte
	gt        *gotypes.Index // Go declarations (lazy): receiver types of calls
}

func skipPath(p string) bool {
	if symbols.IsTestPath(p) {
		return true
	}
	segs := strings.Split(strings.ToLower(p), "/")
	for i, seg := range segs {
		if i < len(segs)-1 && inventory.IsSampleDir(strings.Join(segs[:i+1], "/")) || seg == "vendor" || seg == "node_modules" || seg == "third_party" || seg == "generated" || seg == "__generated__" {
			return true
		}
	}
	return strings.Contains(p, ".pb.") || strings.HasSuffix(p, "_pb2.py") || strings.HasSuffix(p, ".g.cs") || strings.HasSuffix(p, ".designer.cs")
}

func newRepoCtx(kind string, r *model.RepoResult, src map[string][]byte) *repoCtx {
	c := &repoCtx{kind: kind, r: r, name: r.Repo.Name, byPath: map[string]*file{}, funcs: map[string][]model.Function{},
		byID: map[string]model.Function{}, byName: map[string][]model.Function{}, handlerOf: map[string][]model.Entry{},
		callers: map[string][]string{}, blocks: map[string][]block{}, taints: map[string]map[string]bool{}, seen: map[string]bool{}, lineFn: map[string][]int32{}, src: src}
	paths := make([]string, 0, len(src))
	for p := range src {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if langOf(p) == "" || skipPath(p) {
			continue
		}
		raw := string(src[p])
		if isGenerated(raw) {
			continue
		}
		f := newFile(p, raw)
		c.files = append(c.files, f)
		c.byPath[p] = f
	}
	for _, fn := range r.Facts.Functions {
		if fn.Test {
			continue
		}
		c.funcs[fn.Path] = append(c.funcs[fn.Path], fn)
		c.byID[fn.ID] = fn
		c.byName[fn.Name] = append(c.byName[fn.Name], fn)
	}
	for p := range c.funcs {
		fs := c.funcs[p]
		sort.Slice(fs, func(i, j int) bool { return fs[i].Start < fs[j].Start })
	}
	for _, e := range r.Entries {
		if e.HandlerFunc != "" {
			c.handlerOf[e.HandlerFunc] = append(c.handlerOf[e.HandlerFunc], e)
		}
	}
	for _, cl := range r.Facts.Calls {
		if cl.Func != "" {
			c.callers[cl.Name] = append(c.callers[cl.Name], cl.Func)
		}
	}
	return c
}

// hasCode reports whether the repo has analyzable source code.
func (c *repoCtx) hasCode() bool {
	for _, f := range c.files {
		if f.Lang != langConf {
			return true
		}
	}
	return false
}

// funcAt returns the innermost function containing a line. A per-file
// line index keeps it O(1): files with tens of thousands of functions made
// the linear scan quadratic (hostile repos, generated code).
func (c *repoCtx) funcAt(p string, line int) (model.Function, bool) {
	idx, ok := c.lineFn[p]
	if !ok {
		idx = c.buildLineIndex(p)
	}
	if line < 1 || line >= len(idx) || idx[line] < 0 {
		return model.Function{}, false
	}
	return c.funcs[p][idx[line]], true
}

// buildLineIndex paints, for every line, the innermost function (functions
// sorted by start: an inner one starts later and overwrites its parent).
func (c *repoCtx) buildLineIndex(p string) []int32 {
	fs := c.funcs[p]
	maxLine := 0
	for _, fn := range fs {
		maxLine = max(maxLine, fn.End)
	}
	idx := make([]int32, maxLine+1)
	for i := range idx {
		idx[i] = -1
	}
	for i, fn := range fs {
		for l := max(fn.Start, 1); l <= fn.End; l++ {
			if j := idx[l]; j < 0 || fs[j].Start <= fn.Start {
				idx[l] = int32(i)
			}
		}
	}
	c.lineFn[p] = idx
	return idx
}

func funcLabel(fn model.Function) string {
	if fn.Class != "" {
		return fn.Class + "." + fn.Name
	}
	return fn.Name
}

func trigger(e model.Entry) string {
	switch e.Kind {
	case model.EntryHTTP:
		return strings.TrimSpace(e.Method + " " + e.Route)
	case model.EntryGRPC:
		return "gRPC " + e.Service + "/" + e.RPC
	case model.EntryConsumer:
		return "consume " + e.Topic
	case model.EntryCron:
		return "cron " + e.Schedule
	case model.EntryJob:
		return e.Schedule + " " + e.Handler
	}
	return e.ID
}

// reach is the public entry that reaches a function.
type reach struct {
	Entry  model.Entry
	Direct bool
}

// entryFor finds an HTTP/gRPC entry whose handler is the function or calls
// it (by name, up to three levels: a syntactic approximation).
func (c *repoCtx) entryFor(fnID string) (reach, bool) {
	seen := map[string]bool{fnID: true}
	frontier := []string{fnID}
	for depth := 0; depth < 4 && len(frontier) > 0; depth++ {
		var next []string
		for _, id := range frontier {
			for _, e := range c.handlerOf[id] {
				if e.Kind == model.EntryHTTP || e.Kind == model.EntryGRPC {
					return reach{Entry: e, Direct: depth == 0}, true
				}
			}
			fn, ok := c.byID[id]
			if !ok || len(fn.Name) < 3 {
				continue
			}
			for _, caller := range c.callers[fn.Name] {
				if !seen[caller] {
					seen[caller] = true
					next = append(next, caller)
				}
			}
		}
		sort.Strings(next)
		frontier = next
	}
	return reach{}, false
}

var goHandlerSigRe = regexp.MustCompile(`http\.ResponseWriter|\*gin\.Context|echo\.Context|fiber\.Ctx|\*fasthttp\.RequestCtx`)

// isHandler tells whether a function serves requests directly.
func (c *repoCtx) isHandler(fn model.Function) bool {
	if len(c.handlerOf[fn.ID]) > 0 {
		return true
	}
	if f := c.byPath[fn.Path]; f != nil && f.Lang == langGo {
		return goHandlerSigRe.MatchString(f.codeLine(fn.Start))
	}
	return false
}

// ---- taint (intra-function, syntactic) ----

var reqSrc = map[string]*regexp.Regexp{
	langGo:   regexp.MustCompile(`\b\w+\.URL\.Query\(\)|\b(?:r|req|request)\.(?:FormValue|PostFormValue|Form|PostForm|Body|PathValue|URL\.Path|URL\.RawQuery|Header\.Get)\b|chi\.URLParam\(|mux\.Vars\(|\b(?:c|ctx)\.(?:Query|Param|Params|PostForm|FormValue|DefaultQuery|GetHeader|BodyParser|QueryParam|FormFile|Bind|ShouldBind\w*)\(`),
	langJS:   regexp.MustCompile(`\b(?:req|request)\.(?:query|body|params|headers|cookies|files|url)\b|\bctx\.(?:query|params|request\.body)\b|searchParams\.get\(`),
	langPy:   regexp.MustCompile(`\brequest\.(?:args|form|json|values|data|files|cookies|headers|GET|POST|query_params|path_params|get_json)\b`),
	langJava: regexp.MustCompile(`\b(?:request|req|httpRequest|servletRequest)\.(?:getParameter\w*|getHeader|getQueryString|getInputStream|getReader|getPathInfo|getRequestURI)\(`),
	langCS:   regexp.MustCompile(`\bRequest\.(?:Query|Form|Headers|Body|RouteValues|Cookies)\b|HttpContext\.Request\.`),
}

var (
	javaParamRe = regexp.MustCompile(`@(?:RequestParam|PathVariable|RequestBody|RequestHeader|ModelAttribute|QueryParam|PathParam|FormParam)\b(?:\([^)]*\))?\s*(?:final\s+)?[\w<>\[\],.? ]+?\s+(\w+)\s*[,)]`)
	nestParamRe = regexp.MustCompile(`@(?:Param|Query|Body|Headers|Req)\([^)]*\)\s*(\w+)`)
	assignRe    = regexp.MustCompile(`^\s*(?:(?:const|let|var|final|val|auto)\s+)?(?:[\w<>\[\],.?]+\s+)?([\w, ]+?|\{[\w\s,:]+\}|\[[\w\s,]+\])\s*(?::=|=)\s*(.+)$`)
	fnSigRe     = regexp.MustCompile(`(?s)\(([^()]*(?:\([^()]*\)[^()]*)*)\)`)
)

// signature returns the text of a function's parameter list.
func (c *repoCtx) signature(fn model.Function) string {
	f := c.byPath[fn.Path]
	if f == nil {
		return ""
	}
	head := f.span(fn.Start, min(fn.End, fn.Start+12))
	// Skip the Go receiver.
	if f.Lang == langGo {
		if i := strings.Index(head, fn.Name); i >= 0 {
			head = head[i:]
		}
	} else if i := strings.Index(head, fn.Name+"("); i >= 0 {
		head = head[i:]
	} else if i := strings.Index(head, fn.Name); i >= 0 {
		head = head[i:]
	}
	if m := fnSigRe.FindStringSubmatch(head); m != nil {
		return m[1]
	}
	return ""
}

// paramNames returns parameter names (best effort, all languages).
func paramNames(sig, lang string) []string {
	var out []string
	for _, p := range splitArgs(sig) {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		switch lang {
		case langPy:
			p = strings.TrimLeft(p, "*")
			if i := strings.IndexAny(p, ":="); i >= 0 {
				p = p[:i]
			}
			out = append(out, strings.TrimSpace(p))
		case langGo:
			if f := strings.Fields(p); len(f) > 0 {
				out = append(out, f[0])
			}
		case langJS:
			if i := strings.IndexAny(p, ":="); i >= 0 {
				p = p[:i]
			}
			f := strings.Fields(p)
			if len(f) > 0 {
				out = append(out, strings.Trim(f[len(f)-1], "?"))
			}
		default: // Java, C#: the last word before a default value
			if i := strings.Index(p, "="); i >= 0 {
				p = p[:i]
			}
			f := strings.Fields(p)
			if len(f) > 0 {
				out = append(out, f[len(f)-1])
			}
		}
	}
	return out
}

var skipParam = map[string]bool{"self": true, "cls": true, "request": true, "req": true, "res": true, "response": true, "w": true, "r": true, "ctx": true, "context": true, "next": true, "db": true, "session": true, "cancellationToken": true, "ct": true, "token": false}

// taint returns the identifiers of a function that hold request data: the
// parameters bound from the request (FastAPI/Flask, Spring, Nest, ASP.NET
// actions) and the variables assigned from request reads in its body.
func (c *repoCtx) taint(fn model.Function) map[string]bool {
	if t, ok := c.taints[fn.ID]; ok {
		return t
	}
	t := map[string]bool{}
	c.taints[fn.ID] = t
	f := c.byPath[fn.Path]
	if f == nil {
		return t
	}
	sig := c.signature(fn)
	direct := len(c.handlerOf[fn.ID]) > 0
	switch f.Lang {
	case langJava:
		for _, m := range javaParamRe.FindAllStringSubmatch(sig+")", -1) {
			t[m[1]] = true
		}
	case langJS:
		for _, m := range nestParamRe.FindAllStringSubmatch(sig, -1) {
			t[m[1]] = true
		}
	case langPy, langCS:
		if direct {
			for _, p := range paramNames(sig, f.Lang) {
				pt := paramText(sig, p)
				if p == "" || skipParam[p] || strings.Contains(pt, "Depends(") || strings.Contains(pt, "[FromServices]") || strings.Contains(pt, "CancellationToken") || strings.Contains(pt, "Session") {
					continue
				}
				t[p] = true
			}
		}
	}
	src := reqSrc[f.Lang]
	lines := f.Lines
	for pass := 0; pass < 2; pass++ {
		for l := fn.Start; l <= fn.End && l <= len(lines); l++ {
			m := assignRe.FindStringSubmatch(lines[l-1])
			if m == nil || strings.Contains(m[2][:min(len(m[2]), 1)], "=") {
				continue
			}
			rhs := m[2]
			if (src != nil && src.MatchString(rhs)) || mentionsAny(rhs, t) {
				for _, id := range identTokRe.FindAllString(m[1], -1) {
					if id != "_" && id != "err" && id != "ok" && id != "const" && id != "let" && id != "var" {
						t[id] = true
					}
				}
			}
		}
	}
	return t
}

func paramText(sig, name string) string {
	for _, p := range splitArgs(sig) {
		if regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`).MatchString(p) {
			return p
		}
	}
	return ""
}

func mentionsAny(expr string, ids map[string]bool) bool {
	if len(ids) == 0 {
		return false
	}
	for _, id := range identTokRe.FindAllString(stripStrings(expr), -1) {
		if ids[id] {
			return true
		}
	}
	return false
}

// tainted tells whether an expression inside fn carries request data.
func (c *repoCtx) tainted(f *file, fn model.Function, hasFn bool, expr string) bool {
	if src := reqSrc[f.Lang]; src != nil && src.MatchString(expr) {
		return true
	}
	if !hasFn {
		return false
	}
	return mentionsAny(expr, c.taint(fn))
}

// ---- blocks (brace languages) ----

type block struct {
	open, close int
	header      string
}

func (c *repoCtx) blocksOf(f *file) []block {
	if b, ok := c.blocks[f.Path]; ok {
		return b
	}
	var out []block
	var stack []int
	s := f.Code
	var quote byte
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if ch == '\\' && quote != '`' {
				i++
			} else if ch == quote || (ch == '\n' && quote != '`') {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'', '`':
			quote = ch
		case '{':
			stack = append(stack, i)
		case '}':
			if len(stack) > 0 {
				o := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				out = append(out, block{open: o, close: i, header: headerOf(f, o)})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].open < out[j].open })
	c.blocks[f.Path] = out
	return out
}

// headerOf is the text before a '{' on its line (or the previous line when
// the brace stands alone, as in C#/Java Allman style).
func headerOf(f *file, open int) string {
	ln := f.line(open)
	h := strings.TrimSpace(f.Code[f.lineStart(ln):open])
	if h == "" && ln > 1 {
		h = strings.TrimSpace(f.codeLine(ln - 1))
	}
	return h
}

var (
	loopHeadRe = regexp.MustCompile(`^(?:\}\s*)?(?:for|foreach|while|do)\b|\.(?:forEach|ForEach)\(|^(?:\}\s*)?(?:for|while)\s*\(`)
	funcHeadRe = regexp.MustCompile(`\bfunc\b|=>|\bfunction\b|->|\blambda\b|\bdelegate\b`)
	ctrlHeadRe = regexp.MustCompile(`^(?:\}\s*)?(?:if|else|for|foreach|while|do|switch|select|try|catch|finally|using|lock|synchronized|case|default)\b`)
	methodHead = regexp.MustCompile(`\w+\s*\([^)]*\)\s*(?:throws\s+[\w., ]+|:\s*[\w<>\[\]., ?|]+|async)?\s*$`)
)

func isFuncHeader(h string) bool {
	if ctrlHeadRe.MatchString(h) {
		return false
	}
	return funcHeadRe.MatchString(h) || methodHead.MatchString(h)
}

// inLoop tells whether a line sits inside a loop body of its own function
// (a closure between the line and the loop stops the search).
func (c *repoCtx) inLoop(f *file, line int) (bool, int) {
	if f.Lang == langPy {
		return pyInLoop(f, line)
	}
	off := f.lineStart(line) + indentBytes(f.codeLine(line))
	bs := c.blocksOf(f)
	var encl []block
	for _, b := range bs {
		if b.open < off && off <= b.close {
			encl = append(encl, b)
		}
	}
	for i := len(encl) - 1; i >= 0; i-- {
		h := encl[i].header
		if loopHeadRe.MatchString(h) {
			ln := f.line(encl[i].open)
			if strings.TrimSpace(f.codeLine(ln)) == "{" && ln > 1 {
				ln-- // Allman style: the header is on the previous line
			}
			return true, ln
		}
		if isFuncHeader(h) {
			return false, 0
		}
	}
	return false, 0
}

func indentBytes(l string) int { return len(l) - len(strings.TrimLeft(l, " \t")) }

var pyLoopRe = regexp.MustCompile(`^\s*(?:async\s+)?(?:for|while)\b.*:\s*$`)
var pyDefRe = regexp.MustCompile(`^\s*(?:async\s+)?(?:def|class)\b`)

func pyInLoop(f *file, line int) (bool, int) {
	ind := indentOf(f.codeLine(line))
	if ind < 0 {
		return false, 0
	}
	for l := line - 1; l >= 1; l-- {
		t := f.codeLine(l)
		li := indentOf(t)
		if li < 0 || li >= ind {
			continue
		}
		ind = li
		if pyDefRe.MatchString(t) {
			return false, 0
		}
		if pyLoopRe.MatchString(t) {
			return true, l
		}
		if li == 0 {
			return false, 0
		}
	}
	return false, 0
}

// ---- findings ----

// add records a finding from the catalog with optional overrides.
func (c *repoCtx) add(rule string, f *file, line int, o opt) {
	meta, ok := catalog[rule]
	if !ok {
		panic("inspect: regla sin catálogo " + rule)
	}
	prefix := "sec"
	if c.kind == KindQuality {
		prefix = "qual"
	}
	id := fmt.Sprintf("%s:%s:%s:%s:%d", prefix, c.name, rule, f.Path, line)
	if c.seen[id] {
		return
	}
	c.seen[id] = true
	ev := model.Evidence{Repo: c.name, Path: f.Path, Line: line, Snippet: clip(redact(f.rawLine(line)), 200)}
	if o.lineEnd > line {
		ev.LineEnd = o.lineEnd
	}
	x := Finding{ID: id, Rule: rule, Category: meta.Category, Severity: meta.Severity, Confidence: meta.Confidence,
		Title: meta.Title, Description: meta.Description, Attack: meta.Attack, CWE: meta.CWE, OWASP: meta.OWASP,
		FixHint: meta.Fix, Repo: c.name, Evidence: ev, Related: []model.Evidence{}}
	if o.sev != "" {
		x.Severity = o.sev
	}
	if o.conf != "" {
		x.Confidence = o.conf
	}
	if o.title != "" {
		x.Title = o.title
	}
	if o.detail != "" {
		x.Description += " " + o.detail
	}
	if fn, ok := c.funcAt(f.Path, line); ok {
		x.Function = funcLabel(fn)
		if c.kind == KindSecurity && !o.noEntry {
			if rc, ok := c.entryFor(fn.ID); ok {
				x.Entry = trigger(rc.Entry)
				x.Related = append(x.Related, model.Evidence{Repo: c.name, Path: rc.Entry.Evidence.Path, Line: rc.Entry.Evidence.Line})
			}
		}
	}
	x.Related = append(x.Related, o.related...)
	c.out = append(c.out, x)
}

// opt overrides catalog defaults for one finding.
type opt struct {
	sev, conf, title, detail string
	lineEnd                  int
	related                  []model.Evidence
	noEntry                  bool
}

// finish sorts worst first and caps each rule.
func (c *repoCtx) finish() []Finding {
	sortFindings(c.out)
	per := map[string]int{}
	var out []Finding
	for _, f := range c.out {
		limit := MaxPerRule
		if l, ok := ruleCap[f.Rule]; ok {
			limit = l
		}
		if per[f.Rule] >= limit {
			continue
		}
		per[f.Rule]++
		out = append(out, f)
	}
	return out
}

var ruleCap = map[string]int{"todo-comment": 20}

func sortFindings(fs []Finding) {
	confRank := map[string]int{model.ConfHigh: 0, model.ConfMedium: 1, model.ConfLow: 2}
	sort.SliceStable(fs, func(i, j int) bool {
		a, b := fs[i], fs[j]
		if sevRank[a.Severity] != sevRank[b.Severity] {
			return sevRank[a.Severity] < sevRank[b.Severity]
		}
		if confRank[a.Confidence] != confRank[b.Confidence] {
			return confRank[a.Confidence] < confRank[b.Confidence]
		}
		if a.Repo != b.Repo {
			return a.Repo < b.Repo
		}
		if a.Evidence.Path != b.Evidence.Path {
			return a.Evidence.Path < b.Evidence.Path
		}
		if a.Evidence.Line != b.Evidence.Line {
			return a.Evidence.Line < b.Evidence.Line
		}
		return a.Rule < b.Rule
	})
}
