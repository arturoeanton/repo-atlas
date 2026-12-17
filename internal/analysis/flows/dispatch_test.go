package flows

import (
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
	r := model.RepoResult{Repo: model.RepoRef{Name: name}, Facts: facts, Config: cfg, Entries: d.Entries, Outbounds: d.Outbounds, StatusCodes: d.StatusCodes, Dispatches: d.Dispatches}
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
