package detect

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/gotypes"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// Go route support parsed with go/parser (parsing only: nothing is built or
// executed). The tree-sitter facts don't know function parameters, closures
// assigned to variables or range loops, which Go routers use a lot:
//
//	mount := func(g *gin.RouterGroup) { g.GET("/Schemas", h) }
//	mount(r.Group(PREFIX))                       // -> /scim/v2/Schemas
//	mount(r.Group("/tenants/:tenant" + PREFIX))  // -> /tenants/{}/scim/v2/Schemas
//	for _, rt := range Resources { r.POST(rt.Endpoint, Create(rt.Endpoint)) }
//
// A router received as a parameter takes the prefix of every call site (one
// entry per call site); a path built from a range variable becomes a
// placeholder, or the concrete values declared in the repo's JSON files.

type goCallable struct {
	name       string
	params     []string
	start, end int // byte offsets of the whole function (literal)
	decl       bool
	recv       string // receiver type of a method («AccountsHandler»)
}

type goFileIdx struct {
	callables []goCallable
	ranges    []*ast.RangeStmt
	fset      *token.FileSet
}

type goIndex struct {
	files map[string]*goFileIdx
}

func (d *detector) goIdx() *goIndex {
	if d.goix != nil {
		return d.goix
	}
	d.goix = &goIndex{files: map[string]*goFileIdx{}}
	for p, src := range d.in.Sources {
		if !strings.HasSuffix(p, ".go") || symbols.IsTestPath(p) {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, p, src, parser.SkipObjectResolution)
		if f == nil {
			continue
		}
		_ = err // partial trees are still useful
		fi := &goFileIdx{fset: fset}
		off := func(pos token.Pos) int { return fset.Position(pos).Offset }
		params := func(ft *ast.FuncType) []string {
			var out []string
			if ft == nil || ft.Params == nil {
				return nil
			}
			for _, fl := range ft.Params.List {
				if len(fl.Names) == 0 {
					out = append(out, "_")
				}
				for _, n := range fl.Names {
					out = append(out, n.Name)
				}
			}
			return out
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncDecl:
				recv := ""
				if x.Recv != nil && len(x.Recv.List) > 0 {
					recv = gotypes.BaseType(x.Recv.List[0].Type)
				}
				fi.callables = append(fi.callables, goCallable{name: x.Name.Name, params: params(x.Type), start: off(x.Pos()), end: off(x.End()), decl: true, recv: recv})
			case *ast.AssignStmt:
				for i, rhs := range x.Rhs {
					if fl, ok := rhs.(*ast.FuncLit); ok && i < len(x.Lhs) {
						if id, ok := x.Lhs[i].(*ast.Ident); ok {
							fi.callables = append(fi.callables, goCallable{name: id.Name, params: params(fl.Type), start: off(fl.Pos()), end: off(fl.End())})
						}
					}
				}
			case *ast.RangeStmt:
				fi.ranges = append(fi.ranges, x)
			}
			return true
		})
		d.goix.files[p] = fi
	}
	return d.goix
}

// innermost returns the smallest named function (or assigned closure) that
// contains the byte offset.
func (fi *goFileIdx) innermost(off int) *goCallable {
	var best *goCallable
	for i := range fi.callables {
		c := &fi.callables[i]
		if off >= c.start && off < c.end && (best == nil || c.end-c.start < best.end-best.start) {
			best = c
		}
	}
	return best
}

const maxGoPrefixes = 8

func addUnique(xs []string, v string) []string {
	for _, x := range xs {
		if x == v {
			return xs
		}
	}
	if len(xs) >= maxGoPrefixes {
		return xs
	}
	return append(xs, v)
}

// goRoutePrefixes returns the prefixes of a Go route registration. ok is
// false when the receiver doesn't go through a function parameter (the
// classic single-prefix composition applies).
func (x *prefixIndex) goRoutePrefixes(c model.Call) ([]string, bool) {
	base, chain := splitChain(c.Callee)
	ps, viaParam := x.goVarPrefixes(c.Path, c.Func, base, c.Pos-1, 0)
	if !viaParam || len(ps) == 0 {
		return nil, false
	}
	sp := x.scopePrefix(c.Path, c.Scope, 0)
	var out []string
	for _, p := range ps {
		j := joinPrefix(joinPrefix(p, sp), chain)
		out = addUnique(out, j)
		if s := x.siteOf[c.Path+"|"+p]; s != nil && x.siteOf[c.Path+"|"+j] == nil {
			x.siteOf[c.Path+"|"+j] = s
		}
	}
	return out, true
}

// goVarPrefixes resolves the prefixes of the router held by name at offset
// off of file p (function fn). viaParam reports whether a parameter was
// followed to its call sites.
func (x *prefixIndex) goVarPrefixes(p, fn, name string, off, depth int) ([]string, bool) {
	if name == "" || depth > maxPrefixDepth {
		return []string{""}, false
	}
	fi := x.d.goIdx().files[p]
	if v := x.lookupVar(p, fn, name); v != nil {
		if v.kind != "group" || v.parent == "" || v.parent == name {
			return []string{x.varPrefix(p, fn, name, depth)}, false
		}
		if out, ok := x.goParamGroup(p, v, depth); ok {
			return out, true
		}
		parents, via := x.goVarPrefixes(p, v.call.Func, v.parent, v.call.Pos-1, depth+1)
		if !via {
			return []string{x.varPrefix(p, fn, name, depth)}, false
		}
		var out []string
		for _, pp := range parents {
			out = addUnique(out, joinPrefix(pp, v.own))
		}
		return out, true
	}
	if fi == nil || off < 0 {
		return []string{""}, false
	}
	cl := fi.innermost(off)
	if cl == nil {
		return []string{""}, false
	}
	idx := -1
	for i, pn := range cl.params {
		if pn == name {
			idx = i
		}
	}
	if idx < 0 {
		return []string{""}, false
	}
	var out []string
	sites := x.goCallSites(p, cl, idx)
	for _, s := range sites {
		for _, v := range x.goExprPrefixes(s, s.Args[idx].Value, depth+1) {
			out = addUnique(out, v)
		}
	}
	if len(sites) == 0 {
		return []string{""}, false
	}
	return out, true
}

// goCallSites lists the calls of a callable (a declared function or a closure
// assigned in the same file) that pass at least idx+1 arguments, outside its
// own body and outside tests.
func (x *prefixIndex) goCallSites(p string, cl *goCallable, idx int) []*model.Call {
	var out []*model.Call
	for i := range x.d.in.Facts.Calls {
		s := &x.d.in.Facts.Calls[i]
		if s.Name != cl.name || len(s.Args) <= idx || symbols.IsTestPath(s.Path) {
			continue
		}
		if !cl.decl && (s.Path != p || s.Callee != cl.name) {
			continue
		}
		if cl.decl && !strings.HasSuffix(s.Path, ".go") {
			continue
		}
		if s.Path == p && s.Pos-1 >= cl.start && s.Pos-1 < cl.end {
			continue // recursion
		}
		if cl.recv != "" && !x.d.callsMethodOf(s, cl.recv) {
			continue // h.RegisterRoutes(g) of another handler type
		}
		out = append(out, s)
	}
	return out
}

// callsMethodOf tells whether a call site «x.M(…)» can call the method M of
// type recv. Ten handlers with a RegisterRoutes method are ten different
// functions: the receiver's type, resolved from the code (go/parser), says
// which one each call reaches. An unresolved receiver keeps the site.
func (d *detector) callsMethodOf(s *model.Call, recv string) bool {
	if !strings.Contains(s.Callee, ".") {
		return false // a bare M(…) cannot call a method
	}
	if d.gt == nil {
		d.gt = gotypes.Build(d.in.Sources)
	}
	fn := d.funcs[s.Func]
	ts := d.gt.Resolve(s.Path, fn.Name, fn.Class, s.Callee)
	if len(ts) == 0 {
		return true
	}
	for _, t := range ts {
		if t.Type == recv {
			return true
		}
	}
	return false
}

// goParamGroup handles a group whose router and path are both parameters of
// the enclosing function: registerCRUD(g, "/products", h) { grp :=
// g.Group(path); grp.GET("", h.List) }. Each call site gives one prefix,
// pairing its router with its path argument.
func (x *prefixIndex) goParamGroup(p string, v *varDef, depth int) ([]string, bool) {
	fi := x.d.goIdx().files[p]
	if fi == nil || len(v.call.Args) == 0 || v.call.Args[0].Kind != "ident" {
		return nil, false
	}
	cl := fi.innermost(v.call.Pos - 1)
	if cl == nil {
		return nil, false
	}
	ri, pi := -1, -1
	for i, pn := range cl.params {
		if pn == v.parent {
			ri = i
		}
		if pn == v.call.Args[0].Value {
			pi = i
		}
	}
	if ri < 0 || pi < 0 {
		return nil, false
	}
	n := ri
	if pi > n {
		n = pi
	}
	var out []string
	for _, s := range x.goCallSites(p, cl, n) {
		own, ok := x.d.res.Arg(s.Args[pi], s.Func)
		if !ok {
			own = "{" + v.call.Args[0].Value + "}"
		}
		for _, rp := range x.goExprPrefixes(s, s.Args[ri].Value, depth+1) {
			j := joinPrefix(rp, own)
			out = addUnique(out, j)
			if x.siteOf == nil {
				x.siteOf = map[string]*model.Call{}
			}
			if x.siteOf[p+"|"+j] == nil {
				x.siteOf[p+"|"+j] = s
			}
		}
	}
	return out, len(out) > 0
}

// goExprPrefixes evaluates a router expression passed at a call site:
// an identifier, r.Group("/x"), r.PathPrefix("/x").Subrouter(), r.With(mw).
func (x *prefixIndex) goExprPrefixes(site *model.Call, expr string, depth int) []string {
	e, err := parser.ParseExpr(expr)
	if err != nil {
		return []string{""}
	}
	var eval func(n ast.Expr, depth int) []string
	eval = func(n ast.Expr, depth int) []string {
		switch t := n.(type) {
		case *ast.ParenExpr:
			return eval(t.X, depth)
		case *ast.UnaryExpr:
			return eval(t.X, depth)
		case *ast.Ident:
			ps, _ := x.goVarPrefixes(site.Path, site.Func, t.Name, site.Pos-1, depth+1)
			return ps
		case *ast.CallExpr:
			sel, ok := t.Fun.(*ast.SelectorExpr)
			if !ok {
				return []string{""}
			}
			switch sel.Sel.Name {
			case "Group", "PathPrefix", "MapGroup":
				if len(t.Args) == 0 {
					return eval(sel.X, depth)
				}
				own := x.d.goStringExpr(t.Args[0], site.Func)
				var out []string
				for _, p := range eval(sel.X, depth) {
					out = addUnique(out, joinPrefix(p, own))
				}
				return out
			case "Subrouter", "With", "Use":
				return eval(sel.X, depth)
			}
		}
		return []string{""}
	}
	return eval(e, depth)
}

// goStringExpr evaluates a constant string expression (literals, constants,
// concatenations). Unknown identifiers become {name}.
func (d *detector) goStringExpr(e ast.Expr, funcID string) string {
	switch t := e.(type) {
	case *ast.BasicLit:
		if t.Kind == token.STRING {
			if s, err := strconv.Unquote(t.Value); err == nil {
				return s
			}
		}
	case *ast.ParenExpr:
		return d.goStringExpr(t.X, funcID)
	case *ast.BinaryExpr:
		if t.Op == token.ADD {
			return d.goStringExpr(t.X, funcID) + d.goStringExpr(t.Y, funcID)
		}
	case *ast.Ident:
		if v, ok := d.res.Ident(t.Name, funcID); ok {
			return v
		}
		return "{" + t.Name + "}"
	case *ast.SelectorExpr:
		if v, ok := d.res.Ident(t.Sel.Name, funcID); ok {
			return v
		}
		return "{" + t.Sel.Name + "}"
	}
	return "{?}"
}

// goDynamicPaths evaluates a route path that is not a literal: concatenations
// of constants and fields of a range variable. Fields of the range variable
// expand to the values declared in the repo's JSON files (e.g.
// config/resourceType/User.json "endpoint": "/Users") or to a {placeholder}.
// It returns nil when the path can't start with "/".
func (d *detector) goDynamicPaths(c model.Call, arg model.Arg) []string {
	fi := d.goIdx().files[c.Path]
	if fi == nil {
		return nil
	}
	e, err := parser.ParseExpr(arg.Value)
	if err != nil {
		return nil
	}
	off := c.Pos - 1
	var eval func(n ast.Expr) []string
	eval = func(n ast.Expr) []string {
		switch t := n.(type) {
		case *ast.BinaryExpr:
			if t.Op != token.ADD {
				return nil
			}
			var out []string
			for _, a := range eval(t.X) {
				for _, b := range eval(t.Y) {
					out = addUnique(out, a+b)
				}
			}
			return out
		case *ast.SelectorExpr:
			if id, ok := t.X.(*ast.Ident); ok {
				if coll, ok := fi.rangeOver(id.Name, off); ok {
					if vals := d.jsonFieldValues(coll, t.Sel.Name); len(vals) > 0 {
						return vals
					}
					return []string{"/{" + singular(strings.ToLower(coll)) + "}"}
				}
			}
		case *ast.Ident:
			if coll, ok := fi.rangeOver(t.Name, off); ok {
				return []string{"/{" + singular(strings.ToLower(coll)) + "}"}
			}
		}
		return []string{d.goStringExpr(n, c.Func)}
	}
	var out []string
	for _, p := range eval(e) {
		if strings.HasPrefix(p, "/") && !strings.Contains(p, "{?}") {
			out = append(out, p)
		}
	}
	return out
}

// rangeOver reports the collection a range variable iterates at offset off.
func (fi *goFileIdx) rangeOver(name string, off int) (string, bool) {
	for _, rs := range fi.ranges {
		if off < fi.fset.Position(rs.Body.Pos()).Offset || off >= fi.fset.Position(rs.Body.End()).Offset {
			continue
		}
		for _, v := range []ast.Expr{rs.Key, rs.Value} {
			if id, ok := v.(*ast.Ident); ok && id.Name == name {
				switch x := rs.X.(type) {
				case *ast.Ident:
					return x.Name, true
				case *ast.SelectorExpr:
					return x.Sel.Name, true
				}
				return "item", true
			}
		}
	}
	return "", false
}

func singular(s string) string {
	switch {
	case strings.HasSuffix(s, "ies"):
		return strings.TrimSuffix(s, "ies") + "y"
	case strings.HasSuffix(s, "ses"):
		return strings.TrimSuffix(s, "es")
	case strings.HasSuffix(s, "s") && len(s) > 1:
		return strings.TrimSuffix(s, "s")
	}
	return s
}

// jsonFieldValues reads "<field>": "/x" from the repo's JSON files whose path
// mentions the collection (Resources -> config/resourceType/User.json).
func (d *detector) jsonFieldValues(coll, field string) []string {
	key := strings.ToLower(singular(strings.ToLower(coll)))
	re := regexp.MustCompile(`(?i)"` + regexp.QuoteMeta(field) + `"\s*:\s*"(/[^"]*)"`)
	var out []string
	paths := make([]string, 0)
	for p := range d.in.Sources {
		if strings.HasSuffix(strings.ToLower(p), ".json") && strings.Contains(strings.ToLower(path.Dir(p)+"/"+path.Base(p)), key) && !symbols.IsTestPath(p) {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	for _, p := range paths {
		for _, m := range re.FindAllStringSubmatch(string(d.in.Sources[p]), -1) {
			out = addUnique(out, m[1])
		}
	}
	sort.Strings(out)
	return out
}

// goFramework names the Go HTTP framework imported by a file.
func (d *detector) goFramework(p string) string {
	fw := ""
	for _, im := range d.in.Facts.Imports {
		if im.Path != p {
			continue
		}
		m := im.Module
		switch {
		case strings.Contains(m, "gin-gonic/gin"):
			return "Gin"
		case strings.Contains(m, "labstack/echo"):
			return "Echo"
		case strings.Contains(m, "gofiber/fiber"):
			return "Fiber"
		case strings.Contains(m, "go-chi/chi"):
			return "chi"
		case strings.Contains(m, "gorilla/mux"):
			return "gorilla/mux"
		case strings.Contains(m, "julienschmidt/httprouter"):
			return "httprouter"
		case m == "net/http":
			fw = "net/http"
		}
	}
	return fw
}

// gorillaMethods returns the verbs of a chained .Methods("GET", http.MethodPost).
func (d *detector) gorillaMethods(c model.Call) []string {
	var out []string
	for _, o := range d.callsAt[posKey(c.Path, c.Pos)] {
		if o.Name != "Methods" || !strings.HasPrefix(o.Callee, c.Callee+"(") {
			continue
		}
		for _, a := range o.Args {
			v := strings.ToUpper(strings.TrimPrefix(lastSeg(a.Value), "Method"))
			if a.Kind == "string" {
				v = strings.ToUpper(a.Value)
			}
			if httpVerbs[strings.ToLower(v)] != "" {
				out = append(out, v)
			}
		}
	}
	return out
}

// handlerOf names the handler passed as the last argument of a route:
// an identifier, a method reference (h::list), a factory call
// (Create(rt.Endpoint), MetricsHandler(m)) or a wrapper (http.HandlerFunc(x)).
func (d *detector) handlerOf(a model.Arg) string {
	if a.Kind == "other" && goGenericCallRe.MatchString(strings.TrimSpace(a.Value)) {
		a.Kind = "call"
	}
	switch a.Kind {
	case "ident":
		return lastSeg(a.Value)
	case "other":
		if i := strings.LastIndex(a.Value, "::"); i >= 0 {
			return strings.TrimSpace(a.Value[i+2:])
		}
	case "call":
		v := strings.TrimSpace(a.Value)
		i := strings.Index(v, "(")
		if i <= 0 {
			return ""
		}
		name := lastSeg(goGenericRe.ReplaceAllString(v[:i], ""))
		if len(d.byName[strings.ToLower(name)]) > 0 {
			return name
		}
		inner := strings.TrimSpace(strings.TrimSuffix(v[i+1:], ")"))
		if identRe.MatchString(inner) && len(d.byName[strings.ToLower(lastSeg(inner))]) > 0 {
			return lastSeg(inner)
		}
	}
	return ""
}

var identRe = regexp.MustCompile(`^[A-Za-z_][\w.]*$`)

// goGenericRe matches the type arguments of a generic call:
// «api.GetElements[model.Template]».
// goGenericCallRe matches a call with type arguments: F[T](args).
var goGenericCallRe = regexp.MustCompile(`^[A-Za-z_][\w.]*\[[^\[\]()]*\]\(.*\)$`)

var goGenericRe = regexp.MustCompile(`\[[^\[\]()]*\]$`)

// goHandlerFunc resolves a Go handler expression through declared types:
// "s.projects.Create" is the Create method of the type of field projects of
// the receiver, "h.Get" the method of the parameter's type. Several handler
// types often share method names (Create, List…), so the name alone picks the
// wrong one. "pkg.Func" prefers a function of a directory named pkg. It
// returns "" when the types don't decide (findFunc then applies).
func (d *detector) goHandlerFunc(c model.Call, a model.Arg) string {
	expr := strings.TrimPrefix(strings.TrimSpace(a.Value), "&")
	if a.Kind == "other" && goGenericCallRe.MatchString(expr) {
		a.Kind = "call"
	}
	if a.Kind == "call" {
		if i := strings.Index(expr, "("); i > 0 && strings.HasSuffix(expr, ")") {
			// A factory of this repo that returns the handler:
			// api.GetElements[model.Template](data.CollectionTemplate),
			// h.Create(rt.Endpoint). Its body is the handler's.
			factory := goGenericRe.ReplaceAllString(expr[:i], "")
			if identRe.MatchString(factory) && strings.Contains(factory, ".") {
				if id := d.goHandlerFunc(c, model.Arg{Kind: "ident", Value: factory}); id != "" {
					return id
				}
			}
			// A wrapper: http.HandlerFunc(h.X), mw(h.X).
			inner := strings.TrimSpace(expr[i+1 : len(expr)-1])
			if identRe.MatchString(inner) && strings.Contains(inner, ".") {
				expr = inner
			}
		}
	}
	if !identRe.MatchString(expr) || !strings.Contains(expr, ".") {
		return ""
	}
	if d.gt == nil {
		d.gt = gotypes.Build(d.in.Sources)
	}
	method := lastSeg(expr)
	fn := d.funcs[c.Func]
	for _, t := range d.gt.Resolve(c.Path, fn.Name, fn.Class, expr) {
		for _, f := range d.byName[strings.ToLower(method)] {
			if f.Class == t.Type && f.Name == method && !f.Test {
				return f.ID
			}
		}
	}
	// pkg.Func: a free function of a package directory named pkg.
	if parts := strings.Split(expr, "."); len(parts) == 2 {
		for _, f := range d.byName[strings.ToLower(method)] {
			if f.Class == "" && f.Name == method && !f.Test && path.Base(path.Dir(f.Path)) == parts[0] {
				return f.ID
			}
		}
	}
	return ""
}

// goHandlerAtSite resolves a handler expression whose receiver is a
// parameter of the registering function ("h.List" in registerCRUD(g, path,
// h CRUDHandler)) through the argument passed at one call site
// (registerCRUD(v1, "/products", ph) → ProductHandler.List).
func (d *detector) goHandlerAtSite(c model.Call, a model.Arg, site *model.Call) string {
	fi := d.goIdx().files[c.Path]
	if fi == nil || site == nil || a.Kind != "ident" {
		return ""
	}
	base, rest, ok := strings.Cut(strings.TrimPrefix(a.Value, "&"), ".")
	if !ok {
		return ""
	}
	cl := fi.innermost(c.Pos - 1)
	if cl == nil {
		return ""
	}
	for i, pn := range cl.params {
		if pn == base && i < len(site.Args) && site.Args[i].Kind == "ident" {
			return d.goHandlerFunc(model.Call{Path: site.Path, Func: site.Func, Pos: site.Pos}, model.Arg{Kind: "ident", Value: site.Args[i].Value + "." + rest})
		}
	}
	return ""
}
