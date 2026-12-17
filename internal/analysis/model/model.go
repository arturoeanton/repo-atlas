// Package model holds the serializable types produced by the analysis
// pipeline. Every stage reads and writes these types so the results can be
// stored as JSON (versioned by repo and commit) and served to the UI as-is.
package model

import "strings"

// Evidence points at the code that justifies a node, edge, step or finding.
type Evidence struct {
	Repo    string `json:"repo"`
	Path    string `json:"path"`
	Line    int    `json:"line,omitempty"`
	LineEnd int    `json:"line_end,omitempty"`
	Snippet string `json:"snippet,omitempty"`
}

// Confidence levels used across the graph and flows.
const (
	ConfHigh   = "alta"
	ConfMedium = "media"
	ConfLow    = "baja"
	// ConfDeclared marks what a person confirmed and the code cannot show
	// (where a client from a package sends its calls).
	ConfDeclared = "declarada"
)

// Severity levels used by findings and alerts.
const (
	SevHigh   = "alto"
	SevMedium = "medio"
	SevLow    = "bajo"
)

// LangStat is the line count of one language in a repo.
type LangStat struct {
	Name  string  `json:"name"`
	Files int     `json:"files"`
	Lines int     `json:"lines"`
	Pct   float64 `json:"pct"`
}

// OwnerRule is one CODEOWNERS line.
type OwnerRule struct {
	Pattern string   `json:"pattern"`
	Owners  []string `json:"owners"`
}

// Inventory is stage 1: languages, manifests and deployment descriptors.
type Inventory struct {
	Languages   []LangStat `json:"languages"`
	TotalLines  int        `json:"total_lines"`
	TotalFiles  int        `json:"total_files"`
	Manifests   []string   `json:"manifests"`
	Dockerfiles []string   `json:"dockerfiles"`
	Compose     []string   `json:"compose"`
	K8s         []string   `json:"k8s"`
	Helm        []string   `json:"helm"`
	Terraform   []string   `json:"terraform,omitempty"`
	Protos      []string   `json:"protos"`
	OpenAPI     []string   `json:"openapi"`
	// Pages lists the directories that hold pages of a user interface
	// (Razor, server templates, single-file components).
	Pages      []string    `json:"pages,omitempty"`
	CodeOwners []OwnerRule `json:"codeowners"`
	Frameworks []string    `json:"frameworks"`
	Runtime    string      `json:"runtime,omitempty"` // e.g. "Java 21", ".NET 8"
}

// Repo kinds detected in stage 2.
const (
	KindMonorepo    = "monorepo"
	KindService     = "service"
	KindFrontend    = "frontend"
	KindLibrary     = "library"
	KindApplication = "application"
)

// RepoType is stage 2.
type RepoType struct {
	Kind      string   `json:"kind"`
	Reason    string   `json:"reason"`
	Workspace []string `json:"workspace,omitempty"`
}

// Arg is a call, annotation or decorator argument reduced to what the
// detectors need.
type Arg struct {
	Key   string `json:"key,omitempty"`
	Kind  string `json:"kind"` // string | template | ident | concat | call | object | other
	Value string `json:"value"`
	Parts []Arg  `json:"parts,omitempty"`
}

// Function is any function, method or named arrow function.
type Function struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Class      string `json:"class,omitempty"`
	Path       string `json:"path"`
	Lang       string `json:"lang"`
	Start      int    `json:"start"`
	End        int    `json:"end"`
	Complexity int    `json:"complexity"`
	Test       bool   `json:"test,omitempty"`
}

// Call is a call expression or object creation.
type Call struct {
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Func   string `json:"func,omitempty"` // enclosing Function.ID
	Callee string `json:"callee"`
	Name   string `json:"name"`
	New    bool   `json:"new,omitempty"`
	Args   []Arg  `json:"args,omitempty"`
	// RecvType is the receiver's type as the compiler resolves it, when the
	// repo declares it (C# with the Roslyn index): «IOrderRepository» in
	// «_orders.UnitOfWork.SaveEntitiesAsync()» is IUnitOfWork.
	RecvType string `json:"recv_type,omitempty"`
	// Target is the ID of the function of the repo the compiler binds the
	// call to (TypeScript/JavaScript with the compiler index).
	Target string `json:"target,omitempty"`
	// NotRepo: the compiler binds the call to something that is not a
	// function of the repo (a package, the language's library, a parameter):
	// no name of the repo answers it.
	NotRepo bool `json:"not_repo,omitempty"`
	// Pos identifies the call inside its file (start byte + 1).
	Pos int `json:"pos,omitempty"`
	// Scope is the Pos of the call whose function-literal argument contains
	// this call (e.g. chi r.Route("/v1", func(r chi.Router) { r.Get(...) })).
	Scope int `json:"scope,omitempty"`
	// Assign is the variable the call result is assigned to (api := r.Group("/v1")).
	Assign string `json:"assign,omitempty"`
}

// Annotation is a Java annotation, C# attribute or Python/TS decorator.
type Annotation struct {
	Path       string `json:"path"`
	Line       int    `json:"line"`
	Name       string `json:"name"`
	Args       []Arg  `json:"args,omitempty"`
	TargetKind string `json:"target_kind"` // function | class | other
	Target     string `json:"target"`
	TargetFunc string `json:"target_func,omitempty"`
	Class      string `json:"class,omitempty"`
}

// Import is an import / using / require of a module.
type Import struct {
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Module string `json:"module"`
	// Names are the bindings the import introduces: "name" or "name as alias"
	// (JS/TS default, named and namespace imports; Python from-imports).
	Names []string `json:"names,omitempty"`
}

// Enum is an enum (or a Go typed constant group).
type Enum struct {
	Name    string   `json:"name"`
	Path    string   `json:"path"`
	Line    int      `json:"line"`
	Members []string `json:"members"`
}

// Const is a string constant or a binding to an environment variable.
type Const struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Kind  string `json:"kind"` // string | env
	Path  string `json:"path"`
	Line  int    `json:"line"`
	Func  string `json:"func,omitempty"`
	// Default is the value the code falls back to when an env constant's
	// variable is not set: getenv("X", "http://orders"), env.X || "…".
	Default string `json:"default,omitempty"`
}

// Class is a class, interface or struct-like declaration.
type Class struct {
	Name  string   `json:"name"`
	Path  string   `json:"path"`
	Line  int      `json:"line"`
	Bases []string `json:"bases,omitempty"`
}

// Facts is stage 3 raw output: what tree-sitter found in the code.
type Facts struct {
	Functions   []Function   `json:"functions"`
	Calls       []Call       `json:"calls"`
	Annotations []Annotation `json:"annotations"`
	Imports     []Import     `json:"imports"`
	Enums       []Enum       `json:"enums"`
	Consts      []Const      `json:"consts"`
	Classes     []Class      `json:"classes"`
	Protos      []ProtoFile  `json:"protos,omitempty"`
}

// ProtoFile is a parsed .proto file.
type ProtoFile struct {
	Path     string         `json:"path"`
	Package  string         `json:"package"`
	Services []ProtoService `json:"services"`
	Messages []string       `json:"messages"`
}

// ProtoService is a gRPC service declared in a .proto.
type ProtoService struct {
	Name string     `json:"name"`
	Line int        `json:"line"`
	RPCs []ProtoRPC `json:"rpcs"`
}

// ProtoRPC is one rpc of a service.
type ProtoRPC struct {
	// HTTP holds the grpc-gateway bindings of the RPC (google.api.http
	// options, additional_bindings included).
	HTTP     []ProtoHTTP `json:"http,omitempty"`
	Name     string      `json:"name"`
	Input    string      `json:"input"`
	Output   string      `json:"output"`
	Line     int         `json:"line"`
	Path     string      `json:"path"`
	Service  string      `json:"service"`
	Package  string      `json:"package"`
	RepoName string      `json:"repo,omitempty"`
}

// Entry kinds.
const (
	EntryHTTP     = "http"
	EntryGRPC     = "grpc"
	EntryConsumer = "consumer"
	EntryCron     = "cron"
	// EntryJob is work that starts without a request: a hosted service, a
	// Temporal workflow or activity. Schedule says which.
	EntryJob = "job"
)

// ProtoHTTP is one google.api.http binding: "get: /v1/orders/{id}".
type ProtoHTTP struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Line   int    `json:"line"`
}

// Entry is an entry point into a repo.
type Entry struct {
	ID     string `json:"id"`
	Repo   string `json:"repo"`
	Kind   string `json:"kind"`
	Method string `json:"method,omitempty"`
	Route  string `json:"route,omitempty"` // display form: params keep their names ("/users/{id}")
	// RouteKey is the matching form of Route: every parameter is "{}"
	// ("/users/{}"). Edges between repos are matched on it.
	RouteKey    string `json:"route_key,omitempty"`
	Service     string `json:"service,omitempty"`
	RPC         string `json:"rpc,omitempty"`
	Topic       string `json:"topic,omitempty"`
	Broker      string `json:"broker,omitempty"`
	Schedule    string `json:"schedule,omitempty"`
	Handler     string `json:"handler,omitempty"`
	HandlerFunc string `json:"handler_func,omitempty"`
	Framework   string `json:"framework,omitempty"`
	// Confidence is set when the route is inferred (dynamic paths, routing by
	// convention): "media" or "baja". Empty means "alta".
	Confidence string   `json:"confidence,omitempty"`
	Evidence   Evidence `json:"evidence"`
}

// Dispatch is a call that hands a message to an in-process dispatcher
// («mediator.Send(command)»): no code names the handler, the type of the
// message does. To are the handler functions that type selects.
type Dispatch struct {
	FromFunc string   `json:"from_func"`
	Path     string   `json:"path"`
	Line     int      `json:"line"`
	Message  string   `json:"message"`       // the message type
	Via      string   `json:"via,omitempty"` // the dispatcher's type (IMediator)
	To       []string `json:"to"`            // handler Function.IDs, in the order they run
	// Confidence: "alta" when the handler is declared for exactly that
	// message, "media" when it is reached through a wrapper's type argument.
	Confidence string `json:"confidence,omitempty"`
}

// Where a repo's coverage figure comes from (CodeMetrics.CoverageSource
// starts with one of these).
const (
	CoverageFromRepo     = "informe en el repo"
	CoverageFromArtifact = "artefacto de GitHub Actions"
	CoverageFromUpload   = "informe cargado"
)

// Exit is an error response a handler writes: the status code, the line
// and the branch that leads to it («if user == nil», «except NotFound»),
// empty when the line is not under a condition close by.
type Exit struct {
	Code int    `json:"code"`
	Line int    `json:"line"`
	When string `json:"when,omitempty"`
}

// Outbound kinds.
const (
	OutHTTP    = "http"
	OutGRPC    = "grpc"
	OutProduce = "produce"
	OutDB      = "db"
)

// Outbound is a call that leaves the repo.
type Outbound struct {
	ID       string   `json:"id"`
	Repo     string   `json:"repo"`
	Kind     string   `json:"kind"`
	Method   string   `json:"method,omitempty"`
	URL      string   `json:"url,omitempty"`
	Host     string   `json:"host,omitempty"`
	Route    string   `json:"route,omitempty"`     // display form ("/users/{id}")
	RouteKey string   `json:"route_key,omitempty"` // matching form ("/users/{}")
	BaseRef  string   `json:"base_ref,omitempty"`
	Service  string   `json:"service,omitempty"`
	RPC      string   `json:"rpc,omitempty"`
	Topic    string   `json:"topic,omitempty"`
	Broker   string   `json:"broker,omitempty"`
	DB       string   `json:"db,omitempty"`
	Tables   []string `json:"tables,omitempty"` // tables touched by a db outbound
	Access   string   `json:"access,omitempty"` // read | write (db outbounds)
	SQL      string   `json:"sql,omitempty"`    // SQL text of a db outbound, when known
	FromFunc string   `json:"from_func,omitempty"`
	Resolved bool     `json:"resolved"`
	Via      string   `json:"via,omitempty"` // DBVia: the wrapper method that receives the SQL
	// System is the third-party system an http outbound reaches through its
	// SDK (stripe, twilio, smtp…), and Op the SDK operation called.
	System string `json:"system,omitempty"`
	// Store is the name the code gives the database or bucket of a db
	// outbound (client.Database("shop"), Bucket: "invoices-prod").
	Store string `json:"store,omitempty"`
	Op    string `json:"op,omitempty"`
	// HostFrom says where the host comes from when no configuration sets
	// it: the default of the variable that holds it.
	HostFrom string   `json:"host_from,omitempty"`
	Evidence Evidence `json:"evidence"`
}

// Finding is a rule-based observation about the code.
type Finding struct {
	ID       string   `json:"id"`
	Repo     string   `json:"repo"`
	Rule     string   `json:"rule"`
	Severity string   `json:"severity"`
	Title    string   `json:"title"`
	NodeID   string   `json:"node_id,omitempty"`
	FuncID   string   `json:"func_id,omitempty"`
	Evidence Evidence `json:"evidence"`
}

// InfraRef is an infrastructure component referenced by a repo.
type InfraRef struct {
	Kind     string   `json:"kind"` // kafka | postgres | redis | rabbitmq | mysql | mongodb | sqs
	Name     string   `json:"name"`
	Database string   `json:"database,omitempty"`
	Evidence Evidence `json:"evidence"`
}

// DeclaredService is a program or a piece of infrastructure the repo's
// deployment files declare: a service of a compose file, a workload of a
// Kubernetes manifest, a resource of a .NET Aspire host.
type DeclaredService struct {
	Name string `json:"name"`
	// Aliases are other names it answers to (the Kubernetes Services that
	// select the workload).
	Aliases []string `json:"aliases,omitempty"`
	// Dir is the directory of its code in the repo, when the file says
	// (build context, Dockerfile, project path).
	Dir   string `json:"dir,omitempty"`
	Image string `json:"image,omitempty"`
	// Kind is set when it is infrastructure: postgres, redis, kafka…
	Kind     string `json:"kind,omitempty"`
	Database string `json:"database,omitempty"`
	// Env holds the address-like settings it is started with.
	Env map[string]string `json:"env,omitempty"`
	// Refs are the declared services it references or depends on.
	Refs     []string `json:"refs,omitempty"`
	Source   string   `json:"source"` // compose | kubernetes | aspire
	Evidence Evidence `json:"evidence"`
}

// Config is what the config files say: service names, env, infra.
type Config struct {
	// Services are the programs and infrastructure the deployment files declare.
	Services     []DeclaredService `json:"services,omitempty"`
	ServiceNames []string          `json:"service_names"`
	Env          map[string]string `json:"env"`
	EnvSource    map[string]string `json:"env_source,omitempty"`
	Infra        []InfraRef        `json:"infra"`
	Dependencies []Dependency      `json:"dependencies"`
	ModuleName   string            `json:"module_name,omitempty"`
	// Used: sections of service-address keys that the code reads (lowercase
	// section -> where): «DataGateway» read by GetSection("DataGateway").
	Used map[string]Evidence `json:"used,omitempty"`
}

// TargetByCode marks a client target read from the code, not declared.
const TargetByCode = "código"

// ConfigLink is a call to another repo of the workspace read from the code:
// a setting holds that repo's address («DataGateway:BaseUri =
// http://localhost:3003», the repo …DataGateway) and the code reads that
// setting (GetSection("DataGateway")).
type ConfigLink struct {
	Repo     string   `json:"repo"`
	Key      string   `json:"key"`
	Scheme   string   `json:"scheme,omitempty"` // http | https | grpc | "" (host:port)
	Evidence Evidence `json:"evidence"`         // the setting
	Code     Evidence `json:"code"`             // where the code reads it
}

// ExternalClient is a type from a package that the repo calls for data
// (C#, resolved by Roslyn): what RepoAtlas used to draw, by the method
// name alone, as SQL to a database.
// ClientCall is one call made through a client of an external package: the
// sequences draw it towards the repo the client reaches.
type ClientCall struct {
	Type     string   `json:"type"`   // IRepositoryClient
	Method   string   `json:"method"` // QueryAsync
	FromFunc string   `json:"from_func,omitempty"`
	Evidence Evidence `json:"evidence"`
}

type ExternalClient struct {
	Type string `json:"type"` // IRepositoryClient
	// Namespace is where the type comes from when the files that use it
	// agree on a single package namespace; Package the dependency that
	// provides it, when one matches.
	Namespace string     `json:"namespace,omitempty"`
	Package   string     `json:"package,omitempty"`
	Methods   []string   `json:"methods"`
	Calls     int        `json:"calls"`
	Evidence  []Evidence `json:"evidence"`
	// Target is the repo it reaches, from a workspace link (never guessed):
	// confirmed by TargetBy.
	Target   string `json:"target,omitempty"`
	TargetBy string `json:"target_by,omitempty"`
	// Suggest is a candidate target read from the repo's configuration
	// («DataGateway:BaseUri» → the repo named …DataGateway): shown for a
	// person to confirm, never drawn by itself.
	Suggest *ClientSuggestion `json:"suggest,omitempty"`
	// TargetEntry is the entry of Target its calls arrive at, as the flow
	// names it («POST /data/{name}»): the code of the package is not in the
	// workspace, so a person says it.
	TargetEntry string `json:"target_entry,omitempty"`
	// LearnedFrom: nobody declared this repo's target; it is the one a
	// person declared for the same client in the repo named here.
	LearnedFrom string `json:"learned_from,omitempty"`
}

// ClientSuggestion is a candidate target of an external client.
type ClientSuggestion struct {
	Repo     string   `json:"repo"`
	Key      string   `json:"key"` // the configuration key that names it
	Evidence Evidence `json:"evidence"`
}

// Dependency is a declared dependency in a manifest.
type Dependency struct {
	Name     string   `json:"name"`
	Version  string   `json:"version,omitempty"`
	Manifest string   `json:"manifest"`
	Evidence Evidence `json:"evidence"`
}

// CodeMetrics is stage 8 for one repo.
type CodeMetrics struct {
	LOC            int            `json:"loc"`
	Functions      int            `json:"functions"`
	AvgComplexity  float64        `json:"avg_complexity"`
	MaxComplexity  int            `json:"max_complexity"`
	DuplicationPct float64        `json:"duplication_pct"`
	Coverage       *float64       `json:"coverage"`
	CoverageSource string         `json:"coverage_source,omitempty"`
	OutdatedDeps   *int           `json:"outdated_deps"`
	FileComplexity map[string]int `json:"file_complexity"`
	FanIn          int            `json:"fan_in"`
	FanOut         int            `json:"fan_out"`
	Health         int            `json:"health"`
	HealthDetail   []string       `json:"health_detail,omitempty"`
}

// Commit is one commit from git log.
type Commit struct {
	SHA     string   `json:"sha"`
	Author  string   `json:"author"`
	Email   string   `json:"email"`
	Date    string   `json:"date"`
	Subject string   `json:"subject"`
	Files   []string `json:"files"`
}

// GitStats is the git-derived part of stage 8.
type GitStats struct {
	Available bool           `json:"available"`
	Commits   int            `json:"commits"`
	Churn90   map[string]int `json:"churn_90d"`
	// Churn30 and Churn365 are the same count over the other two periods
	// the metrics view offers (absent in analyses made before they existed).
	Churn30     map[string]int `json:"churn_30d,omitempty"`
	Churn365    map[string]int `json:"churn_365d,omitempty"`
	Authors90   map[string]int `json:"authors_90d"`
	BusFactor   *int           `json:"bus_factor"`
	Recent      []Commit       `json:"recent"`
	FirstCommit string         `json:"first_commit,omitempty"`
	LastCommit  string         `json:"last_commit,omitempty"`
}

// FileInfo is a source file with its size.
type FileInfo struct {
	Path  string `json:"path"`
	Lang  string `json:"lang"`
	Lines int    `json:"lines"`
	Test  bool   `json:"test,omitempty"`
}

// RepoRef identifies a repo.
type RepoRef struct {
	ID       int64  `json:"id"`
	FullName string `json:"full_name"`
	Name     string `json:"name"`
}

// RepoResult is everything computed for one repo at one commit.
type RepoResult struct {
	Repo      RepoRef    `json:"repo"`
	CommitSHA string     `json:"commit_sha"`
	Inventory Inventory  `json:"inventory"`
	Type      RepoType   `json:"type"`
	Facts     Facts      `json:"facts"`
	Config    Config     `json:"config"`
	Entries   []Entry    `json:"entries"`
	Outbounds []Outbound `json:"outbounds"`
	// Dispatches: calls that hand a message to an in-process dispatcher
	// (a mediator) and the handlers its type selects.
	Dispatches []Dispatch `json:"dispatches,omitempty"`
	// DBVia: SQL the repo builds but hands to its own wrapper (a client of a
	// data gateway, say) instead of a driver. Only the data model reads it:
	// the repo does not talk to the database itself.
	DBVia []Outbound `json:"db_via,omitempty"`
	// Clients are types from packages (not database drivers) that receive
	// data-access calls: «IRepositoryClient.QueryAsync(…)». The code does
	// not say where they go; a workspace link (declared by a person) can.
	Clients []ExternalClient `json:"clients,omitempty"`
	// ClientCalls are the calls made through those clients, one by one.
	ClientCalls []ClientCall `json:"client_calls,omitempty"`
	// ConfigLinks are calls to other repos read from settings the code uses
	// (recomputed with the workspace: graph.SuggestTargets).
	ConfigLinks []ConfigLink `json:"config_links,omitempty"`
	Findings    []Finding    `json:"findings"`
	Code        CodeMetrics  `json:"code"`
	Git         GitStats     `json:"git"`
	Monorepo    *Monorepo    `json:"monorepo,omitempty"`
	// Units are the programs the repo builds and runs (see Deployable).
	Units         []Deployable     `json:"units,omitempty"`
	StateMachines []StateMachine   `json:"state_machines"`
	Files         []FileInfo       `json:"files"`
	StatusCodes   map[string][]int `json:"status_codes,omitempty"` // func id -> HTTP codes seen
	// Exits: func id -> the error responses a handler writes (code ≥ 400),
	// each at its line and with the condition that guards it.
	Exits    map[string][]Exit `json:"exits,omitempty"`
	TestRefs map[string]int    `json:"test_refs,omitempty"` // handler name -> test files that mention it
}

// Kinds of a deployable unit.
const (
	UnitService = "service" // serves HTTP or gRPC
	UnitWorker  = "worker"  // consumes messages, runs jobs
	UnitWeb     = "web"     // a web application served to a browser
	UnitCLI     = "cli"     // a command-line program: a tool, a migration
	UnitApp     = "app"     // a containerized program with no entry point of the above
)

// Deployable is a program the repo builds and runs: a .NET executable
// project, a Go «package main», a directory with a Dockerfile and its own
// manifest. A repo with several is several containers of a C4 diagram.
type Deployable struct {
	Name string `json:"name"`
	Dir  string `json:"dir"` // "" is the repo's root
	Kind string `json:"kind"`
	Lang string `json:"lang,omitempty"`
	// Runs says what declares it runnable («proyecto web de .NET»).
	Runs string `json:"runs"`
	// Entries counts its entry points by kind (http, grpc, consumer, cron, job).
	Entries map[string]int `json:"entries,omitempty"`
	// Uses are the stores, brokers and external systems its code reaches;
	// Calls, the hosts it calls over HTTP or gRPC.
	Uses  []string `json:"uses,omitempty"`
	Calls []string `json:"calls,omitempty"`
	// Code lists the directories outside Dir whose code the unit is made of:
	// the projects it references, the packages its main imports.
	Code []string `json:"code,omitempty"`
	// UI is set when it serves a user interface (a web framework, pages).
	UI       bool     `json:"ui,omitempty"`
	Evidence Evidence `json:"evidence"`
}

// Owns reports whether a file is part of the unit's code: under its
// directory, or in one of the directories it is made of.
func (d Deployable) Owns(file string) bool {
	if d.Dir != "" && (file == d.Dir || strings.HasPrefix(file, d.Dir+"/")) {
		return true
	}
	dir := ""
	if i := strings.LastIndex(file, "/"); i >= 0 {
		dir = file[:i]
	}
	for _, c := range d.Code {
		if dir == c || (d.Lang != "go" && strings.HasPrefix(file, c+"/")) {
			return true
		}
	}
	return false
}

// Monorepo is stage 5.
type Monorepo struct {
	Tools      []string      `json:"tools"`
	ToolFiles  []string      `json:"tool_files"`
	Packages   []Package     `json:"packages"`
	Edges      []PackageEdge `json:"edges"`
	Cycles     [][]string    `json:"cycles"`
	Orphans    []string      `json:"orphans"`
	Violations []Finding     `json:"violations"`
	Findings   []Finding     `json:"findings"`
	Languages  []LangStat    `json:"languages"`
	Layers     []Layer       `json:"layers"`
}

// Layer is a group of packages (apps/, packages/, go.work…).
type Layer struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Detail string `json:"detail"`
}

// Package is an internal package of a monorepo.
type Package struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Dir       string   `json:"dir"`
	Lang      string   `json:"lang"`
	Layer     string   `json:"layer"`
	Framework string   `json:"framework,omitempty"`
	Manifest  string   `json:"manifest"`
	Declared  []string `json:"declared,omitempty"`
	// Kind is "app", "library" or "test" when it can be inferred cheaply
	// from the manifest (csproj Sdk/OutputType, package.json, Go main…).
	Kind string `json:"kind,omitempty"`
	// Entry is the resolved public entry file of a JS/TS package.
	Entry string `json:"entry,omitempty"`
}

// PackageEdge is an internal dependency between packages.
type PackageEdge struct {
	From      string     `json:"from"`
	To        string     `json:"to"`
	Declared  bool       `json:"declared"`
	Imported  bool       `json:"imported"`
	Violation bool       `json:"violation,omitempty"`
	Evidence  []Evidence `json:"evidence,omitempty"`
}

// State machine types.
type StateMachine struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Entity       string       `json:"entity"`
	Repo         string       `json:"repo"`
	Evidence     Evidence     `json:"evidence"`
	States       []State      `json:"states"`
	Transitions  []Transition `json:"transitions"`
	Alerts       []Finding    `json:"alerts"`
	DominantFile string       `json:"dominant_file,omitempty"`
	// Source: "enum" (declared enum), "sql" (UPDATE … SET col = 'x') or "ia".
	Source string `json:"source,omitempty"`
	// Dynamic: state writes whose new value is not in the code (SET col = $1).
	Dynamic []Evidence `json:"dynamic,omitempty"`
	// AI marks a machine or transitions proposed by AI (verified against the code).
	AI *StatesAI `json:"ai,omitempty"`
}

// StatesAI describes the AI completion applied to a state machine.
type StatesAI struct {
	Provider string `json:"provider"`
	Model    string `json:"model,omitempty"`
	Added    int    `json:"added"`
}

// State is one state of a state machine.
type State struct {
	Name    string `json:"name"`
	Initial bool   `json:"initial,omitempty"`
	Final   bool   `json:"final,omitempty"`
	Tested  bool   `json:"tested"`
}

// Transition is an observed state change.
type Transition struct {
	From       string   `json:"from"`
	To         string   `json:"to"`
	Trigger    string   `json:"trigger"`
	Guarded    bool     `json:"guarded"`
	Dominant   bool     `json:"dominant"`
	Confidence string   `json:"confidence"`
	Evidence   Evidence `json:"evidence"`
	// AI: proposed by AI from the cited line (not by the deterministic detector).
	AI bool `json:"ai,omitempty"`
	// Note: the AI's one-line reason, shown next to the evidence.
	Note string `json:"note,omitempty"`
}
