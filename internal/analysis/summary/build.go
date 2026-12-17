package summary

import (
	"encoding/json"
	"fmt"
	"math"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
	"github.com/arturoeanton/repo-atlas/internal/analysis/importance"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/sdk"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

// Input is what one card is built from.
type Input struct {
	Repo     model.RepoResult
	Sources  map[string][]byte // analyzed sources plus README/LICENSE/Dockerfiles
	Tables   []datamodel.Table // whole workspace (filtered by repo inside)
	DBs      []datamodel.Database
	Topology graph.Topology
	KeyFiles []importance.KeyFile // per-repo importance ranking
}

// BuildAll builds the cards of a workspace, in repo order.
func BuildAll(repos []model.RepoResult, sources map[string]map[string][]byte, dm datamodel.DataModel, topo graph.Topology, th importance.Theory) []Card {
	out := make([]Card, 0, len(repos))
	for _, r := range repos {
		kf := th.RepoKeyFiles[r.Repo.Name]
		if kf == nil {
			for _, k := range th.KeyFiles {
				if k.Repo == r.Repo.Name {
					kf = append(kf, k)
				}
			}
		}
		out = append(out, Build(Input{Repo: r, Sources: sources[r.Repo.Name], Tables: dm.Tables, DBs: dm.Databases, Topology: topo, KeyFiles: kf}))
	}
	return out
}

// Build computes the card of one repo.
func Build(in Input) Card {
	r := in.Repo
	b := &builder{in: in, repo: r.Repo.Name}
	c := Card{Repo: r.Repo.Name, FullName: r.Repo.FullName, CommitSHA: r.CommitSHA, Runtime: r.Inventory.Runtime}
	c.Stats, c.Languages = b.stats()
	c.Frameworks = b.frameworks()
	c.Run = b.run()
	c.Exposes = b.exposes()
	c.Packages = b.packages()
	c.EntryFiles = b.entryFiles(c.Exposes)
	c.Stats.Endpoints = c.Exposes.HTTP + c.Exposes.GRPC
	c.Stats.Tables = len(b.tables())
	c.DependsOn = b.depends(c.Frameworks)
	c.Vocabulary = b.vocabulary(c.Exposes)
	c.Readme = b.readme()
	c.License = b.license()
	c.Kind, c.KindLabel, c.KindReason, c.KindEvidence = b.kind(c)
	c.StartReading = b.startReading(c)
	c.Text = Render(c)
	ensure(&c)
	return c
}

type builder struct {
	in   Input
	repo string
}

func (b *builder) ev(p string, line int) model.Evidence {
	return model.Evidence{Repo: b.repo, Path: p, Line: max(line, 1)}
}

func (b *builder) src(p string) string { return string(b.in.Sources[p]) }

// ---- size and languages ----

var vendorNames = []string{"jquery", "bootstrap", "popper", "lodash", "moment", "tiny-slider", "glightbox", "wow.", "count-up",
	"niceedit", "select2", "datatables", "fontawesome", "font-awesome", "swiper", "slick", "owl.carousel", "chart.js", "highlight.pack",
	"modernizr", "polyfill", "d3.v", "three.min", "aos."}

// Vendored reports files that are not the repo's own code: minified bundles,
// copied third-party libraries and generated code.
func Vendored(p string, content []byte) bool {
	lp := strings.ToLower(p)
	base := path.Base(lp)
	if strings.Contains(base, ".min.") || strings.HasSuffix(base, ".bundle.js") || strings.HasSuffix(base, ".pb.go") || strings.HasSuffix(base, "_pb2.py") ||
		strings.HasSuffix(base, ".g.cs") || strings.HasSuffix(base, ".designer.cs") || strings.Contains(base, ".generated.") {
		return true
	}
	for _, d := range []string{"/libs/", "/vendor/", "/third_party/", "/thirdparty/", "/bower_components/", "/external/", "/migrations/"} {
		if strings.Contains("/"+lp, d) {
			return true
		}
	}
	if strings.HasSuffix(base, ".js") || strings.HasSuffix(base, ".css") {
		for _, n := range vendorNames {
			if strings.HasPrefix(base, n) {
				return true
			}
		}
	}
	if len(content) > 2000 && (strings.HasSuffix(base, ".js") || strings.HasSuffix(base, ".css")) {
		if n := strings.Count(string(content), "\n") + 1; len(content)/n > 300 {
			return true // minified without .min in the name
		}
	}
	return false
}

// generated is code produced by a tool (ANTLR, protoc…): not domain vocabulary.
func generated(p string) bool {
	base := strings.ToLower(path.Base(p))
	for _, s := range []string{"_lexer.", "_parser.", "_listener.", "_visitor.", "_base_listener", "_base_visitor", ".pb.", "_grpc.", "zz_generated", "_gen.", ".gen."} {
		if strings.Contains(base, s) {
			return true
		}
	}
	return Vendored(p, nil)
}

func (b *builder) own(f model.FileInfo) bool { return !Vendored(f.Path, b.in.Sources[f.Path]) }

func (b *builder) stats() (Stats, []Lang) {
	var st Stats
	by := map[string]int{}
	total := 0
	for _, f := range b.in.Repo.Files {
		if !b.own(f) {
			st.Vendored++
			continue
		}
		st.Files++
		st.LOC += f.Lines
		if f.Test {
			st.TestFiles++
			continue
		}
		by[f.Lang] += f.Lines
		total += f.Lines
	}
	st.HasTests = st.TestFiles > 0
	var langs []Lang
	for n, l := range by {
		if n == "" || l == 0 {
			continue
		}
		langs = append(langs, Lang{Name: n, Lines: l, Pct: math.Round(float64(l)*1000/float64(max(total, 1))) / 10})
	}
	sort.Slice(langs, func(i, j int) bool {
		if langs[i].Lines != langs[j].Lines {
			return langs[i].Lines > langs[j].Lines
		}
		return langs[i].Name < langs[j].Name
	})
	return st, langs
}

// mainLang is the main programming language (not SQL/Shell/Protobuf when
// there is another one).
func mainLang(langs []Lang) string {
	for _, l := range langs {
		switch l.Name {
		case "SQL", "Shell", "Protobuf":
			continue
		}
		if l.Pct >= 5 {
			return l.Name
		}
	}
	if len(langs) > 0 {
		return langs[0].Name
	}
	return ""
}

// ---- frameworks and libraries (from declared dependencies) ----

type known struct {
	label, cat string
	match      func(n string) bool
}

func exact(names ...string) func(string) bool {
	return func(n string) bool {
		for _, x := range names {
			if n == x {
				return true
			}
		}
		return false
	}
}

func prefix(ps ...string) func(string) bool {
	return func(n string) bool {
		for _, p := range ps {
			if strings.HasPrefix(n, p) {
				return true
			}
		}
		return false
	}
}

func contains(ps ...string) func(string) bool {
	return func(n string) bool {
		for _, p := range ps {
			if strings.Contains(n, p) {
				return true
			}
		}
		return false
	}
}

// knownDeps maps dependency names (lowercase) to frameworks, data stores and
// brokers. Order matters only for display.
var knownDeps = []known{
	// web / rpc
	{"gin", "web", prefix("github.com/gin-gonic/gin")},
	{"Fiber", "web", prefix("github.com/gofiber/fiber")},
	{"Echo", "web", prefix("github.com/labstack/echo")},
	{"chi", "web", prefix("github.com/go-chi/chi")},
	{"gorilla/mux", "web", prefix("github.com/gorilla/mux")},
	{"gRPC", "rpc", exact("google.golang.org/grpc", "grpcio", "@grpc/grpc-js", "grpc.aspnetcore", "grpc-netty", "grpc-netty-shaded")},
	{"Spring Boot", "web", contains("spring-boot-starter")},
	{"ASP.NET Core", "web", prefix("microsoft.aspnetcore")},
	{"Express", "web", exact("express")},
	{"NestJS", "web", exact("@nestjs/core")},
	{"Fastify", "web", exact("fastify")},
	{"Koa", "web", exact("koa")},
	{"FastAPI", "web", exact("fastapi")},
	{"Flask", "web", exact("flask")},
	{"Django", "web", exact("django")},
	{"Next.js", "ui", exact("next")},
	{"React", "ui", exact("react")},
	{"Vue", "ui", exact("vue")},
	{"Angular", "ui", exact("@angular/core")},
	{"Svelte", "ui", exact("svelte", "@sveltejs/kit")},
	// cli / workers
	{"Cobra", "cli", prefix("github.com/spf13/cobra")},
	{"urfave/cli", "cli", prefix("github.com/urfave/cli")},
	{"Click", "cli", exact("click")},
	{"Typer", "cli", exact("typer")},
	{"Commander", "cli", exact("commander")},
	{"yargs", "cli", exact("yargs")},
	{"Celery", "worker", exact("celery")},
	{"River", "worker", prefix("github.com/riverqueue/river")},
	{"BullMQ", "worker", exact("bullmq", "bull")},
	// orm
	{"GORM", "orm", prefix("gorm.io/gorm")},
	{"ent", "orm", prefix("entgo.io/ent")},
	{"sqlc", "orm", prefix("github.com/sqlc-dev")},
	{"SQLAlchemy", "orm", exact("sqlalchemy", "flask-sqlalchemy")},
	{"Prisma", "orm", exact("prisma", "@prisma/client")},
	{"TypeORM", "orm", exact("typeorm")},
	{"Sequelize", "orm", exact("sequelize")},
	{"Mongoose", "orm", exact("mongoose")},
	{"Entity Framework Core", "orm", prefix("microsoft.entityframeworkcore")},
	{"JPA/Hibernate", "orm", contains("spring-boot-starter-data-jpa", "hibernate-core")},
	// auth
	{"JWT", "auth", prefix("github.com/golang-jwt/jwt", "pyjwt", "jsonwebtoken", "system.identitymodel.tokens.jwt", "jjwt")},
	{"Flask-Login", "auth", exact("flask-login")},
	{"Flask-Security", "auth", exact("flask-security", "flask-security-too")},
	{"OAuth", "auth", exact("oauthlib", "requests-oauthlib", "flask-dance", "golang.org/x/oauth2", "passport")},
}

// storeDeps maps drivers to the data store / broker they reach.
var storeDeps = []struct {
	kind, label, cat string
	match            func(string) bool
}{
	{"postgres", "PostgreSQL", "db", contains("jackc/pgx", "lib/pq", "psycopg", "asyncpg", "npgsql", "org.postgresql", "postgresql")},
	{"postgres", "PostgreSQL", "db", exact("pg", "postgres")},
	{"mysql", "MySQL", "db", contains("go-sql-driver/mysql", "pymysql", "mysqlclient", "mysql-connector", "mysql2", "mysqlconnector", "pomelo.entityframeworkcore.mysql")},
	{"sqlite", "SQLite", "db", contains("sqlite")},
	{"sqlserver", "SQL Server", "db", contains("sqlserver", "mssql", "microsoft.data.sqlclient", "system.data.sqlclient")},
	{"mongodb", "MongoDB", "db", contains("mongo-driver", "pymongo", "motor", "mongodb.driver", "mongoose")},
	{"mongodb", "MongoDB", "db", exact("mongodb")},
	{"couchbase", "Couchbase", "db", contains("couchbase")},
	{"cassandra", "Cassandra", "db", contains("gocql", "cassandra")},
	{"dynamodb", "DynamoDB", "db", contains("dynamodb")},
	{"redis", "Redis", "cache", contains("go-redis", "ioredis", "stackexchange.redis", "jedis", "lettuce", "redis-py")},
	{"redis", "Redis", "cache", exact("redis")},
	{"elasticsearch", "Elasticsearch", "search", contains("elasticsearch", "opensearch")},
	{"kafka", "Kafka", "broker", contains("kafka", "sarama")},
	{"rabbitmq", "RabbitMQ", "broker", contains("amqp", "pika", "rabbitmq", "masstransit.rabbitmq")},
	{"nats", "NATS", "broker", contains("nats-io/nats", "nats.py", "nats.ws")},
	{"nats", "NATS", "broker", exact("nats")},
	{"sqs", "Amazon SQS", "broker", contains("aws-sdk-go-v2/service/sqs", "@aws-sdk/client-sqs", "awssdk.sqs")},
	{"pubsub", "Google Pub/Sub", "broker", contains("cloud.google.com/go/pubsub", "google-cloud-pubsub", "@google-cloud/pubsub")},
}

var infraLabel = map[string]string{
	"postgres": "PostgreSQL", "mysql": "MySQL", "sqlite": "SQLite", "sqlserver": "SQL Server", "mongodb": "MongoDB", "couchbase": "Couchbase",
	"redis": "Redis", "kafka": "Kafka", "rabbitmq": "RabbitMQ", "sqs": "Amazon SQS", "nats": "NATS", "elasticsearch": "Elasticsearch",
	"cassandra": "Cassandra", "dynamodb": "DynamoDB", "oracle": "Oracle", "mariadb": "MariaDB", "db": "Base de datos", "pubsub": "Google Pub/Sub",
}

var infraCat = map[string]string{"redis": "cache", "kafka": "broker", "rabbitmq": "broker", "sqs": "broker", "nats": "broker", "pubsub": "broker", "elasticsearch": "search"}

func label(kind string) string {
	if l := infraLabel[kind]; l != "" {
		return l
	}
	if kind == "" {
		return "Base de datos"
	}
	return strings.ToUpper(kind[:1]) + kind[1:]
}

func (b *builder) frameworks() []Fact {
	var out []Fact
	seen := map[string]bool{}
	for _, d := range b.in.Repo.Config.Dependencies {
		n := strings.ToLower(d.Name)
		for _, k := range knownDeps {
			if !seen[k.label] && k.match(n) {
				if (k.cat == "cli" || k.cat == "auth" || k.cat == "worker") && !b.imported(n) {
					continue // pinned transitively (requirements.txt), not used by the code
				}
				seen[k.label] = true
				detail := d.Name
				if d.Version != "" {
					detail += " " + d.Version
				}
				out = append(out, Fact{Label: k.label, Detail: detail, Category: k.cat, Evidence: b.ev(d.Evidence.Path, d.Evidence.Line)})
			}
		}
	}
	// Frameworks found by the inventory without a dependency line (csproj Sdk.Web, Next version…).
	for _, f := range b.in.Repo.Inventory.Frameworks {
		base := strings.Fields(f)[0]
		dup := false
		for k := range seen {
			if strings.EqualFold(strings.Fields(k)[0], base) || strings.EqualFold(k, f) {
				dup = true
			}
		}
		if dup {
			continue
		}
		p, line := b.findInManifests(frameworkNeedle(f))
		if strings.Contains(lineText(b.src(p), line), "indirect") {
			continue // a transitive requirement, not the repo's framework
		}
		seen[f] = true
		out = append(out, Fact{Label: f, Category: frameworkCat(f), Evidence: b.ev(p, line)})
	}
	return out
}

func frameworkCat(f string) string {
	switch strings.Fields(f)[0] {
	case "React", "Vue", "Angular", "Next.js", "Vite", "Svelte":
		return "ui"
	case "gRPC":
		return "rpc"
	}
	return "web"
}

func lineText(s string, line int) string {
	ls := strings.Split(s, "\n")
	if line < 1 || line > len(ls) {
		return ""
	}
	return ls[line-1]
}

// imported reports whether some source file imports the dependency.
func (b *builder) imported(dep string) bool {
	dep = strings.ToLower(dep)
	alt := strings.ReplaceAll(dep, "-", "_")
	for _, im := range b.in.Repo.Facts.Imports {
		m := strings.ToLower(im.Module)
		if m == dep || m == alt || strings.HasPrefix(m, dep+"/") || strings.HasPrefix(m, alt+".") || strings.HasPrefix(m, dep+".") {
			return true
		}
	}
	return false
}

func frameworkNeedle(f string) string {
	switch {
	case strings.HasPrefix(f, "ASP.NET"):
		return "Sdk.Web"
	case strings.HasPrefix(f, "Spring Boot"):
		return "spring-boot"
	case strings.HasPrefix(f, "Next.js"):
		return `"next"`
	}
	return strings.ToLower(strings.Fields(f)[0])
}

func (b *builder) findInManifests(needle string) (string, int) {
	for _, m := range b.in.Repo.Inventory.Manifests {
		s := b.src(m)
		if i := strings.Index(strings.ToLower(s), strings.ToLower(needle)); i >= 0 {
			return m, strings.Count(s[:i], "\n") + 1
		}
	}
	if len(b.in.Repo.Inventory.Manifests) > 0 {
		return b.in.Repo.Inventory.Manifests[0], 1
	}
	return "", 0
}

// ---- how it runs ----

var (
	pyMainRe     = regexp.MustCompile(`(?m)^if\s+__name__\s*==\s*['"]__main__['"]\s*:`)
	pyRunRe      = regexp.MustCompile(`(?m)^\s*(app|application|server)\.run\(|uvicorn\.run\(|serve\(app`)
	dockerCmdRe  = regexp.MustCompile(`(?im)^\s*(CMD|ENTRYPOINT)\s+(.+)$`)
	dockerExpose = regexp.MustCompile(`(?im)^\s*EXPOSE\s+(.+)$`)
	dockerFromRe = regexp.MustCompile(`(?im)^\s*FROM\s+(\S+)`)
	helmNameRe   = regexp.MustCompile(`(?m)^name:\s*(\S+)`)
	csMainRe     = regexp.MustCompile(`WebApplication\.CreateBuilder|Host\.CreateDefaultBuilder|static\s+(async\s+)?\w+\s+Main\(`)
)

func lineAt(s string, i int) int { return strings.Count(s[:i], "\n") + 1 }

func (b *builder) codeFiles() []string {
	var out []string
	for _, f := range b.in.Repo.Files {
		if !f.Test && b.own(f) {
			out = append(out, f.Path)
		}
	}
	return out
}

func (b *builder) run() []Fact {
	var out []Fact
	add := func(f Fact) {
		if len(out) < MaxRun && f.Evidence.Path != "" {
			out = append(out, f)
		}
	}
	r := b.in.Repo
	// Go binaries: func main in package main.
	var mains []model.Function
	for _, f := range r.Facts.Functions {
		if f.Name == "main" && f.Class == "" && !f.Test && strings.HasSuffix(f.Path, ".go") && strings.Contains(b.src(f.Path), "package main") && !Vendored(f.Path, nil) {
			mains = append(mains, f)
		}
	}
	sort.Slice(mains, func(i, j int) bool {
		return len(mains[i].Path) < len(mains[j].Path) || len(mains[i].Path) == len(mains[j].Path) && mains[i].Path < mains[j].Path
	})
	for i, f := range mains {
		if i >= 3 {
			break
		}
		name := path.Base(path.Dir(f.Path))
		if path.Dir(f.Path) == "." {
			name = b.repo
		}
		add(Fact{Label: "Binario Go `" + name + "`", Detail: "func main en " + f.Path, Category: "runtime", Evidence: b.ev(f.Path, f.Start)})
	}
	// Spring Boot / Java main.
	for _, a := range r.Facts.Annotations {
		if a.Name == "SpringBootApplication" {
			add(Fact{Label: "Aplicación Spring Boot", Detail: "@SpringBootApplication " + a.Target, Category: "runtime", Evidence: b.ev(a.Path, a.Line)})
			break
		}
	}
	// .NET Program.cs.
	for _, p := range b.codeFiles() {
		if strings.HasSuffix(p, "Program.cs") {
			s := b.src(p)
			if loc := csMainRe.FindStringIndex(s); loc != nil {
				add(Fact{Label: "Programa .NET", Detail: p, Category: "runtime", Evidence: b.ev(p, lineAt(s, loc[0]))})
			}
		}
	}
	// Python entry points.
	for _, p := range b.codeFiles() {
		if !strings.HasSuffix(p, ".py") {
			continue
		}
		s := b.src(p)
		if loc := pyRunRe.FindStringIndex(s); loc != nil {
			add(Fact{Label: "servidor Python con `" + strings.TrimSpace(strings.SplitN(s[loc[0]:], "(", 2)[0]) + "()`", Detail: strings.TrimSpace(s[loc[0]:min(len(s), loc[0]+60)]), Category: "runtime", Evidence: b.ev(p, lineAt(s, loc[0]))})
		} else if loc := pyMainRe.FindStringIndex(s); loc != nil {
			add(Fact{Label: "Script Python `" + p + "`", Detail: "if __name__ == \"__main__\"", Category: "runtime", Evidence: b.ev(p, lineAt(s, loc[0]))})
		} else if path.Base(p) == "manage.py" {
			add(Fact{Label: "Proyecto Django (`manage.py`)", Category: "runtime", Evidence: b.ev(p, 1)})
		}
	}
	// package.json scripts and bin.
	for _, m := range r.Inventory.Manifests {
		if path.Base(m) != "package.json" || strings.Count(m, "/") > 1 {
			continue
		}
		s := b.src(m)
		var pj struct {
			Scripts map[string]string `json:"scripts"`
			Bin     json.RawMessage   `json:"bin"`
		}
		if json.Unmarshal([]byte(s), &pj) != nil {
			continue
		}
		for _, k := range []string{"start", "dev", "serve"} {
			if cmd, ok := pj.Scripts[k]; ok {
				if i := strings.Index(s, `"`+k+`"`); i >= 0 {
					add(Fact{Label: "npm run " + k, Detail: cmd, Category: "runtime", Evidence: b.ev(m, lineAt(s, i))})
				}
				break
			}
		}
		if len(pj.Bin) > 0 {
			if i := strings.Index(s, `"bin"`); i >= 0 {
				add(Fact{Label: "Ejecutable npm (bin)", Category: "cli", Evidence: b.ev(m, lineAt(s, i))})
			}
		}
	}
	// Dockerfiles: the last CMD/ENTRYPOINT and EXPOSE.
	for _, d := range r.Inventory.Dockerfiles {
		s := b.src(d)
		if s == "" {
			add(Fact{Label: "Imagen Docker", Detail: d, Category: "deploy", Evidence: b.ev(d, 1)})
			continue
		}
		ms := dockerCmdRe.FindAllStringSubmatchIndex(s, -1)
		detail, line := "", 1
		if len(ms) > 0 {
			m := ms[len(ms)-1]
			detail = strings.TrimSpace(s[m[2]:m[3]]) + " " + strings.TrimSpace(s[m[4]:m[5]])
			line = lineAt(s, m[0])
		} else if m := dockerFromRe.FindStringSubmatchIndex(s); m != nil {
			detail, line = "FROM "+s[m[2]:m[3]], lineAt(s, m[0])
		}
		if m := dockerExpose.FindStringSubmatch(s); m != nil {
			detail = strings.TrimSpace(detail + " · puerto " + strings.TrimSpace(m[1]))
		}
		add(Fact{Label: "Imagen Docker (`" + d + "`)", Detail: truncate(detail, 90), Category: "deploy", Evidence: b.ev(d, line)})
		break
	}
	for _, p := range sortedKeys(b.in.Sources) {
		if strings.EqualFold(p, "Procfile") {
			add(Fact{Label: "Procfile", Detail: truncate(firstLine(b.src(p)), 80), Category: "deploy", Evidence: b.ev(p, 1)})
		}
	}
	for _, h := range r.Inventory.Helm {
		if path.Base(strings.ToLower(h)) != "chart.yaml" {
			continue
		}
		s := b.src(h)
		name, line := path.Base(path.Dir(h)), 1
		if m := helmNameRe.FindStringSubmatchIndex(s); m != nil {
			name, line = s[m[2]:m[3]], lineAt(s, m[0])
		}
		add(Fact{Label: "Chart de Helm `" + name + "`", Category: "deploy", Evidence: b.ev(h, line)})
		break
	}
	if len(r.Inventory.Compose) > 0 {
		add(Fact{Label: "docker compose", Detail: strings.Join(r.Inventory.Compose, ", "), Category: "deploy", Evidence: b.ev(r.Inventory.Compose[0], 1)})
	}
	if len(r.Inventory.K8s) > 0 {
		add(Fact{Label: plural(len(r.Inventory.K8s), "manifiesto de Kubernetes", "manifiestos de Kubernetes"), Category: "deploy", Evidence: b.ev(r.Inventory.K8s[0], 1)})
	}
	return out
}

// ---- what it exposes ----

var opsSegments = map[string]bool{"health": true, "healthz": true, "readyz": true, "livez": true, "ready": true, "live": true, "ping": true, "metrics": true,
	"status": true, "static": true, "assets": true, "favicon.ico": true, "robots.txt": true, "sitemap.xml": true, "swagger": true, "docs": true, "openapi.json": true, "version": true}

var prefixSegments = map[string]bool{"api": true, "v1": true, "v2": true, "v3": true, "rest": true, "public": true, "internal": true}

func isParam(seg string) bool {
	return seg == "{}" || strings.HasPrefix(seg, "{") || strings.HasPrefix(seg, ":") || strings.HasPrefix(seg, "<") || seg == "*" || strings.HasPrefix(seg, "$")
}

// resourceOf is the first meaningful segment of a route ("/api/v1/invoices/{id}" → "invoices").
func resourceOf(route string) string {
	segs := strings.Split(strings.Trim(route, "/"), "/")
	for i, s := range segs {
		if s == "" || isParam(s) || prefixSegments[strings.ToLower(s)] || strings.HasPrefix(s, ".") {
			continue
		}
		// SCIM-style "/scim/v2/Users": the version marks a prefix.
		if i+1 < len(segs) && prefixSegments[strings.ToLower(segs[i+1])] {
			continue
		}
		return s
	}
	return "/"
}

var (
	cobraUseRe  = regexp.MustCompile(`Use:\s*"([a-zA-Z][\w-]*)`)
	clickCmdRe  = regexp.MustCompile(`@(?:\w+\.)?command\((?:\s*(?:name\s*=\s*)?["']([\w-]+)["'])?`)
	argparseRe  = regexp.MustCompile(`add_parser\(\s*["']([\w-]+)["']`)
	commanderRe = regexp.MustCompile(`\.command\(\s*["']([\w-]+)`)
)

func (b *builder) exposes() Exposes {
	r := b.in.Repo
	var x Exposes
	type group struct {
		res     *Resource
		methods map[string]bool
		order   int
		handled bool
	}
	groups := map[string]*group{}
	seenRoute := map[string]bool{}
	services := map[string]bool{}
	for _, e := range r.Entries {
		switch e.Kind {
		case model.EntryHTTP:
			key := e.Method + " " + e.Route
			if seenRoute[key] {
				continue
			}
			seenRoute[key] = true
			x.HTTP++
			name := resourceOf(e.Route)
			g := groups[strings.ToLower(name)]
			if g == nil {
				disp := name
				if name != "/" {
					disp = "/" + name
				}
				g = &group{res: &Resource{Name: disp, Sample: strings.TrimSpace(e.Method + " " + e.Route), Ops: opsSegments[strings.ToLower(name)], Evidence: b.ev(e.Evidence.Path, e.Evidence.Line)}, methods: map[string]bool{}, order: len(groups)}
				groups[strings.ToLower(name)] = g
			}
			if !g.handled && e.Handler != "" {
				// Prefer a sample with a handler (detected server-side).
				g.handled = true
				g.res.Sample, g.res.Evidence = strings.TrimSpace(e.Method+" "+e.Route), b.ev(e.Evidence.Path, e.Evidence.Line)
			}
			g.res.Count++
			if e.Method != "" {
				g.methods[e.Method] = true
			}
		case model.EntryGRPC:
			x.GRPC++
			if !services[e.Service] && e.Service != "" {
				services[e.Service] = true
				x.Services = append(x.Services, Fact{Label: e.Service, Detail: e.RPC, Category: "rpc", Evidence: b.ev(e.Evidence.Path, e.Evidence.Line)})
			}
		case model.EntryConsumer:
			x.Consumers++
			if len(x.Topics) < 4 {
				x.Topics = append(x.Topics, Fact{Label: e.Topic, Detail: e.Broker, Category: "broker", Evidence: b.ev(e.Evidence.Path, e.Evidence.Line)})
			}
		case model.EntryCron, model.EntryJob:
			x.Crons++
			if len(x.Jobs) < 4 {
				x.Jobs = append(x.Jobs, Fact{Label: orStr(e.Handler, e.Schedule), Detail: e.Schedule, Category: "worker", Evidence: b.ev(e.Evidence.Path, e.Evidence.Line)})
			}
		}
	}
	// Contract repos: services declared in .proto without an implementation here.
	if x.GRPC == 0 {
		for _, pf := range r.Facts.Protos {
			for _, s := range pf.Services {
				if !services[s.Name] && len(x.Services) < 6 {
					services[s.Name] = true
					x.Services = append(x.Services, Fact{Label: s.Name, Detail: fmt.Sprintf("%d RPC (contrato)", len(s.RPCs)), Category: "rpc", Evidence: b.ev(pf.Path, s.Line)})
				}
			}
		}
	}
	gs := make([]*group, 0, len(groups))
	for _, g := range groups {
		ms := make([]string, 0, len(g.methods))
		for m := range g.methods {
			ms = append(ms, m)
		}
		sort.Slice(ms, func(i, j int) bool { return methodRank(ms[i]) < methodRank(ms[j]) })
		g.res.Methods = ms
		gs = append(gs, g)
	}
	sort.Slice(gs, func(i, j int) bool {
		a, c := gs[i], gs[j]
		if a.res.Ops != c.res.Ops {
			return !a.res.Ops
		}
		if a.res.Count != c.res.Count {
			return a.res.Count > c.res.Count
		}
		return a.order < c.order
	})
	for _, g := range gs {
		if len(x.Resources) < MaxResources {
			x.Resources = append(x.Resources, *g.res)
		}
	}
	x.Commands = b.commands()
	x.CLI = len(x.Commands)
	return x
}

// packages are the internal packages of a monorepo (apps first).
func (b *builder) packages() []Fact {
	m := b.in.Repo.Monorepo
	if m == nil {
		return []Fact{}
	}
	ps := append([]model.Package{}, m.Packages...)
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].Kind == "app" && ps[j].Kind != "app" })
	var out []Fact
	for _, p := range ps {
		if p.Kind == "test" || len(out) >= 8 {
			continue
		}
		out = append(out, Fact{Label: orStr(p.Dir, p.Name), Detail: orStr(p.Framework, p.Lang), Category: orStr(p.Kind, "package"), Evidence: b.ev(p.Manifest, 1)})
	}
	return out
}

// entryFiles are the files that register most entries (routes first).
func (b *builder) entryFiles(x Exposes) []Fact {
	count := map[string]int{}
	first := map[string]int{}
	for _, e := range b.in.Repo.Entries {
		p := e.Evidence.Path
		if p == "" || symbolsTest(p) || x.HTTP > 0 && e.Kind != model.EntryHTTP || !strings.Contains(p, ".") || Vendored(p, nil) {
			continue
		}
		if e.Kind == model.EntryHTTP && e.Handler == "" && (strings.HasSuffix(p, ".js") || strings.HasSuffix(p, ".ts")) && x.HTTP > 0 {
			continue // client-side calls seen as routes in static JS
		}
		count[p]++
		if first[p] == 0 || e.Evidence.Line < first[p] {
			first[p] = e.Evidence.Line
		}
	}
	type kv struct {
		p string
		n int
	}
	var all []kv
	for p, n := range count {
		all = append(all, kv{p, n})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].n != all[j].n {
			return all[i].n > all[j].n
		}
		return all[i].p < all[j].p
	})
	what := func(n int) string {
		if x.HTTP > 0 {
			return plural(n, "ruta", "rutas")
		}
		return plural(n, "entrada", "entradas")
	}
	var out []Fact
	for _, a := range all {
		if len(out) >= 4 {
			break
		}
		out = append(out, Fact{Label: a.p, Detail: what(a.n), Category: "entry", Evidence: b.ev(a.p, first[a.p])})
	}
	return out
}

func methodRank(m string) int {
	switch m {
	case "GET":
		return 0
	case "POST":
		return 1
	case "PUT":
		return 2
	case "PATCH":
		return 3
	case "DELETE":
		return 4
	}
	return 5
}

func (b *builder) commands() []Fact {
	var out []Fact
	seen := map[string]bool{}
	for _, p := range b.codeFiles() {
		s := b.src(p)
		var re *regexp.Regexp
		switch {
		case strings.HasSuffix(p, ".go") && strings.Contains(s, "cobra"):
			re = cobraUseRe
		case strings.HasSuffix(p, ".py") && (strings.Contains(s, "import click") || strings.Contains(s, "import typer")):
			re = clickCmdRe
		case strings.HasSuffix(p, ".py") && strings.Contains(s, "argparse"):
			re = argparseRe
		case (strings.HasSuffix(p, ".js") || strings.HasSuffix(p, ".ts")) && strings.Contains(s, "commander"):
			re = commanderRe
		default:
			continue
		}
		for _, m := range re.FindAllStringSubmatchIndex(s, -1) {
			name := ""
			if m[2] >= 0 {
				name = s[m[2]:m[3]]
			}
			if name == "" || seen[name] || len(out) >= 8 {
				continue
			}
			seen[name] = true
			out = append(out, Fact{Label: name, Category: "cli", Evidence: b.ev(p, lineAt(s, m[0]))})
		}
	}
	return out
}

// ---- what it depends on ----

func (b *builder) tables() []datamodel.Table {
	var out []datamodel.Table
	for _, t := range b.in.Tables {
		if has(t.DefinedIn, b.repo) || has(t.Readers, b.repo) || has(t.Writers, b.repo) {
			out = append(out, t)
		}
	}
	return out
}

func has(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func (b *builder) depends(fw []Fact) []Dep {
	var out []Dep
	seen := map[string]bool{}
	add := func(d Dep) {
		key := d.Kind + "|" + strings.ToLower(d.Name)
		if seen[key] || d.Evidence.Path == "" || len(out) >= MaxDeps {
			return
		}
		seen[key] = true
		out = append(out, d)
	}
	r := b.in.Repo
	storeKind := func(kind string) string {
		if c := infraCat[kind]; c != "" {
			return c
		}
		return "db"
	}
	// Databases of the data model (tables evidence of this repo first).
	for _, db := range b.in.DBs {
		if !has(db.Repos, b.repo) {
			continue
		}
		var e model.Evidence
		for _, t := range b.tables() {
			if t.DB == db.ID {
				for _, x := range t.Evidence {
					if x.Repo == b.repo {
						e = x
						break
					}
				}
			}
			if e.Path != "" {
				break
			}
		}
		if e.Path == "" {
			for _, o := range r.Outbounds {
				if o.Kind == model.OutDB && "infra:"+o.DB == db.ID {
					e = o.Evidence
					break
				}
			}
		}
		if e.Path != "" {
			add(Dep{Kind: storeKind(db.Kind), Name: label(db.Kind), Target: storeTarget(r, db.Kind), Evidence: b.ev(e.Path, e.Line)})
		}
	}
	// Direct drivers declared in manifests.
	for _, d := range r.Config.Dependencies {
		n := strings.ToLower(d.Name)
		for _, s := range storeDeps {
			if s.match(n) {
				add(Dep{Kind: s.cat, Name: s.label, Target: storeTarget(r, s.kind), Evidence: b.ev(d.Evidence.Path, d.Evidence.Line)})
				break
			}
		}
	}
	// Connection URIs in code and config ("sqlite:///file.db", "postgres://…").
	for _, p := range sortedKeys(b.in.Sources) {
		if symbolsTest(p) || Vendored(p, nil) || IsDocPath(p) {
			continue
		}
		s := b.src(p)
		for _, m := range uriRe.FindAllStringSubmatchIndex(s, -1) {
			kind := uriKind(strings.ToLower(s[m[2]:m[3]]))
			add(Dep{Kind: storeKind(kind), Name: label(kind), Target: storeTarget(r, kind), Evidence: b.ev(p, lineAt(s, m[0]))})
		}
	}
	// Outbounds: databases, brokers.
	for _, o := range r.Outbounds {
		switch o.Kind {
		case model.OutDB:
			if o.DB != "" && o.DB != "db" {
				add(Dep{Kind: storeKind(o.DB), Name: label(o.DB), Target: storeTarget(r, o.DB), Evidence: b.ev(o.Evidence.Path, o.Evidence.Line)})
			}
		case model.OutProduce:
			if o.Broker != "" {
				add(Dep{Kind: "broker", Name: label(o.Broker), Target: "infra:" + o.Broker, Evidence: b.ev(o.Evidence.Path, o.Evidence.Line)})
			}
		}
	}
	for _, e := range r.Entries {
		if e.Kind == model.EntryConsumer && e.Broker != "" {
			add(Dep{Kind: "broker", Name: label(e.Broker), Target: "infra:" + e.Broker, Evidence: b.ev(e.Evidence.Path, e.Evidence.Line)})
		}
	}
	// Infra declared in compose/k8s/config.
	for _, i := range r.Config.Infra {
		if i.Evidence.Path != "" {
			add(Dep{Kind: storeKind(i.Kind), Name: label(i.Kind), Target: storeTarget(r, i.Kind), Evidence: b.ev(i.Evidence.Path, i.Evidence.Line)})
		}
	}
	// Other repos of the workspace (topology edges).
	self := graph.RepoNodeID(b.repo)
	nodes := map[string]graph.Node{}
	for _, n := range b.in.Topology.Nodes {
		nodes[n.ID] = n
	}
	for _, e := range b.in.Topology.Edges {
		if e.From != self || e.To == self {
			continue
		}
		n, ok := nodes[e.To]
		if !ok || n.Kind != "repo" {
			continue
		}
		var ev model.Evidence
		for _, x := range e.Evidence {
			if x.Repo == b.repo {
				ev = x
				break
			}
		}
		if ev.Path == "" {
			continue
		}
		add(Dep{Kind: "repo", Name: n.Label, Target: n.ID, Evidence: b.ev(ev.Path, ev.Line)})
	}
	// External HTTP APIs (outbounds with a literal host that matched nothing).
	for _, o := range b.in.Topology.Unmatched {
		if o.Repo != b.repo || o.Kind != model.OutHTTP {
			continue
		}
		h := strings.ToLower(o.Host)
		if h == "" || strings.ContainsAny(h, "${}") || h == "localhost" || strings.HasPrefix(h, "127.") || !strings.Contains(h, ".") {
			continue
		}
		add(Dep{Kind: "external", Name: h, Evidence: b.ev(o.Evidence.Path, o.Evidence.Line)})
	}
	_ = fw
	specific := false
	for _, d := range out {
		if d.Kind == "db" && graph.InfraKind(d.Target) != "db" {
			specific = true
		}
	}
	if specific {
		var keep []Dep
		for _, d := range out {
			if graph.InfraKind(d.Target) != "db" {
				keep = append(keep, d)
			}
		}
		out = keep
	}
	sort.SliceStable(out, func(i, j int) bool { return depRank(out[i].Kind) < depRank(out[j].Kind) })
	return out
}

var uriRe = regexp.MustCompile(`["'=\s](postgres(?:ql)?|mysql|mariadb|sqlite|mongodb(?:\+srv)?|rediss?|amqps?|sqlserver|mssql|nats|cassandra|couchbases?)(?:\+\w+)?://`)

func uriKind(s string) string {
	switch {
	case strings.HasPrefix(s, "postgres"):
		return "postgres"
	case strings.HasPrefix(s, "mongodb"):
		return "mongodb"
	case strings.HasPrefix(s, "redis"):
		return "redis"
	case strings.HasPrefix(s, "amqp"):
		return "rabbitmq"
	case s == "mssql":
		return "sqlserver"
	case strings.HasPrefix(s, "couchbase"):
		return "couchbase"
	}
	return s
}

// IsDocPath is a root README/LICENSE/COPYING or a Dockerfile.
func IsDocPath(p string) bool {
	l := strings.ToLower(path.Base(p))
	stem := strings.TrimSuffix(l, path.Ext(l))
	return l == "dockerfile" || strings.HasPrefix(l, "dockerfile.") || !strings.Contains(p, "/") && (stem == "readme" || stem == "license" || stem == "licence" || stem == "copying")
}

func depRank(k string) int {
	switch k {
	case "db":
		return 0
	case "cache", "search":
		return 1
	case "broker":
		return 2
	case "repo":
		return 3
	}
	return 4
}

// ---- kind ----

func (b *builder) kind(c Card) (kind, lbl, reason string, ev *model.Evidence) {
	r := b.in.Repo
	firstEntry := func(kinds ...string) *model.Evidence {
		for _, e := range r.Entries {
			for _, k := range kinds {
				if e.Kind == k && e.Evidence.Path != "" {
					x := b.ev(e.Evidence.Path, e.Evidence.Line)
					return &x
				}
			}
		}
		return nil
	}
	hasCat := func(cat string) *model.Evidence {
		for _, f := range c.Frameworks {
			if f.Category == cat {
				x := f.Evidence
				return &x
			}
		}
		return nil
	}
	code := 0
	for _, l := range c.Languages {
		switch l.Name {
		case "SQL", "Shell", "Protobuf":
		default:
			code += l.Lines
		}
	}
	runtime := false
	for _, f := range c.Run {
		runtime = runtime || f.Category == "runtime"
	}
	// Infra: deployment descriptors and (almost) no program of its own.
	deploy := !runtime && c.Exposes.CLI == 0 && (len(r.Inventory.Helm)+len(r.Inventory.K8s)+len(r.Inventory.Compose) > 0 || code == 0 && len(r.Inventory.Dockerfiles) > 0)
	switch {
	case r.Type.Kind == model.KindMonorepo:
		return KindMonorepo, "Monorepo", r.Type.Reason, b.firstManifest()
	case code < 300 && deploy && len(r.Entries) == 0:
		p := ""
		switch {
		case len(r.Inventory.Helm) > 0:
			p = r.Inventory.Helm[0]
		case len(r.Inventory.K8s) > 0:
			p = r.Inventory.K8s[0]
		case len(r.Inventory.Compose) > 0:
			p = r.Inventory.Compose[0]
		default:
			p = r.Inventory.Dockerfiles[0]
		}
		x := b.ev(p, 1)
		return KindInfra, "Infraestructura", "casi todo son descriptores de despliegue (Helm, Kubernetes, compose)", &x
	case r.Type.Kind == model.KindFrontend:
		e := hasCat("ui")
		if e == nil {
			e = b.firstManifest()
		}
		return KindFrontend, "Frontend", r.Type.Reason, e
	case c.Exposes.HTTP+c.Exposes.GRPC > 0:
		return KindBackend, "Servicio backend", "expone rutas HTTP o servicios gRPC", firstEntry(model.EntryHTTP, model.EntryGRPC)
	case c.Exposes.Consumers+c.Exposes.Crons > 0:
		return KindWorker, "Worker", "solo consume mensajes o ejecuta tareas programadas", firstEntry(model.EntryConsumer, model.EntryCron, model.EntryJob)
	case c.Exposes.CLI > 0 || hasCat("cli") != nil:
		if len(c.Exposes.Commands) > 0 {
			x := c.Exposes.Commands[0].Evidence
			return KindCLI, "CLI", "define comandos de línea de comandos", &x
		}
		return KindCLI, "CLI", "usa una librería de línea de comandos", hasCat("cli")
	case r.Type.Kind == model.KindLibrary:
		return KindLibrary, "Librería", r.Type.Reason, b.firstManifest()
	}
	for _, f := range c.Run {
		if f.Category == "runtime" {
			x := f.Evidence
			return KindApplication, "Aplicación", "se ejecuta como proceso pero no se detectaron entradas", &x
		}
	}
	return KindApplication, "Aplicación", orStr(r.Type.Reason, "desplegable sin entradas detectadas"), b.firstManifest()
}

func (b *builder) firstManifest() *model.Evidence {
	ms := append([]string{}, b.in.Repo.Inventory.Manifests...)
	sort.Slice(ms, func(i, j int) bool { return strings.Count(ms[i], "/") < strings.Count(ms[j], "/") })
	if len(ms) == 0 {
		return nil
	}
	x := b.ev(ms[0], 1)
	return &x
}

// ---- where to start reading ----

func (b *builder) startReading(c Card) []Reading {
	var out []Reading
	seen := map[string]bool{}
	add := func(p string, line int, why string) {
		if p == "" || seen[p] || len(out) >= MaxReading || Vendored(p, b.in.Sources[p]) {
			return
		}
		if _, ok := b.in.Sources[p]; !ok {
			return
		}
		seen[p] = true
		out = append(out, Reading{Path: p, Line: line, Why: why})
	}
	for _, f := range c.Run {
		if f.Category == "runtime" && f.Evidence.Path != "" && !strings.HasSuffix(f.Evidence.Path, ".json") {
			add(f.Evidence.Path, f.Evidence.Line, "Punto de entrada: aquí arranca el proceso.")
			break
		}
	}
	// Router: the file that registers most entries.
	if len(c.EntryFiles) > 0 {
		f := c.EntryFiles[0]
		add(f.Evidence.Path, f.Evidence.Line, "Registra "+f.Detail+": el mapa de lo que expone.")
	}
	// Domain model: the file that defines most tables.
	defs := map[string]int{}
	defLine := map[string]int{}
	names := map[string][]string{}
	for _, t := range b.tables() {
		for _, e := range t.Evidence {
			if e.Repo == b.repo && e.Path != "" {
				defs[e.Path]++
				if defLine[e.Path] == 0 {
					defLine[e.Path] = e.Line
				}
				names[e.Path] = append(names[e.Path], t.Name)
				break
			}
		}
	}
	if p := argmax(defs); p != "" {
		add(p, defLine[p], "Define el modelo de datos: "+strings.Join(firstN(uniq(names[p]), 4), ", ")+".")
	}
	// Data access: the file with most database calls.
	dbc := map[string]int{}
	dbLine := map[string]int{}
	for _, o := range b.in.Repo.Outbounds {
		if o.Kind == model.OutDB && o.Evidence.Path != "" {
			dbc[o.Evidence.Path]++
			if dbLine[o.Evidence.Path] == 0 {
				dbLine[o.Evidence.Path] = o.Evidence.Line
			}
		}
	}
	if p := argmax(dbc); p != "" {
		add(p, dbLine[p], fmt.Sprintf("Concentra el acceso a datos (%d consultas).", dbc[p]))
	}
	for _, k := range b.in.KeyFiles {
		why := k.Role
		if strings.HasPrefix(why, "Usado por") || why == "" {
			why = "Uno de los archivos más referenciados por el resto del código."
		} else {
			why += "."
		}
		add(k.Path, 0, why)
	}
	return out
}

func symbolsTest(p string) bool {
	lp := strings.ToLower(p)
	return strings.Contains(lp, "_test.") || strings.Contains(lp, ".test.") || strings.Contains(lp, ".spec.") || strings.Contains(lp, "/test/") || strings.Contains(lp, "/tests/")
}

func argmax(m map[string]int) string {
	best, n := "", 0
	for k, v := range m {
		if v > n || v == n && v > 0 && k < best {
			best, n = k, v
		}
	}
	return best
}

func uniq(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

func firstN(xs []string, n int) []string {
	if len(xs) > n {
		return xs[:n]
	}
	return xs
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			return t
		}
	}
	return ""
}

func sortedKeys(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func ensure(c *Card) {
	if c.Languages == nil {
		c.Languages = []Lang{}
	}
	if c.Frameworks == nil {
		c.Frameworks = []Fact{}
	}
	if c.Run == nil {
		c.Run = []Fact{}
	}
	if c.EntryFiles == nil {
		c.EntryFiles = []Fact{}
	}
	if c.Packages == nil {
		c.Packages = []Fact{}
	}
	if c.DependsOn == nil {
		c.DependsOn = []Dep{}
	}
	if c.Vocabulary == nil {
		c.Vocabulary = []Term{}
	}
	if c.StartReading == nil {
		c.StartReading = []Reading{}
	}
	x := &c.Exposes
	for _, p := range []*[]Fact{&x.Services, &x.Topics, &x.Jobs, &x.Commands} {
		if *p == nil {
			*p = []Fact{}
		}
	}
	if x.Resources == nil {
		x.Resources = []Resource{}
	}
	for i := range x.Resources {
		if x.Resources[i].Methods == nil {
			x.Resources[i].Methods = []string{}
		}
	}
}

// storeTarget is the topology node of a repo's store of that kind: its own
// node for a database, a cache or a bucket; the shared one for a broker.
func storeTarget(r model.RepoResult, kind string) string {
	if sdk.CatOf(kind) == sdk.CatQueue {
		return graph.InfraNodeID(kind)
	}
	return graph.StoreNodeID(r, kind)
}
