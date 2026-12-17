package inspect

import (
	"fmt"
	"github.com/arturoeanton/repo-atlas/internal/analysis/gotypes"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// ---- auth and attack surface ----

var (
	authWordRe    = regexp.MustCompile(`(?i)auth|jwt|bearer|token|guard|login_required|passport|api_?key|session|protect|require_?user|ensure_?logged|verify_?user|current_?user|permission|roles?\b|secured|oauth|oidc`)
	authAnnRe     = regexp.MustCompile(`^(?:Authorize|PreAuthorize|PostAuthorize|Secured|RolesAllowed|UseGuards|login_required|jwt_required|token_required|requires_auth|auth_required|permission_required|permission_classes|Roles|Auth|Authenticated|RequireAuth|verify_jwt_in_request|fresh_jwt_required|requires_scope)$|(?i)auth|guard`)
	anonAnnRe     = regexp.MustCompile(`^(?:AllowAnonymous|PermitAll|Public|SkipAuth|NoAuth|public_route)$`)
	globalAuthRe  = regexp.MustCompile(`FallbackPolicy|anyRequest\(\)\.authenticated\(\)|APP_GUARD|useGlobalGuards\(|MapControllers\(\)\.RequireAuthorization\(|\bFastAPI\([^)]*dependencies\s*=\s*\[\s*Depends\(\s*\w*(?:auth|user|token|verify)\w*|DEFAULT_PERMISSION_CLASSES[^\n]*IsAuthenticated|(?:ListenAndServe\w*\(|\bHandler\s*:\s*)[^\n]*(?i:auth|jwt|requireLogin|session)\w*[.(]`)
	permitAllRe   = regexp.MustCompile(`requestMatchers\(([^)]*)\)\.permitAll\(\)|antMatchers\(([^)]*)\)\.permitAll\(\)`)
	exemptPrefRe  = regexp.MustCompile(`HasPrefix\(\s*\w+\.URL\.Path\s*,\s*"([^"]+)"\s*\)|\.startsWith\(\s*['"]([^'"]+)['"]\s*\)|\.startswith\(\s*["']([^"']+)["']\s*\)`)
	dependsAuthRe = regexp.MustCompile(`(?i)Depends\(\s*\w*(?:auth|user|token|verify|current|jwt|api_?key|security)\w*`)
	pyRouterDepRe = regexp.MustCompile(`(?m)^\s*(\w+)\s*=\s*APIRouter\([^)]*dependencies\s*=\s*\[[^\]]*Depends\(\s*\w*(?i:auth|user|token|verify|current|jwt|api_?key|security)`)
	pyIncludeRe   = regexp.MustCompile(`include_router\(\s*([\w.]+)[^)\n]*dependencies\s*=\s*\[[^\]]*Depends\(\s*\w*(?i:auth|user|token|verify|current|jwt|api_?key|security)`)
	pyDecoVarRe   = regexp.MustCompile(`^\s*@(\w+)\.`)
	skipRouteRe   = regexp.MustCompile(`(?i)(?:^|/)(?:health\w*|ready\w*|readiness|live\w*|liveness|metrics|ping|status|version|login|logout|signin|signup|sign-in|sign-up|register|callback|oauth\w*|auth|favicon\.ico|swagger\w*|docs|openapi\w*|robots\.txt|\.well-known)(?:/|$)`)
	mutatingRe    = regexp.MustCompile(`^(?:POST|PUT|PATCH|DELETE|ANY)$`)
	grpcAuthRe    = regexp.MustCompile(`(?i)(?:UnaryInterceptor|StreamInterceptor|ChainUnaryInterceptor|Interceptors\.Add|ServerInterceptor|intercept\w*)[^\n]*(?:auth|jwt|token)`)
	// strongAuthRe is evidence inside a middleware body that it authenticates.
	strongAuthRe = regexp.MustCompile(`Authorization|Bearer|StatusUnauthorized|Unauthorized|\b401\b|jwt\.Parse|VerifyToken|ValidateToken|verifyToken|validateToken`)
	routeCallRe  = regexp.MustCompile(`(?i)^(?:get|post|put|patch|delete|head|options|any|all|handle|handlefunc|method|match|add)$`)
	jsUsePrefRe  = regexp.MustCompile(`\.use\(\s*['"](/[^'"]*)['"]`)
)

// authSignal is evidence that some routes require authentication.
type authSignal struct {
	text      string
	lang      string
	exempt    []string // route prefixes the middleware lets through
	netHTTP   bool     // applies to net/http ServeMux routes too
	fileOnly  string   // path when the signal applies to one file only
	afterLine int      // with fileOnly or same file: only routes registered after this line (Express)
	prefix    string   // only routes under this prefix (app.use('/admin', auth, …))
	recv      string   // only routes registered on this (field) receiver, e.g. s.router
	pyVar     string   // FastAPI: only routes of this APIRouter variable …
	pyFile    string   // … defined in this file ("" = any file whose base matches pyModule)
	pyModule  string
	useFile   string // file of the Express use (with afterLine)
	framework string // only entries of this framework (Fiber prefix groups)
}

// argsAuth tells whether call arguments install authentication: by name
// (Authenticate(a), requireUIAuth()) or, for a plain reference, by the body
// of the function it names. It returns the evidence text.
func (c *repoCtx) argsAuth(args []model.Arg) (string, bool) {
	for _, a := range args {
		if a.Kind == "string" || a.Kind == "template" {
			continue
		}
		v := stripStrings(a.Value)
		name := v
		if i := strings.IndexByte(name, '('); i >= 0 {
			name = name[:i]
		}
		if i := strings.LastIndex(name, "."); i >= 0 {
			name = name[i+1:]
		}
		body := ""
		for _, fn := range c.byName[strings.TrimSpace(name)] {
			if f := c.byPath[fn.Path]; f != nil {
				body += " " + f.span(fn.Start, fn.End)
			}
		}
		if authWordRe.MatchString(v) || strongAuthRe.MatchString(body) {
			return v + body, true
		}
	}
	return "", false
}

func receiverOf(callee string) string {
	if i := strings.LastIndex(callee, "."); i >= 0 {
		return callee[:i]
	}
	return ""
}

func (c *repoCtx) authSignals() []authSignal {
	var out []authSignal
	for _, cl := range c.r.Facts.Calls {
		if cl.Name != "Use" && cl.Name != "use" && cl.Name != "UseMiddleware" && cl.Name != "add_middleware" && cl.Name != "before_request" {
			continue
		}
		f := c.byPath[cl.Path]
		if f == nil {
			continue
		}
		txt := f.codeLine(cl.Line)
		ev, ok := c.argsAuth(cl.Args)
		if !ok && !authWordRe.MatchString(stripStrings(txt)) {
			continue
		}
		s := authSignal{text: txt + " " + ev, lang: f.Lang}
		for _, m := range exemptPrefRe.FindAllStringSubmatch(ev, -1) {
			for _, g := range m[1:] {
				if g != "" {
					s.exempt = append(s.exempt, g)
				}
			}
		}
		recv := receiverOf(cl.Callee)
		switch f.Lang {
		case langGo:
			// A Use on a plain variable is resolved through the router
			// context of each route (routerAuth); only a field receiver
			// (s.router.Use) is matched by its text across files.
			if !strings.Contains(recv, ".") {
				continue
			}
			s.recv = recv
		case langJS:
			if m := jsUsePrefRe.FindStringSubmatch(txt); m != nil {
				s.prefix = m[1]
			}
			// Express app.use only protects routes registered after it in the
			// same file (and routers mounted later); router.use is file-scoped.
			if !strings.Contains(txt, "app.use") {
				s.fileOnly = f.Path
			}
			s.afterLine, s.useFile = cl.Line, f.Path
		}
		out = append(out, s)
	}
	out = append(out, c.fiberGroupSignals()...)
	for _, f := range c.files {
		if f.Lang == langConf {
			continue
		}
		if !f.mentions("fallbackpolicy", "authenticated", "app_guard", "globalguards", "requireauthorization", "dependencies", "permission_classes", "listenandserve", "handler") {
			continue
		}
		if m := globalAuthRe.FindString(f.Code); m != "" {
			out = append(out, authSignal{text: m + " " + f.Code[:min(len(f.Code), 4000)], lang: f.Lang, netHTTP: true})
		}
		if f.Lang == langPy {
			for _, m := range pyRouterDepRe.FindAllStringSubmatch(f.Code, -1) {
				out = append(out, authSignal{text: m[0], lang: langPy, pyVar: m[1], pyFile: f.Path})
			}
			for _, m := range pyIncludeRe.FindAllStringSubmatch(f.Code, -1) {
				ref := m[1]
				s := authSignal{text: m[0], lang: langPy, pyVar: ref}
				if i := strings.LastIndex(ref, "."); i >= 0 {
					s.pyModule, s.pyVar = ref[:i], ref[i+1:]
					if j := strings.LastIndex(s.pyModule, "."); j >= 0 {
						s.pyModule = s.pyModule[j+1:]
					}
				} else {
					s.pyFile = f.Path
				}
				out = append(out, s)
			}
		}
	}
	return out
}

// authKind names the mechanism a piece of text speaks of; when it names
// none, the one the repo as a whole uses (repoAuthKind, computed once).
func authKind(text, fallback string) string {
	t := strings.ToLower(text)
	switch {
	case strings.Contains(t, "apikey") || strings.Contains(t, "api_key") || strings.Contains(t, "api-key") || strings.Contains(t, "x-api-key"):
		return "api-key"
	case strings.Contains(t, "jwt") || strings.Contains(t, "bearer"):
		return "jwt"
	case strings.Contains(t, "oauth") || strings.Contains(t, "oidc") || strings.Contains(t, "openid"):
		return "oauth"
	case strings.Contains(t, "session") || strings.Contains(t, "cookie") || strings.Contains(t, "login_required"):
		return "session"
	}
	return fallback
}

// repoAuthKind is the mechanism the repo's auth code speaks of.
func repoAuthKind(repoText string) string {
	rt := strings.ToLower(repoText)
	switch {
	case strings.Contains(rt, "jwt") || strings.Contains(rt, "bearer"):
		return "jwt"
	case strings.Contains(rt, "oauth") || strings.Contains(rt, "openid"):
		return "oauth"
	case strings.Contains(rt, "apikey") || strings.Contains(rt, "api_key") || strings.Contains(rt, "x-api-key"):
		return "api-key"
	}
	return "session"
}

// regCall is the route registration call of an entry (same file and line).
func (c *repoCtx) regCall(e model.Entry) (model.Call, bool) {
	for _, cl := range c.callsAt(e.Evidence.Path, e.Evidence.Line) {
		if routeCallRe.MatchString(cl.Name) && strings.Contains(cl.Callee, ".") {
			return cl, true
		}
	}
	return model.Call{}, false
}

func (c *repoCtx) callsAt(path string, line int) []model.Call {
	if c.callIdx == nil {
		c.callIdx = map[string][]model.Call{}
		for _, cl := range c.r.Facts.Calls {
			k := cl.Path
			c.callIdx[k] = append(c.callIdx[k], cl)
		}
	}
	var out []model.Call
	for _, cl := range c.callIdx[path] {
		if line == 0 || cl.Line == line {
			out = append(out, cl)
		}
	}
	return out
}

// routerAuth resolves the router a route is registered on (Go and Node):
// a Use with authentication on the same router and scope, a group created
// with an authentication middleware (gin r.Group("/x", Auth())), a chi
// r.Group/r.Route closure that calls Use, parent groups, and routers passed
// as a parameter to a mount function (all call sites must be protected).
func (c *repoCtx) routerAuth(path string, scope, pos, line int, recv string, depth int) (string, bool) {
	if depth > 5 || recv == "" {
		return "", false
	}
	calls := c.callsAt(path, 0)
	// A chained registration, «r.Use(mw).Get("/a", h).Post("/b", h)»: the
	// router is «r», and a Use in the chain installs its middleware.
	if i := strings.IndexByte(recv, '('); i >= 0 {
		head := recv[:i]
		for _, cl := range calls {
			if (cl.Name == "Use" || cl.Name == "use") && cl.Callee == head && strings.HasPrefix(recv, cl.Callee+"(") && cl.Line <= line {
				if ev, ok := c.argsAuth(cl.Args); ok {
					return ev, true
				}
			}
		}
		return c.routerAuth(path, scope, pos, line, receiverOf(head), depth+1)
	}
	// 1. Use on the same router, same closure scope, before the route.
	for _, cl := range calls {
		if (cl.Name == "Use" || cl.Name == "use") && cl.Scope == scope && receiverOf(cl.Callee) == recv && (pos == 0 || cl.Pos < pos) {
			if ev, ok := c.argsAuth(cl.Args); ok {
				return ev, true
			}
		}
	}
	// 2. Inside a closure (chi r.Group(func(r chi.Router){…}), r.Route): the enclosing call.
	if scope != 0 {
		for _, cl := range calls {
			if cl.Pos != scope {
				continue
			}
			if ev, ok := c.argsAuth(nonFuncArgs(cl.Args)); ok {
				return ev, true
			}
			if ev, ok := c.routerAuth(path, cl.Scope, cl.Pos, cl.Line, receiverOf(cl.Callee), depth+1); ok {
				return ev, true
			}
			return "", false
		}
	}
	// 3. The router variable was created from a group of another router.
	var best *model.Call
	for i, cl := range calls {
		if cl.Assign == recv && (pos == 0 || cl.Pos < pos) && (best == nil || cl.Pos > best.Pos) {
			best = &calls[i]
		}
	}
	if best != nil {
		if strings.Contains(best.Callee, ".") && (best.Name == "Group" || best.Name == "Route" || best.Name == "Party" || best.Name == "Prefix" || best.Name == "PathPrefix" || best.Name == "Subrouter") {
			if ev, ok := c.argsAuth(best.Args); ok {
				return ev, true
			}
			return c.routerAuth(path, best.Scope, best.Pos, best.Line, receiverOf(best.Callee), depth+1)
		}
		return "", false
	}
	// 4. A router received as a parameter: every call site must pass a protected router.
	fn, ok := c.funcAt(path, line)
	if !ok {
		return "", false
	}
	f := c.byPath[path]
	if f == nil {
		return "", false
	}
	idx := -1
	for i, p := range paramNames(c.signature(fn), f.Lang) {
		if p == recv {
			idx = i
		}
	}
	if idx < 0 {
		return "", false
	}
	evidence, sites := "", 0
	for _, cl := range c.r.Facts.Calls {
		if cl.Name != fn.Name || idx >= len(cl.Args) || cl.Func == fn.ID {
			continue
		}
		if fn.Class != "" && f.Lang == langGo && !c.goCallsMethodOf(cl, fn.Class) {
			continue // h.RegisterRoutes(g) of another handler type
		}
		sites++
		a := cl.Args[idx]
		var ev string
		var ok bool
		switch {
		case a.Kind == "ident" && identOnlyRe.MatchString(a.Value):
			ev, ok = c.routerAuth(cl.Path, cl.Scope, cl.Pos, cl.Line, a.Value, depth+1)
		case a.Kind == "call":
			// mount(r.Group("/x", Auth())): the group call sits on the same line.
			for _, g := range c.callsAt(cl.Path, cl.Line) {
				if g.Pos > cl.Pos && strings.HasPrefix(a.Value, g.Callee+"(") {
					if ev, ok = c.argsAuth(g.Args); !ok {
						ev, ok = c.routerAuth(cl.Path, g.Scope, g.Pos, g.Line, receiverOf(g.Callee), depth+1)
					}
					break
				}
			}
		}
		if !ok {
			return "", false
		}
		evidence += " " + ev
	}
	return evidence, sites > 0
}

// exemptFrom tells whether a middleware body lets a route prefix through.
func exemptFrom(body, route string) bool {
	for _, m := range exemptPrefRe.FindAllStringSubmatch(body, -1) {
		for _, g := range m[1:] {
			if g != "" && strings.HasPrefix(route, g) {
				return true
			}
		}
	}
	return false
}

func nonFuncArgs(args []model.Arg) []model.Arg {
	var out []model.Arg
	for _, a := range args {
		if strings.HasPrefix(strings.TrimSpace(a.Value), "func") || strings.Contains(a.Value, "=>") {
			continue
		}
		out = append(out, a)
	}
	return out
}

// classAnnotations returns the annotations of a class and its base classes
// ([Authorize] on a base controller protects the derived ones).
func (c *repoCtx) classAnnotations(class, path string) []model.Annotation {
	var out []model.Annotation
	seen := map[string]bool{}
	cur := []string{class}
	first := true
	for depth := 0; depth < 4 && len(cur) > 0; depth++ {
		var next []string
		for _, name := range cur {
			if seen[name] {
				continue
			}
			seen[name] = true
			for _, a := range c.r.Facts.Annotations {
				if a.TargetKind == "class" && a.Target == name && (!first || a.Path == path) {
					out = append(out, a)
				}
			}
			for _, k := range c.r.Facts.Classes {
				if k.Name == name && (!first || k.Path == path) {
					for _, b := range k.Bases {
						b = strings.TrimSpace(b)
						if i := strings.IndexAny(b, "<("); i >= 0 {
							b = b[:i]
						}
						if i := strings.LastIndex(b, "."); i >= 0 {
							b = b[i+1:]
						}
						next = append(next, b)
					}
				}
			}
		}
		first = false
		cur = next
	}
	return out
}

// entryAuth returns the auth kind of an entry, or AuthNone / AuthUnknown.
// explicit is true when the code declares the route public on purpose
// (permitAll, a prefix the auth middleware lets through): it stays in the
// attack surface but is not reported as a finding.
func (c *repoCtx) entryAuth(e model.Entry, signals []authSignal, repoText, repoKind string) (kind string, explicit bool) {
	f := c.byPath[e.Evidence.Path]
	fn, hasFn := c.byID[e.HandlerFunc]
	// Annotations on the handler or its class (and base classes);
	// [AllowAnonymous] on the handler wins over [Authorize] on the class.
	if c.anonymousAnn(e) {
		return AuthNone, false
	}
	if hasFn {
		var anns []model.Annotation
		for _, a := range c.r.Facts.Annotations {
			if a.TargetFunc == fn.ID {
				anns = append(anns, a)
			}
		}
		if fn.Class != "" {
			anns = append(anns, c.classAnnotations(fn.Class, fn.Path)...)
		}
		for _, a := range anns {
			if anonAnnRe.MatchString(a.Name) {
				continue
			}
			if authAnnRe.MatchString(a.Name) {
				var args []string
				for _, x := range a.Args {
					args = append(args, x.Value)
				}
				return authKind(a.Name+" "+strings.Join(args, " "), repoKind), true
			}
		}
		// FastAPI/Flask dependencies in the signature.
		if sig := c.signature(fn); dependsAuthRe.MatchString(sig) {
			return authKind(sig, repoKind), true
		}
	}
	// Middleware in the registration chain (Express, chi With, ASP.NET RequireAuthorization).
	if f != nil {
		reg := stripStrings(f.codeLine(e.Evidence.Line))
		if e.Handler != "" {
			reg = strings.ReplaceAll(reg, e.Handler, "")
		}
		if strings.Contains(reg, "AllowAnonymous") {
			return AuthNone, false
		}
		if authWordRe.MatchString(reg) {
			return authKind(reg, repoKind), true
		}
		// The router the route is registered on (groups, closures, mount functions).
		if f.Lang == langGo || f.Lang == langJS {
			if cl, ok := c.regCall(e); ok {
				if ev, ok := c.routerAuth(cl.Path, cl.Scope, cl.Pos, cl.Line, receiverOf(cl.Callee), 0); ok {
					if exemptFrom(ev, e.Route) {
						return AuthNone, true
					}
					return authKind(ev, repoKind), true
				}
			}
		}
	}
	// Global / router-level middleware.
	for _, s := range signals {
		if !c.signalCovers(s, e, f) {
			continue
		}
		for _, p := range s.exempt {
			if strings.HasPrefix(e.Route, p) {
				return AuthNone, true
			}
		}
		for _, mm := range permitAllRe.FindAllStringSubmatch(s.text, -1) {
			for _, g := range mm[1:] {
				for _, p := range regexp.MustCompile(`"([^"]+)"`).FindAllStringSubmatch(g, -1) {
					pref := strings.TrimSuffix(strings.TrimSuffix(p[1], "**"), "*")
					if strings.HasPrefix(e.Route, pref) {
						return AuthNone, true
					}
				}
			}
		}
		return authKind(s.text, repoKind), true
	}
	if e.Kind == model.EntryGRPC {
		if m := grpcAuthRe.FindString(repoText); m != "" {
			return authKind(m, repoKind), true
		}
		return AuthUnknown, false
	}
	return AuthNone, false
}

func (c *repoCtx) signalCovers(s authSignal, e model.Entry, f *file) bool {
	if f != nil && s.lang != f.Lang {
		return false
	}
	if e.Framework == "net/http" && !s.netHTTP {
		return false // a chi/gin Use does not wrap a plain ServeMux
	}
	if s.fileOnly != "" && s.fileOnly != e.Evidence.Path {
		return false
	}
	if s.afterLine > 0 && s.useFile == e.Evidence.Path && e.Evidence.Line < s.afterLine {
		return false
	}
	if s.prefix != "" && !strings.HasPrefix(e.Route, s.prefix) {
		return false
	}
	if s.framework != "" && e.Framework != s.framework {
		return false
	}
	if s.recv != "" {
		cl, ok := c.regCall(e)
		if !ok || receiverOf(cl.Callee) != s.recv {
			return false
		}
	}
	if s.pyVar != "" {
		if f == nil {
			return false
		}
		if s.pyFile != "" && s.pyFile != e.Evidence.Path {
			return false
		}
		if s.pyModule != "" {
			base := e.Evidence.Path[strings.LastIndex(e.Evidence.Path, "/")+1:]
			if strings.TrimSuffix(base, ".py") != s.pyModule && !strings.HasSuffix(e.Evidence.Path, "/"+s.pyModule+"/__init__.py") {
				return false
			}
		}
		m := pyDecoVarRe.FindStringSubmatch(f.codeLine(e.Evidence.Line))
		if m == nil || m[1] != s.pyVar {
			return false
		}
	}
	return true
}

// authSurface lists public entries with their auth and flags the
// unauthenticated ones (skipping health, metrics and login routes).
func (c *repoCtx) authSurface() ([]PublicEntry, []SurfaceItem) {
	signals := c.authSignals()
	var b strings.Builder
	for _, f := range c.files {
		if f.Lang != langConf {
			b.WriteString(f.Code[:min(len(f.Code), 20000)])
		}
	}
	repoText := b.String()
	repoKind := repoAuthKind(repoText)
	var pub []PublicEntry
	var unauth []SurfaceItem
	entries := append([]model.Entry{}, c.r.Entries...)
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	firstOut := len(c.out)
	defer func() { c.collapseNoAuth(firstOut, pub) }()
	for _, e := range entries {
		if e.Kind != model.EntryHTTP && e.Kind != model.EntryGRPC {
			continue
		}
		if skipPath(e.Evidence.Path) {
			continue
		}
		ev := model.Evidence{Repo: c.name, Path: e.Evidence.Path, Line: e.Evidence.Line, Snippet: clip(redact(e.Evidence.Snippet), 200)}
		kind, explicit := c.entryAuth(e, signals, repoText, repoKind)
		pub = append(pub, PublicEntry{Repo: c.name, Trigger: trigger(e), Auth: kind, Evidence: ev})
		if kind != AuthNone || e.Kind != model.EntryHTTP || skipRouteRe.MatchString(e.Route) || (e.Route == "/" && e.Method == "GET") {
			continue
		}
		unauth = append(unauth, SurfaceItem{Repo: c.name, Trigger: trigger(e), Evidence: ev})
		fn, hasFn := c.byID[e.HandlerFunc]
		body := ""
		if hasFn {
			body = c.funcText(fn)
		}
		if publicByDesign(e, body) {
			continue // still on the attack surface; not a finding
		}
		f := c.byPath[e.Evidence.Path]
		if f == nil || explicit {
			continue
		}
		o := opt{sev: lo, title: "Ruta sin autenticación visible: " + trigger(e), noEntry: true}
		if mutatingRe.MatchString(e.Method) {
			o.sev = me
		}
		if webhookRouteRe.MatchString(e.Route) {
			o.title = "Webhook sin verificación de firma visible: " + trigger(e)
		}
		if hasFn {
			o.related = []model.Evidence{{Repo: c.name, Path: fn.Path, Line: fn.Start}}
		}
		before := len(c.out)
		c.add("unauthenticated-endpoint", f, e.Evidence.Line, o)
		if len(c.out) > before {
			c.out[len(c.out)-1].Entry = trigger(e)
			if hasFn {
				c.out[len(c.out)-1].Function = funcLabel(fn)
			}
			if c.anonymousAnn(e) && mutatingRe.MatchString(e.Method) {
				c.add("anonymous-mutation", f, e.Evidence.Line, opt{noEntry: true})
			}
		}
	}
	return pub, unauth
}

var (
	// publicSegRe: the code itself groups the route as public.
	publicSegRe = regexp.MustCompile(`(?i)(?:^|/)(?:public|pub|anon|anonymous|open)(?:/|$)`)
	// staticRouteRe / staticServeRe: a file server mounted on a wildcard.
	staticServeRe = regexp.MustCompile(`FileServer|StripPrefix|\.Static\(|express\.static|serveStatic|StaticFiles|send_from_directory|UseStaticFiles|ServeFile|http\.Dir\(|embed\.FS|\.FS\(`)
	// pageRenderRe: a handler that renders a page or serves a file and does
	// nothing else of note.
	pageRenderRe   = regexp.MustCompile(`(?i)\b(?:Render|ExecuteTemplate|render_template|TemplateResponse|res\.render|View\(|ServeFile|SendFile|send_file|sitemap|robots)\b`)
	dataAccessRe   = regexp.MustCompile(`(?i)\b(?:Query|QueryRow|Exec|Find|Insert|Update|Delete|Save|Create|Select|Where)\w*\(|\.(?:objects|session)\.|\brepo\w*\.|\bdb\.|\bstore\.`)
	webhookRouteRe = regexp.MustCompile(`(?i)(?:^|/|-|_)(?:webhooks?|hooks?|notifications?|ipn)(?:/|$|-|_)`)
	// signatureRe: a webhook handler that checks who sent the request.
	signatureRe = regexp.MustCompile(`(?i)signature|hmac|x-hub-|x-signature|stripe\.Webhook|constructEvent|ValidateSignature|verify\w*(?:webhook|request|payload|sign)|webhook_?secret|shared_?secret`)
)

var fiberAppRe = regexp.MustCompile(`(\w+)\s*:?=\s*fiber\.New\(`)

// fiberGroupSignals: in Fiber, app.Group("/api/v1", auth) registers auth as
// a Use on the prefix, so it runs before every route under /api/v1, whatever
// group object registers it later (v1 := app.Group("/api/v1") included).
// Only groups of the app itself (the variable fiber.New() returns) count:
// their prefix is absolute.
func (c *repoCtx) fiberGroupSignals() []authSignal {
	var out []authSignal
	apps := map[string]map[string]bool{} // path -> app variables
	for _, f := range c.files {
		if f.Lang == langGo && strings.Contains(f.Code, "gofiber/fiber") {
			for _, m := range fiberAppRe.FindAllStringSubmatch(f.Code, -1) {
				if apps[f.Path] == nil {
					apps[f.Path] = map[string]bool{}
				}
				apps[f.Path][m[1]] = true
			}
		}
	}
	for _, cl := range c.r.Facts.Calls {
		if cl.Name != "Group" || len(cl.Args) < 2 || cl.Args[0].Kind != "string" || !apps[cl.Path][receiverOf(cl.Callee)] {
			continue
		}
		prefix := strings.Trim(cl.Args[0].Value, `"`+"`")
		if !strings.HasPrefix(prefix, "/") || prefix == "/" {
			continue // Group("", auth) applies by registration order: routerAuth handles it
		}
		if ev, ok := c.argsAuth(cl.Args[1:]); ok {
			out = append(out, authSignal{text: c.byPath[cl.Path].codeLine(cl.Line) + " " + ev, lang: langGo, prefix: prefix, framework: "Fiber"})
		}
	}
	return out
}

// goCallsMethodOf tells whether a Go call site «x.M(…)» reaches the method
// M of type recv, resolving x's type from the code (go/parser). An
// unresolved receiver keeps the site.
func (c *repoCtx) goCallsMethodOf(s model.Call, recv string) bool {
	if !strings.Contains(s.Callee, ".") {
		return false
	}
	if c.gt == nil {
		c.gt = gotypes.Build(c.src)
	}
	fn := c.byID[s.Func]
	ts := c.gt.Resolve(s.Path, fn.Name, fn.Class, s.Callee)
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

// collapseNoAuth: when no route of the repo has authentication, the service
// has none, and that is one finding (listing the routes), not one per route.
func (c *repoCtx) collapseNoAuth(from int, pub []PublicEntry) {
	for _, p := range pub {
		if p.Auth != AuthNone && p.Auth != "" {
			return // some routes are protected: each unprotected one is news
		}
	}
	var idx []int
	for i := from; i < len(c.out); i++ {
		if c.out[i].Rule == "unauthenticated-endpoint" {
			idx = append(idx, i)
		}
	}
	if len(idx) <= 3 {
		return
	}
	mut := 0
	first := idx[0]
	for _, i := range idx {
		if c.out[i].Severity == me {
			mut++
			if c.out[first].Severity != me {
				first = i
			}
		}
	}
	keep := c.out[first]
	keep.Title = fmt.Sprintf("Ninguna ruta del servicio tiene autenticación visible (%d rutas", len(idx))
	if mut > 0 {
		keep.Title += fmt.Sprintf(", %d modifican datos", mut)
	}
	keep.Title += ")"
	keep.Entry, keep.Function = "", ""
	keep.Related = []model.Evidence{}
	for _, i := range idx {
		if i != first && len(keep.Related) < 30 {
			keep.Related = append(keep.Related, c.out[i].Evidence)
		}
	}
	drop := map[int]bool{}
	for _, i := range idx {
		drop[i] = true
	}
	out := c.out[:from:from]
	for i := from; i < len(c.out); i++ {
		switch {
		case i == first:
			out = append(out, keep)
		case !drop[i]:
			out = append(out, c.out[i])
		}
	}
	c.out = out
}

// publicByDesign: routes the code makes public on purpose. A GET page the
// handler renders without touching data (landing, legal, sitemap), a file
// server, a route the code groups under /public, and a webhook whose handler
// verifies the sender's signature (that is its authentication).
func publicByDesign(e model.Entry, body string) bool {
	if publicSegRe.MatchString(e.Route) {
		return true
	}
	if strings.Contains(e.Route, "*") && staticServeRe.MatchString(e.Evidence.Snippet+" "+body) {
		return true
	}
	if webhookRouteRe.MatchString(e.Route) && signatureRe.MatchString(body) {
		return true
	}
	return e.Method == "GET" && body != "" && pageRenderRe.MatchString(body) && !dataAccessRe.MatchString(body)
}

// funcText is the source of a function (its lines in the file).
func (c *repoCtx) funcText(fn model.Function) string {
	f := c.byPath[fn.Path]
	if f == nil || fn.Start < 1 || fn.Start > len(f.Lines) {
		return ""
	}
	end := min(max(fn.End, fn.Start), len(f.Lines), fn.Start+400)
	return strings.Join(f.Lines[fn.Start-1:end], "\n")
}

func (c *repoCtx) anonymousAnn(e model.Entry) bool {
	for _, a := range c.r.Facts.Annotations {
		if a.TargetFunc == e.HandlerFunc && e.HandlerFunc != "" && anonAnnRe.MatchString(a.Name) {
			return true
		}
	}
	return false
}
