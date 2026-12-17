package symbols

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// EnvRe matches reads of environment variables in the supported languages.
var EnvRe = regexp.MustCompile(`(?:os\.Getenv|System\.getenv\(\)\.get(?:OrDefault)?|System\.getenv|Environment\.GetEnvironmentVariable|os\.getenv|os\.environ\.get|getenv)\(\s*["'@]?"?([A-Za-z0-9_]+)["']|os\.environ\[\s*["']([A-Za-z0-9_]+)["']\s*\]|(?:process\.env|import\.meta\.env)\.([A-Za-z0-9_]+)|process\.env\[\s*["']([A-Za-z0-9_]+)["']\s*\]`)

// CfgRe matches reads of application settings: .NET configuration keys,
// connection strings, the upper-case attributes of a settings object
// (pydantic, Django), Flask's app.config and Node's config services.
var CfgRe = regexp.MustCompile(`(?:[Cc]onfiguration|[Cc]onfig|_config|_configuration|[Ss]ettings)\s*\[\s*["']([A-Za-z0-9_:.\-]+)["']\s*\]` +
	`|\.(?:GetRequiredValue|GetValue(?:<[^>]*>)?|GetRequiredSection|GetSection)\(\s*"([A-Za-z0-9_:.\-]+)"` +
	`|\.(GetConnectionString\(\s*"[A-Za-z0-9_:.\-]+)"` +
	`|\b(?:settings|config|cfg|conf|Config|Settings)\.([A-Z][A-Z0-9_]{2,})\b` +
	`|\b(?:config|configService|ConfigService|env|environ)\.(?:get|getOrThrow|str|url)(?:<[^>]*>)?\(\s*["']([A-Za-z0-9_:.\-]+)["']`)

// EnvKey returns the environment variable or setting read in an expression, if any.
func EnvKey(text string) string {
	m := EnvRe.FindStringSubmatch(text)
	if m == nil {
		if c := CfgRe.FindStringSubmatch(text); c != nil {
			for i, g := range c[1:] {
				if g == "" {
					continue
				}
				if i == 2 { // GetConnectionString("name"
					return "ConnectionStrings:" + g[strings.Index(g, `"`)+1:]
				}
				return g
			}
		}
		return ""
	}
	for _, g := range m[1:] {
		if g != "" {
			return g
		}
	}
	return ""
}

type funcRange struct {
	start, end uint
	id         string
}

type extractor struct {
	lang        *Lang
	path        string
	src         []byte
	facts       model.Facts
	funcs       []funcRange
	byNodeStart map[uint]string
	expired     func() bool
	timedOut    bool
}

const maxText = 240

func clip(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > maxText {
		return s[:maxText] + "…"
	}
	return s
}

func (e *extractor) text(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	return n.Utf8Text(e.src)
}

func line(n *sitter.Node) int { return int(n.StartPosition().Row) + 1 }

// MaxParseTime bounds the parse and the queries of one file: a pathological
// file (deep nesting, huge generated code) is abandoned, not waited for.
const MaxParseTime = 5 * time.Second

// ErrParseBudget is returned when a file exceeds MaxParseTime or ctx ends.
var ErrParseBudget = errors.New("el parseo superó el tiempo límite")

// ExtractFile parses one file and returns its facts. Paths are repo-relative.
func ExtractFile(langKey, path string, src []byte) (model.Facts, error) {
	return ExtractFileCtx(context.Background(), langKey, path, src)
}

// ExtractFileCtx is ExtractFile bounded by ctx and MaxParseTime. A panic
// while walking the tree becomes an error for this file only.
func ExtractFileCtx(ctx context.Context, langKey, path string, src []byte) (facts model.Facts, err error) {
	defer func() {
		if r := recover(); r != nil {
			facts, err = model.Facts{}, fmt.Errorf("no se pudo parsear %s: %v", path, r)
		}
	}()
	deadline := time.Now().Add(MaxParseTime)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	expired := func() bool { return ctx.Err() != nil || time.Now().After(deadline) }
	l, err := GetLang(langKey)
	if err != nil {
		return model.Facts{}, err
	}
	if l == nil {
		return model.Facts{}, fmt.Errorf("lenguaje no soportado: %s", langKey)
	}
	p := sitter.NewParser()
	defer p.Close()
	if err := p.SetLanguage(l.language); err != nil {
		return model.Facts{}, err
	}
	n := len(src)
	tree := p.ParseWithOptions(func(i int, _ sitter.Point) []byte {
		if i < n {
			return src[i:]
		}
		return []byte{}
	}, nil, &sitter.ParseOptions{ProgressCallback: func(sitter.ParseState) bool { return expired() }})
	if tree == nil {
		if expired() {
			return model.Facts{}, fmt.Errorf("%s: %w", path, ErrParseBudget)
		}
		return model.Facts{}, fmt.Errorf("no se pudo parsear %s", path)
	}
	defer tree.Close()
	e := &extractor{lang: l, path: path, src: src, byNodeStart: map[uint]string{}, expired: expired}
	if l.query == nil {
		e.runDart(tree.RootNode())
	} else {
		e.run(tree.RootNode())
	}
	if e.timedOut {
		return model.Facts{}, fmt.Errorf("%s: %w", path, ErrParseBudget)
	}
	e.facts.Consts = append(e.facts.Consts, settingConsts(path, src)...)
	e.facts.Consts = append(e.facts.Consts, envPatternConsts(path, src)...)
	return e.facts, nil
}

type match struct {
	kind string
	node *sitter.Node
	subs map[string]*sitter.Node
}

var kindCaptures = map[string]bool{"function": true, "call": true, "new": true, "annotation": true, "import": true, "enum": true, "class": true, "const": true, "typeconst": true}

func (e *extractor) run(root *sitter.Node) {
	qc := sitter.NewQueryCursor()
	defer qc.Close()
	names := e.lang.query.CaptureNames()
	var ms []match
	it := qc.Matches(e.lang.query, root, e.src)
	for k, m := 0, it.Next(); m != nil; k, m = k+1, it.Next() {
		if e.expired != nil && k%256 == 0 && e.expired() {
			e.timedOut = true
			return
		}
		mm := match{subs: map[string]*sitter.Node{}}
		for i := range m.Captures {
			c := m.Captures[i]
			n := c.Node
			name := names[c.Index]
			if kindCaptures[name] {
				mm.kind = name
				mm.node = &n
			} else {
				mm.subs[name] = &n
			}
		}
		if mm.node != nil {
			ms = append(ms, mm)
		}
	}
	// Functions first so calls and consts can find their enclosing function.
	for _, m := range ms {
		if m.kind == "function" {
			e.addFunction(m)
		}
	}
	sort.Slice(e.funcs, func(i, j int) bool { return e.funcs[i].start < e.funcs[j].start })
	typed := map[string]*model.Enum{}
	var typedOrder []string
	for _, m := range ms {
		switch m.kind {
		case "call":
			e.addCall(m, false)
		case "new":
			e.addCall(m, true)
		case "annotation":
			e.addAnnotation(m)
		case "import":
			e.addImport(m)
		case "enum":
			e.addEnum(m)
		case "class":
			e.addClass(m)
		case "const":
			e.addConst(m)
		case "typeconst":
			name, typ := e.text(m.subs["name"]), e.text(m.subs["type"])
			if name == "" || typ == "" {
				continue
			}
			en, ok := typed[typ]
			if !ok {
				en = &model.Enum{Name: typ, Path: e.path, Line: line(m.node)}
				typed[typ] = en
				typedOrder = append(typedOrder, typ)
			}
			en.Members = append(en.Members, name)
		}
	}
	for _, t := range typedOrder {
		if len(typed[t].Members) >= 2 {
			e.facts.Enums = append(e.facts.Enums, *typed[t])
		}
	}
}

var goRecvRe = regexp.MustCompile(`(\w+)(?:\[[^\]]*\])?\s*\)\s*$`)

func (e *extractor) enclosingClass(n *sitter.Node) string {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if e.lang.ClassKind[p.Kind()] {
			if nm := p.ChildByFieldName("name"); nm != nil {
				return e.text(nm)
			}
		}
	}
	return ""
}

func (e *extractor) addFunction(m match) {
	n := m.node
	name := e.text(m.subs["name"])
	if n.Kind() == "assignment_expression" && name == "exports" {
		// module.exports = async function apiRoutes(...) {...}
		if r := n.ChildByFieldName("right"); r != nil {
			if nm := r.ChildByFieldName("name"); nm != nil {
				name = e.text(nm)
			}
		}
	}
	if name == "" {
		return
	}
	class := ""
	if r := m.subs["receiver"]; r != nil {
		if mm := goRecvRe.FindStringSubmatch(e.text(r)); mm != nil {
			class = mm[1]
		}
	} else {
		class = e.enclosingClass(n)
	}
	full := name
	if class != "" {
		full = class + "." + name
	}
	f := model.Function{
		Name: name, Class: class, Path: e.path, Lang: e.lang.Name,
		Start: line(n), End: int(n.EndPosition().Row) + 1,
		Complexity: e.complexity(n), Test: IsTestPath(e.path),
	}
	f.ID = fmt.Sprintf("%s#%s:%d", e.path, full, f.Start)
	e.facts.Functions = append(e.facts.Functions, f)
	e.funcs = append(e.funcs, funcRange{start: n.StartByte(), end: n.EndByte(), id: f.ID})
	e.byNodeStart[n.StartByte()] = f.ID
}

func (e *extractor) complexity(n *sitter.Node) int {
	c := 1
	var walk func(x *sitter.Node)
	walk = func(x *sitter.Node) {
		k := x.Kind()
		if e.lang.Decisions[k] {
			c++
		} else if e.lang.BoolOps[k] {
			if op := x.ChildByFieldName("operator"); op != nil {
				switch e.text(op) {
				case "&&", "||", "??":
					c++
				}
			}
		}
		for i := uint(0); i < x.NamedChildCount(); i++ {
			if ch := x.NamedChild(i); ch != nil {
				walk(ch)
			}
		}
	}
	walk(n)
	return c
}

// enclosingFunc returns the innermost function containing a byte offset.
func (e *extractor) enclosingFunc(b uint) string {
	best := ""
	bestSize := ^uint(0)
	for _, f := range e.funcs {
		if f.start <= b && b < f.end && f.end-f.start < bestSize {
			best, bestSize = f.id, f.end-f.start
		}
	}
	return best
}

var genericRe = regexp.MustCompile(`<[^<>]*>`)

func lastSegment(s string) string {
	s = genericRe.ReplaceAllString(s, "")
	s = strings.TrimSpace(s)
	if i := strings.LastIndexAny(s, ".:"); i >= 0 {
		s = s[i+1:]
	}
	return strings.TrimSpace(s)
}

func (e *extractor) addCall(m match, isNew bool) {
	n := m.node
	var callee string
	if c := m.subs["callee"]; c != nil {
		callee = e.text(c)
	} else if nm := m.subs["name"]; nm != nil { // java method_invocation
		callee = e.text(nm)
		if obj := n.ChildByFieldName("object"); obj != nil {
			callee = e.text(obj) + "." + callee
		}
	}
	callee = clip(genericRe.ReplaceAllString(callee, ""))
	if callee == "" {
		return
	}
	args := m.subs["args"]
	if args == nil {
		args = n.ChildByFieldName("arguments")
	}
	if args == nil && e.lang.QueryDir == "kotlin" {
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if ch := n.NamedChild(i); ch != nil && ch.Kind() == "value_arguments" {
				args = ch
			}
		}
	}
	call := model.Call{
		Path: e.path, Line: line(n), Func: e.enclosingFunc(n.StartByte()),
		Callee: callee, Name: lastSegment(callee), New: isNew,
		Pos: int(n.StartByte()) + 1, Scope: e.callScope(n), Assign: e.assignTarget(n),
	}
	if args != nil {
		call.Args = e.args(args)
	}
	e.facts.Calls = append(e.facts.Calls, call)
}

// closureKinds are anonymous function nodes that can be passed as callbacks.
var closureKinds = map[string]bool{
	"func_literal": true, "arrow_function": true, "function_expression": true, "function": true,
	"lambda_expression": true, "anonymous_method_expression": true, "lambda": true, "lambda_literal": true,
}

// callNodeKinds are the call node kinds of every supported grammar.
var callNodeKinds = map[string]bool{
	"call_expression": true, "call": true, "invocation_expression": true, "method_invocation": true,
}

// callScope returns the Pos of the call that receives, as an argument, the
// closure enclosing n. It stops at the first named function boundary.
func (e *extractor) callScope(n *sitter.Node) int {
	for p := n.Parent(); p != nil; p = p.Parent() {
		k := p.Kind()
		if closureKinds[k] {
			q := p.Parent()
			if q != nil && q.Kind() == "annotated_lambda" { // Kotlin trailing lambda: route("/x") { ... }
				if c := q.Parent(); c != nil && callNodeKinds[c.Kind()] {
					return int(c.StartByte()) + 1
				}
				return 0
			}
			for q != nil && (q.Kind() == "argument" || q.Kind() == "parenthesized_expression") {
				q = q.Parent()
			}
			if q == nil || (q.Kind() != "argument_list" && q.Kind() != "arguments") {
				return 0
			}
			if c := q.Parent(); c != nil && callNodeKinds[c.Kind()] {
				return int(c.StartByte()) + 1
			}
			return 0
		}
		if e.lang.FuncKinds[k] || e.lang.ClassKind[k] {
			return 0
		}
	}
	return 0
}

// assignWrappers are nodes allowed between a call and the declaration that
// binds its result.
var assignWrappers = map[string]bool{
	"await_expression": true, "await": true, "parenthesized_expression": true, "expression_list": true,
	"equals_value_clause": true, "non_null_expression": true, "as_expression": true, "satisfies_expression": true,
}

// assignTarget returns the variable a call result is bound to, if any.
func (e *extractor) assignTarget(n *sitter.Node) string {
	p := n.Parent()
	for p != nil && assignWrappers[p.Kind()] {
		p = p.Parent()
	}
	if p == nil {
		return ""
	}
	var lhs *sitter.Node
	switch p.Kind() {
	case "variable_declarator", "var_spec":
		lhs = p.ChildByFieldName("name")
		if lhs == nil && p.NamedChildCount() > 0 {
			lhs = p.NamedChild(0)
		}
	case "short_var_declaration", "assignment_statement", "assignment", "assignment_expression":
		lhs = p.ChildByFieldName("left")
	}
	if lhs == nil {
		return ""
	}
	if lhs.Kind() == "expression_list" && lhs.NamedChildCount() > 0 {
		lhs = lhs.NamedChild(0)
	}
	t := strings.TrimSpace(e.text(lhs))
	for _, pre := range []string{"this.", "self."} {
		t = strings.TrimPrefix(t, pre)
	}
	if t == "" || strings.ContainsAny(t, " ()[]{},.") {
		return ""
	}
	return t
}

func (e *extractor) args(list *sitter.Node) []model.Arg {
	var out []model.Arg
	for i := uint(0); i < list.NamedChildCount(); i++ {
		ch := list.NamedChild(i)
		if ch == nil || strings.Contains(ch.Kind(), "comment") {
			continue
		}
		out = append(out, e.arg(ch))
		if len(out) >= 8 {
			break
		}
	}
	return out
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	// Python/C# prefixes: f"", r'', b"", $"", @"".
	for len(s) > 0 && strings.ContainsRune("fFrRbBuU$@", rune(s[0])) && len(s) > 1 && strings.ContainsRune("\"'`$@", rune(s[1])) {
		s = s[1:]
	}
	for _, q := range []string{`"""`, `'''`, `"`, `'`, "`"} {
		if len(s) >= 2*len(q) && strings.HasPrefix(s, q) && strings.HasSuffix(s, q) {
			return s[len(q) : len(s)-len(q)]
		}
	}
	return s
}

var csInterp = regexp.MustCompile(`\{([^{}:]+)(?::[^{}]*)?\}`)

func (e *extractor) arg(n *sitter.Node) model.Arg {
	k := n.Kind()
	t := e.text(n)
	switch {
	case k == "value_argument": // Kotlin: value = "x" or "x"
		var key string
		var last *sitter.Node
		for i := uint(0); i < n.NamedChildCount(); i++ {
			ch := n.NamedChild(i)
			if ch == nil || strings.Contains(ch.Kind(), "comment") {
				continue
			}
			if last != nil && key == "" && last.Kind() == "identifier" {
				key = e.text(last)
			}
			last = ch
		}
		if last == nil {
			return model.Arg{Kind: "other", Value: clip(t)}
		}
		a := e.arg(last)
		a.Key = key
		return a
	case k == "collection_literal": // Kotlin ["/a", "/b"]
		return model.Arg{Kind: "list", Value: clip(t)}
	case k == "argument" || k == "attribute_argument" || k == "parenthesized_expression": // C# wrappers
		var key string
		var last *sitter.Node
		// «Roles = "Admin"»: the grammar gives the name as a field.
		nameN := n.ChildByFieldName("name")
		if nameN != nil {
			key = strings.TrimSpace(e.text(nameN))
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			ch := n.NamedChild(i)
			if ch == nil || nameN != nil && ch.StartByte() == nameN.StartByte() {
				continue
			}
			switch ch.Kind() {
			case "name_colon", "name_equals":
				key = strings.Trim(strings.TrimSpace(e.text(ch)), ":=")
				key = strings.TrimSpace(key)
			default:
				last = ch
			}
		}
		if last == nil {
			return model.Arg{Kind: "other", Value: clip(t)}
		}
		a := e.arg(last)
		if key != "" {
			a.Key = key
		}
		return a
	case k == "keyword_argument" || k == "element_value_pair" || k == "assignment_expression":
		var keyN, valN *sitter.Node
		switch k {
		case "element_value_pair":
			keyN, valN = n.ChildByFieldName("key"), n.ChildByFieldName("value")
		case "keyword_argument":
			keyN, valN = n.ChildByFieldName("name"), n.ChildByFieldName("value")
		default:
			keyN, valN = n.ChildByFieldName("left"), n.ChildByFieldName("right")
		}
		if valN == nil {
			return model.Arg{Kind: "other", Value: clip(t)}
		}
		a := e.arg(valN)
		a.Key = e.text(keyN)
		return a
	case k == "template_string":
		return model.Arg{Kind: "template", Value: unquote(t)}
	case k == "interpolated_string_expression":
		v := unquote(t)
		v = csInterp.ReplaceAllString(v, "$${$1}")
		return model.Arg{Kind: "template", Value: v}
	case e.lang.Strings[k]:
		v := unquote(t)
		if e.lang.QueryDir == "python" && strings.HasPrefix(strings.TrimSpace(t), "f") {
			return model.Arg{Kind: "template", Value: csInterp.ReplaceAllString(v, "$${$1}")}
		}
		return model.Arg{Kind: "string", Value: v}
	case e.lang.Idents[k] || k == "scoped_type_identifier" || k == "type_identifier":
		return model.Arg{Kind: "ident", Value: clip(t)}
	case k == "binary_expression" || k == "binary_operator":
		op := n.ChildByFieldName("operator")
		if op != nil && e.text(op) == "+" {
			l, r := n.ChildByFieldName("left"), n.ChildByFieldName("right")
			if l != nil && r != nil {
				var parts []model.Arg
				for _, side := range []*sitter.Node{l, r} {
					a := e.arg(side)
					if a.Kind == "concat" {
						parts = append(parts, a.Parts...)
					} else {
						parts = append(parts, a)
					}
				}
				return model.Arg{Kind: "concat", Value: clip(t), Parts: parts}
			}
		}
	case k == "call_expression" || k == "call" || k == "invocation_expression" || k == "method_invocation":
		return model.Arg{Kind: "call", Value: clip(t)}
	case k == "object" || k == "composite_literal" || k == "dictionary" || k == "initializer_expression" || k == "anonymous_object_creation_expression":
		return model.Arg{Kind: "object", Value: clip(t)}
	case k == "element_value_array_initializer" || k == "list" || k == "array" || k == "array_initializer":
		return model.Arg{Kind: "list", Value: clip(t)}
	}
	return model.Arg{Kind: "other", Value: clip(t)}
}

func (e *extractor) annotationTarget(n *sitter.Node) *sitter.Node {
	if e.lang.QueryDir == "kotlin" {
		// The grammar reads "@A\n@B(\"x\")\nclass C" at the top level as an
		// annotated expression followed by the class.
		top := n
		for p := n.Parent(); p != nil && (p.Kind() == "annotated_expression" || p.Kind() == "modifiers"); p = p.Parent() {
			top = p
		}
		if top.Kind() == "annotated_expression" {
			if s := top.NextNamedSibling(); s != nil && e.lang.ClassKind[s.Kind()] {
				return s
			}
			return nil
		}
	}
	p := n.Parent()
	for depth := 0; p != nil && depth < 4; depth++ {
		k := p.Kind()
		switch k {
		case "decorated_definition":
			return p.ChildByFieldName("definition")
		case "class_body":
			for s := n.NextNamedSibling(); s != nil; s = s.NextNamedSibling() {
				if s.Kind() != "decorator" {
					return s
				}
			}
			return nil
		case "export_statement":
			return p.ChildByFieldName("declaration")
		case "modifiers", "attribute_list":
			n = p
			p = p.Parent()
			continue
		default:
			return p
		}
	}
	return nil
}

func (e *extractor) addAnnotation(m match) {
	n := m.node
	a := model.Annotation{Path: e.path, Line: line(n)}
	switch n.Kind() {
	case "decorator": // python, ts
		var inner *sitter.Node
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if ch := n.NamedChild(i); ch != nil && !strings.Contains(ch.Kind(), "comment") {
				inner = ch
				break
			}
		}
		if inner == nil {
			return
		}
		if inner.Kind() == "call" || inner.Kind() == "call_expression" {
			a.Name = clip(e.text(inner.ChildByFieldName("function")))
			if args := inner.ChildByFieldName("arguments"); args != nil {
				a.Args = e.args(args)
			}
		} else {
			a.Name = clip(e.text(inner))
		}
	default: // java annotation / marker_annotation, c# attribute
		a.Name = clip(e.text(m.subs["name"]))
		args := m.subs["args"]
		if args == nil {
			for i := uint(0); i < n.NamedChildCount(); i++ {
				if ch := n.NamedChild(i); ch != nil && ch.Kind() == "attribute_argument_list" {
					args = ch
				}
			}
		}
		if args == nil && e.lang.QueryDir == "kotlin" {
			if p := n.Parent(); p != nil && p.Kind() == "annotated_expression" {
				for i := uint(0); i < p.NamedChildCount(); i++ {
					if ch := p.NamedChild(i); ch != nil && ch.Kind() == "parenthesized_expression" {
						a.Args = []model.Arg{e.arg(ch.NamedChild(0))}
					}
				}
			}
		}
		if args != nil {
			a.Args = e.args(args)
		}
	}
	if a.Name == "" {
		return
	}
	t := e.annotationTarget(n)
	if t != nil {
		k := t.Kind()
		if nm := t.ChildByFieldName("name"); nm != nil {
			a.Target = e.text(nm)
		}
		switch {
		case e.lang.FuncKinds[k]:
			a.TargetKind = "function"
			a.TargetFunc = e.byNodeStart[t.StartByte()]
			a.Class = e.enclosingClass(t)
		case e.lang.ClassKind[k]:
			a.TargetKind = "class"
			a.Class = a.Target
		default:
			a.TargetKind = "other"
			a.Class = e.enclosingClass(t)
		}
	}
	e.facts.Annotations = append(e.facts.Annotations, a)
}

func (e *extractor) addImport(m match) {
	mod := unquote(e.text(m.subs["module"]))
	if mod == "" {
		return
	}
	e.facts.Imports = append(e.facts.Imports, model.Import{Path: e.path, Line: line(m.node), Module: clip(mod), Names: e.importNames(m.node)})
}

// importNames lists the bindings of a JS/TS import or a Python from-import.
func (e *extractor) importNames(n *sitter.Node) []string {
	var out []string
	var walk func(x *sitter.Node, depth int)
	walk = func(x *sitter.Node, depth int) {
		if x == nil || depth > 4 {
			return
		}
		switch x.Kind() {
		case "import_specifier", "aliased_import":
			name, alias := x.ChildByFieldName("name"), x.ChildByFieldName("alias")
			if name != nil && alias != nil {
				out = append(out, e.text(name)+" as "+e.text(alias))
			} else if name != nil {
				out = append(out, e.text(name))
			}
			return
		case "namespace_import":
			for i := uint(0); i < x.NamedChildCount(); i++ {
				if ch := x.NamedChild(i); ch != nil && ch.Kind() == "identifier" {
					out = append(out, "* as "+e.text(ch))
				}
			}
			return
		case "import_clause":
			for i := uint(0); i < x.NamedChildCount(); i++ {
				ch := x.NamedChild(i)
				if ch != nil && ch.Kind() == "identifier" {
					out = append(out, "default as "+e.text(ch))
				} else {
					walk(ch, depth+1)
				}
			}
			return
		case "import_from_statement":
			mod := x.ChildByFieldName("module_name")
			for i := uint(0); i < x.NamedChildCount(); i++ {
				ch := x.NamedChild(i)
				if ch == nil || (mod != nil && ch.StartByte() == mod.StartByte()) {
					continue
				}
				if ch.Kind() == "dotted_name" {
					out = append(out, e.text(ch))
				} else {
					walk(ch, depth+1)
				}
			}
			return
		}
		for i := uint(0); i < x.NamedChildCount(); i++ {
			walk(x.NamedChild(i), depth+1)
		}
	}
	walk(n, 0)
	return out
}

func (e *extractor) addEnum(m match) {
	en := model.Enum{Name: e.text(m.subs["name"]), Path: e.path, Line: line(m.node)}
	body := m.subs["members"]
	if body == nil {
		return
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		ch := body.NamedChild(i)
		if ch == nil {
			continue
		}
		switch ch.Kind() {
		case "enum_constant", "enum_member_declaration", "enum_assignment":
			if nm := ch.ChildByFieldName("name"); nm != nil {
				en.Members = append(en.Members, e.text(nm))
			}
		case "property_identifier":
			en.Members = append(en.Members, e.text(ch))
		}
	}
	if len(en.Members) > 0 {
		e.facts.Enums = append(e.facts.Enums, en)
	}
}

var basesSplit = regexp.MustCompile(`[,\s]+`)

func (e *extractor) addClass(m match) {
	n := m.node
	c := model.Class{Name: e.text(m.subs["name"]), Path: e.path, Line: line(n)}
	if c.Name == "" {
		return
	}
	var parts []string
	for _, f := range []string{"superclass", "interfaces", "superclasses"} {
		if b := n.ChildByFieldName(f); b != nil {
			parts = append(parts, e.text(b))
		}
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		ch := n.NamedChild(i)
		if ch == nil {
			continue
		}
		if ch.Kind() == "base_list" || ch.Kind() == "class_heritage" || ch.Kind() == "delegation_specifiers" {
			parts = append(parts, e.text(ch))
		}
	}
	for _, p := range parts {
		p = genericRe.ReplaceAllString(p, "")
		p = strings.NewReplacer("extends", " ", "implements", " ", "(", " ", ")", " ", ":", " ", "metaclass=", " ").Replace(p)
		for _, b := range basesSplit.Split(p, -1) {
			if b = strings.TrimSpace(b); b != "" {
				c.Bases = append(c.Bases, b)
			}
		}
	}
	e.facts.Classes = append(e.facts.Classes, c)
	// Python enums are classes that inherit from Enum.
	if e.lang.QueryDir == "python" {
		isEnum := false
		for _, b := range c.Bases {
			if strings.HasSuffix(b, "Enum") {
				isEnum = true
			}
		}
		if body := n.ChildByFieldName("body"); isEnum && body != nil {
			en := model.Enum{Name: c.Name, Path: e.path, Line: c.Line}
			for i := uint(0); i < body.NamedChildCount(); i++ {
				st := body.NamedChild(i)
				if st == nil || st.Kind() != "expression_statement" || st.NamedChildCount() == 0 {
					continue
				}
				if as := st.NamedChild(0); as != nil && as.Kind() == "assignment" {
					if l := as.ChildByFieldName("left"); l != nil && l.Kind() == "identifier" {
						en.Members = append(en.Members, e.text(l))
					}
				}
			}
			if len(en.Members) > 0 {
				e.facts.Enums = append(e.facts.Enums, en)
			}
		}
	}
}

var tmplStart = regexp.MustCompile("^(?:\\$@?\"|@\\$\"|`|f[\"'])")

// templateOf renders an interpolated string or a concatenation as a
// template: literal text plus ${name} for each variable part.
func (e *extractor) templateOf(n *sitter.Node) (string, bool) {
	a := e.arg(n)
	var flat func(a model.Arg) (string, bool)
	flat = func(a model.Arg) (string, bool) {
		switch a.Kind {
		case "string", "template":
			return a.Value, true
		case "ident":
			return "${" + a.Value + "}", true
		case "call", "other":
			if k := EnvKey(a.Value); k != "" {
				return "${env:" + k + "}", true
			}
			return "${?}", true
		case "concat":
			var sb strings.Builder
			for _, p := range a.Parts {
				v, ok := flat(p)
				if !ok {
					return "", false
				}
				sb.WriteString(v)
			}
			return sb.String(), true
		}
		return "", false
	}
	if a.Kind != "template" && a.Kind != "concat" {
		return "", false
	}
	v, ok := flat(a)
	if !ok || !strings.ContainsAny(v, "/:.") {
		return "", false // not an address or a path: nothing to follow
	}
	return v, true
}

func (e *extractor) addConst(m match) {
	n := m.node
	name := e.text(m.subs["name"])
	if name == "" {
		return
	}
	if n.Kind() == "pair" && (strings.ToUpper(name) != name || strings.ToLower(name) == name) {
		return // object keys are constants only when written as such (API_PREFIX)
	}
	val := m.subs["value"]
	var valText string
	var isString bool
	if val != nil {
		valText = e.text(val)
		isString = e.lang.Strings[val.Kind()] && val.Kind() != "template_string" && val.Kind() != "interpolated_string_expression"
	} else {
		// C# variable_declarator: the value is a direct child after the name.
		for i := uint(0); i < n.NamedChildCount(); i++ {
			ch := n.NamedChild(i)
			if ch == nil || ch.Kind() == "identifier" {
				continue
			}
			if ch.Kind() == "equals_value_clause" && ch.NamedChildCount() > 0 {
				ch = ch.NamedChild(0)
			}
			val = ch
			valText = e.text(ch)
			isString = e.lang.Strings[ch.Kind()] && ch.Kind() != "interpolated_string_expression"
			break
		}
	}
	if val == nil {
		return
	}
	c := model.Const{Name: name, Path: e.path, Line: line(n), Func: e.enclosingFunc(n.StartByte())}
	pyKind, pyVal := "", ""
	if strings.HasSuffix(e.path, ".py") && !isString {
		pyKind, pyVal = formatTemplate(valText)
	}
	if pyKind == "template" && strings.ContainsAny(pyVal, "/:.") {
		// '{}/{}'.format(base, id): a string built from other values
		c.Kind, c.Value = "template", pyVal
	} else if key := EnvKey(valText); key != "" && !strings.ContainsAny(strings.TrimSpace(valText), "\n") && len(valText) < 200 && !tmplStart.MatchString(strings.TrimSpace(valText)) {
		c.Kind, c.Value, c.Default = "env", key, envDefault(valText)
	} else if isString {
		c.Kind, c.Value = "string", unquote(valText)
	} else if v, ok := e.templateOf(val); ok {
		// $"{baseUrl}items/{id}", `${API}/users`, base + "/x": the value
		// with its variable parts as ${name}.
		c.Kind, c.Value = "template", v
	} else {
		return
	}
	if len(c.Value) > 300 {
		return
	}
	e.facts.Consts = append(e.facts.Consts, c)
}
