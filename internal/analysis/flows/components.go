package flows

import (
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/gotypes"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Components: lifelines inside a repo for flows that stay in one repo.
//
// Id format: "cmp:<repo>:<component>", where <component> is the class or Go
// receiver type of a method ("cmp:billing:PaymentsController") or, for a free
// function, its file path without extension ("cmp:goscim:scim/op_create").
// Flows that cross repos keep "repo:<name>" lifelines (the topology ids), so
// highlights from the agent and the map still match.

// ComponentID builds the participant id of a component.
func ComponentID(repo, component string) string { return "cmp:" + repo + ":" + component }

// ExternalID is the participant of an HTTP host outside the workspace.
func ExternalID(host string) string { return "ext:" + host }

// dynamicID is the lifeline of the calls whose address has no name at all.
const dynamicID = "ext:url-dinamica"

// Actor participants that trigger an entry.
const (
	ActorClient    = "actor:client"
	ActorGRPC      = "actor:grpc-client"
	ActorScheduler = "actor:scheduler"
	ActorRuntime   = "actor:runtime" // starts hosted services, workers, workflows
)

type component struct {
	key   string // id suffix
	label string
	layer string
	repo  string
	lang  string
	dir   string
}

// Layers of a component lifeline. "Consumidor" is never guessed from a name:
// it needs broker evidence (the component handles a consumer entry), so an
// ANTLR listener or a UI event listener isn't a message consumer. "Puerto" is
// the interface a call is dispatched through (hexagonal ports).
const (
	LayerController = "Controlador"
	LayerMiddleware = "Middleware"
	LayerService    = "Servicio"
	LayerPort       = "Puerto"
	LayerRepository = "Repositorio"
	LayerConsumer   = "Consumidor"
	LayerParser     = "Parser"
	LayerValidation = "Validación"
	LayerModel      = "Modelo"
	LayerConfig     = "Config"
	LayerUtil       = "Utilidad"
	LayerOther      = "Componente"
)

var (
	layerRules = []struct {
		re    *regexp.Regexp
		layer string
	}{
		{regexp.MustCompile(`(?i)(middleware|interceptor|guard$)`), LayerMiddleware},
		{regexp.MustCompile(`(?i)(parser|lexer|tokenizer|grammar|visitor|antlr)`), LayerParser},
		// CQRS: the handler of a command or a query is the use case, not the
		// entry point that received the request.
		{regexp.MustCompile(`(?i)(command|query|request|domainevent|notification)handler$`), LayerService},
		{regexp.MustCompile(`(?i)(controller|handler|resource$|endpoint|router|routes?$|views?$|viewset|api$|servlet|^op_|grpc.*service$|servicer$)`), LayerController},
		{regexp.MustCompile(`(?i)(repositor|repo$|store$|dao$|mapper$|gateway|adapter|client$|persistence|storage|dbcontext|context$|^db$|cache)`), LayerRepository},
		{regexp.MustCompile(`(?i)(service|usecase|use_case|interactor|application|manager|engine|processor|command|query|facade)`), LayerService},
		{regexp.MustCompile(`(?i)(config|settings|options$|^env$|bootstrap|wiring|^wire$|container$|module$|startup$|^program$|^main$)`), LayerConfig},
		{regexp.MustCompile(`(?i)(valid|schema|serializ|dto$|request$|response$)`), LayerValidation},
		{regexp.MustCompile(`(?i)(util|helper|common|format|convert|^strings?$|^errors?$)`), LayerUtil},
		{regexp.MustCompile(`(?i)(^models?$|entity$|entities$)`), LayerModel},
	}
	dirLayer = map[string]string{
		"controllers": LayerController, "controller": LayerController, "handlers": LayerController, "handler": LayerController,
		"routes": LayerController, "api": LayerController, "web": LayerController, "http": LayerController, "rest": LayerController, "views": LayerController,
		"middleware": LayerMiddleware, "middlewares": LayerMiddleware, "interceptors": LayerMiddleware,
		"services": LayerService, "service": LayerService, "usecases": LayerService, "usecase": LayerService, "application": LayerService,
		"ports": LayerPort, "port": LayerPort,
		"repositories": LayerRepository, "repository": LayerRepository, "store": LayerRepository, "storage": LayerRepository, "dao": LayerRepository,
		"persistence": LayerRepository, "infrastructure": LayerRepository, "adapters": LayerRepository, "db": LayerRepository,
		"parser": LayerParser, "parsers": LayerParser, "grammar": LayerParser, "antlr": LayerParser, "lexer": LayerParser,
		"validation": LayerValidation, "validators": LayerValidation, "schemas": LayerValidation, "dto": LayerValidation, "dtos": LayerValidation,
		"domain": LayerModel, "model": LayerModel, "models": LayerModel, "entity": LayerModel, "entities": LayerModel,
		"config": LayerConfig, "configs": LayerConfig, "settings": LayerConfig, "bootstrap": LayerConfig,
		"util": LayerUtil, "utils": LayerUtil, "helpers": LayerUtil, "common": LayerUtil, "shared": LayerUtil,
	}
	// webDirRe: inbound adapters named after the transport (web_fiber, http_api, grpc_server).
	webDirRe = regexp.MustCompile(`^(web|http|rest|grpc)[_-]|[_-](web|http|rest|fiber|gin|echo|chi|mux)$`)
)

// layerOf classifies a component by its name, then by its directory (the
// deepest segment that says something wins).
func layerOf(name, dir string) string {
	for _, r := range layerRules {
		if r.re.MatchString(name) {
			return r.layer
		}
	}
	segs := strings.Split(strings.ToLower(dir), "/")
	for i := len(segs) - 1; i >= 0; i-- {
		if l, ok := dirLayer[segs[i]]; ok {
			return l
		}
		if webDirRe.MatchString(segs[i]) {
			return LayerController
		}
	}
	return LayerOther
}

func fileComponent(repo, p, lang string) component {
	key := strings.TrimSuffix(p, path.Ext(p))
	label := path.Base(key)
	return component{key: key, label: label, layer: layerOf(label, path.Dir(p)), repo: repo, lang: lang, dir: path.Dir(p)}
}

func componentOf(repo string, f model.Function) component {
	if f.Class != "" {
		return component{key: f.Class, label: f.Class, layer: layerOf(f.Class, path.Dir(f.Path)), repo: repo, lang: f.Lang, dir: path.Dir(f.Path)}
	}
	return fileComponent(repo, f.Path, f.Lang)
}

// ---- Dispatch for classes (Java, C#, TS/JS, Python) ----

// ooTypes resolves "this.orderService.findAll()" / "_svc.Find()" /
// "self.repo.save()" to the method of the field's declared type, or of the
// classes that implement it (class X implements I / X : I), with DI
// registrations (AddScoped<I, Impl>) breaking ties.
type ooTypes struct {
	classByName map[string][]model.Class
	implOf      map[string][]string // interface/base -> classes
	di          map[string]string   // interface -> registered implementation
	methods     map[string]map[string]bool
	src         map[string][]byte
	fieldCache  map[string]string
}

var diRe = regexp.MustCompile(`Add(?:Scoped|Transient|Singleton)<\s*(\w+)\s*,\s*(\w+)\s*>`)

func buildOOTypes(r *model.RepoResult, src map[string][]byte) *ooTypes {
	o := &ooTypes{classByName: map[string][]model.Class{}, implOf: map[string][]string{}, di: map[string]string{}, methods: map[string]map[string]bool{}, src: src, fieldCache: map[string]string{}}
	for _, c := range r.Facts.Classes {
		if strings.HasSuffix(c.Path, ".go") {
			continue
		}
		o.classByName[c.Name] = append(o.classByName[c.Name], c)
		for _, b := range c.Bases {
			b = lastSeg(strings.TrimSpace(b))
			if i := strings.Index(b, "<"); i > 0 {
				b = b[:i]
			}
			o.implOf[b] = append(o.implOf[b], c.Name)
		}
	}
	for _, f := range r.Facts.Functions {
		if f.Class == "" || f.Test {
			continue
		}
		if o.methods[f.Class] == nil {
			o.methods[f.Class] = map[string]bool{}
		}
		o.methods[f.Class][f.Name] = true
	}
	for p, b := range src {
		if strings.HasSuffix(p, ".cs") {
			for _, m := range diRe.FindAllSubmatch(b, -1) {
				o.di[string(m[1])] = string(m[2])
			}
		}
	}
	return o
}

// fieldType finds the declared type of a field/parameter name in a file:
// "private final OrderService orderService", "IOrderService svc",
// "private readonly svc: OrderService", "self.repo = Repo()", "repo: Repo".
func (o *ooTypes) fieldType(p, name string) string {
	k := p + "|" + name
	if t, ok := o.fieldCache[k]; ok {
		return t
	}
	src := string(o.src[p])
	if !strings.Contains(src, name) {
		o.fieldCache[k] = ""
		return ""
	}
	q := regexp.QuoteMeta(name)
	t := ""
	for _, re := range []*regexp.Regexp{
		regexp.MustCompile(`\b([A-Z]\w*)(?:<[^>()]*>)?\??\s+` + q + `\s*[;=,)]`),
		regexp.MustCompile(`\b` + q + `\??\s*:\s*([A-Z]\w*)`),
		regexp.MustCompile(`self\.` + q + `\s*=\s*([A-Z]\w*)\(`),
		regexp.MustCompile(`this\.` + q + `\s*=\s*new\s+([A-Z]\w*)`),
	} {
		if m := re.FindStringSubmatch(src); m != nil {
			t = m[1]
			break
		}
	}
	if t == "" {
		// A variable built from a class of the repo: «contacts_db =
		// ContactsDb(uri)», «const svc = new OrderService()». Every
		// assignment in the file must agree.
		for _, m := range regexp.MustCompile(`(?m)(?:^|[\s(,;])`+q+`\s*(?::\s*[\w.<>\[\]]+\s*)?=\s*(?:await\s+)?(?:new\s+)?([A-Z]\w*)\s*\(`).FindAllStringSubmatch(src, -1) {
			if len(o.classByName[m[1]]) == 0 || t != "" && t != m[1] {
				t = ""
				break
			}
			t = m[1]
		}
	}
	o.fieldCache[k] = t
	return t
}

// resolve returns the classes whose method answers the call.
func (o *ooTypes) resolve(f model.Function, c model.Call) []gotypes.Target {
	if o == nil {
		return nil
	}
	t, method := c.RecvType, c.Name // the compiler's answer, when there is one
	if t == "" {
		if strings.ContainsAny(c.Callee, "()[]") {
			return nil
		}
		parts := strings.Split(c.Callee, ".")
		if len(parts) < 2 {
			return nil
		}
		if parts[0] == "this" || parts[0] == "self" {
			parts = parts[1:]
		}
		if len(parts) != 2 {
			return nil
		}
		method = parts[1]
		t = o.fieldType(f.Path, parts[0])
	}
	if t == "" {
		return nil
	}
	if o.methods[t][method] && !o.isInterface(t) {
		return []gotypes.Target{{Type: t, Conf: "alta"}}
	}
	impls := []string{}
	seen := map[string]bool{}
	for _, im := range o.implOf[t] {
		if !seen[im] && o.methods[im][method] {
			seen[im] = true
			impls = append(impls, im)
		}
	}
	sort.Strings(impls)
	if len(impls) > 1 {
		if reg := o.di[t]; reg != "" && seen[reg] {
			return []gotypes.Target{{Type: reg, Iface: t, Conf: "media"}}
		}
	}
	conf := "media"
	if len(impls) > 1 {
		conf = "baja"
	}
	var out []gotypes.Target
	for _, im := range impls {
		out = append(out, gotypes.Target{Type: im, Iface: t, Conf: conf})
	}
	return out
}

// isInterface: a type with implementers whose own methods are only
// declarations (C#/Java interfaces show up as classes in the facts).
func (o *ooTypes) isInterface(t string) bool {
	if len(o.implOf[t]) == 0 {
		return false
	}
	for _, c := range o.classByName[t] {
		lines := strings.Split(string(o.src[c.Path]), "\n")
		if c.Line-1 < len(lines) && c.Line > 0 && strings.Contains(lines[c.Line-1], "interface") {
			return true
		}
	}
	return strings.HasPrefix(t, "I") && len(t) > 1 && t[1] >= 'A' && t[1] <= 'Z'
}

// trivialName: accessors, loggers and similar helpers collapsed from the
// sequence (they are walked, but don't get their own arrow).
var trivialRe = regexp.MustCompile(`(?i)^(log|logf|logger|debug|info|warn|warning|error|errorf|trace|print|printf|println|tostring|string|equals|hashcode|close|dispose|len|size|isempty|valueof|of|must|wrap|wrapf|new)$`)

// logClassRe: classes that only write logs or metrics (the «Log» class of
// source-generated LoggerMessage methods, say).
var logClassRe = regexp.MustCompile(`^(Log|Logs|Logger|Logging|LoggerExtensions|Telemetry|Metrics|Diagnostics|Instrumentation)$`)

// trivialName: logging and plumbing, whatever the body does.
func trivialName(name string, f model.Function) bool {
	return trivialRe.MatchString(name) || logClassRe.MatchString(f.Class)
}

// trivialTarget: a trivial name, or an accessor-shaped name (getX, setX,
// isX) whose body calls nothing. getUser() that calls a repository is a
// real step, not a getter.
func trivialTarget(name string, f model.Function, calls int) bool {
	if trivialName(name, f) {
		return true
	}
	return isAccessor(name) && calls == 0
}
