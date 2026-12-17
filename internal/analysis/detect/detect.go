package detect

import (
	"bytes"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/csindex"
	"github.com/arturoeanton/repo-atlas/internal/analysis/gotypes"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/sdk"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// ProtoIndex maps a gRPC service name to its RPCs (from every .proto in the
// workspace).
type ProtoIndex map[string][]model.ProtoRPC

// Input bundles what detection needs for one repo.
type Input struct {
	Repo    string
	Facts   model.Facts
	Config  model.Config
	Inv     model.Inventory
	Protos  ProtoIndex
	Sources map[string][]byte
	// CS is the Roslyn index of the repo's C# code (nil without the tool):
	// with it, C# data access is decided by the receiver's real type.
	CS *csindex.Index
}

// Result is the output of detection.
type Result struct {
	Entries     []model.Entry
	Outbounds   []model.Outbound
	StatusCodes map[string][]int
	Exits       map[string][]model.Exit
	DBVia       []model.Outbound
	Clients     []model.ExternalClient
	ClientCalls []model.ClientCall
	Dispatches  []model.Dispatch
}

type detector struct {
	// extStubs are the variables that hold a gRPC client built from stubs of
	// an external package: file -> variable -> service.
	springVals map[string]map[string]string
	extStubs   map[string]map[string]string
	in         Input
	res        *Resolver
	funcs      map[string]model.Function
	byName     map[string][]model.Function
	out        Result
	seenEntry  map[string]bool
	imp        *importSDK // JS/TS, Python, JVM: SDKs by import (lazy)
	// namedConsumers: see flushNamedConsumers.
	namedConsumers []model.Entry
	seenOut        map[string]bool
	clients        map[string]model.Evidence  // gRPC service -> client creation
	clientRoots    map[string]map[string]bool // gRPC service -> programs that create a client
	cs             csClients                  // C# package clients (Roslyn)
	frontend       bool
	px             *prefixIndex
	db             *dbIndex
	brokers        map[string]map[string]bool // path -> brokers imported
	celery         map[string]string          // task function -> task name
	bullQ          map[string]string          // path|var -> BullMQ queue name
	goix           *goIndex
	gt             *gotypes.Index           // Go declarations, built on first use
	callsAt        map[string][]*model.Call // path|pos -> calls (chains share a pos)
	annByFunc      map[string][]model.Annotation
	usedIDs        map[string]bool
	lines          map[string][]string // path -> source lines (snippets)
	// classes by name and by base (inherited routes), built on first use
	classByName map[string][]model.Class
	subclasses  map[string][]model.Class
	gen         map[string]bool // path -> generated code (lazy)
	busFiles    map[string]bool // C# files that implement the repo's own bus (lazy)
	// csReqMakers: C# functions of the repo that build an HttpRequestMessage
	// from their parameters, by name (nil until asked).
	csReqMakers map[string]bool
	csOptSect   map[string]string    // options class -> section of the settings
	jsInst      map[string]string    // JS client instance (axios.create…) -> its base address
	jsWrap      map[string]jsWrapper // JS function that makes the request for its callers
	jsGenBase   string               // base address given to the generated OpenAPI client
	csHTTP      map[string]string    // C# typed HttpClient class -> registered address
	csHTTPNamed map[string]string    // C# named HttpClient -> registered address
	grpcHost    map[string]string    // gRPC service -> address its client is registered with
	roots       []string             // directories that hold a manifest, longest first (lazy)
}

// generated reports whether a file is generated code (stubs, designers).
func (d *detector) generated(p string) bool {
	if g, ok := d.gen[p]; ok {
		return g
	}
	if d.gen == nil {
		d.gen = map[string]bool{}
	}
	g := symbols.IsGenerated(p, d.in.Sources[p])
	d.gen[p] = g
	return g
}

// moduleRoot is the directory of the nearest manifest above a file: the
// program or package the file belongs to inside a repo that holds several.
func (d *detector) moduleRoot(p string) string {
	if d.roots == nil {
		seen := map[string]bool{}
		for _, m := range d.in.Inv.Manifests {
			dir := path.Dir(m)
			if dir == "." {
				dir = ""
			}
			if !seen[dir] {
				seen[dir] = true
				d.roots = append(d.roots, dir)
			}
		}
		sort.Slice(d.roots, func(i, j int) bool { return len(d.roots[i]) > len(d.roots[j]) })
		if d.roots == nil {
			d.roots = []string{}
		}
	}
	for _, r := range d.roots {
		if r == "" || strings.HasPrefix(p, r+"/") {
			return r
		}
	}
	return ""
}

// Run detects entries and outbounds in one repo.
func Run(in Input) Result {
	d := &detector{
		in: in, res: NewResolver(in.Facts, in.Config),
		funcs: map[string]model.Function{}, byName: map[string][]model.Function{},
		seenEntry: map[string]bool{}, seenOut: map[string]bool{}, clients: map[string]model.Evidence{},
		grpcHost: map[string]string{}, celery: map[string]string{}, bullQ: map[string]string{}, callsAt: map[string][]*model.Call{}, usedIDs: map[string]bool{},
	}
	for i := range in.Facts.Calls {
		c := &in.Facts.Calls[i]
		if c.Pos > 0 {
			d.callsAt[posKey(c.Path, c.Pos)] = append(d.callsAt[posKey(c.Path, c.Pos)], c)
		}
	}
	d.out.StatusCodes = map[string][]int{}
	d.out.Exits = map[string][]model.Exit{}
	for _, f := range in.Facts.Functions {
		d.funcs[f.ID] = f
		d.byName[strings.ToLower(f.Name)] = append(d.byName[strings.ToLower(f.Name)], f)
	}
	for _, fw := range in.Inv.Frameworks {
		for _, x := range []string{"React", "Vue", "Angular", "Next.js"} {
			if strings.HasPrefix(fw, x) {
				d.frontend = true
			}
		}
	}
	d.px = newPrefixIndex(d)
	d.db = d.buildDBIndex()
	d.annotationEntries()
	d.callEntries()
	d.aspnetConventional()
	d.massTransitConsumers()
	d.flushNamedConsumers()
	d.backgroundJobs()
	d.grpcServers()
	d.csEvents()
	d.nextRoutes()
	d.csRegistrations()
	d.csDispatches()
	d.jsClients()
	d.javaInjectedStubs()
	d.outbounds()
	d.externalStubCalls()
	d.csContainers()
	d.csClientHosts()
	d.declaredEnv()
	d.hostOrigins()
	d.goMessages()
	d.statusCodes()
	sort.SliceStable(d.out.Entries, func(i, j int) bool {
		a, b := d.out.Entries[i], d.out.Entries[j]
		if a.Evidence.Path != b.Evidence.Path {
			return a.Evidence.Path < b.Evidence.Path
		}
		return a.Evidence.Line < b.Evidence.Line
	})
	sort.SliceStable(d.out.Outbounds, func(i, j int) bool {
		a, b := d.out.Outbounds[i], d.out.Outbounds[j]
		if a.Evidence.Path != b.Evidence.Path {
			return a.Evidence.Path < b.Evidence.Path
		}
		if a.Evidence.Line != b.Evidence.Line {
			return a.Evidence.Line < b.Evidence.Line
		}
		return a.ID < b.ID
	})
	d.out.Entries = mountedTwice(d.out.Entries)
	d.out.Clients = d.cs.result(d.in.Config.Dependencies)
	// Only the calls of the types that are clients (a DTO's Add() is not).
	isClient := map[string]bool{}
	for _, c := range d.out.Clients {
		isClient[c.Type] = true
	}
	kept := d.out.ClientCalls[:0]
	have := map[string]bool{}
	for _, cc := range d.out.ClientCalls {
		if isClient[cc.Type] {
			kept = append(kept, cc)
			have[fmt.Sprintf("%s|%d|%s", cc.FromFunc, cc.Evidence.Line, cc.Method)] = true
		}
	}
	d.out.ClientCalls = kept
	// Every call on a client counts, whatever its method is called
	// («QueryReferenceAsync», «SendAsync»): the compiler says the receiver is
	// that type. The names of data access only decided which types are
	// clients.
	if len(isClient) > 0 && d.in.CS != nil {
		for _, c := range d.in.Facts.Calls {
			if !strings.HasSuffix(c.Path, ".cs") || c.New || c.Func == "" || d.generated(c.Path) || symbols.IsTestPath(c.Path) {
				continue
			}
			k := fmt.Sprintf("%s|%d|%s", c.Func, c.Line, c.Name)
			if have[k] {
				continue
			}
			ci, ok := d.in.CS.Lookup(c.Path, c.Line, c.Name)
			if !ok {
				continue
			}
			// The receiver itself, not what a call on it returns
			// («(await _repo.QueryAsync(q)).DataAsList()»).
			if typ := ci.Recv; ci.RecvKind == csindex.KindExternal && isClient[typ] {
				have[k] = true
				d.out.ClientCalls = append(d.out.ClientCalls, model.ClientCall{Type: typ, Method: c.Name, FromFunc: c.Func, Evidence: d.ev(c.Path, c.Line)})
				for i := range d.out.Clients {
					if cl := &d.out.Clients[i]; cl.Type == typ {
						cl.Calls++
						if !slices.Contains(cl.Methods, c.Name) {
							cl.Methods = append(cl.Methods, c.Name)
							sort.Strings(cl.Methods)
						}
					}
				}
			}
		}
	}
	return d.out
}

func (d *detector) ev(path string, line int) model.Evidence {
	return model.Evidence{Repo: d.in.Repo, Path: path, Line: line, Snippet: d.snippetAt(path, line)}
}

// snippetAt is snippet with the file split once (ev runs for every call).
func (d *detector) snippetAt(path string, line int) string {
	if d.lines == nil {
		d.lines = map[string][]string{}
	}
	ls, ok := d.lines[path]
	if !ok {
		if src := d.in.Sources[path]; src != nil {
			ls = strings.Split(string(src), "\n")
		}
		d.lines[path] = ls
	}
	if line <= 0 || line > len(ls) {
		return ""
	}
	s := strings.TrimSpace(ls[line-1])
	if len(s) > 160 {
		s = s[:160] + "…"
	}
	return s
}

func snippet(src []byte, line int) string {
	if src == nil || line <= 0 {
		return ""
	}
	lines := strings.Split(string(src), "\n")
	if line > len(lines) {
		return ""
	}
	s := strings.TrimSpace(lines[line-1])
	if len(s) > 160 {
		s = s[:160] + "…"
	}
	return s
}

func (d *detector) addEntry(e model.Entry) {
	if symbols.IsTestPath(e.Evidence.Path) {
		return // routes registered by tests are fixtures, not the service's API
	}
	key := e.Kind + "|" + e.Method + "|" + NormalizeRoute(e.Route) + "|" + e.Service + "|" + e.RPC + "|" + e.Topic + "|" + e.Handler + "|" + e.Schedule
	if d.seenEntry[key] {
		return
	}
	d.seenEntry[key] = true
	e.Repo = d.in.Repo
	if e.Route != "" {
		e.RouteKey = NormalizeRoute(e.Route)
	}
	e.ID = fmt.Sprintf("%s:entry:%s:%s:%d", d.in.Repo, e.Kind, e.Evidence.Path, e.Evidence.Line)
	// Several entries on one line (methods=[...], one per mount, CRUD of a
	// viewset): the first keeps the plain ID, the rest get a suffix.
	if d.usedIDs[e.ID] {
		base := e.ID + ":" + e.Method + ":" + e.RouteKey
		e.ID = base
		for i := 2; d.usedIDs[e.ID]; i++ {
			e.ID = fmt.Sprintf("%s:%d", base, i)
		}
	}
	d.usedIDs[e.ID] = true
	if e.HandlerFunc == "" && e.Handler != "" {
		e.HandlerFunc = d.findFunc(e.Handler, e.Evidence.Path, "")
	}
	d.out.Entries = append(d.out.Entries, e)
}

// findFunc resolves a handler name to a function in the repo, preferring the
// same file and then the same class.
func (d *detector) findFunc(name, path, class string) string {
	name = lastSeg(strings.TrimPrefix(strings.TrimSpace(name), "&"))
	cands := d.byName[strings.ToLower(name)]
	if len(cands) == 0 {
		return ""
	}
	for _, f := range cands {
		if f.Path == path && (class == "" || f.Class == class) {
			return f.ID
		}
	}
	for _, f := range cands {
		if class != "" && f.Class == class {
			return f.ID
		}
	}
	var nonTest []model.Function
	for _, f := range cands {
		if !f.Test {
			nonTest = append(nonTest, f)
		}
	}
	if len(nonTest) == 1 {
		return nonTest[0].ID
	}
	if len(nonTest) > 1 {
		// Same directory wins.
		for _, f := range nonTest {
			if filepath.Dir(f.Path) == filepath.Dir(path) {
				return f.ID
			}
		}
		return nonTest[0].ID
	}
	return ""
}

var httpVerbs = map[string]string{
	"get": "GET", "post": "POST", "put": "PUT", "patch": "PATCH", "delete": "DELETE", "head": "HEAD", "options": "OPTIONS",
}

func verbFromName(n string) string {
	l := strings.ToLower(n)
	for _, p := range []string{"map", "http"} {
		l = strings.TrimPrefix(l, p)
	}
	l = strings.TrimSuffix(l, "mapping")
	return httpVerbs[l]
}

func joinRoute(prefix, p string) string {
	if prefix == "" {
		return "/" + strings.TrimLeft(p, "/")
	}
	if p == "" {
		return "/" + strings.Trim(prefix, "/")
	}
	return "/" + strings.Trim(prefix, "/") + "/" + strings.TrimLeft(p, "/")
}

func firstString(r *Resolver, args []model.Arg, funcID string, keys ...string) (string, bool) {
	want := map[string]bool{}
	for _, k := range keys {
		want[k] = true
	}
	for _, a := range args {
		if len(keys) > 0 && a.Key != "" && !want[a.Key] {
			continue
		}
		if len(keys) > 0 && a.Key == "" && !want[""] {
			continue
		}
		switch a.Kind {
		case "string", "ident", "template", "concat":
			v, ok := r.Arg(a, funcID)
			if v != "" {
				return v, ok
			}
		case "list":
			if m := quotedRe.FindStringSubmatch(a.Value); m != nil {
				return m[1], true
			}
			for _, part := range strings.Split(strings.Trim(a.Value, "{}[]() "), ",") {
				if v, ok := r.Ident(strings.TrimSpace(part), funcID); ok {
					return v, true
				}
			}
		}
	}
	return "", false
}

var quotedRe = regexp.MustCompile(`["']([^"']+)["']`)

func (d *detector) classAnnotations(path, class string) []model.Annotation {
	var out []model.Annotation
	for _, a := range d.in.Facts.Annotations {
		if a.TargetKind == "class" && a.Target == class && a.Path == path {
			out = append(out, a)
		}
	}
	return out
}

func (d *detector) annotationEntries() {
	for _, a := range d.in.Facts.Annotations {
		if a.TargetKind != "function" {
			continue
		}
		if d.celeryEntry(a) {
			continue
		}
		name := lastSeg(a.Name)
		handler := a.Target
		ev := d.ev(a.Path, a.Line)
		if d.annotationRoute(a) {
			continue
		}
		switch name {
		// Consumers
		case "KafkaListener", "RabbitListener", "SqsListener", "JmsListener", "EventPattern", "MessagePattern", "KafkaHandler":
			topic, _ := firstString(d.res, a.Args, a.TargetFunc, "topics", "queues", "value", "destination", "")
			broker := "kafka"
			switch name {
			case "RabbitListener":
				broker = "rabbitmq"
			case "SqsListener":
				broker = "sqs"
			case "JmsListener":
				broker = "jms"
			}
			if topic == "" {
				continue
			}
			d.addEntry(model.Entry{Kind: model.EntryConsumer, Topic: topic, Broker: broker, Handler: handler, HandlerFunc: a.TargetFunc, Evidence: ev})
		// Temporal: the method a workflow runs, an activity it calls.
		case "WorkflowRun", "WorkflowMethod", "workflow.run":
			d.addEntry(model.Entry{Kind: model.EntryJob, Schedule: "workflow de Temporal", Handler: jobName(a.Class, handler), HandlerFunc: a.TargetFunc, Evidence: ev})
		case "Activity", "ActivityMethod", "activity.defn":
			d.addEntry(model.Entry{Kind: model.EntryJob, Schedule: "actividad de Temporal", Handler: jobName(a.Class, handler), HandlerFunc: a.TargetFunc, Evidence: ev})
		// Crons
		case "Scheduled", "Cron":
			sched, _ := firstString(d.res, a.Args, a.TargetFunc, "cron", "")
			if sched == "" {
				for _, x := range a.Args {
					if strings.HasPrefix(x.Key, "fixed") {
						sched = x.Key + "=" + x.Value
					}
				}
			}
			d.addEntry(model.Entry{Kind: model.EntryCron, Schedule: sched, Handler: handler, HandlerFunc: a.TargetFunc, Evidence: ev})
		}
	}
}

var objPathRe = regexp.MustCompile(`\bpath\s*:\s*["'` + "`" + `]([^"'` + "`" + `]*)["'` + "`" + `]`)

func (d *detector) classPrefix(path, class, annot string) string {
	for _, ca := range d.classAnnotations(path, class) {
		if lastSeg(ca.Name) == annot {
			p, _ := firstString(d.res, ca.Args, "", "", "value", "path")
			if p == "" {
				// Nest @Controller({ path: 'users', version: '1' })
				for _, x := range ca.Args {
					if x.Kind == "object" {
						if m := objPathRe.FindStringSubmatch(x.Value); m != nil {
							return m[1]
						}
					}
				}
			}
			return p
		}
	}
	return ""
}

// nestGlobal returns the prefix set with app.setGlobalPrefix('api', {
// exclude: ['health'] }) by the app that contains a controller (the
// bootstrap file's directory, without a trailing src/, must contain it:
// monorepos hold several Nest apps), and the excluded paths.
func (d *detector) nestGlobal(controller string) (string, map[string]bool) {
	c := d.nestAppCall(controller, "setGlobalPrefix")
	if c == nil || len(c.Args) == 0 {
		return "", nil
	}
	v, ok := d.res.Arg(c.Args[0], c.Func)
	if !ok {
		return "", nil
	}
	exclude := map[string]bool{}
	for _, a := range c.Args[1:] {
		for _, q := range quotedAllRe.FindAllStringSubmatch(a.Value, -1) {
			exclude[strings.Trim(q[1], "/")] = true
		}
	}
	return v, exclude
}

// nestAppCall finds app.<name>(...) in the bootstrap of the app that holds
// a controller.
func (d *detector) nestAppCall(controller, name string) *model.Call {
	for i := range d.in.Facts.Calls {
		c := &d.in.Facts.Calls[i]
		if c.Name != name {
			continue
		}
		root := strings.TrimSuffix(filepath.ToSlash(filepath.Dir(c.Path)), "/src")
		if root == "src" || root == "." {
			root = ""
		}
		if root != "" && !strings.HasPrefix(controller, root+"/") {
			continue
		}
		return c
	}
	return nil
}

// nestURIVersioning: app.enableVersioning() with URI versioning (the
// default type).
func (d *detector) nestURIVersioning(controller string) bool {
	c := d.nestAppCall(controller, "enableVersioning")
	if c == nil {
		return false
	}
	for _, a := range c.Args {
		if strings.Contains(a.Value, "VersioningType.") && !strings.Contains(a.Value, "VersioningType.URI") {
			return false
		}
	}
	return true
}

var nestVersionRe = regexp.MustCompile(`\bversion\s*:\s*(\[[^\]]*\]|["'` + "`" + `][^"'` + "`" + `]*["'` + "`" + `])`)

// nestVersions: @Version('2') / @Version(['1', '2']) on the method, else
// @Controller({ version: '1' }).
func (d *detector) nestVersions(a model.Annotation) []string {
	var out []string
	for _, x := range d.funcAnnotations(a.TargetFunc) {
		if lastSeg(x.Name) == "Version" {
			for _, arg := range x.Args {
				for _, q := range quotedAllRe.FindAllStringSubmatch(arg.Value, -1) {
					out = append(out, q[1])
				}
				if arg.Kind == "string" && len(out) == 0 {
					out = append(out, arg.Value)
				}
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, ca := range d.classAnnotations(a.Path, a.Class) {
		if lastSeg(ca.Name) != "Controller" {
			continue
		}
		for _, x := range ca.Args {
			if m := nestVersionRe.FindStringSubmatch(x.Value); m != nil {
				for _, q := range quotedAllRe.FindAllStringSubmatch(m[1], -1) {
					out = append(out, q[1])
				}
			}
		}
	}
	return out
}

var (
	routeCallNames = map[string]bool{
		"Get": true, "Post": true, "Put": true, "Patch": true, "Delete": true, "Head": true, "Options": true,
		"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true,
		"get": true, "post": true, "put": true, "patch": true, "delete": true, "del": true, "all": true,
		"Handle": true, "HandleFunc": true, "MapGet": true, "MapPost": true, "MapPut": true, "MapDelete": true, "MapPatch": true,
		"path": true, "re_path": true, "add_api_route": true, "add_url_rule": true,
		"Any": true, "All": true, "Method": true, "MethodFunc": true, "Handler": true,
		"add_get": true, "add_post": true, "add_put": true, "add_patch": true, "add_delete": true, "add_head": true, "add_route": true,
	}
	clientRecv = regexp.MustCompile(`(?i)^(axios|http|https|client|api|request|requests|httpx|session|fetch|\$http|ky|got|superagent|restTemplate|webClient|httpClient|_http|_client)$`)
	cronSpecRe = regexp.MustCompile(`^[\d*/,\-?LW#]+(\s+[\d*/,\-?LW#A-Za-z]+){4,6}$`)
	consumerRe = regexp.MustCompile(`(?i)(consumer|subscriber|kafka|reader|listener|channel)`)
	producerRe = regexp.MustCompile(`(?i)(kafka|producer|template|publisher|writer|bus|sender|channel|sns|sqs)`)
	topicKeyRe = regexp.MustCompile(`(?i)\b(?:topic|Topic|queue|QueueUrl|routing_key|routingKey)\s*[:=]\s*["']([^"']+)["']`)
	topicIdent = regexp.MustCompile(`(?i)\b(?:topic|Topic)\s*[:=]\s*([A-Za-z_][\w.]*)`)
)

// handlerArg reports whether the last argument of a call is a request handler
// (a function of the repo, or an inline closure in Go): "api.Get("/x", s.h)"
// on a router named api is a route, not an HTTP client call.
func (d *detector) handlerArg(c model.Call) bool {
	if len(c.Args) < 2 {
		return false
	}
	h := c.Args[len(c.Args)-1]
	switch h.Kind {
	case "ident":
		return len(d.byName[strings.ToLower(lastSeg(h.Value))]) > 0
	case "other":
		v := strings.TrimSpace(h.Value)
		if strings.HasSuffix(c.Path, ".go") {
			return strings.HasPrefix(v, "func")
		}
		// JS/TS inline handler in a file that imports a server framework.
		return isJSPath(c.Path) && (strings.Contains(v, "=>") || strings.HasPrefix(v, "function") || strings.HasPrefix(v, "async")) && d.serverFile(c.Path)
	}
	return false
}

// serverFile reports whether a JS/TS file imports a server framework.
func (d *detector) serverFile(p string) bool {
	if serverRequire.Match(d.in.Sources[p]) {
		return true
	}
	for _, im := range d.in.Facts.Imports {
		if im.Path != p {
			continue
		}
		m := strings.ToLower(im.Module)
		for _, srv := range []string{"express", "fastify", "koa", "hono", "@nestjs/", "@koa/router", "koa-router", "restify", "@hapi/"} {
			if m == srv || strings.HasPrefix(m, srv) {
				return true
			}
		}
	}
	return false
}

// clientOnly reports whether a file in a frontend repo is browser code: JS/TS
// that doesn't import a server framework. Go/Python/C#/Java files and Node
// servers in a polyglot repo with a React app keep their routes.
func (d *detector) clientOnly(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs":
	default:
		return false
	}
	if serverRequire.Match(d.in.Sources[path]) {
		return false
	}
	for _, im := range d.in.Facts.Imports {
		if im.Path != path {
			continue
		}
		m := strings.ToLower(im.Module)
		for _, srv := range []string{"express", "fastify", "koa", "hono", "@nestjs/", "@koa/router", "restify"} {
			if m == srv || strings.HasPrefix(m, srv) {
				return false
			}
		}
	}
	return true
}

var serverRequire = regexp.MustCompile(`require\(\s*['"](express|fastify|koa|hono|@nestjs/[a-z-]+|@koa/router|koa-router|restify|@hapi/hapi)['"]\s*\)`)

var (
	seqDefineRe    = regexp.MustCompile(`(?:const|let|var)\s+([A-Z]\w*)\s*=\s*\w+\.define\(`)
	seqClassRe     = regexp.MustCompile(`class\s+([A-Z]\w*)\s+extends\s+(?:Sequelize\.)?Model\b`)
	mongooseRe     = regexp.MustCompile(`(?:const|let|var)\s+([A-Z]\w*)\s*=\s*(?:mongoose\.)?model\(\s*['"]`)
	ormModelOps    = map[string]bool{"findByPk": true, "findAll": true, "findOne": true, "findOrCreate": true, "findAndCountAll": true, "create": true, "bulkCreate": true, "update": true, "upsert": true, "destroy": true, "count": true, "find": true, "findById": true, "findByIdAndUpdate": true, "findByIdAndDelete": true, "insertMany": true, "updateOne": true, "updateMany": true, "deleteOne": true, "deleteMany": true, "aggregate": true, "countDocuments": true}
	ormModelWrites = map[string]bool{"bulkCreate": true, "upsert": true, "destroy": true, "findByIdAndUpdate": true, "findByIdAndDelete": true, "insertMany": true, "updateOne": true, "updateMany": true, "deleteOne": true, "deleteMany": true, "findOrCreate": true}
)

// jsORMModels lists the Sequelize ("sql") and Mongoose ("mongodb") model
// names declared in the repo's JS/TS files.
func (d *detector) jsORMModels() map[string]string {
	out := map[string]string{}
	for p, src := range d.in.Sources {
		if !isJSPath(p) || symbols.IsTestPath(p) {
			continue
		}
		if bytes.Contains(src, []byte("sequelize")) {
			for _, re := range []*regexp.Regexp{seqDefineRe, seqClassRe} {
				for _, m := range re.FindAllSubmatch(src, -1) {
					out[string(m[1])] = "sql"
				}
			}
		}
		if bytes.Contains(src, []byte("mongoose")) {
			for _, m := range mongooseRe.FindAllSubmatch(src, -1) {
				out[string(m[1])] = "mongodb"
			}
		}
	}
	return out
}

var (
	knexRe     = regexp.MustCompile(`^(?:this\.)?(\w+)\(\s*['"]([\w.]+)['"]\s*\)\.`)
	knexWrites = map[string]bool{"insert": true, "update": true, "del": true, "delete": true, "merge": true, "increment": true, "decrement": true, "truncate": true}
)

// chainRoot is the receiver a call chain starts from:
// "r.db.WithContext(ctx).Where(x).First" → "db".
func chainRoot(callee string) string {
	head, _, _ := strings.Cut(callee, "(")
	if i := strings.LastIndex(head, "."); i >= 0 {
		return lastSeg(head[:i])
	}
	return ""
}

func receiverOf(callee string) string {
	c := callee
	if i := strings.LastIndex(c, "."); i >= 0 {
		c = c[:i]
	} else {
		return ""
	}
	if i := strings.LastIndexAny(c, ".)"); i >= 0 {
		c = c[i+1:]
	}
	return c
}

func (d *detector) callEntries() {
	for _, c := range d.in.Facts.Calls {
		recv := receiverOf(c.Callee)
		ev := d.ev(c.Path, c.Line)
		if d.messagingEntry(c, recv, ev) {
			continue
		}
		switch {
		case d.jsRouteChain(c, ev), d.ktorRoute(c, ev):
		// Router registrations: r.Post("/x", h), app.get('/x', fn), app.MapGet("/x", ...), path("x/", view)
		case routeCallNames[c.Name] && len(c.Args) >= 2 && !c.New:
			d.routeCall(c, recv, ev)
		case d.routeObjects(c, ev), d.webFluxRoute(c, ev), d.flaskRestful(c, ev), d.drfRegister(c, recv, ev):
		// Kafka/Rabbit/SQS consumers by subscription
		case (c.Name == "Subscribe" || c.Name == "subscribe") && consumerRe.MatchString(c.Callee):
			broker := pickBroker(d.brokersIn(c.Path), c.Callee)
			if broker == "" {
				continue // no broker client imported: not a message subscription
			}
			hf := d.consumeLoop(c)
			for _, t := range d.topics(c) {
				d.addEntry(model.Entry{Kind: model.EntryConsumer, Topic: t, Broker: broker, Handler: d.funcName(hf), HandlerFunc: hf, Evidence: ev})
			}
		case c.Name == "KafkaConsumer" || c.Name == "AIOKafkaConsumer" || (c.Name == "NewReader" && strings.Contains(c.Callee, "kafka")):
			for _, t := range d.topics(c) {
				h, hf := d.consumerHandler(c)
				d.addEntry(model.Entry{Kind: model.EntryConsumer, Topic: t, Broker: "kafka", Handler: h, HandlerFunc: hf, Evidence: ev})
			}
		case c.Name == "BasicConsume" || c.Name == "basic_consume" || c.Name == "consume" && strings.Contains(strings.ToLower(recv), "channel"):
			for _, t := range d.topics(c) {
				h, hf := d.consumerHandler(c)
				d.addEntry(model.Entry{Kind: model.EntryConsumer, Topic: t, Broker: "rabbitmq", Handler: h, HandlerFunc: hf, Evidence: ev})
			}
		// Crons: scheduler.add_job(fn, "cron", hour=2), c.AddFunc("0 2 * * *", fn), cron.schedule("...", fn)
		case c.Name == "add_job" && len(c.Args) >= 2:
			trig, _ := d.res.Arg(c.Args[1], c.Func)
			if trig != "cron" && trig != "interval" {
				continue
			}
			var parts []string
			for _, a := range c.Args[2:] {
				if a.Key != "" {
					parts = append(parts, a.Key+"="+a.Value)
				}
			}
			d.addEntry(model.Entry{Kind: model.EntryCron, Schedule: trig + " " + strings.Join(parts, " "), Handler: lastSeg(c.Args[0].Value), Evidence: ev})
		case (c.Name == "AddFunc" || c.Name == "AddJob" || c.Name == "schedule") && len(c.Args) >= 2 && strings.Contains(strings.ToLower(c.Callee), "cron") || (c.Name == "AddFunc" && len(c.Args) >= 2):
			spec, _ := d.res.Arg(c.Args[0], c.Func)
			if !cronSpecRe.MatchString(strings.TrimSpace(spec)) && !strings.HasPrefix(spec, "@") {
				continue
			}
			d.addEntry(model.Entry{Kind: model.EntryCron, Schedule: spec, Handler: lastSeg(c.Args[1].Value), Evidence: ev})
		}
	}
}

// consumeNames are the calls that take the next message of a subscription.
var consumeNames = map[string]bool{"Consume": true, "consume": true, "Poll": true, "poll": true, "ReadMessage": true, "FetchMessage": true, "getMessages": true, "receive": true, "Receive": true}

// consumeLoop is the function that handles the messages of a subscription:
// the one that subscribes when it also takes them, else the function of
// the same file that takes them from the same consumer («_consumer.
// Subscribe(topic)» in the constructor, «_consumer.Consume(ct)» in the loop).
func (d *detector) consumeLoop(sub model.Call) string {
	recv := strings.TrimSuffix(sub.Callee, "."+sub.Name)
	found := ""
	for _, c := range d.in.Facts.Calls {
		if c.Path != sub.Path || !consumeNames[c.Name] || strings.TrimSuffix(c.Callee, "."+c.Name) != recv || c.Func == "" {
			continue
		}
		if c.Func == sub.Func {
			return sub.Func
		}
		if found == "" {
			found = c.Func
		}
	}
	if found != "" {
		return found
	}
	return sub.Func
}

func (d *detector) funcName(id string) string {
	if f, ok := d.funcs[id]; ok {
		return f.Name
	}
	return ""
}

// topics extracts topic names from a call's arguments.
func (d *detector) topics(c model.Call) []string {
	var out []string
	seen := map[string]bool{}
	add := func(t string) {
		if t != "" && !seen[t] && !strings.Contains(t, " ") {
			seen[t] = true
			out = append(out, t)
		}
	}
	for i, a := range c.Args {
		switch a.Kind {
		case "string", "ident", "template":
			if i > 0 && a.Key == "" && len(out) > 0 {
				continue
			}
			v, ok := d.res.Arg(a, c.Func)
			if a.Kind == "ident" && !ok {
				continue
			}
			if a.Key == "" || strings.Contains(strings.ToLower(a.Key), "topic") || strings.Contains(strings.ToLower(a.Key), "queue") {
				add(v)
			}
		case "object", "list", "other":
			for _, m := range topicKeyRe.FindAllStringSubmatch(a.Value, -1) {
				add(m[1])
			}
			if a.Kind == "list" {
				for _, m := range quotedRe.FindAllStringSubmatch(a.Value, -1) {
					add(m[1])
				}
			}
			for _, m := range topicIdent.FindAllStringSubmatch(a.Value, -1) {
				if v, ok := d.res.Ident(m[1], c.Func); ok {
					add(v)
				}
			}
		}
		if len(out) > 0 && i == 0 {
			break
		}
	}
	return out
}

func isGRPCInfra(svc string) bool {
	return grpcInfra[svc] || strings.EqualFold(svc, "health") || strings.EqualFold(svc, "reflection")
}

// addClient records where a gRPC client of a service is created.
func (d *detector) addClient(svc string, ev model.Evidence) {
	if d.generated(ev.Path) || symbols.IsTestPath(ev.Path) || isGRPCInfra(svc) {
		return
	}
	d.clients[svc] = ev
	if d.clientRoots == nil {
		d.clientRoots = map[string]map[string]bool{}
	}
	if d.clientRoots[svc] == nil {
		d.clientRoots[svc] = map[string]bool{}
	}
	d.clientRoots[svc][d.moduleRoot(ev.Path)] = true
}

// goTypes is the repo's Go declarations, built on first use.
func (d *detector) goTypes() *gotypes.Index {
	if d.gt == nil {
		d.gt = gotypes.Build(d.in.Sources)
	}
	return d.gt
}

// grpcServers finds gRPC service implementations.
var (
	goRegisterRe = regexp.MustCompile(`^Register(\w+)Server$`)
	// grpc-js: server.addService(pkg.Currency.service, {convert, …}) and
	// the generated form server.addService(CurrencyService, impl).
	jsAddServiceRe = regexp.MustCompile(`(?:^|\.)(\w+?)(?:Service)?\.service$|^(\w+?)Service$`)
	// Services of the gRPC runtime itself: not part of the system's API.
	grpcInfra   = map[string]bool{"Health": true, "ServerReflection": true}
	goGatewayRe = regexp.MustCompile(`^Register(\w+)Handler(?:FromEndpoint|Server|Client)?$`)
	pyAddRe     = regexp.MustCompile(`^add_(\w+)Servicer_to_server$`)
)

func (d *detector) grpcServers() {
	// grpc-gateway: the HTTP bindings of a service are served by the repo
	// that registers its gateway handler (Register<Svc>HandlerFromEndpoint,
	// Register<Svc>HandlerServer, Register<Svc>Handler).
	gateway := map[string]bool{}
	for _, c := range d.in.Facts.Calls {
		if m := goGatewayRe.FindStringSubmatch(c.Name); m != nil && !symbols.IsTestPath(c.Path) {
			gateway[m[1]] = true
		}
	}
	addRPCs := func(service, class, path string, line int, fw string) {
		if isGRPCInfra(service) || d.generated(path) {
			return
		}
		rpcs := d.in.Protos[service]
		ev := d.ev(path, line)
		root := d.moduleRoot(path)
		if len(rpcs) == 0 {
			d.addEntry(model.Entry{Kind: model.EntryGRPC, Service: service, Framework: fw, Evidence: ev})
			return
		}
		for _, r := range rpcs {
			// The method that serves the RPC: of the registered type when the
			// code names it, else the one written (not generated) in the
			// same program as the registration.
			fid := ""
			for _, f := range d.byName[strings.ToLower(r.Name)] {
				if f.Test || d.generated(f.Path) {
					continue
				}
				if class != "" && f.Class == class {
					fid = f.ID
					break
				}
				if class == "" && d.moduleRoot(f.Path) == root && (fid == "" || f.Path == path) {
					fid = f.ID
				}
			}
			e := model.Entry{Kind: model.EntryGRPC, Service: service, RPC: r.Name, Handler: r.Name, HandlerFunc: fid, Framework: fw, Evidence: ev}
			if f, ok := d.funcs[fid]; ok {
				e.Evidence = d.ev(f.Path, f.Start)
				e.Handler = f.Name
			}
			d.addEntry(e)
			if gateway[service] {
				for _, h := range r.HTTP {
					he := model.Entry{Kind: model.EntryHTTP, Method: h.Method, Route: DisplayRoute(h.Path), Service: service, RPC: r.Name,
						Handler: e.Handler, HandlerFunc: e.HandlerFunc, Framework: "grpc-gateway", Evidence: e.Evidence}
					d.addEntry(he)
				}
			}
		}
	}
	for _, c := range d.in.Facts.Classes {
		for _, b := range c.Bases {
			seg := lastSeg(b)
			switch {
			case strings.HasSuffix(seg, "ImplBase"): // Java
				addRPCs(strings.TrimSuffix(seg, "ImplBase"), c.Name, c.Path, c.Line, "grpc-java")
			case strings.HasSuffix(seg, "Base") && strings.Contains(b, ".") && strings.TrimSuffix(seg, "Base") == lastSeg(strings.TrimSuffix(b, "."+seg)): // C# X.XBase
				addRPCs(strings.TrimSuffix(seg, "Base"), c.Name, c.Path, c.Line, "Grpc.AspNetCore")
			case strings.HasSuffix(seg, "Servicer"): // Python
				addRPCs(strings.TrimSuffix(seg, "Servicer"), c.Name, c.Path, c.Line, "grpcio")
			}
		}
	}
	for _, c := range d.in.Facts.Calls {
		if m := goRegisterRe.FindStringSubmatch(c.Name); m != nil {
			// pb.RegisterXServer(srv, impl): impl's declared type owns the methods.
			class := ""
			if len(c.Args) >= 2 && c.Args[1].Kind == "ident" {
				f := d.funcs[c.Func]
				class = d.goTypes().TypeOf(c.Path, f.Name, f.Class, c.Args[1].Value)
			} else if len(c.Args) >= 2 {
				class = goLitTypeRe.FindString(strings.TrimLeft(c.Args[1].Value, "&"))
				if i := strings.LastIndex(class, "."); i >= 0 {
					class = class[i+1:]
				}
			}
			addRPCs(m[1], class, c.Path, c.Line, "grpc-go")
		}
		if m := pyAddRe.FindStringSubmatch(c.Name); m != nil {
			addRPCs(m[1], "", c.Path, c.Line, "grpcio")
		}
		if c.Name == "addService" && len(c.Args) >= 1 && isJSPath(c.Path) {
			if m := jsAddServiceRe.FindStringSubmatch(strings.TrimSpace(c.Args[0].Value)); m != nil {
				svc := m[1] + m[2]
				if _, ok := d.in.Protos[svc]; !ok {
					if _, ok := d.in.Protos[svc+"Service"]; ok {
						svc += "Service"
					}
				}
				if len(d.in.Protos[svc]) > 0 {
					addRPCs(svc, "", c.Path, c.Line, "grpc-js")
				}
			}
		}
	}
}

var nextRouteRe = regexp.MustCompile(`(?:^|/)app/(.*)/route\.(?:ts|js|tsx|jsx)$`)
var nextPagesAPIRe = regexp.MustCompile(`(?:^|/)pages/(api/.*)\.(?:ts|js)$`)

// nextRoutes finds Next.js route handlers (app/**/route.ts exporting GET/POST…).
func (d *detector) nextRoutes() {
	for _, f := range d.in.Facts.Functions {
		if m := nextRouteRe.FindStringSubmatch(f.Path); m != nil {
			if method := httpVerbs[strings.ToLower(f.Name)]; method != "" && f.Name == strings.ToUpper(f.Name) {
				route := "/" + regexp.MustCompile(`\(([^)]*)\)/?`).ReplaceAllString(m[1], "")
				d.addEntry(model.Entry{Kind: model.EntryHTTP, Method: method, Route: DisplayRoute(strings.NewReplacer("[", "{", "]", "}").Replace(route)), Handler: f.Name, HandlerFunc: f.ID, Framework: "Next.js", Evidence: d.ev(f.Path, f.Start)})
			}
		}
		if m := nextPagesAPIRe.FindStringSubmatch(f.Path); m != nil && f.Name == "handler" {
			d.addEntry(model.Entry{Kind: model.EntryHTTP, Method: "ANY", Route: DisplayRoute("/" + strings.NewReplacer("[", "{", "]", "}").Replace(strings.TrimSuffix(m[1], "/index"))), Handler: f.Name, HandlerFunc: f.ID, Framework: "Next.js", Evidence: d.ev(f.Path, f.Start)})
		}
	}
}

func (d *detector) addOut(o model.Outbound) {
	if symbols.IsTestPath(o.Evidence.Path) {
		return
	}
	// A generated gRPC stub declares the call; the program makes it elsewhere.
	// (A generated HTTP client is where the route is written: it stays.)
	if o.Kind == model.OutGRPC && (isGRPCInfra(o.Service) || d.generated(o.Evidence.Path)) {
		return
	}
	o.Repo = d.in.Repo
	if o.Route != "" {
		o.RouteKey = NormalizeRoute(o.Route)
	}
	o.ID = fmt.Sprintf("%s:out:%s:%s:%d:%s%s%s", d.in.Repo, o.Kind, o.Evidence.Path, o.Evidence.Line, o.RPC, o.Topic, o.RouteKey)
	if d.seenOut[o.ID] {
		return
	}
	d.seenOut[o.ID] = true
	d.out.Outbounds = append(d.out.Outbounds, o)
}

var (
	goNewClientRe = regexp.MustCompile(`^New(\w+)Client$`)
	goLitTypeRe   = regexp.MustCompile(`^[\w.]+`)
	// new pkg.CurrencyService(addr, creds) (grpc-js, proto-loader) and
	// new CurrencyServiceClient(addr, creds) (generated).
	jsGrpcClientRe = regexp.MustCompile(`(?:^|\.)(\w+?)(?:Client)?$`)
	javaStubRe     = regexp.MustCompile(`(\w+)Grpc\.new(?:Blocking|Future)?Stub$`)
	pyStubRe       = regexp.MustCompile(`^(\w+)Stub$`)
	csClientRe     = regexp.MustCompile(`^(\w+)\.(\w+)Client$`)
	httpNames      = map[string]string{
		"getForObject": "GET", "getForEntity": "GET", "postForObject": "POST", "postForEntity": "POST", "exchange": "", "put": "PUT", "delete": "DELETE", "patch": "PATCH",
		"GetAsync": "GET", "PostAsync": "POST", "PutAsync": "PUT", "DeleteAsync": "DELETE", "PatchAsync": "PATCH", "GetFromJsonAsync": "GET",
		"PostAsJsonAsync": "POST", "PutAsJsonAsync": "PUT", "GetStringAsync": "GET", "SendAsync": "",
		"get": "GET", "post": "POST", "head": "HEAD", "request": "",
	}
	csRelRouteRe = regexp.MustCompile(`^[A-Za-z_][\w\-]*(?:/[\w\-{}.]*)*(?:\?.*)?$`)
	jqueryHTTP   = map[string]string{"get": "GET", "getJSON": "GET", "post": "POST", "ajax": "GET", "load": "GET"}
	methodInOpts = regexp.MustCompile(`(?i)method\s*:\s*["'](\w+)["']`)
	dbWriteNames = map[string]bool{
		"save": true, "saveAll": true, "saveAndFlush": true, "insert": true, "update": true, "delete": true, "persist": true, "merge": true,
		"SaveChanges": true, "SaveChangesAsync": true, "Add": true, "AddAsync": true, "Remove": true, "Update": true,
		"Exec": true, "ExecContext": true, "commit": true, "begin": true, "add": true, "create": true, "upsert": true,
		"executeUpdate": true, "ExecuteSqlRaw": true, "Create": true, "Save": true, "Updates": true, "Delete": true, "FirstOrCreate": true, "remove": true, "softDelete": true,
		// sqlx and Dapper
		"NamedExec": true, "NamedExecContext": true, "MustExec": true, "ExecuteAsync": true,
	}
	dbReadNames = map[string]bool{
		"findAll": true, "findById": true, "findOne": true, "findBy": true, "Find": true, "FindAsync": true, "query": true, "Query": true,
		"QueryRow": true, "QueryContext": true, "QueryRowContext": true, "execute": true, "executemany": true, "connect": true,
		"findMany": true, "findUnique": true, "findFirst": true, "queryForObject": true, "queryForList": true, "ToListAsync": true, "FirstOrDefaultAsync": true,
		"First": true, "Scan": true, "Pluck": true, "Take": true, "Last": true,
		"find": true, "findOneBy": true, "findOneOrFail": true, "findAndCount": true, "getMany": true, "getOne": true,
		// sqlx and Dapper
		"SelectContext": true, "GetContext": true, "NamedQuery": true, "NamedQueryContext": true,
		"QueryAsync": true, "QueryFirstOrDefaultAsync": true, "QuerySingleOrDefaultAsync": true, "QueryFirstAsync": true, "ExecuteScalarAsync": true,
	}
	dbRecvRe = regexp.MustCompile(`(?i)(repository|repo|dao|^_?db$|dbcontext|_context$|^context$|^_?conn(?:ection)?$|^gdb$|^cursor$|^cur$|^session$|^engine$|^pool$|^tx$|jdbcTemplate|entityManager|prisma|knex|^sequelize$|datasource$|^db\b)`)
)

var (
	pySessionOps = map[string]bool{"exec": true, "get": true, "scalars": true, "scalar": true, "execute": true, "query": true, "get_one": true}
	pySessionRe  = regexp.MustCompile(`(?i)(?:^|\.)(?:db_?)?session\.\w+$|^db\.\w+$`)
)

// IsDBWrite reports whether a db outbound looks like a write.
func IsDBWrite(name string) bool { return dbWriteNames[name] }

func (d *detector) dbKind() string {
	// The engine the code opens: pgxpool.New, sql.Open("mysql", …).
	if ks := d.goOpenedEngines(); len(ks) == 1 {
		return ks[0]
	}
	// Drivers the code actually imports win over manifests and compose files.
	seen := map[string]bool{}
	var kinds []string
	for _, im := range d.in.Facts.Imports {
		if k := DriverKind(im.Module); k != "" && !sideStore(k) && !seen[k] && !symbols.IsTestPath(im.Path) {
			seen[k] = true
			kinds = append(kinds, k)
		}
	}
	if len(kinds) == 1 {
		return kinds[0]
	}
	// What the ORM is configured with says the engine: Prisma's datasource
	// provider, the dialect of Sequelize, TypeORM, Knex or Drizzle.
	if k := d.ormProvider(); k != "" {
		return k
	}
	for _, i := range d.in.Config.Infra {
		switch i.Kind {
		case "postgres", "mysql", "mongodb", "sqlserver":
			return i.Kind
		}
	}
	for _, dep := range d.in.Config.Dependencies {
		n := strings.ToLower(dep.Name)
		switch {
		case strings.Contains(n, "postgres") || strings.Contains(n, "npgsql") || strings.Contains(n, "psycopg") || strings.Contains(n, "jackc/pgx") || n == "pg" || strings.Contains(n, "asyncpg"):
			return "postgres"
		case strings.Contains(n, "mysql"):
			return "mysql"
		case strings.Contains(n, "mongo"):
			return "mongodb"
		}
	}
	return "db"
}

var (
	prismaProviderRe = regexp.MustCompile(`(?s)datasource\s+\w+\s*\{[^}]*?\bprovider\s*=\s*"(\w+)"`)
	ormDialectRe     = regexp.MustCompile(`\b(?:dialect|client)\s*:\s*["'](postgres(?:ql)?|pg|mysql2?|mariadb|sqlite3?|better-sqlite3|mssql|mongodb|cockroachdb)["']|\btype\s*:\s*["'](postgres|mysql|mariadb|sqlite|better-sqlite3|mssql|mongodb|cockroachdb)["']`)
	ormEngines       = map[string]string{"postgresql": "postgres", "postgres": "postgres", "pg": "postgres", "cockroachdb": "postgres", "mysql": "mysql", "mysql2": "mysql", "mariadb": "mysql",
		"sqlite": "sqlite", "sqlite3": "sqlite", "better-sqlite3": "sqlite", "sqlserver": "sqlserver", "mssql": "sqlserver", "mongodb": "mongodb"}
)

// ormProvider returns the engine the repo's ORM configuration names, when
// every configuration names the same one.
func (d *detector) ormProvider() string {
	found := map[string]bool{}
	for p, b := range d.in.Sources {
		if symbols.IsTestPath(p) {
			continue
		}
		switch {
		case strings.HasSuffix(p, ".prisma"):
			if m := prismaProviderRe.FindSubmatch(b); m != nil {
				found[ormEngines[strings.ToLower(string(m[1]))]] = true
			}
		case isJSPath(p) && len(b) < 200_000 && (bytes.Contains(b, []byte("dialect")) || bytes.Contains(b, []byte("DataSource")) || bytes.Contains(b, []byte("knex"))):
			for _, m := range ormDialectRe.FindAllSubmatch(b, 5) {
				found[ormEngines[strings.ToLower(string(m[1])+string(m[2]))]] = true
			}
		}
	}
	delete(found, "")
	if len(found) != 1 {
		return ""
	}
	for k := range found {
		return k
	}
	return ""
}

func (d *detector) outbounds() {
	repoDB := d.dbKind()
	fileDB := map[string]string{}
	for _, im := range d.in.Facts.Imports {
		if k := DriverKind(im.Module); k != "" && !sideStore(k) {
			if prev, ok := fileDB[im.Path]; ok && prev != k {
				k = "" // several drivers in one file: fall back to the repo's
			}
			fileDB[im.Path] = k
		}
	}
	ormModels := d.jsORMModels()
	wrapper := d.localDBWrappers(repoDB)
	d.res.Declared = d.declaredValue
	stubMods := d.stubModules()
	defer func() { d.res.File = "" }()
	for _, c := range d.in.Facts.Calls {
		if f, ok := d.funcs[c.Func]; ok && f.Test {
			continue
		}
		d.res.File = c.Path
		recv := receiverOf(c.Callee)
		ev := d.ev(c.Path, c.Line)
		// gRPC client stubs
		if m := goNewClientRe.FindStringSubmatch(c.Name); m != nil && (len(d.in.Protos[m[1]]) > 0 || strings.Contains(c.Callee, "pb.")) {
			d.addClient(m[1], ev)
			d.addOut(model.Outbound{Kind: model.OutGRPC, Service: m[1], FromFunc: c.Func, Resolved: true, Evidence: ev})
			continue
		}
		if m := javaStubRe.FindStringSubmatch(c.Callee); m != nil {
			d.addClient(m[1], ev)
			d.addOut(model.Outbound{Kind: model.OutGRPC, Service: m[1], FromFunc: c.Func, Resolved: true, Evidence: ev})
			continue
		}
		if c.New {
			if m := csClientRe.FindStringSubmatch(c.Callee); m != nil && m[1] == m[2] {
				d.addClient(m[1], ev)
				d.addOut(model.Outbound{Kind: model.OutGRPC, Service: m[1], FromFunc: c.Func, Resolved: true, Evidence: ev})
				continue
			}
		}
		if m := pyStubRe.FindStringSubmatch(c.Name); m != nil && len(d.in.Protos[m[1]]) > 0 {
			d.addClient(m[1], ev)
			d.addOut(model.Outbound{Kind: model.OutGRPC, Service: m[1], FromFunc: c.Func, Resolved: true, Evidence: ev})
			continue
		}
		if c.New && isJSPath(c.Path) {
			if m := jsGrpcClientRe.FindStringSubmatch(c.Callee); m != nil && len(d.in.Protos[m[1]]) > 0 && !isGRPCInfra(m[1]) {
				d.addClient(m[1], ev)
				d.addOut(model.Outbound{Kind: model.OutGRPC, Service: m[1], FromFunc: c.Func, Resolved: true, Evidence: ev})
				continue
			}
		}
		if svc := d.externalStub(c, stubMods); svc != "" {
			d.noteStub(c, svc)
			d.addClient(svc, ev)
			d.addOut(model.Outbound{Kind: model.OutGRPC, Service: svc, FromFunc: c.Func, Resolved: true, Evidence: ev})
			continue
		}
		// Go: a value of a catalogued SDK (S3, Redis, MongoDB, Stripe…),
		// by the type the code declares.
		handled, lib := d.goSDKOut(c, recv, ev)
		d.goMethodValues(c, ev)
		if handled {
			continue
		}
		if !handled && lib.Cat == "" {
			if handled, lib = d.csSDKOut(c, recv, ev); handled {
				continue
			}
		}
		if !handled && lib.Cat == "" {
			if handled, lib = d.importSDKOut(c, recv, ev); handled {
				continue
			}
		}
		// HTTP clients
		if o, ok := d.httpCall(c, recv); ok {
			o.Evidence = ev
			d.addOut(o)
			continue
		}
		// Producers (import-gated, see messaging.go)
		if d.messagingOut(c, recv, ev) {
			continue
		}
		// Sequelize / Mongoose models: Book.findByPk(id), User.find({})
		if kind, ok := ormModels[recv]; ok && isJSPath(c.Path) && ormModelOps[c.Name] {
			dbk := kind
			if dbk == "sql" {
				dbk = repoDB
				if k := fileDB[c.Path]; k != "" {
					dbk = k
				}
			}
			access := "read"
			if dbWriteNames[c.Name] || ormModelWrites[c.Name] {
				access = "write"
			}
			d.addOut(model.Outbound{Kind: model.OutDB, DB: dbk, Method: c.Name, Access: access, FromFunc: c.Func, Resolved: dbk != "db", Evidence: ev})
			continue
		}
		// Django ORM: Article.objects.filter(pk=pk)
		if strings.HasSuffix(c.Path, ".py") && strings.Contains(c.Callee, ".objects.") && !strings.Contains(c.Callee, "(") {
			d.addOut(model.Outbound{Kind: model.OutDB, DB: repoDB, Method: c.Name, FromFunc: c.Func, Resolved: repoDB != "db", Evidence: ev})
			continue
		}
		// Knex query builder: db('users').where({ id }).first()
		if m := knexRe.FindStringSubmatch(c.Callee); m != nil && isJSPath(c.Path) && dbRecvRe.MatchString(m[1]) {
			dbk := repoDB
			if k := fileDB[c.Path]; k != "" {
				dbk = k
			}
			access := "read"
			if knexWrites[c.Name] {
				access = "write"
			}
			d.addOut(model.Outbound{Kind: model.OutDB, DB: dbk, Method: c.Name, Tables: []string{m[2]}, Access: access, FromFunc: c.Func, Resolved: dbk != "db", Evidence: ev})
			continue
		}
		// SQLAlchemy / SQLModel sessions: «session.exec(select(Item))»,
		// «session.get(Item, id)», «db.session.scalars(…)». A session is
		// also what HTTP clients call theirs, so the call must name a model.
		if strings.HasSuffix(c.Path, ".py") && pySessionOps[c.Name] && len(d.db.pyModels) > 0 && pySessionRe.MatchString(c.Callee) {
			if tables, access, _ := d.dbTables(c, recv); len(tables) > 0 {
				d.addOut(model.Outbound{Kind: model.OutDB, DB: repoDB, Method: c.Name, Tables: tables, Access: access, FromFunc: c.Func, Resolved: repoDB != "db", Evidence: ev})
				continue
			}
		}
		// A Spring Data repository of the repo: its declared type says it is
		// the database, whatever the field or the method is called.
		if tables, access, sql, ok := d.javaRepoAccess(c, recv); ok {
			d.addOut(model.Outbound{Kind: model.OutDB, DB: repoDB, Method: c.Name, Tables: tables, Access: access, SQL: sql, FromFunc: c.Func, Resolved: repoDB != "db", Evidence: ev})
			continue
		}
		// Database access
		if recv == "" && strings.Contains(c.Callee, ").") {
			recv = chainRoot(c.Callee) // GORM: r.db.WithContext(ctx).First(&u)
		}
		byName := (dbWriteNames[c.Name] || dbReadNames[c.Name]) && (dbRecvRe.MatchString(recv) || gormTableRe.MatchString(c.Callee)) ||
			(strings.HasPrefix(c.Callee, "_db.") || strings.HasPrefix(c.Callee, "db.")) && (dbWriteNames[c.Name] || dbReadNames[c.Name])
		// C# with the Roslyn index: the receiver's real type decides, not
		// its name. «_repo.QueryAsync(…)» on a client from a package is a
		// call to that client; on an NpgsqlConnection (Dapper) or a
		// DbContext it is the database.
		// Entity Framework: the query is over an entity of the repo, whatever
		// the variable that holds it is called.
		if strings.HasSuffix(c.Path, ".cs") && d.in.CS != nil && efOps[c.Name] != "" {
			if ci, ok := d.in.CS.Lookup(c.Path, c.Line, c.Name); ok && d.efAccess(c, ci, repoDB, ev) {
				continue
			}
		}
		if strings.HasSuffix(c.Path, ".cs") && d.in.CS != nil && (dbWriteNames[c.Name] || dbReadNames[c.Name]) {
			if ci, ok := d.in.CS.Lookup(c.Path, c.Line, c.Name); ok {
				switch v, typ := csClassify(ci); v {
				case csDriver:
					byName = true
				case csOwnCode:
					if tables, access, sql := d.dbTables(c, recv); byName && (sql != "" || len(tables) > 0) {
						d.out.DBVia = append(d.out.DBVia, model.Outbound{Kind: model.OutDB, Method: c.Name, Tables: tables, Access: access, SQL: sql, FromFunc: c.Func, Via: typ + "." + c.Name, Evidence: ev})
					}
					continue
				case csExternal:
					d.cs.add(typ, ci, ev)
					d.out.ClientCalls = append(d.out.ClientCalls, model.ClientCall{Type: typ, Method: c.Name, FromFunc: c.Func, Evidence: ev})
					continue
				case csRuntime:
					continue
				}
			}
		}
		// «_db.QueryAsync(sql)» on a method this repo implements itself is a
		// call into its own code (a data-gateway client, say), not a driver.
		if via := wrapper(c); byName && via != "" {
			if tables, access, sql := d.dbTables(c, recv); sql != "" || len(tables) > 0 {
				d.out.DBVia = append(d.out.DBVia, model.Outbound{Kind: model.OutDB, Method: c.Name, Tables: tables, Access: access, SQL: sql, FromFunc: c.Func, Via: via, Evidence: ev})
			}
			continue
		}
		// Go: the receiver is a value of a SQL library (database/sql, pgx,
		// sqlx, GORM), whatever its name.
		if lib.Cat == sdk.CatSQL && (dbWriteNames[c.Name] || dbReadNames[c.Name]) {
			byName = true
		}
		if byName || strings.HasPrefix(c.Callee, "prisma.") || strings.HasPrefix(c.Callee, "jdbcTemplate.") {
			tables, access, sql := d.dbTables(c, recv)
			dbk := repoDB
			if k := fileDB[c.Path]; k != "" {
				dbk = k
			}
			if lib.Cat == sdk.CatSQL && lib.Kind != "" {
				dbk = lib.Kind // pgx is PostgreSQL
			}
			d.addOut(model.Outbound{Kind: model.OutDB, DB: dbk, Method: c.Name, Tables: tables, Access: access, SQL: sql, FromFunc: c.Func, Resolved: dbk != "db", Evidence: ev})
		}
	}
	// gRPC RPC calls on known clients: h.invoices.CreateInvoice(ctx, req)
	for svc, clientEv := range d.clients {
		rpcs := d.in.Protos[svc]
		for _, c := range d.in.Facts.Calls {
			if !strings.Contains(c.Callee, ".") || c.New {
				continue
			}
			// In a repo of several programs, the call is of the program that
			// creates the client.
			if !d.clientRoots[svc][d.moduleRoot(c.Path)] || d.generated(c.Path) {
				continue
			}
			for _, r := range rpcs {
				name := c.Name
				if strings.HasSuffix(c.Path, ".cs") {
					name = strings.TrimSuffix(name, "Async") // the generated client has both
				}
				if strings.EqualFold(name, r.Name) && !strings.HasPrefix(c.Callee, "super.") {
					// Skip the server implementation calling itself.
					// (In Go the receiver's type decides, below: «getProduct» in
					// rpc.go calling the client's GetProduct is a call.)
					if f, ok := d.funcs[c.Func]; ok && !strings.HasSuffix(c.Path, ".go") && strings.EqualFold(f.Name, r.Name) && strings.Contains(f.Path, "rpc") {
						continue
					}
					if strings.HasSuffix(c.Path, ".go") && d.goNotStub(c, svc) {
						continue
					}
					d.addOut(model.Outbound{Kind: model.OutGRPC, Service: svc, RPC: r.Name, Host: d.grpcHost[svc], FromFunc: c.Func, Resolved: true, Evidence: d.ev(c.Path, c.Line)})
				}
			}
		}
		_ = clientEv
	}
}

func (d *detector) httpCall(c model.Call, recv string) (model.Outbound, bool) {
	var urlArg *model.Arg
	jq := false
	method := ""
	prefix := ""
	lname := c.Name
	var own model.Arg
	ownOK := false
	if isJSPath(c.Path) {
		own, method, prefix, ownOK = d.jsClientCall(c, recv)
	}
	if strings.HasSuffix(c.Path, ".cs") {
		own, method, ownOK = d.csRequestMessage(c)
	}
	if strings.HasSuffix(c.Path, ".dart") {
		if own, ownOK = dartURL(c, recv); ownOK {
			method = httpVerbs[strings.ToLower(lname)]
		}
	}
	switch {
	case ownOK:
		urlArg = &own
	case c.Callee == "fetch" || c.Callee == "window.fetch" || c.Callee == "globalThis.fetch":
		if len(c.Args) == 0 {
			return model.Outbound{}, false
		}
		urlArg = &c.Args[0]
		method = "GET"
		if len(c.Args) > 1 {
			if m := methodInOpts.FindStringSubmatch(c.Args[1].Value); m != nil {
				method = strings.ToUpper(m[1])
			}
		}
	case isJSPath(c.Path) && (recv == "$" || recv == "jQuery") && jqueryHTTP[lname] != "":
		if len(c.Args) == 0 || c.Args[0].Kind == "object" {
			return model.Outbound{}, false // $.ajax({...}): url and type inside the options
		}
		urlArg = &c.Args[0]
		method = jqueryHTTP[lname]
		jq = true
	case c.Callee == "axios" || strings.HasPrefix(c.Callee, "axios."):
		if len(c.Args) == 0 {
			return model.Outbound{}, false
		}
		urlArg = &c.Args[0]
		method = httpVerbs[strings.ToLower(lname)]
		if method == "" {
			if c.Callee != "axios" && lname != "request" {
				return model.Outbound{}, false // axios.create(…), axios.isAxiosError(…)
			}
			method = "GET"
		}
	case strings.HasSuffix(c.Path, ".go") && recv == "http" && (lname == "Get" || lname == "Post" || lname == "Head" || lname == "PostForm"):
		if len(c.Args) == 0 {
			return model.Outbound{}, false
		}
		urlArg = &c.Args[0]
		method = strings.ToUpper(strings.TrimSuffix(lname, "Form"))
	case strings.HasSuffix(c.Path, ".go") && recv == "http" && (lname == "NewRequest" || lname == "NewRequestWithContext"):
		i := 0
		if lname == "NewRequestWithContext" {
			i = 1
		}
		if len(c.Args) < i+2 {
			return model.Outbound{}, false
		}
		mv, ok := d.res.Arg(c.Args[i], c.Func)
		if !ok || mv == "" { // http.MethodPost is a stdlib constant, not in the repo
			mv = strings.ToUpper(strings.TrimPrefix(lastSeg(c.Args[i].Value), "Method"))
		}
		method = strings.ToUpper(mv)
		urlArg = &c.Args[i+1]
	case strings.HasSuffix(c.Path, ".py") && httpVerbs[lname] != "" && (recv == "requests" || recv == "httpx" || d.pyHTTPSession(c.Path, recv, c.Callee)):
		if len(c.Args) == 0 {
			return model.Outbound{}, false
		}
		urlArg = &c.Args[0]
		for i := range c.Args {
			if c.Args[i].Key == "url" {
				urlArg = &c.Args[i] // requests.post(json=body, url=…)
			}
		}
		method = httpVerbs[lname]
	case strings.HasSuffix(c.Path, ".java") && strings.Contains(strings.ToLower(recv), "resttemplate") && httpNames[lname] != "" || lname == "exchange" && strings.Contains(strings.ToLower(recv), "resttemplate"):
		if len(c.Args) == 0 {
			return model.Outbound{}, false
		}
		urlArg = &c.Args[0]
		method = httpNames[lname]
		if lname == "exchange" && len(c.Args) > 1 {
			method = strings.ToUpper(lastSeg(c.Args[1].Value))
		}
	case strings.HasSuffix(c.Path, ".java") && lname == "uri":
		if len(c.Args) == 0 {
			return model.Outbound{}, false
		}
		urlArg = &c.Args[0]
		method = "GET"
		for _, v := range []string{"post", "put", "delete", "patch"} {
			if strings.Contains(c.Callee, "."+v+"(") {
				method = strings.ToUpper(v)
			}
		}
	case strings.HasSuffix(c.Path, ".cs") && regexp.MustCompile(`(?i)(client|http)`).MatchString(recv) && strings.HasSuffix(lname, "Async") && httpNames[lname] != "":
		if len(c.Args) == 0 {
			return model.Outbound{}, false
		}
		urlArg = &c.Args[0]
		method = httpNames[lname]
	default:
		return model.Outbound{}, false
	}
	u, ok := d.res.Arg(*urlArg, c.Func)
	if u == "" {
		return model.Outbound{}, false
	}
	if prefix != "" && !strings.Contains(u, "://") && !strings.HasPrefix(u, "${") {
		u = strings.TrimRight(prefix, "/") + "/" + strings.TrimLeft(u, "/")
		ok = ok && !strings.Contains(prefix, "${")
	}
	if isJSPath(c.Path) {
		if w := d.jsWrap[d.funcs[c.Func].Name]; w.fn == c.Func && w.fn != "" && strings.Contains(u, "${"+w.param+"}") {
			return model.Outbound{}, false // the wrapper itself: its callers make the calls
		}
	}
	// .NET HttpClient with a BaseAddress takes relative routes: «query»,
	// «orders/{id}» are /query and /orders/{id} on that base.
	if strings.HasSuffix(c.Path, ".cs") && !strings.HasPrefix(u, "${") && csRelRouteRe.MatchString(tmplRe.ReplaceAllString(u, "{x}")) {
		u = "/" + u
	}
	host, path, base := SplitURL(u)
	if host == "" && strings.HasSuffix(c.Path, ".go") {
		// The base of the URL is a field, a constant or a helper: the
		// value the code assigns to it.
		if full, found := d.goURL(c, *urlArg); found {
			u, ok = full, true
			host, path, base = SplitURL(u)
		} else if strings.HasPrefix(full, "${") && base == "" {
			_, path, base = SplitURL(full) // the variable that holds the base
		}
	}
	if host == "" && base != "" {
		if full, found := d.springURL(c.Path, u, base); found {
			u = full
			host, path, base = SplitURL(u)
		}
	}
	if host == "" && path == "" && base == "" || jq && host == "" && strings.Trim(path, "/") == "" {
		return model.Outbound{}, false // jQuery $.get(url): nothing of the URL is known
	}
	if method == "" {
		method = "GET"
	}
	return model.Outbound{
		Kind: model.OutHTTP, Method: method, URL: u, Host: host, Route: DisplayRoute(path), BaseRef: base,
		FromFunc: c.Func, Resolved: ok && host != "",
	}, true
}

var statusNames = map[string]int{
	"StatusOK": 200, "StatusCreated": 201, "StatusAccepted": 202, "StatusNoContent": 204, "StatusFound": 302,
	"StatusBadRequest": 400, "StatusUnauthorized": 401, "StatusForbidden": 403, "StatusNotFound": 404, "StatusConflict": 409,
	"StatusUnprocessableEntity": 422, "StatusInternalServerError": 500, "StatusBadGateway": 502, "StatusServiceUnavailable": 503,
	"StatusGatewayTimeout": 504,
	"OK":                   200, "CREATED": 201, "ACCEPTED": 202, "NO_CONTENT": 204, "BAD_REQUEST": 400, "UNAUTHORIZED": 401, "FORBIDDEN": 403,
	"NOT_FOUND": 404, "CONFLICT": 409, "INTERNAL_SERVER_ERROR": 500, "BAD_GATEWAY": 502,
}

var (
	statusNameRe = regexp.MustCompile(`(?:http\.|HttpStatus\.|status\.HTTP_)(Status\w+|[A-Z_]+)`)
	statusNumRe  = regexp.MustCompile(`(?:status(?:_code)?\s*[(=:]\s*|StatusCode\(|WriteHeader\()\s*(\d{3})`)
	csResultRe   = regexp.MustCompile(`\b(Ok|Created|NotFound|BadRequest|Conflict|NoContent|Unauthorized)\(`)
	csResultCode = map[string]int{"Ok": 200, "Created": 201, "NotFound": 404, "BadRequest": 400, "Conflict": 409, "NoContent": 204, "Unauthorized": 401}
)

var guardRe = regexp.MustCompile(`^(?:\}\s*)?(?:if|else if|elif|else|catch|except|case|when|unless|default)\b`)

// guardOf is the branch a line of a function is under: the nearest «if»,
// «catch», «except» or «case» on that line or the three above it.
func guardOf(lines []string, at int) string {
	for i := at; i >= 0 && i >= at-3; i-- {
		t := strings.TrimSpace(lines[i])
		if !guardRe.MatchString(t) {
			continue
		}
		t = strings.TrimSpace(strings.TrimPrefix(t, "}"))
		if j := strings.Index(t, "{"); j > 0 && i == at {
			t = t[:j] // «if (x == null) { return NotFound(); }»
		}
		t = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(t), "{:"))
		if t == "else" || t == "default" {
			continue
		}
		if r := []rune(t); len(r) > 70 {
			t = string(r[:69]) + "…"
		}
		return t
	}
	return ""
}

// statusCodes records the HTTP status codes each HTTP handler can return.
func (d *detector) statusCodes() {
	for _, e := range d.out.Entries {
		if e.Kind != model.EntryHTTP || e.HandlerFunc == "" {
			continue
		}
		f, ok := d.funcs[e.HandlerFunc]
		if !ok {
			continue
		}
		lines := strings.Split(string(d.in.Sources[f.Path]), "\n")
		if f.End > len(lines) {
			continue
		}
		body := strings.Join(lines[f.Start-1:f.End], "\n")
		seen := map[int]bool{}
		var codes []int
		var exits []model.Exit
		add := func(c, off int) {
			if c < 100 || c >= 600 || seen[c] {
				return
			}
			seen[c] = true
			codes = append(codes, c)
			if c >= 400 {
				rel := strings.Count(body[:off], "\n")
				exits = append(exits, model.Exit{Code: c, Line: f.Start + rel, When: guardOf(lines[f.Start-1:f.End], rel)})
			}
		}
		for _, m := range statusNameRe.FindAllStringSubmatchIndex(body, -1) {
			name := body[m[2]:m[3]]
			if c, ok := statusNames[name]; ok {
				add(c, m[0])
			} else if n, err := strconv.Atoi(strings.SplitN(name, "_", 2)[0]); err == nil {
				add(n, m[0])
			}
		}
		for _, m := range statusNumRe.FindAllStringSubmatchIndex(body, -1) {
			n, _ := strconv.Atoi(body[m[2]:m[3]])
			add(n, m[0])
		}
		if strings.HasSuffix(f.Path, ".cs") {
			for _, m := range csResultRe.FindAllStringSubmatchIndex(body, -1) {
				add(csResultCode[body[m[2]:m[3]]], m[0])
			}
		}
		sort.Slice(exits, func(i, j int) bool { return exits[i].Line < exits[j].Line })
		if len(exits) > 0 {
			d.out.Exits[f.ID] = exits
		}
		sort.Ints(codes)
		if len(codes) > 0 {
			d.out.StatusCodes[f.ID] = codes
		}
	}
}

// pyHTTPSession: a «session»/«client» receiver is an HTTP client only in a
// file that imports one (requests, httpx, aiohttp…). SQLAlchemy's
// «db.session.delete(x)» / «session.get(Model, id)» are not HTTP calls.
func (d *detector) pyHTTPSession(path, recv, callee string) bool {
	l := strings.ToLower(recv)
	if !strings.HasSuffix(l, "session") && !strings.HasSuffix(l, "client") {
		return false
	}
	// Flask-SQLAlchemy / SQLAlchemy: db.session.*, self.db.session.*
	if full := strings.ToLower(callee); strings.Contains(full, "db.session.") || strings.HasPrefix(full, "db_session.") {
		return false
	}
	for _, im := range d.in.Facts.Imports {
		if im.Path != path {
			continue
		}
		switch strings.SplitN(im.Module, ".", 2)[0] {
		case "requests", "httpx", "aiohttp", "urllib3", "niquests":
			return true
		}
	}
	return false
}

// localDBWrappers reports, for a call matched as database access by its
// method name alone (QueryAsync, ExecuteAsync, Create…), whether it goes to
// a method the repo implements itself rather than to a driver: when that
// implementation makes HTTP calls (a client of a data gateway) or when the
// repo has no database driver or ORM at all. Flows still follow the call
// into the wrapper, where the real outbound is detected.
func (d *detector) localDBWrappers(repoDB string) func(model.Call) string {
	byName := map[string][]string{} // method name -> function IDs (non-test)
	for id, f := range d.funcs {
		if !f.Test {
			byName[f.Name] = append(byName[f.Name], id)
		}
	}
	httpIn := map[string]bool{}
	for _, c := range d.in.Facts.Calls {
		if _, ok := d.httpCall(c, receiverOf(c.Callee)); ok {
			httpIn[c.Func] = true
		}
	}
	lang := func(p string) string { return strings.ToLower(p[strings.LastIndexByte(p, '.')+1:]) }
	qual := func(f model.Function) string {
		if f.Class != "" {
			return f.Class + "." + f.Name
		}
		return f.Name
	}
	// The wrapper's name ("" = a driver call): the implementation with HTTP
	// calls first, else any local one when the repo has no driver at all.
	return func(c model.Call) string {
		local := ""
		for _, id := range byName[c.Name] {
			f := d.funcs[id]
			if id == c.Func || lang(f.Path) != lang(c.Path) {
				continue // a method calling a driver method of the same name
			}
			if httpIn[id] {
				return qual(f)
			}
			if local == "" || qual(f) < local {
				local = qual(f)
			}
		}
		if repoDB == "db" {
			return local
		}
		return ""
	}
}

// goNotStub reports whether the declared type of a Go call's receiver shows
// it is not the gRPC client of svc: a type of this repo that implements the
// method itself (a service with a method named like the RPC), or a value of
// another package's type. Unknown types are not ruled out.
func (d *detector) goNotStub(c model.Call, svc string) bool {
	if d.gt == nil {
		d.gt = gotypes.Build(d.in.Sources)
	}
	fn := d.funcs[c.Func]
	stub := func(t string) bool {
		return strings.EqualFold(t, svc+"Client") || strings.EqualFold(t, svc+"ServiceClient")
	}
	if ts := d.gt.Resolve(c.Path, fn.Name, fn.Class, c.Callee); len(ts) > 0 {
		for _, t := range ts {
			if stub(t.Type) || stub(t.Iface) {
				return false
			}
		}
		return true
	}
	if e, ok := d.gt.ExtType(c.Path, fn.Name, fn.Class, c.Callee); ok && e.Type != "" {
		return !stub(e.Type)
	}
	return false
}

// mountedTwice drops the second mount of a route whose handler arrives as a
// value («app.All("/data/:id", data)» in a function that receives «data»):
// the same program registers that route with its real handler elsewhere, and
// the copy says nothing of its own.
func mountedTwice(es []model.Entry) []model.Entry {
	key := func(e model.Entry) string {
		top, _, _ := strings.Cut(e.Evidence.Path, "/")
		return top + "|" + e.Method + "|" + e.RouteKey
	}
	// The mount that names its handler («h.Status») is the one to keep.
	best := map[string]int{}
	rank := func(e model.Entry) int {
		switch {
		case e.HandlerFunc == "":
			return 0
		case strings.Contains(e.HandlerFunc, "."+e.Handler+":") || strings.Contains(e.HandlerFunc, "#"+e.Handler+":"):
			return 2 // written as the function is named, not a value that resembles it
		}
		return 1
	}
	for i, e := range es {
		if e.Kind != model.EntryHTTP || e.HandlerFunc == "" {
			continue
		}
		if j, ok := best[key(e)]; !ok || rank(e) > rank(es[j]) {
			best[key(e)] = i
		}
	}
	if len(best) == 0 {
		return es
	}
	kept := make([]model.Entry, 0, len(es))
	for i, e := range es {
		if j, ok := best[key(e)]; ok && e.Kind == model.EntryHTTP && i != j && e.Handler != "" &&
			(e.HandlerFunc == "" || e.HandlerFunc == es[j].HandlerFunc) {
			continue
		}
		kept = append(kept, e)
	}
	return kept
}
