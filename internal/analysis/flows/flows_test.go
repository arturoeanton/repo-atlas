package flows

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/detect"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

// repoOf extracts facts and runs detection over inline sources.
func repoOf(t *testing.T, name string, files map[string]string) (model.RepoResult, map[string][]byte) {
	t.Helper()
	var facts model.Facts
	src := map[string][]byte{}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		b := []byte(files[p])
		src[p] = b
		f, err := symbols.ExtractFile(symbols.LangKeyForPath(p), p, b)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		facts.Functions = append(facts.Functions, f.Functions...)
		facts.Calls = append(facts.Calls, f.Calls...)
		facts.Annotations = append(facts.Annotations, f.Annotations...)
		facts.Imports = append(facts.Imports, f.Imports...)
		facts.Consts = append(facts.Consts, f.Consts...)
		facts.Classes = append(facts.Classes, f.Classes...)
	}
	cfg := model.Config{Infra: []model.InfraRef{{Kind: "postgres"}}}
	d := detect.Run(detect.Input{Repo: name, Facts: facts, Config: cfg, Sources: src})
	r := model.RepoResult{Repo: model.RepoRef{Name: name}, Facts: facts, Config: cfg, Entries: d.Entries, Outbounds: d.Outbounds, StatusCodes: d.StatusCodes, Exits: d.Exits}
	r.Type.Kind = model.KindService
	return r, src
}

func build(t *testing.T, name string, files map[string]string) []Flow {
	t.Helper()
	r, src := repoOf(t, name, files)
	repos := []model.RepoResult{r}
	return BuildWithSources(repos, graph.Build(repos), map[string]map[string][]byte{name: src})
}

func steps(f Flow) []string {
	var out []string
	for _, s := range f.Steps {
		out = append(out, fmt.Sprintf("%s %s -> %s %q %s", s.Kind, s.From, s.To, s.Label, s.Confidence))
	}
	return out
}

func flowFor(t *testing.T, fl []Flow, trigger string) Flow {
	t.Helper()
	for _, f := range fl {
		if f.Trigger == trigger {
			return f
		}
	}
	var ts []string
	for _, f := range fl {
		ts = append(ts, f.Trigger)
	}
	t.Fatalf("no flow %q in %v", trigger, ts)
	return Flow{}
}

func wantSteps(t *testing.T, f Flow, want ...string) {
	t.Helper()
	if got := steps(f); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("flow %s steps:\n  %s\nwant:\n  %s", f.ID, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

const hexHandler = `package http

import "github.com/gin-gonic/gin"

type Handler struct{ svc InvoiceService }

func Register(r *gin.Engine, h *Handler) {
	r.POST("/invoices", h.CreateInvoice)
	r.GET("/ping", h.Ping)
}

func (h *Handler) CreateInvoice(c *gin.Context) {
	h.svc.Create(c)
}

func (h *Handler) Ping(c *gin.Context) {}
`

// A hexagonal Go service: the handler calls a port (interface field); the
// unique implementation is followed with confianza media.
func TestGoInterfaceDispatchUniqueImplementer(t *testing.T) {
	fl := build(t, "inv", map[string]string{
		"internal/http/handler.go": hexHandler,
		"internal/http/ports.go": `package http

type InvoiceService interface { Create(c any) error }
`,
		"internal/app/service.go": `package app

type Service struct{ repo Repo }

func (s *Service) Create(c any) error { return s.repo.Save(c) }
`,
		"internal/app/repo.go": `package app

type Repo interface { Save(x any) error }

type PgRepo struct{ db *sql.DB }

func (r *PgRepo) Save(x any) error {
	_, err := r.db.Exec("INSERT INTO invoices (id) VALUES ($1)", x)
	return err
}
`,
	})
	f := flowFor(t, fl, "POST /invoices")
	wantSteps(t, f,
		`call actor:client -> cmp:inv:Handler "POST /invoices" alta`,
		`call cmp:inv:Handler -> cmp:inv:InvoiceService "InvoiceService.Create()" media`,
		`call cmp:inv:InvoiceService -> cmp:inv:Service "Service.Create()" media`,
		`call cmp:inv:Service -> cmp:inv:Repo "Repo.Save()" media`,
		`call cmp:inv:Repo -> cmp:inv:PgRepo "PgRepo.Save()" media`,
		`call cmp:inv:PgRepo -> infra:postgres/@inv "SQL · Exec · invoices" alta`)
	if f.CrossRepo || f.Group != "Handler" || f.Method != "POST" || f.Route != "/invoices" {
		t.Errorf("flow metadata: %+v", f)
	}
	// Every entry gets a flow, also the ones that do nothing else.
	ping := flowFor(t, fl, "GET /ping")
	wantSteps(t, ping, `call actor:client -> cmp:inv:Handler "GET /ping" alta`)
	for _, p := range f.Participants {
		if p.Kind == "component" && (p.Repo != "inv" || p.Layer == "") {
			t.Errorf("component participant without repo/layer: %+v", p)
		}
	}
}

// Several implementations: the port and each alternative, confianza baja.
func TestGoInterfaceDispatchAlternatives(t *testing.T) {
	fl := build(t, "scim", map[string]string{
		"scim/router.go": `package scim

import "github.com/gin-gonic/gin"

var DB Store

func NewRouter(r *gin.Engine) { r.POST("/search", Search) }

func Search(c *gin.Context) { DB.Find("x") }
`,
		"scim/store.go": `package scim

type Store interface { Find(q string) error }
`,
		"scim/store_sqlite.go": `package scim

type SQLiteStore struct{ db *sql.DB }

func (s *SQLiteStore) Find(q string) error {
	_, err := s.db.Query("SELECT id FROM resources")
	return err
}
`,
		"scim/store_memory.go": `package scim

type MemoryStore struct{}

func (m *MemoryStore) Find(q string) error { return nil }
`,
	})
	wantSteps(t, flowFor(t, fl, "POST /search"),
		`call actor:client -> cmp:scim:scim/router "POST /search" alta`,
		`call cmp:scim:scim/router -> cmp:scim:Store "Store.Find()" baja`,
		`call cmp:scim:Store -> cmp:scim:MemoryStore "alt: MemoryStore.Find()" baja`,
		`call cmp:scim:Store -> cmp:scim:SQLiteStore "alt: SQLiteStore.Find()" baja`,
		`call cmp:scim:SQLiteStore -> infra:postgres/@scim "SQL · Query · resources" alta`)
}

// Spring: controller -> service (field type) -> repository (Spring Data).
func TestJavaFieldTypeDispatch(t *testing.T) {
	fl := build(t, "shop", map[string]string{
		"src/web/OrderController.java": `package web;
@RestController
@RequestMapping("/orders")
public class OrderController {
    private final OrderService orderService;
    @GetMapping
    public List<Order> list() { return orderService.findAll(); }
}
`,
		"src/service/OrderService.java": `package service;
public interface OrderService { List<Order> findAll(); }
`,
		"src/service/OrderServiceImpl.java": `package service;
@Service
public class OrderServiceImpl implements OrderService {
    private final OrderRepository repository;
    public List<Order> findAll() { return repository.findAll(); }
}
`,
	})
	wantSteps(t, flowFor(t, fl, "GET /orders"),
		`call actor:client -> cmp:shop:OrderController "GET /orders" alta`,
		`call cmp:shop:OrderController -> cmp:shop:OrderService "OrderService.findAll()" media`,
		`call cmp:shop:OrderService -> cmp:shop:OrderServiceImpl "OrderServiceImpl.findAll()" media`,
		`call cmp:shop:OrderServiceImpl -> infra:postgres/@shop "SQL · findAll · Order" alta`)
}

// C#: two implementations, the DI registration decides.
func TestCSharpDIRegistrationBreaksTies(t *testing.T) {
	fl := build(t, "pay", map[string]string{
		"Controllers/PaymentsController.cs": `[ApiController]
[Route("payments")]
public class PaymentsController : ControllerBase {
    private readonly IPaymentService _svc;
    public PaymentsController(IPaymentService svc) { _svc = svc; }
    [HttpPost]
    public IActionResult Pay() { _svc.Charge(); return Ok(); }
}
`,
		"Services/PaymentService.cs": `public interface IPaymentService { void Charge(); }
public class StripePaymentService : IPaymentService { public void Charge() { } }
public class FakePaymentService : IPaymentService { public void Charge() { } }
`,
		"Program.cs": `builder.Services.AddScoped<IPaymentService, StripePaymentService>();
`,
	})
	wantSteps(t, flowFor(t, fl, "POST /payments"),
		`call actor:client -> cmp:pay:PaymentsController "POST /payments" alta`,
		`call cmp:pay:PaymentsController -> cmp:pay:IPaymentService "IPaymentService.Charge()" media`,
		`call cmp:pay:IPaymentService -> cmp:pay:StripePaymentService "StripePaymentService.Charge()" media`)
}

func TestLayerOf(t *testing.T) {
	cases := map[[2]string]string{
		{"OrdersController", "src"}: "Controlador", {"InvoiceService", ""}: "Servicio", {"SQLiteStore", ""}: "Repositorio",
		{"op_create", "scim"}: "Controlador", {"helpers", "internal/handlers"}: "Utilidad", {"x", "pkg/repository"}: "Repositorio",
		{"routes", "internal/handlers"}:                  "Controlador",
		{"scimfilter_listener_implement", "scim/parser"}: "Parser", {"OrderEventListener", "src"}: "Componente",
		{"AuthMiddleware", ""}: "Middleware", {"server", "internal/adapters/web_fiber"}: "Controlador",
		{"AppConfig", ""}: "Config", {"stringutil", "pkg"}: "Utilidad", {"OrderRepository", "internal/ports"}: "Repositorio",
		{"orders", "internal/ports"}: "Puerto", {"Order", "internal/domain"}: "Modelo",
	}
	for in, want := range cases {
		if got := layerOf(in[0], in[1]); got != want {
			t.Errorf("layerOf(%q, %q) = %q, want %q", in[0], in[1], got, want)
		}
	}
}
