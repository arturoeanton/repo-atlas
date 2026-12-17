package detect

import (
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Call-registered routes: router.Get("/x", h) in every language, plus the
// framework variants that need more than "verb + path + handler".

var (
	goVerbPatternRe = regexp.MustCompile(`^(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)\s+(?:[^/\s]*)(/.*)$`)
	rePathGroupRe   = regexp.MustCompile(`\(\?P<(\w+)>[^)]*\)`)
	reAnyGroupRe    = regexp.MustCompile(`\([^)]*\)`)
	objMethodRe     = regexp.MustCompile(`\bmethods?\s*:\s*(\[[^\]]*\]|["'` + "`" + `][\w*]+["'` + "`" + `])`)
	objURLRe        = regexp.MustCompile(`\b(?:url|path)\s*:\s*["'` + "`" + `]([^"'` + "`" + `]*)["'` + "`" + `]`)
	objHandlerRe    = regexp.MustCompile(`\bhandler\s*:\s*([A-Za-z_$][\w$.]*)`)
	objSplitRe      = regexp.MustCompile(`\{[^{}]*(?:\{[^{}]*\}[^{}]*)*\}`)
	webFluxPredRe   = regexp.MustCompile(`^(GET|POST|PUT|PATCH|DELETE)\(\s*"([^"]*)"`)
	aiohttpAdd      = map[string]string{"add_get": "GET", "add_post": "POST", "add_put": "PUT", "add_patch": "PATCH", "add_delete": "DELETE", "add_head": "HEAD", "add_route": ""}
	pyVerbMethods   = []string{"get", "post", "put", "patch", "delete", "head", "options"}
)

// routeCall handles a call whose name is a route registration
// (routeCallNames): Go routers, Express/Koa/Fastify, ASP.NET minimal APIs,
// Django path/re_path, Flask add_url_rule, Spring WebFlux builders, aiohttp.
func (d *detector) routeCall(c model.Call, recv string, ev model.Evidence) {
	// jQuery «$.get('/api/x', cb)» runs in the browser: a call to the
	// server (see httpCall), never a route of it.
	if isJSPath(c.Path) && (recv == "$" || recv == "jQuery") {
		return
	}
	if (clientRecv.MatchString(recv) && recv != "http" || (recv == "http" && c.Name != "HandleFunc" && c.Name != "Handle")) && !d.handlerArg(c) && d.handlerOf(c.Args[len(c.Args)-1]) == "" {
		return
	}
	if d.frontend && d.clientOnly(c.Path) && !strings.HasPrefix(c.Name, "Map") {
		return
	}
	isGo := strings.HasSuffix(c.Path, ".go")
	isPy := strings.HasSuffix(c.Path, ".py")
	args := c.Args
	method := ""
	// httprouter / chi: router.Handle("POST", "/x", h), r.Method("GET", "/x", h)
	if isGo && len(args) >= 3 && args[0].Kind == "string" && httpVerbs[strings.ToLower(args[0].Value)] != "" && args[1].Kind == "string" {
		method, args = strings.ToUpper(args[0].Value), args[1:]
	}
	// aiohttp router.add_route("GET", "/x", h)
	if isPy && c.Name == "add_route" && len(args) >= 3 && args[0].Kind == "string" {
		method, args = strings.ToUpper(args[0].Value), args[1:]
	}
	// Python registers a route by call only with a function as handler
	// (aiohttp, Starlette, Bottle). «self.client.get("/api/x", params=p)» of
	// a load test or an SDK is a request, whatever the receiver is called.
	if isPy && aiohttpAdd[c.Name] == "" && c.Name != "add_route" && c.Name != "path" && c.Name != "re_path" && c.Name != "add_url_rule" && recv != "web" {
		isFunc := false
		for _, a := range args[1:] {
			if a.Key == "" && a.Kind == "ident" && len(d.byName[strings.ToLower(lastSeg(a.Value))]) > 0 {
				isFunc = true
			}
		}
		if !isFunc {
			return
		}
	}
	isDjango := c.Name == "path" || c.Name == "re_path"
	if isDjango {
		d.djangoRoute(c, ev)
		return
	}
	if c.Name == "add_url_rule" {
		d.flaskURLRule(c, ev)
		return
	}
	last := args[len(args)-1]
	for i := len(args) - 1; i > 0 && last.Key != "" && last.Key != "endpoint"; i-- {
		last = args[i-1] // keyword options after the handler (methods=[...], name=...)
	}
	handler := d.handlerOf(last)
	handlerFunc := ""
	if isGo {
		handlerFunc = d.goHandlerFunc(c, last)
	} else {
		handlerFunc = d.px.jsHandlerFunc(c, last)
	}
	conf := ""
	var paths []string
	p, ok := d.res.Arg(args[0], c.Func)
	switch {
	case args[0].Kind == "string" && ok,
		!isGo && (args[0].Kind == "template" || args[0].Kind == "concat" || args[0].Kind == "ident") && ok && strings.HasPrefix(p, "/"):
		paths = []string{p}
	case isGo && (args[0].Kind == "ident" || args[0].Kind == "concat") && (handler != "" || d.handlerArg(c)):
		if ok && strings.HasPrefix(p, "/") {
			paths = []string{p}
		} else if dyn := d.goDynamicPaths(c, args[0]); len(dyn) > 0 {
			paths, conf = dyn, model.ConfMedium
		}
	}
	if len(paths) == 0 {
		return
	}
	methods := []string{}
	if method != "" {
		methods = append(methods, method)
	} else if m := verbFromName(c.Name); m != "" {
		methods = append(methods, m)
	} else if m := httpVerbs[strings.ToLower(c.Name)]; m != "" {
		methods = append(methods, m)
	} else if m := aiohttpAdd[c.Name]; m != "" {
		methods = append(methods, m)
	} else if c.Name == "del" && !isGo && !isPy { // Koa router.del
		methods = append(methods, "DELETE")
	}
	if c.Name == "add_api_route" {
		if ms := pyMethodsKw(c.Args); len(ms) > 0 {
			methods = ms
		}
	}
	fw := d.callFramework(c, recv)
	if c.Name == "HandleFunc" || c.Name == "Handle" {
		if gm := d.gorillaMethods(c); len(gm) > 0 {
			methods = gm
		}
	}
	if len(methods) == 0 {
		methods = []string{"ANY"}
	}
	var prefixes []string
	if isGo {
		if ps, ok := d.px.goRoutePrefixes(c); ok {
			prefixes = ps
		}
	}
	if prefixes == nil {
		prefixes = []string{d.px.routePrefix(c)}
	}
	for _, raw := range paths {
		ms, pp := methods, raw
		if isGo && (c.Name == "HandleFunc" || c.Name == "Handle") {
			if !strings.HasPrefix(pp, "/") && !goVerbPatternRe.MatchString(pp) {
				continue
			}
			if m := goVerbPatternRe.FindStringSubmatch(pp); m != nil { // Go 1.22 "POST /x"
				ms, pp = []string{m[1]}, m[2]
			}
		} else if pp == "" && isGo {
			// gin/echo/fiber: g.GET("", h) is the group's own path.
		} else if !strings.HasPrefix(pp, "/") {
			continue
		}
		for _, pre := range prefixes {
			hf := handlerFunc
			if site := d.px.siteOf[c.Path+"|"+pre]; isGo && site != nil {
				if x := d.goHandlerAtSite(c, last, site); x != "" {
					hf = x
				}
			}
			for _, m := range ms {
				d.addEntry(model.Entry{Kind: model.EntryHTTP, Method: m, Route: DisplayRoute(joinPrefix(pre, pp)), Handler: handler, HandlerFunc: hf, Framework: fw, Confidence: conf, Evidence: ev})
			}
		}
	}
}

// callFramework labels a call-registered route.
func (d *detector) callFramework(c model.Call, recv string) string {
	ext := strings.ToLower(filepath.Ext(c.Path))
	switch {
	case strings.HasPrefix(c.Name, "Map"):
		return "ASP.NET minimal API"
	case ext == ".go":
		if fw := d.goFramework(c.Path); fw != "" {
			return fw
		}
		if c.Name == "HandleFunc" || c.Name == "Handle" {
			return "net/http"
		}
		return "Go"
	case ext == ".java" || ext == ".kt":
		return "Spring WebFlux"
	case ext == ".py":
		if aiohttpAdd[c.Name] != "" || aiohttpAdd[c.Name] == "" && c.Name == "add_route" || recv == "web" {
			return "aiohttp"
		}
		return "Python"
	}
	return d.jsFramework(c.Path)
}

// jsFramework names the Node server framework a file imports.
func (d *detector) jsFramework(p string) string {
	mods := map[string]bool{}
	for _, im := range d.in.Facts.Imports {
		if im.Path == p {
			mods[strings.ToLower(im.Module)] = true
		}
	}
	for _, m := range serverRequireAll.FindAllStringSubmatch(string(d.in.Sources[p]), -1) {
		mods[strings.ToLower(m[1])] = true
	}
	switch {
	case mods["fastify"]:
		return "Fastify"
	case mods["koa"] || mods["@koa/router"] || mods["koa-router"]:
		return "Koa"
	case mods["@hapi/hapi"] || mods["hapi"]:
		return "Hapi"
	case mods["hono"]:
		return "Hono"
	case mods["restify"]:
		return "Restify"
	}
	return "Express"
}

var serverRequireAll = regexp.MustCompile(`require\(\s*['"]([@\w/.-]+)['"]\s*\)`)

// routeObjects handles Fastify fastify.route({method, url, handler}) and Hapi
// server.route({method, path, handler}) (or a list of them).
func (d *detector) routeObjects(c model.Call, ev model.Evidence) bool {
	if c.Name != "route" || len(c.Args) == 0 || !isJSPath(c.Path) {
		return false
	}
	text, objPath := c.Args[0].Value, c.Path
	switch c.Args[0].Kind {
	case "object", "list":
	case "ident":
		// server.route(bookRoutes) with bookRoutes = require('./routes/books')
		// exporting the array of route objects.
		v := d.px.lookupVar(c.Path, c.Func, c.Args[0].Value)
		if v == nil || v.kind != "module" {
			return false
		}
		m := moduleExportsListRe.FindSubmatchIndex(d.in.Sources[v.module])
		if m == nil {
			return false
		}
		text, objPath = jsUncomment(string(d.in.Sources[v.module][m[2]:])), v.module
	default:
		return false
	}
	if d.frontend && d.clientOnly(c.Path) {
		return true
	}
	fw := d.jsFramework(c.Path)
	for _, obj := range objSplitRe.FindAllString(text, -1) {
		mu := objURLRe.FindStringSubmatch(obj)
		mm := objMethodRe.FindStringSubmatch(obj)
		if mu == nil || mm == nil || !strings.HasPrefix(mu[1], "/") {
			continue
		}
		handler, hf := "", ""
		if mh := objHandlerRe.FindStringSubmatch(obj); mh != nil && mh[1] != "async" && mh[1] != "function" {
			handler = lastSeg(mh[1])
			hf = d.px.jsHandlerFunc(model.Call{Path: objPath}, model.Arg{Kind: "ident", Value: mh[1]})
		}
		var methods []string
		for _, q := range quotedAllRe.FindAllStringSubmatch(mm[1], -1) {
			m := strings.ToUpper(q[1])
			if m == "*" {
				m = "ANY"
			}
			methods = append(methods, m)
		}
		pre := d.px.routePrefix(c)
		for _, m := range methods {
			d.addEntry(model.Entry{Kind: model.EntryHTTP, Method: m, Route: DisplayRoute(joinPrefix(pre, mu[1])), Handler: handler, HandlerFunc: hf, Framework: fw, Evidence: ev})
		}
	}
	return true
}

var moduleExportsListRe = regexp.MustCompile(`(?:module\.exports|export\s+default)\s*=?\s*(\[)`)

// jsUncomment blanks // line comments (commented-out route objects).
func jsUncomment(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if t := strings.TrimSpace(l); strings.HasPrefix(t, "//") {
			lines[i] = ""
		}
	}
	return strings.Join(lines, "\n")
}

var quotedAllRe = regexp.MustCompile(`["'` + "`" + `]([^"'` + "`" + `]+)["'` + "`" + `]`)

// webFluxRoute handles RouterFunctions.route(GET("/x"), h::list) and
// .andRoute(POST("/x"), h::create).
func (d *detector) webFluxRoute(c model.Call, ev model.Evidence) bool {
	if (c.Name != "route" && c.Name != "andRoute") || len(c.Args) < 2 || c.Args[0].Kind != "call" || !strings.HasSuffix(c.Path, ".java") {
		return false
	}
	m := webFluxPredRe.FindStringSubmatch(strings.TrimSpace(c.Args[0].Value))
	if m == nil {
		return false
	}
	d.addEntry(model.Entry{Kind: model.EntryHTTP, Method: m[1], Route: DisplayRoute(m[2]), Handler: d.handlerOf(c.Args[1]), Framework: "Spring WebFlux", Evidence: ev})
	return true
}

// ---- Python ----

// classVerbMethods lists the HTTP verb methods defined by a class-based view
// (Flask MethodView, flask_restful Resource, Django View/APIView).
func (d *detector) classVerbMethods(class string) []model.Function {
	var out []model.Function
	for _, v := range pyVerbMethods {
		for _, f := range d.byName[v] {
			if f.Class == class && !f.Test {
				out = append(out, f)
			}
		}
	}
	return out
}

// classViewEntries adds one entry per verb method of a class-based view, or
// an ANY entry when the class isn't in the repo.
func (d *detector) classViewEntries(class, route, fw string, ev model.Evidence, methods []string) {
	fns := d.classVerbMethods(class)
	if len(fns) == 0 {
		if len(methods) == 0 {
			methods = d.drfGenericMethods(class)
		}
		if len(methods) == 0 {
			methods = []string{"ANY"}
		}
		for _, m := range methods {
			d.addEntry(model.Entry{Kind: model.EntryHTTP, Method: m, Route: DisplayRoute(route), Handler: class, Framework: fw, Evidence: ev})
		}
		return
	}
	for _, f := range fns {
		d.addEntry(model.Entry{Kind: model.EntryHTTP, Method: strings.ToUpper(f.Name), Route: DisplayRoute(route), Handler: class + "." + f.Name, HandlerFunc: f.ID, Framework: fw, Evidence: ev})
	}
}

// drfGenerics: the verbs of DRF generic views (by base class).
var drfGenerics = map[string][]string{
	"ListAPIView": {"GET"}, "CreateAPIView": {"POST"}, "RetrieveAPIView": {"GET"}, "DestroyAPIView": {"DELETE"},
	"UpdateAPIView": {"PUT", "PATCH"}, "ListCreateAPIView": {"GET", "POST"}, "RetrieveUpdateAPIView": {"GET", "PUT", "PATCH"},
	"RetrieveDestroyAPIView": {"GET", "DELETE"}, "RetrieveUpdateDestroyAPIView": {"GET", "PUT", "PATCH", "DELETE"},
	"ListView": {"GET"}, "DetailView": {"GET"}, "TemplateView": {"GET"}, "RedirectView": {"GET"},
}

func (d *detector) drfGenericMethods(class string) []string {
	for _, c := range d.classesNamed(class) {
		for _, b := range c.Bases {
			if ms, ok := drfGenerics[lastSeg(b)]; ok {
				return ms
			}
		}
	}
	return nil
}

var asViewRe = regexp.MustCompile(`([A-Za-z_]\w*)\.as_view\s*\(`)

// pyMethodsKw reads methods=["GET", "POST"].
func pyMethodsKw(args []model.Arg) []string {
	var out []string
	for _, a := range args {
		if a.Key == "methods" {
			for _, q := range quotedAllRe.FindAllStringSubmatch(a.Value, -1) {
				out = append(out, strings.ToUpper(q[1]))
			}
		}
	}
	return out
}

// flaskURLRule handles app.add_url_rule("/x", view_func=V.as_view("v")) and
// add_url_rule("/x", "name", fn, methods=[...]).
func (d *detector) flaskURLRule(c model.Call, ev model.Evidence) {
	if !strings.HasSuffix(c.Path, ".py") || len(c.Args) == 0 || c.Args[0].Kind != "string" {
		return
	}
	rule, _ := d.res.Arg(c.Args[0], c.Func)
	var view *model.Arg
	pos := 0
	for i := range c.Args {
		a := &c.Args[i]
		if a.Key == "view_func" {
			view = a
		}
		if a.Key == "" {
			pos++
			if pos == 3 && view == nil {
				view = a
			}
		}
	}
	if view == nil {
		return
	}
	rule = joinPrefix(d.px.routePrefix(c), rule)
	methods := pyMethodsKw(c.Args)
	if m := asViewRe.FindStringSubmatch(view.Value); m != nil {
		d.classViewEntries(m[1], rule, "Flask", ev, methods)
		return
	}
	if len(methods) == 0 {
		methods = []string{"GET"}
	}
	for _, m := range methods {
		d.addEntry(model.Entry{Kind: model.EntryHTTP, Method: m, Route: DisplayRoute(rule), Handler: d.handlerOf(*view), Framework: "Flask", Evidence: ev})
	}
}

// flaskRestful handles api.add_resource(UserResource, "/users", "/users/<id>").
func (d *detector) flaskRestful(c model.Call, ev model.Evidence) bool {
	if c.Name != "add_resource" || !strings.HasSuffix(c.Path, ".py") || len(c.Args) < 2 || c.Args[0].Kind != "ident" {
		return false
	}
	class := lastSeg(c.Args[0].Value)
	for _, a := range c.Args[1:] {
		if a.Kind == "string" && a.Key == "" && strings.HasPrefix(a.Value, "/") {
			d.classViewEntries(class, a.Value, "Flask-RESTful", ev, nil)
		}
	}
	return true
}

// djangoRe converts a re_path regex to a route: ^items/(?P<pk>\d+)/$ -> items/{pk}/
func djangoRe(p string) string {
	p = strings.TrimSuffix(strings.TrimPrefix(p, "^"), "$")
	p = rePathGroupRe.ReplaceAllString(p, "{$1}")
	p = reAnyGroupRe.ReplaceAllString(p, "{}")
	return strings.NewReplacer(`\.`, ".", `\-`, "-", `\/`, "/", "?", "").Replace(p)
}

// djangoRoute handles path()/re_path() in urls.py: include() prefixes,
// class-based views (one entry per verb method) and function views (ANY).
func (d *detector) djangoRoute(c model.Call, ev model.Evidence) {
	if filepath.Base(c.Path) != "urls.py" || len(c.Args) < 2 || c.Args[0].Kind != "string" {
		return
	}
	p, _ := d.res.Arg(c.Args[0], c.Func)
	if c.Name == "re_path" {
		p = djangoRe(p)
	}
	view := c.Args[1]
	if view.Kind == "call" && strings.HasPrefix(strings.TrimSpace(view.Value), "include(") {
		return // a prefix, not a route
	}
	for _, pre := range d.djangoPrefixes(c.Path, 0) {
		route := joinPrefix(pre, p)
		if route == "" {
			route = "/"
		}
		if m := asViewRe.FindStringSubmatch(view.Value); m != nil {
			d.classViewEntries(m[1], route, "Django", ev, nil)
			continue
		}
		handler := d.handlerOf(view)
		hf := d.findFunc(handler, c.Path, "")
		methods := d.djangoViewMethods(hf)
		if len(methods) == 0 {
			methods = []string{"ANY"}
		}
		for _, m := range methods {
			d.addEntry(model.Entry{Kind: model.EntryHTTP, Method: m, Route: DisplayRoute(route), Handler: handler, HandlerFunc: hf, Framework: "Django", Evidence: ev})
		}
	}
}

var includeModRe = regexp.MustCompile(`^include\(\s*(?:\(\s*)?["']([\w.]+)["']`)
var includeVarRe = regexp.MustCompile(`^include\(\s*([A-Za-z_]\w*)\.urls\b`)

// djangoPrefixes returns the prefixes under which a urls.py module is
// included (path("api/", include("shop.urls"))). A module included nowhere is
// the root ("").
func (d *detector) djangoPrefixes(file string, depth int) []string {
	if depth > maxPrefixDepth {
		return []string{""}
	}
	var out []string
	for _, c := range d.in.Facts.Calls {
		if (c.Name != "path" && c.Name != "re_path") || len(c.Args) < 2 || c.Args[1].Kind != "call" || filepath.Base(c.Path) != "urls.py" {
			continue
		}
		m := includeModRe.FindStringSubmatch(strings.TrimSpace(c.Args[1].Value))
		if m == nil || d.px.resolvePy(c.Path, m[1]) != file {
			continue
		}
		p, _ := d.res.Arg(c.Args[0], c.Func)
		if c.Name == "re_path" {
			p = djangoRe(p)
		}
		for _, pre := range d.djangoPrefixes(c.Path, depth+1) {
			out = addUnique(out, joinPrefix(pre, p))
		}
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

// djangoRouterPrefixes returns the prefixes of a DRF router variable included
// with path("api/", include(router.urls)) in the same file.
func (d *detector) djangoRouterPrefixes(file, router string) []string {
	var out []string
	for _, c := range d.in.Facts.Calls {
		if c.Path != file || (c.Name != "path" && c.Name != "re_path") || len(c.Args) < 2 || c.Args[1].Kind != "call" {
			continue
		}
		m := includeVarRe.FindStringSubmatch(strings.TrimSpace(c.Args[1].Value))
		if m == nil || m[1] != router {
			continue
		}
		p, _ := d.res.Arg(c.Args[0], c.Func)
		if c.Name == "re_path" {
			p = djangoRe(p)
		}
		for _, pre := range d.djangoPrefixes(file, 0) {
			out = addUnique(out, joinPrefix(pre, p))
		}
	}
	if len(out) == 0 {
		return d.djangoPrefixes(file, 0)
	}
	return out
}

// drfActions maps DRF viewset bases and mixins to the actions they provide.
var drfActions = map[string][]string{
	"ModelViewSet":         {"list", "create", "retrieve", "update", "partial_update", "destroy"},
	"ReadOnlyModelViewSet": {"list", "retrieve"},
	"ListModelMixin":       {"list"},
	"CreateModelMixin":     {"create"},
	"RetrieveModelMixin":   {"retrieve"},
	"UpdateModelMixin":     {"update", "partial_update"},
	"DestroyModelMixin":    {"destroy"},
}

var drfVerb = map[string]struct {
	method string
	detail bool
}{
	"list": {"GET", false}, "create": {"POST", false}, "retrieve": {"GET", true},
	"update": {"PUT", true}, "partial_update": {"PATCH", true}, "destroy": {"DELETE", true},
}

// drfRegister handles router.register(r"accounts", AccountViewSet): one entry
// per CRUD action the viewset provides plus its @action methods.
func (d *detector) drfRegister(c model.Call, recv string, ev model.Evidence) bool {
	if c.Name != "register" || !strings.HasSuffix(c.Path, ".py") || len(c.Args) < 2 || c.Args[0].Kind != "string" || c.Args[1].Kind != "ident" {
		return false
	}
	isRouter := false
	for _, x := range d.in.Facts.Calls {
		if x.Path == c.Path && x.Assign == recv && strings.HasSuffix(x.Name, "Router") {
			isRouter = true
		}
	}
	if !isRouter {
		return false
	}
	prefix, _ := d.res.Arg(c.Args[0], c.Func)
	prefix = strings.Trim(strings.TrimSuffix(strings.TrimPrefix(prefix, "^"), "$"), "/")
	class := lastSeg(c.Args[1].Value)
	acts := map[string]bool{}
	var bases []string
	for _, cl := range d.in.Facts.Classes {
		if cl.Name == class {
			bases = append(bases, cl.Bases...)
		}
	}
	for _, b := range bases {
		for _, a := range drfActions[lastSeg(b)] {
			acts[a] = true
		}
	}
	fnOf := map[string]model.Function{}
	for _, f := range d.in.Facts.Functions {
		if f.Class == class && !f.Test {
			fnOf[f.Name] = f
			if _, ok := drfVerb[f.Name]; ok {
				acts[f.Name] = true
			}
		}
	}
	names := make([]string, 0, len(acts))
	for a := range acts {
		names = append(names, a)
	}
	sort.Strings(names)
	for _, pre := range d.djangoRouterPrefixes(c.Path, recv) {
		base := joinPrefix(pre, prefix)
		for _, a := range names {
			v := drfVerb[a]
			route := base
			if v.detail {
				route = joinPrefix(base, "{pk}")
			}
			e := model.Entry{Kind: model.EntryHTTP, Method: v.method, Route: DisplayRoute(route), Handler: class + "." + a, Framework: "Django REST framework", Evidence: ev}
			if f, ok := fnOf[a]; ok {
				e.HandlerFunc = f.ID
			}
			d.addEntry(e)
		}
		// @action(detail=True, methods=["post"], url_path="x")
		for _, an := range d.in.Facts.Annotations {
			if an.TargetKind != "function" || lastSeg(an.Name) != "action" || an.Class != class {
				continue
			}
			detail, sub := false, an.Target
			methods := []string{"GET"}
			for _, x := range an.Args {
				switch x.Key {
				case "detail":
					detail = x.Value == "True"
				case "url_path":
					sub = strings.Trim(x.Value, `"'`)
				case "methods":
					methods = methods[:0]
					for _, q := range quotedAllRe.FindAllStringSubmatch(x.Value, -1) {
						methods = append(methods, strings.ToUpper(q[1]))
					}
				}
			}
			route := base
			if detail {
				route = joinPrefix(route, "{pk}")
			}
			route = joinPrefix(route, sub)
			for _, m := range methods {
				d.addEntry(model.Entry{Kind: model.EntryHTTP, Method: m, Route: DisplayRoute(route), Handler: class + "." + an.Target, HandlerFunc: an.TargetFunc, Framework: "Django REST framework", Evidence: d.ev(an.Path, an.Line)})
			}
		}
	}
	return true
}

var jsRouteChainRe = regexp.MustCompile(`^(.*?)\.route\(\s*['"` + "`" + `]([^'"` + "`" + `]+)['"` + "`" + `]\s*\)`)

// jsRouteChain handles Express router.route('/x').get(h).put(h2): one entry
// per chained verb, under the router's prefix.
func (d *detector) jsRouteChain(c model.Call, ev model.Evidence) bool {
	if !isJSPath(c.Path) || len(c.Args) == 0 || c.New {
		return false
	}
	verb := httpVerbs[strings.ToLower(c.Name)]
	if c.Name == "all" {
		verb = "ANY"
	}
	m := jsRouteChainRe.FindStringSubmatch(c.Callee)
	if verb == "" || m == nil || !strings.HasPrefix(m[2], "/") {
		return false
	}
	if d.frontend && d.clientOnly(c.Path) {
		return true
	}
	last := c.Args[len(c.Args)-1]
	base := lastSeg(strings.TrimPrefix(m[1], "this."))
	pre := joinPrefix(d.px.funcPrefix(c.Func, 0), d.px.varPrefix(c.Path, c.Func, base, 0))
	d.addEntry(model.Entry{Kind: model.EntryHTTP, Method: verb, Route: DisplayRoute(joinPrefix(pre, m[2])), Handler: d.handlerOf(last),
		HandlerFunc: d.px.jsHandlerFunc(c, last), Framework: d.jsFramework(c.Path), Evidence: ev})
	return true
}

// djangoViewMethods reads @require_http_methods(["GET"]), @require_GET,
// @require_POST, @require_safe and DRF @api_view(["GET", "POST"]) on a
// function view.
func (d *detector) djangoViewMethods(fid string) []string {
	if fid == "" {
		return nil
	}
	for _, a := range d.funcAnnotations(fid) {
		switch n := lastSeg(a.Name); n {
		case "require_http_methods", "api_view":
			var out []string
			for _, x := range a.Args {
				for _, q := range quotedAllRe.FindAllStringSubmatch(x.Value, -1) {
					out = append(out, strings.ToUpper(q[1]))
				}
				if x.Kind == "string" {
					out = append(out, strings.ToUpper(x.Value))
				}
			}
			if len(out) == 0 && n == "api_view" {
				out = []string{"GET"}
			}
			return out
		case "require_GET", "require_safe":
			return []string{"GET"}
		case "require_POST":
			return []string{"POST"}
		}
	}
	return nil
}

// ktorRoute handles the Ktor routing DSL: get { }, get("{id}") { }, post { }
// inside route("/x") { } blocks and Route extension functions.
func (d *detector) ktorRoute(c model.Call, ev model.Evidence) bool {
	if !isKotlin(c.Path) || len(c.Args) > 1 {
		return false
	}
	verb := httpVerbs[c.Name]
	if verb == "" || c.Callee != c.Name || !d.importsPrefix(c.Path, "io.ktor") {
		return false
	}
	p := ""
	if len(c.Args) == 1 {
		v, ok := d.res.Arg(c.Args[0], c.Func)
		if !ok || c.Args[0].Kind != "string" && c.Args[0].Kind != "ident" {
			return false
		}
		p = v
	}
	if c.Scope == 0 && p == "" {
		return false
	}
	pre := joinPrefix(d.px.funcPrefix(c.Func, 0), d.px.scopePrefix(c.Path, c.Scope, 0))
	route := joinPrefix(pre, p)
	if route == "" {
		route = "/"
	}
	d.addEntry(model.Entry{Kind: model.EntryHTTP, Method: verb, Route: DisplayRoute(route), Framework: "Ktor", Evidence: ev})
	return true
}

// importsPrefix reports whether a file imports a module starting with pre.
func (d *detector) importsPrefix(p, pre string) bool {
	for _, im := range d.in.Facts.Imports {
		if im.Path == p && strings.HasPrefix(im.Module, pre) {
			return true
		}
	}
	return false
}
