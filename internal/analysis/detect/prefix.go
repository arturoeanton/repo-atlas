package detect

import (
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Route prefix composition.
//
// Routers are rarely registered with their full path: chi nests r.Route and
// r.Mount, gin/echo/fiber and ASP.NET use groups, Express mounts routers with
// app.use, FastAPI/Flask include routers and blueprints with a prefix. The
// prefixIndex records, from the facts alone, every variable that holds a
// router/group (with its own prefix) and every mount (a router, module or
// function attached under a prefix), and composes them for each route.

type varDef struct {
	call   *model.Call
	name   string
	kind   string // group | router | module
	own    string // prefix declared by the variable itself
	parent string // receiver the group hangs from (api := r.Group(...))
	module string // repo path of the module bound by require()
}

type mount struct {
	call     *model.Call
	fromRecv string // router the target is mounted on (or the group var passed to a function)
	prefix   string
	replace  bool // Flask register_blueprint(url_prefix=) replaces the blueprint prefix
	tPath    string
	tVar     string // "" = any router of tPath
	tFunc    string
	tFile    string // every route of a module (a Hapi plugin object)
}

type prefixIndex struct {
	d      *detector
	byPos  map[string]*model.Call
	vars   map[string][]*varDef // path|name
	mounts []mount
	files  map[string]bool
	binds  map[string]map[string]importBind // path -> local name -> binding
	siteOf map[string]*model.Call           // path|prefix -> call site that produced a Go prefix
}

type importBind struct {
	module string // module text as written
	name   string // imported name ("default", "*", or the exported name)
}

var (
	chainGroupRe      = regexp.MustCompile(`\.(?:Group|MapGroup|PathPrefix)\(\s*["` + "`" + `]([^"` + "`" + `]*)["` + "`" + `]`)
	koaPrefixRe       = regexp.MustCompile(`\bprefix\s*:\s*["'` + "`" + `]([^"'` + "`" + `]*)["'` + "`" + `]`)
	routerCtorRe      = regexp.MustCompile(`^(?:express\.)?Router$|^APIRouter$|^Blueprint$|^NewRouter$|^NewServeMux$`)
	hapiPluginRe      = regexp.MustCompile(`\bplugin\s*:\s*([A-Za-z_$][\w$.]*)`)
	jsExportFuncRe    = regexp.MustCompile(`(?m)^[ \t]*(?:module\.exports\s*=|export\s+default)\s*(?:async\s+)?(?:function\b|\([^)]*\)\s*=>|\w+\s*=>)`)
	jsExportNameRe    = regexp.MustCompile(`(?m)^[ \t]*(?:module\.exports\s*=|export\s+default)\s*([A-Za-z_$][\w$]*)\s*;?\s*$`)
	destructRequireRe = regexp.MustCompile(`(?:const|let|var)\s*\{([^{}]*)\}\s*=\s*require\(\s*['"]([^'"]+)['"]\s*\)`)
	mountPrefixArg    = map[string][]string{"include_router": {"prefix"}, "register_blueprint": {"url_prefix"}}
)

func posKey(p string, pos int) string { return p + "|" + strconv.Itoa(pos) }

// splitChain separates the receiver variable of a call from the group
// prefixes chained before the method: app.MapGroup("/v1").MapGet -> ("app", "/v1").
func splitChain(callee string) (base, chain string) {
	head := callee
	if i := strings.LastIndex(head, "."); i >= 0 {
		head = head[:i]
	} else {
		return "", ""
	}
	for _, m := range chainGroupRe.FindAllStringSubmatch(head, -1) {
		chain = joinPrefix(chain, m[1])
	}
	if i := strings.Index(head, "("); i >= 0 {
		head = head[:i]
		if j := strings.LastIndex(head, "."); j >= 0 {
			head = head[:j]
		} else {
			head = ""
		}
	}
	head = strings.TrimPrefix(strings.TrimPrefix(head, "this."), "self.")
	return lastSeg(head), chain
}

// joinPrefix joins two route fragments normalizing slashes; "" stays "".
func joinPrefix(a, b string) string {
	a, b = strings.Trim(strings.TrimSpace(a), "/"), strings.Trim(strings.TrimSpace(b), "/")
	switch {
	case a == "" && b == "":
		return ""
	case a == "":
		return "/" + b
	case b == "":
		return "/" + a
	}
	return "/" + a + "/" + b
}

func newPrefixIndex(d *detector) *prefixIndex {
	x := &prefixIndex{d: d, byPos: map[string]*model.Call{}, vars: map[string][]*varDef{}, files: map[string]bool{}, binds: map[string]map[string]importBind{}}
	for p := range d.in.Sources {
		x.files[p] = true
	}
	calls := d.in.Facts.Calls
	for i := range calls {
		c := &calls[i]
		x.files[c.Path] = true
		if c.Pos > 0 {
			x.byPos[posKey(c.Path, c.Pos)] = c
		}
	}
	for _, im := range d.in.Facts.Imports {
		for _, n := range im.Names {
			name, alias := n, n
			if i := strings.Index(n, " as "); i >= 0 {
				name, alias = n[:i], n[i+4:]
			}
			if x.binds[im.Path] == nil {
				x.binds[im.Path] = map[string]importBind{}
			}
			x.binds[im.Path][alias] = importBind{module: im.Module, name: name}
		}
	}
	// CommonJS destructuring: const { ordersRouter, getOrder: get } = require('./x')
	for p, src := range d.in.Sources {
		if !isJSPath(p) {
			continue
		}
		for _, m := range destructRequireRe.FindAllSubmatch(src, -1) {
			for _, part := range strings.Split(string(m[1]), ",") {
				name, alias, ok := strings.Cut(strings.TrimSpace(part), ":")
				name, alias = strings.TrimSpace(name), strings.TrimSpace(alias)
				if !ok {
					alias = name
				}
				if !identRe.MatchString(name) || !identRe.MatchString(alias) {
					continue
				}
				if x.binds[p] == nil {
					x.binds[p] = map[string]importBind{}
				}
				if _, seen := x.binds[p][alias]; !seen {
					x.binds[p][alias] = importBind{module: string(m[2]), name: name}
				}
			}
		}
	}
	// Variables first: mounts resolve their targets against them.
	for i := range calls {
		c := &calls[i]
		if c.Assign == "" {
			continue
		}
		base, chain := splitChain(c.Callee)
		v := &varDef{call: c, name: c.Assign, parent: base}
		switch {
		case (c.Name == "Group" || c.Name == "MapGroup") && len(c.Args) > 0 && isStringArg(c.Args[0]):
			s, _ := d.res.Arg(c.Args[0], c.Func)
			v.kind, v.own = "group", joinPrefix(chain, s)
		case chain != "":
			v.kind, v.own = "group", chain
		case routerCtorRe.MatchString(c.Name) || c.Callee == "express.Router" || c.Callee == "Router":
			v.kind, v.parent = "router", ""
			switch c.Name {
			case "APIRouter":
				v.own, _ = kwString(d.res, c, "prefix")
			case "Blueprint":
				v.own, _ = kwString(d.res, c, "url_prefix")
			default: // Koa: new Router({ prefix: '/k' })
				if isJSPath(c.Path) && len(c.Args) > 0 && c.Args[0].Kind == "object" {
					if m := koaPrefixRe.FindStringSubmatch(c.Args[0].Value); m != nil {
						v.own = m[1]
					}
				}
			}
		case c.Callee == "require" && len(c.Args) > 0:
			if m, ok := d.res.Arg(c.Args[0], c.Func); ok {
				if p := x.resolveModule(c.Path, m); p != "" {
					v.kind, v.module, v.parent = "module", p, ""
				}
			}
		}
		if v.kind != "" {
			k := c.Path + "|" + c.Assign
			x.vars[k] = append(x.vars[k], v)
		}
	}
	for i := range calls {
		c := &calls[i]
		x.addMounts(c)
	}
	return x
}

func isStringArg(a model.Arg) bool {
	return a.Kind == "string" || a.Kind == "template" || a.Kind == "concat" || a.Kind == "ident"
}

func kwString(r *Resolver, c *model.Call, key string) (string, bool) {
	for _, a := range c.Args {
		if a.Key == key {
			v, ok := r.Arg(a, c.Func)
			return v, ok
		}
	}
	return "", false
}

func (x *prefixIndex) addMounts(c *model.Call) {
	recv, _ := splitChain(c.Callee)
	switch {
	// Express: app.use('/p', [mw...], router)
	case c.Name == "use" && len(c.Args) >= 2 && isJSPath(c.Path) && isStringArg(c.Args[0]):
		p, ok := x.d.res.Arg(c.Args[0], c.Func)
		if !ok || !strings.HasPrefix(p, "/") {
			return
		}
		target := c.Args[len(c.Args)-1]
		for _, a := range c.Args[1:] {
			// Koa: api.use('/items', items.routes(), items.allowedMethods())
			if a.Kind == "call" && strings.HasSuffix(strings.TrimSpace(a.Value), ".routes()") {
				target = model.Arg{Kind: "ident", Value: strings.TrimSuffix(strings.TrimSpace(a.Value), ".routes()")}
				break
			}
		}
		x.addMount(c, recv, p, false, target)
	// Fastify: fastify.register(plugin, { prefix: '/p' }); Hapi:
	// server.register({ plugin, routes: { prefix: '/p' } }) and
	// server.register(plugin, { routes: { prefix: '/p' } }).
	case c.Name == "register" && isJSPath(c.Path) && len(c.Args) >= 1:
		var target *model.Arg
		pre := ""
		for i := range c.Args {
			a := c.Args[i]
			if a.Kind == "object" {
				if m := koaPrefixRe.FindStringSubmatch(a.Value); m != nil {
					pre = m[1]
				}
				if m := hapiPluginRe.FindStringSubmatch(a.Value); m != nil && target == nil {
					target = &model.Arg{Kind: "ident", Value: m[1]}
				}
			} else if target == nil && (a.Kind == "ident" || a.Kind == "call") {
				target = &c.Args[i]
			}
		}
		if target == nil || pre == "" {
			return
		}
		x.addMount(c, recv, pre, false, *target)
	// Ktor: route("/api") { orderRoutes() } with fun Route.orderRoutes().
	case isKotlin(c.Path) && len(c.Args) == 0 && c.Scope != 0 && !routeCallNames[c.Name]:
		if fid := x.d.findFunc(c.Name, c.Path, ""); fid != "" && isKotlin(x.d.funcs[fid].Path) && fid != c.Func {
			x.mounts = append(x.mounts, mount{call: c, tFunc: fid})
		}
	// chi: r.Mount("/p", sub)
	case c.Name == "Mount" && len(c.Args) >= 2 && strings.HasSuffix(c.Path, ".go"):
		p, _ := x.d.res.Arg(c.Args[0], c.Func)
		x.addMount(c, recv, p, false, c.Args[1])
	// FastAPI include_router / Flask register_blueprint
	case mountPrefixArg[c.Name] != nil && len(c.Args) >= 1:
		p, ok := kwString(x.d.res, c, mountPrefixArg[c.Name][0])
		x.addMount(c, recv, p, ok && c.Name == "register_blueprint", c.Args[0])
	// Go: routes.Register(api) where api is a group with a prefix.
	case strings.HasSuffix(c.Path, ".go") && !routeCallNames[c.Name] && c.Name != "Group" && c.Name != "Route":
		for _, a := range c.Args {
			if a.Kind != "ident" || strings.Contains(a.Value, ".") {
				continue
			}
			v := x.lookupVar(c.Path, c.Func, a.Value)
			if v == nil || v.kind != "group" {
				continue
			}
			if fid := x.d.findFunc(c.Name, c.Path, ""); fid != "" && fid != c.Func {
				x.mounts = append(x.mounts, mount{call: c, fromRecv: a.Value, tFunc: fid})
			}
			return
		}
	}
}

func isJSPath(p string) bool {
	switch path.Ext(p) {
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts":
		return true
	}
	return false
}

// addMount resolves the mounted target (a local router, a module or a
// function) and records the mount.
func (x *prefixIndex) addMount(c *model.Call, recv, prefix string, replace bool, target model.Arg) {
	m := mount{call: c, fromRecv: recv, prefix: prefix, replace: replace}
	switch target.Kind {
	case "ident":
		name, attr := target.Value, ""
		if i := strings.Index(name, "."); i >= 0 {
			name, attr = name[:i], lastSeg(name[i+1:])
		}
		if v := x.lookupVar(c.Path, c.Func, name); v != nil {
			if v.kind == "module" {
				m.tPath, m.tVar = v.module, attr
			} else if attr == "" {
				m.tPath, m.tVar = c.Path, name
			}
		} else if b, ok := x.binds[c.Path][name]; ok {
			m.tPath, m.tVar = x.resolveBinding(c.Path, b, attr)
		} else if fid := x.d.findFunc(name, c.Path, ""); fid != "" && attr == "" {
			m.tFunc = fid
		}
	case "call":
		v := target.Value
		if strings.HasPrefix(v, "require(") {
			if mm := quotedRe.FindStringSubmatch(v); mm != nil {
				m.tPath = x.resolveModule(c.Path, mm[1])
			}
		} else if i := strings.Index(v, "("); i > 0 {
			if fid := x.d.findFunc(lastSeg(v[:i]), c.Path, ""); fid != "" {
				m.tFunc = fid
			}
		}
	}
	if m.tPath != "" && m.tVar == "" && c.Name == "register" {
		// A plugin module: its routes hang from the exported function.
		if fid := x.jsExportedFunc(m.tPath); fid != "" {
			m.tPath, m.tFunc = "", fid
		} else {
			m.tPath, m.tFile = "", m.tPath // module.exports = { register(server) {...} }
		}
	}
	if m.tPath == "" && m.tFunc == "" && m.tFile == "" {
		return
	}
	x.mounts = append(x.mounts, m)
}

// resolveBinding maps an imported name to (file, router variable).
func (x *prefixIndex) resolveBinding(from string, b importBind, attr string) (string, string) {
	if isJSPath(from) {
		p := x.resolveModule(from, b.module)
		if p == "" {
			return "", ""
		}
		if b.name == "default" || b.name == "*" {
			return p, attr
		}
		return p, b.name
	}
	if strings.HasSuffix(from, ".py") {
		// from app.routers import invoices  -> app/routers/invoices.py (attr = var)
		// from app.routers.invoices import router -> app/routers/invoices.py (var = router)
		if p := x.resolvePy(from, b.module+"."+b.name); p != "" {
			return p, attr
		}
		if p := x.resolvePy(from, b.module); p != "" {
			return p, b.name
		}
	}
	return "", ""
}

// resolveModule resolves a relative JS/TS module to a repo file.
func (x *prefixIndex) resolveModule(from, mod string) string {
	if !strings.HasPrefix(mod, ".") {
		return ""
	}
	base := path.Join(path.Dir(from), mod)
	for _, ext := range []string{"", ".ts", ".js", ".tsx", ".jsx", ".mjs", ".cjs", "/index.ts", "/index.js"} {
		if x.files[base+ext] {
			return base + ext
		}
	}
	return ""
}

// resolvePy resolves a dotted Python module (absolute or relative) to a file.
func (x *prefixIndex) resolvePy(from, mod string) string {
	rel := strings.TrimLeft(mod, ".")
	dots := len(mod) - len(rel)
	sub := strings.ReplaceAll(rel, ".", "/")
	var cands []string
	if dots > 0 {
		dir := path.Dir(from)
		for i := 1; i < dots; i++ {
			dir = path.Dir(dir)
		}
		cands = append(cands, path.Join(dir, sub)+".py", path.Join(dir, sub, "__init__.py"))
	} else {
		cands = append(cands, sub+".py", sub+"/__init__.py")
	}
	for _, c := range cands {
		if x.files[c] {
			return c
		}
	}
	if dots == 0 { // repos with a src/ layout
		var hits []string
		for f := range x.files {
			for _, c := range cands {
				if strings.HasSuffix(f, "/"+c) {
					hits = append(hits, f)
				}
			}
		}
		sort.Strings(hits)
		if len(hits) > 0 {
			return hits[0]
		}
	}
	return ""
}

// lookupVar finds a router/group variable visible from a function: same
// function first, then module level.
func (x *prefixIndex) lookupVar(p, fn, name string) *varDef {
	if name == "" {
		return nil
	}
	var global *varDef
	for _, v := range x.vars[p+"|"+name] {
		if v.call.Func == fn {
			return v
		}
		if v.call.Func == "" && global == nil {
			global = v
		}
	}
	return global
}

const maxPrefixDepth = 8

// varPrefix is the full prefix of the router held by a variable.
func (x *prefixIndex) varPrefix(p, fn, name string, depth int) string {
	if depth > maxPrefixDepth {
		return ""
	}
	v := x.lookupVar(p, fn, name)
	if v == nil || v.kind == "module" {
		return ""
	}
	for _, m := range x.mounts {
		if m.tPath != p || (m.tVar != "" && m.tVar != name) || (m.tVar == "" && v.kind != "router") {
			continue
		}
		base := joinPrefix(x.mountBase(m, depth+1), m.prefix)
		if m.replace {
			return base
		}
		return joinPrefix(base, v.own)
	}
	if v.parent != "" && v.parent != name {
		return joinPrefix(x.varPrefix(p, v.call.Func, v.parent, depth+1), v.own)
	}
	return v.own
}

// mountBase is the prefix of the router a mount is attached to.
func (x *prefixIndex) mountBase(m mount, depth int) string {
	c := m.call
	return joinPrefix(joinPrefix(x.funcPrefix(c.Func, depth), x.scopePrefix(c.Path, c.Scope, depth)), x.varPrefix(c.Path, c.Func, m.fromRecv, depth))
}

// funcPrefix is the prefix under which a whole function registers routes
// (chi r.Mount("/p", subRouter()), routes.Register(api)).
func (x *prefixIndex) funcPrefix(fn string, depth int) string {
	if fn == "" || depth > maxPrefixDepth {
		return ""
	}
	for _, m := range x.mounts {
		if m.tFunc == fn {
			return joinPrefix(x.mountBase(m, depth+1), m.prefix)
		}
	}
	return ""
}

// scopePrefix composes the chi r.Route("/p", func(r chi.Router) {...})
// closures that enclose a call.
func (x *prefixIndex) scopePrefix(p string, pos, depth int) string {
	if pos == 0 || depth > maxPrefixDepth {
		return ""
	}
	s := x.byPos[posKey(p, pos)]
	if s == nil {
		return ""
	}
	outer := x.scopePrefix(p, s.Scope, depth+1)
	ktor := s.Name == "route" && isKotlin(p) && len(s.Args) == 1
	if (s.Name != "Route" || len(s.Args) < 2) && !ktor || len(s.Args) == 0 || !isStringArg(s.Args[0]) {
		return outer
	}
	own, ok := x.d.res.Arg(s.Args[0], s.Func)
	if !ok && s.Args[0].Kind != "string" {
		return outer // a constant we can't resolve: don't invent a prefix
	}
	base, chain := splitChain(s.Callee)
	if outer == "" {
		outer = x.varPrefix(p, s.Func, base, depth+1)
	}
	return joinPrefix(joinPrefix(outer, chain), own)
}

// filePrefix is the prefix of a plugin module mounted as a whole.
func (x *prefixIndex) filePrefix(p string, depth int) string {
	if depth > maxPrefixDepth {
		return ""
	}
	for _, m := range x.mounts {
		if m.tFile == p {
			return joinPrefix(x.mountBase(m, depth+1), m.prefix)
		}
	}
	return ""
}

// routePrefix is the prefix of a route registered by call c.
func (x *prefixIndex) routePrefix(c model.Call) string {
	base, chain := splitChain(c.Callee)
	pre := x.funcPrefix(c.Func, 0)
	if pre == "" {
		pre = x.filePrefix(c.Path, 0)
	}
	if sp := x.scopePrefix(c.Path, c.Scope, 0); sp != "" {
		return joinPrefix(joinPrefix(pre, sp), chain)
	}
	return joinPrefix(joinPrefix(pre, x.varPrefix(c.Path, c.Func, base, 0)), chain)
}

// decoratorPrefix is the prefix of a route declared with @router.get(...).
func (x *prefixIndex) decoratorPrefix(a model.Annotation) string {
	recv := a.Name
	if i := strings.LastIndex(recv, "."); i >= 0 {
		recv = lastSeg(recv[:i])
	} else {
		return ""
	}
	return x.varPrefix(a.Path, "", recv, 0)
}

// jsHandlerFunc resolves a JS/TS handler through the module it comes from:
// controller.getUser with controller = require('../controllers/user'), or
// getOrder imported/destructured from '../controllers/order'. Several
// modules often export the same name (a controller's getUser and the
// service's getUser), so the name alone picks the wrong one.
func (x *prefixIndex) jsHandlerFunc(c model.Call, a model.Arg) string {
	if a.Kind != "ident" || !isJSPath(c.Path) {
		return ""
	}
	obj, fn, dotted := strings.Cut(a.Value, ".")
	file := ""
	if dotted {
		if strings.Contains(fn, ".") {
			return ""
		}
		if v := x.lookupVar(c.Path, c.Func, obj); v != nil && v.kind == "module" {
			file = v.module
		} else if b, ok := x.binds[c.Path][obj]; ok && (b.name == "default" || b.name == "*") {
			file = x.resolveModule(c.Path, b.module)
		}
	} else if b, ok := x.binds[c.Path][obj]; ok {
		fn, file = b.name, x.resolveModule(c.Path, b.module)
		if fn == "default" {
			fn = obj
		}
	}
	if file == "" {
		return ""
	}
	for _, f := range x.d.byName[strings.ToLower(fn)] {
		if f.Path == file && f.Name == fn {
			return f.ID
		}
	}
	return ""
}

// jsExportedFunc returns the function a JS/TS module exports as a whole
// (module.exports = fn, export default function …).
func (x *prefixIndex) jsExportedFunc(p string) string {
	src := x.d.in.Sources[p]
	if loc := jsExportFuncRe.FindIndex(src); loc != nil {
		line := strings.Count(string(src[:loc[0]]), "\n") + 1
		for _, f := range x.d.in.Facts.Functions {
			if f.Path == p && f.Start == line {
				return f.ID
			}
		}
	}
	if m := jsExportNameRe.FindSubmatch(src); m != nil {
		for _, f := range x.d.byName[strings.ToLower(string(m[1]))] {
			if f.Path == p && f.Name == string(m[1]) {
				return f.ID
			}
		}
	}
	return ""
}

func isKotlin(p string) bool { return strings.HasSuffix(p, ".kt") || strings.HasSuffix(p, ".kts") }
