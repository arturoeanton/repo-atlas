package flows

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/csindex"
	"github.com/arturoeanton/repo-atlas/internal/analysis/detect"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

// buildCS is build with the facts a C# compiler index adds.
func buildCS(t *testing.T, name string, files map[string]string, index string) []Flow {
	t.Helper()
	ix, err := csindex.Parse([]byte(index))
	if err != nil {
		t.Fatal(err)
	}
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
	for i := range facts.Calls {
		c := &facts.Calls[i]
		if ci, ok := ix.Lookup(c.Path, c.Line, c.Name); ok && ci.RecvKind == csindex.KindRepo {
			c.RecvType = ci.Recv
		}
	}
	cfg := model.Config{Infra: []model.InfraRef{{Kind: "postgres"}}}
	d := detect.Run(detect.Input{Repo: name, Facts: facts, Config: cfg, Sources: src, CS: ix})
	r := model.RepoResult{Repo: model.RepoRef{Name: name}, Facts: facts, Config: cfg, Entries: d.Entries, Outbounds: d.Outbounds, StatusCodes: d.StatusCodes, Exits: d.Exits, Dispatches: d.Dispatches}
	r.Type.Kind = model.KindService
	repos := []model.RepoResult{r}
	return BuildWithSources(repos, graph.Build(repos), map[string]map[string][]byte{name: src})
}

const cqrsController = `[ApiController]
[Route("api/orders")]
public class OrdersController : ControllerBase {
    private readonly IMediator _mediator;
    [HttpPut("cancel")]
    public async Task<IActionResult> Cancel(CancelOrderCommand command) {
        await _mediator.Send(command);
        return Ok();
    }
    [HttpGet]
    public async Task<IActionResult> List() {
        IQueryable<Order> query = _queries.Recent();
        var rows = await query.Where(o => o.Open).ToListAsync();
        return Ok(rows);
    }
}`

const cqrsHandler = `public class CancelOrderCommandHandler : IRequestHandler<CancelOrderCommand, bool> {
    private readonly IOrderRepository _orders;
    public async Task<bool> Handle(CancelOrderCommand command, CancellationToken ct) {
        var order = await _orders.Load(command.OrderNumber);
        return await _orders.UnitOfWork.SaveEntitiesAsync(ct);
    }
}`

const cqrsInfra = `public class OrderingContext : DbContext, IUnitOfWork {
    public DbSet<Order> Orders { get; set; }
    public async Task<bool> SaveEntitiesAsync(CancellationToken ct) {
        await base.SaveChangesAsync(ct);
        return true;
    }
}
public class OrderRepository : IOrderRepository {
    private readonly OrderingContext _context;
    public IUnitOfWork UnitOfWork => _context;
    public async Task<Order> Load(int id) {
        return await _context.Orders.FindAsync(id);
    }
}`

const cqrsIndex = `{"version":1,"files":3,"types":[
 {"name":"CancelOrderCommandHandler","full":"X.CancelOrderCommandHandler","kind":"class","path":"Handlers/CancelOrderCommandHandler.cs","line":1,"bases":["IRequestHandler"],"generic":["IRequestHandler<CancelOrderCommand,Boolean>"]},
 {"name":"OrderingContext","full":"X.OrderingContext","kind":"class","path":"Infra/Ordering.cs","line":1,"bases":["DbContext","IUnitOfWork"]},
 {"name":"OrderRepository","full":"X.OrderRepository","kind":"class","path":"Infra/Ordering.cs","line":8,"bases":["IOrderRepository"]}],
"calls":[
 {"path":"Controllers/OrdersController.cs","line":7,"name":"Send","recv":"IMediator","recv_kind":"external","arg0":"CancelOrderCommand"},
 {"path":"Controllers/OrdersController.cs","line":13,"name":"ToListAsync","recv":"IQueryable","recv_kind":"framework","elem":"Order","elem_via":"IQueryable"},
 {"path":"Handlers/CancelOrderCommandHandler.cs","line":4,"name":"Load","recv":"IOrderRepository","recv_kind":"repo"},
 {"path":"Handlers/CancelOrderCommandHandler.cs","line":5,"name":"SaveEntitiesAsync","recv":"IUnitOfWork","recv_kind":"repo"},
 {"path":"Infra/Ordering.cs","line":4,"name":"SaveChangesAsync","recv":"DbContext","recv_kind":"external"},
 {"path":"Infra/Ordering.cs","line":12,"name":"FindAsync","recv":"DbSet","recv_kind":"external","root":"OrderingContext","root_kind":"repo","root_bases":["DbContext","IUnitOfWork"],"elem":"Order","elem_via":"DbSet"}]}`

// A command handed to a mediator reaches the handler declared for its type;
// from there the calls follow the types the compiler resolved, down to the
// table the entity maps to. Nothing here is decided by a name.
func TestCSharpMediatorAndEntityFramework(t *testing.T) {
	fl := buildCS(t, "ordering", map[string]string{
		"Controllers/OrdersController.cs":       cqrsController,
		"Handlers/CancelOrderCommandHandler.cs": cqrsHandler,
		"Infra/Ordering.cs":                     cqrsInfra,
	}, cqrsIndex)
	cancel := strings.Join(steps(flowFor(t, fl, "PUT /api/orders/cancel")), "\n")
	for _, want := range []string{
		`cmp:ordering:OrdersController -> cmp:ordering:CancelOrderCommandHandler "CancelOrderCommandHandler.Handle() · CancelOrderCommand" alta`,
		`cmp:ordering:IOrderRepository -> cmp:ordering:OrderRepository "OrderRepository.Load()"`,
		"FindAsync · Orders",
		`cmp:ordering:IUnitOfWork -> cmp:ordering:OrderingContext "OrderingContext.SaveEntitiesAsync()"`,
	} {
		if !strings.Contains(cancel, want) {
			t.Errorf("falta %q en:\n%s", want, cancel)
		}
	}
	// A query kept in a variable is still a query over the entity's table.
	list := strings.Join(steps(flowFor(t, fl, "GET /api/orders")), "\n")
	if !strings.Contains(list, "ToListAsync · Orders") {
		t.Errorf("la consulta LINQ no llega a la tabla:\n%s", list)
	}
	// The handler of a command is the use case, not a controller.
	for _, f := range fl {
		for _, p := range f.Participants {
			if p.Label == "CancelOrderCommandHandler" && p.Layer != LayerService {
				t.Errorf("capa de CancelOrderCommandHandler: %s", p.Layer)
			}
		}
	}
}

// A variable built from a class of the repo is typed by that class.
func TestPythonVariableBuiltFromClass(t *testing.T) {
	fl := build(t, "contacts", map[string]string{
		"contacts.py": `from flask import Flask
from db import ContactsDb

def create_app():
    app = Flask(__name__)

    @app.route("/contacts/<username>", methods=["GET"])
    def get_contacts(username):
        return contacts_db.get_contacts(username)

    contacts_db = ContactsDb("uri")
    return app
`,
		"db.py": `class ContactsDb:
    def __init__(self, uri):
        self.engine = create_engine(uri)

    def get_contacts(self, username):
        with self.engine.connect() as conn:
            return conn.execute("SELECT * FROM contacts WHERE username = :u")
`,
	})
	got := strings.Join(steps(flowFor(t, fl, "GET /contacts/{username}")), "\n")
	if !strings.Contains(got, "ContactsDb.get_contacts()") || !strings.Contains(got, "contacts") {
		t.Errorf("el handler no llega a la clase ni a la tabla:\n%s", got)
	}
}

// A getter-shaped method reached through an interface is a call to another
// component (the port and its service), not an accessor to hide; the same
// name on a plain data type with no calls is one.
func TestGetterThroughPortIsAStep(t *testing.T) {
	fl := build(t, "catalog", map[string]string{
		"Controllers/LimitsController.cs": `[ApiController]
[Route("api/limits")]
public class LimitsController : ControllerBase {
    private readonly ILimitsProvider _limits;
    private readonly Settings _settings;
    [HttpGet]
    public IActionResult Get() {
        var name = _settings.GetName();
        return Ok(_limits.GetLimits());
    }
}`,
		"Services/LimitsProvider.cs": `public interface ILimitsProvider { Limits GetLimits(); }
public class LimitsProvider : ILimitsProvider {
    public Limits GetLimits() { return _fixed; }
}
public class Settings {
    public string GetName() { return _name; }
}`,
	})
	got := strings.Join(steps(flowFor(t, fl, "GET /api/limits")), "\n")
	if !strings.Contains(got, `"ILimitsProvider.GetLimits()"`) || !strings.Contains(got, `"LimitsProvider.GetLimits()"`) {
		t.Errorf("el despacho por el puerto no está:\n%s", got)
	}
	if strings.Contains(got, "GetName") {
		t.Errorf("un getter de un tipo de datos es un paso:\n%s", got)
	}
}

// Two programs of one repo: a gRPC call from one reaches the handler of the
// other; a service no analyzed code implements is shown as what it is.
func TestCallBetweenProgramsOfOneRepo(t *testing.T) {
	r, src := repoProtos(t, "shop", detect.ProtoIndex{"CartService": {{Name: "GetCart", Output: "Cart"}}, "CurrencyService": {{Name: "Convert", Output: "Money"}}}, map[string]string{
		"src/checkout/main.go": `package main

import (
	"fmt"
	"context"
	"net/http"

	pb "shop/genproto"
	"google.golang.org/grpc"
)

type server struct {
	cart     pb.CartServiceClient
	currency pb.CurrencyServiceClient
}

func main() {
	conn, _ := grpc.Dial("cart:7070")
	s := &server{cart: pb.NewCartServiceClient(conn), currency: pb.NewCurrencyServiceClient(conn)}
	http.HandleFunc("/checkout", s.checkout)
}

func (s *server) checkout(w http.ResponseWriter, r *http.Request) {
	s.cart.GetCart(context.Background(), &pb.GetCartRequest{})
	s.currency.Convert(context.Background(), &pb.ConvertRequest{})
}
`,
		"src/cart/server.py": `import grpc
import shop_pb2_grpc

class CartService(shop_pb2_grpc.CartServiceServicer):
    def GetCart(self, request, context):
        return load_cart(request)

def load_cart(request):
    return cursor.execute("SELECT * FROM carts WHERE user_id = %s")

def serve():
    server = grpc.server()
    shop_pb2_grpc.add_CartServiceServicer_to_server(CartService(), server)
`,
	})
	r.Units = []model.Deployable{{Name: "checkout", Dir: "src/checkout", Kind: model.UnitService}, {Name: "cart", Dir: "src/cart", Kind: model.UnitService}}
	repos := []model.RepoResult{r}
	fl := BuildWithSources(repos, graph.Build(repos), map[string]map[string][]byte{"shop": src})
	var got string
	for _, f := range fl {
		if strings.Contains(f.Trigger, "/checkout") {
			got = strings.Join(steps(f), "\n")
		}
	}
	if got == "" {
		var ts []string
		for _, f := range fl {
			ts = append(ts, f.Trigger)
		}
		t.Fatalf("sin flujo de /checkout: %v", ts)
	}
	for _, want := range []string{
		`cmp:shop:CartService "GetCart · gRPC"`, // into the other program…
		"carts",                                 // …down to its table
		`ext:grpc:currencyservice "Convert · gRPC"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en:\n%s", want, got)
		}
	}
	// One program alone: nothing to tell apart, nothing linked inside it.
	r.Units = nil
	repos = []model.RepoResult{r}
	for _, f := range BuildWithSources(repos, graph.Build(repos), map[string]map[string][]byte{"shop": src}) {
		if strings.Contains(f.Trigger, "/checkout") && strings.Contains(strings.Join(steps(f), "\n"), "cmp:shop:CartService") {
			t.Error("un repo de un solo programa no enlaza consigo mismo")
		}
	}
}

// SQLModel / SQLAlchemy sessions name the table of the model they query,
// also when the statement is built first and run later; a function handed
// to an executor is followed.
func TestPythonSessionsAndCallbacks(t *testing.T) {
	fl := build(t, "api", map[string]string{
		"models.py": `from sqlmodel import SQLModel, Field

class ItemBase(SQLModel):
    title: str

class Item(ItemBase, table=True):
    id: int = Field(primary_key=True)

class Audit(SQLModel, table=True):
    __tablename__ = "audit_log"
    id: int = Field(primary_key=True)
`,
		"routes.py": `from fastapi import APIRouter
from sqlmodel import select
from models import Item, Audit

router = APIRouter()

@router.get("/items/{id}")
def read_item(session, id: int):
    return session.get(Item, id)

@router.get("/items")
def list_items(session, skip: int = 0):
    statement = (
        select(Item)
        .offset(skip)
    )
    return session.exec(statement).all()

@router.post("/sync")
def sync(session, executor):
    executor.submit(write_audit)
    return {}

def write_audit():
    return db_session.exec(select(Audit)).all()
`,
	})
	for trigger, want := range map[string]string{
		"GET /items/{id}": "get · item",
		"GET /items":      "exec · item",
		"POST /sync":      "audit_log",
	} {
		if got := strings.Join(steps(flowFor(t, fl, trigger)), "\n"); !strings.Contains(got, want) {
			t.Errorf("%s: falta %q en:\n%s", trigger, want, got)
		}
	}
}

// repoProtos is repoOf with the services the repo's .proto files declare.
func repoProtos(t *testing.T, name string, protos detect.ProtoIndex, files map[string]string) (model.RepoResult, map[string][]byte) {
	t.Helper()
	r, src := repoOf(t, name, files)
	d := detect.Run(detect.Input{Repo: name, Facts: r.Facts, Config: r.Config, Sources: src, Protos: protos})
	r.Entries, r.Outbounds, r.StatusCodes, r.Exits = d.Entries, d.Outbounds, d.StatusCodes, d.Exits
	return r, src
}

// A Next.js API route calls a gateway object exported by a module: the
// method is the one of the module named like the receiver, also when
// another module has a function of the same name.
func TestGatewayObjectOfAModule(t *testing.T) {
	fl := build(t, "shop", map[string]string{
		"pages/api/data.ts": `import AdGateway from '../../gateways/rpc/Ad.gateway';

const handler = async ({ method, query }, res) => {
  const { ads } = await AdGateway.listAds(query.contextKeys);
  return res.status(200).json(ads);
};

export default handler;
`,
		"gateways/rpc/Ad.gateway.ts": `const AdGateway = () => ({
  listAds(contextKeys: string[]) {
    return fetch('http://ads.internal/ads?keys=' + contextKeys);
  },
});

export default AdGateway();
`,
		"gateways/Api.gateway.ts": `const ApiGateway = () => ({
  listAds(contextKeys: string[]) {
    return request({ url: '/api/data', queryParams: { contextKeys } });
  },
});

export default ApiGateway();
`,
	})
	got := strings.Join(steps(flowFor(t, fl, "ANY /api/data")), "\n")
	if !strings.Contains(got, `"listAds()"`) || !strings.Contains(got, "ads.internal") {
		t.Errorf("la ruta no llega a la pasarela ni a su llamada:\n%s", got)
	}
	if strings.Contains(got, "Api.gateway") || strings.Contains(got, "ApiGateway") {
		t.Errorf("fue a la pasarela equivocada:\n%s", got)
	}
}

// «cache.get(id)» on a loading cache runs the loader on a miss: the flow
// goes on into load() and what it reads.
func TestJavaLoadingCacheReachesItsLoader(t *testing.T) {
	fl := build(t, "ledger", map[string]string{
		"src/main/java/bank/BalanceController.java": `package bank;
@RestController
public class BalanceController {
    private LoadingCache<String, Long> cache;
    private LoadingCache<String, Deque<Transaction>> history;

    @GetMapping("/balances/{accountId}")
    public ResponseEntity<?> getBalance(@PathVariable String accountId) {
        Long balance = cache.get(accountId);
        return new ResponseEntity<Long>(balance, HttpStatus.OK);
    }
}`,
		"src/main/java/bank/BalanceCache.java": `package bank;
@Configuration
public class BalanceCache {
    @Autowired
    private TransactionRepository dbRepo;

    @Bean(name = "cache")
    public LoadingCache<String, Long> initializeCache() {
        CacheLoader loader = new CacheLoader<String, Long>() {
            @Override
            public Long load(String accountId) {
                return dbRepo.findBalance(accountId);
            }
        };
        return CacheBuilder.newBuilder().build(loader);
    }
}`,
		"src/main/java/bank/HistoryCache.java": `package bank;
public class HistoryCache {
    public LoadingCache<String, Deque<Transaction>> init() {
        return CacheBuilder.newBuilder().build(new CacheLoader<String, Deque<Transaction>>() {
            @Override
            public Deque<Transaction> load(String accountId) {
                return other.findRecent(accountId);
            }
        });
    }
}`,
		"src/main/java/bank/TransactionRepository.java": `package bank;
public interface TransactionRepository extends CrudRepository<Transaction, Long> {
    @Query("SELECT SUM(amount) FROM transactions WHERE to_acct = ?1")
    Long findBalance(String account);
}`,
	})
	got := strings.Join(steps(flowFor(t, fl, "GET /balances/{accountId}")), "\n")
	if !strings.Contains(got, "load() · al faltar en la caché") || !strings.Contains(got, "BalanceCache") {
		t.Errorf("la lectura de la caché no llega a su loader:\n%s", got)
	}
	if strings.Contains(got, "HistoryCache") {
		t.Errorf("fue al loader de otra caché:\n%s", got)
	}
}

// The error responses of a handler are alternative endings of its flow:
// the code, the branch it is under and the line; they do not count as
// what the flow does.
func TestErrorEndingsOfAnEntry(t *testing.T) {
	fl := build(t, "api", map[string]string{
		"main.go": `package main

import (
	"fmt"
	"encoding/json"
	"net/http"
)

func main() {
	http.HandleFunc("/orders", createOrder)
	http.HandleFunc("/health", health)
}

func createOrder(w http.ResponseWriter, r *http.Request) {
	var in order
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	if in.Total <= 0 {
		w.WriteHeader(422)
		return
	}
	if err := store(in); err != nil {
		http.Error(w, "no", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func store(o order) error {
	_, err := db.Exec("INSERT INTO orders (total) VALUES ($1)", o.Total)
	return err
}

func health(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }
`,
	})
	f := flowFor(t, fl, "ANY /orders")
	var errs []string
	for _, s := range f.Steps {
		if s.Kind == StepError {
			errs = append(errs, fmt.Sprintf("%s @ %s %s->%s", s.Label, strings.TrimSpace(s.Evidence.Snippet), s.From, s.To))
		}
	}
	want := []string{
		"400 Bad Request · if err := json.NewDecoder(r.Body).Decode(&in); err != nil @ http.Error(w, \"bad body\", http.StatusBadRequest) cmp:api:main->actor:client",
		"422 Unprocessable Entity · if in.Total <= 0 @ w.WriteHeader(422) cmp:api:main->actor:client",
		"500 Internal Server Error · if err := store(in); err != nil @ http.Error(w, \"no\", http.StatusInternalServerError) cmp:api:main->actor:client",
	}
	if strings.Join(errs, "\n") != strings.Join(want, "\n") {
		t.Errorf("finales de error:\n%s\nquiero:\n%s", strings.Join(errs, "\n"), strings.Join(want, "\n"))
	}
	if last := f.Steps[len(f.Steps)-1]; last.Kind != StepError || last.N != len(f.Steps) {
		t.Errorf("los errores van al final y numerados: %+v", last)
	}
	if Body(f.Steps) != len(f.Steps)-3 || Body(f.Steps) < 2 {
		t.Errorf("Body = %d de %d", Body(f.Steps), len(f.Steps))
	}
	if h := flowFor(t, fl, "ANY /health"); Body(h.Steps) != len(h.Steps) {
		t.Errorf("un handler sin errores tiene finales de error: %v", steps(h))
	}
}
