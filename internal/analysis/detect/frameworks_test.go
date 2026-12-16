package detect

import (
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// routesFW lists "METHOD /route [framework]" of the HTTP entries.
func routesFW(r Result) []string {
	var out []string
	for _, e := range r.Entries {
		if e.Kind == model.EntryHTTP {
			out = append(out, e.Method+" "+e.Route+" ["+e.Framework+"]")
		}
	}
	return sortedCopy(out)
}

func sortedCopy(xs []string) []string {
	out := append([]string(nil), xs...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func entryBy(r Result, method, route string) *model.Entry {
	for i := range r.Entries {
		if r.Entries[i].Method == method && r.Entries[i].Route == route {
			return &r.Entries[i]
		}
	}
	return nil
}

func TestGoNetHTTPGorillaHttprouter(t *testing.T) {
	r := runSrc(t, map[string]string{"main.go": `package main

import (
	"net/http"

	"github.com/gorilla/mux"
)

func main() {
	r := mux.NewRouter()
	r.HandleFunc("/items", listItems).Methods("GET", "HEAD")
	api := r.PathPrefix("/api").Subrouter()
	api.HandleFunc("/orders/{id}", getOrder).Methods(http.MethodGet)
	api.Handle("/raw", http.HandlerFunc(raw))
	m := http.NewServeMux()
	m.HandleFunc("POST /v2/items/{id}", getOrder)
}

func listItems(w http.ResponseWriter, r *http.Request) {}
func getOrder(w http.ResponseWriter, r *http.Request)  {}
func raw(w http.ResponseWriter, r *http.Request)       {}
`, "hr/router.go": `package hr

import "github.com/julienschmidt/httprouter"

func Routes() {
	router := httprouter.New()
	router.GET("/hr/:id", show)
	router.Handle("POST", "/hr", create)
}

func show()   {}
func create() {}
`})
	wantSet(t, routesFW(r),
		"GET /items [gorilla/mux]", "HEAD /items [gorilla/mux]", "GET /api/orders/{id} [gorilla/mux]", "ANY /api/raw [gorilla/mux]",
		"POST /v2/items/{id} [gorilla/mux]", "GET /hr/{id} [httprouter]", "POST /hr [httprouter]")
	if e := entryBy(r, "ANY", "/api/raw"); e == nil || e.Handler != "raw" {
		t.Errorf("http.HandlerFunc(raw) handler = %+v", e)
	}
}

// A router received as a parameter takes the prefix of every call site, also
// through closures and functions that pass it along; paths built from a
// range variable become placeholders (or the values of the repo's JSON).
func TestGoRouterParamsDynamicRoutesAndFactories(t *testing.T) {
	files := map[string]string{"scim/router.go": `package scim

import "github.com/gin-gonic/gin"

const PREFIX = "/scim/v2"

func NewRouter(r *gin.Engine) {
	mountDiscovery := func(group *gin.RouterGroup) {
		group.GET("/Schemas", DiscoverySchemas)
	}
	mountDiscovery(r.Group(PREFIX))
	tenant := r.Group("/tenants/:tenant" + PREFIX)
	mountDiscovery(tenant)
	scimGroup := r.Group(PREFIX)
	ReadResourceType(scimGroup)
	r.GET("/metrics", MetricsHandler(nil))
}

func ReadResourceType(r gin.IRouter) {
	mountResourceRoutes(r)
}

func mountResourceRoutes(r gin.IRouter) {
	for _, resourceType := range Resources {
		r.POST(resourceType.Endpoint, Create(resourceType.Endpoint))
		r.GET(resourceType.Endpoint+"/:id", Read(resourceType.Endpoint))
	}
}

func DiscoverySchemas(c *gin.Context) {}
func MetricsHandler(m any) gin.HandlerFunc { return func(c *gin.Context) {} }
func Create(rt string) gin.HandlerFunc     { return func(c *gin.Context) {} }
func Read(rt string) gin.HandlerFunc       { return func(c *gin.Context) {} }
`}
	r := runSrc(t, files)
	wantSet(t, routes(r), "GET /scim/v2/Schemas", "GET /tenants/{tenant}/scim/v2/Schemas", "GET /metrics",
		"POST /scim/v2/{resource}", "GET /scim/v2/{resource}/{id}")
	if e := entryBy(r, "POST", "/scim/v2/{resource}"); e == nil || e.Handler != "Create" || e.HandlerFunc == "" || e.Confidence != model.ConfMedium {
		t.Errorf("factory handler / confidence: %+v", e)
	}
	if e := entryBy(r, "GET", "/metrics"); e == nil || e.Handler != "MetricsHandler" {
		t.Errorf("metrics handler: %+v", e)
	}
	// With the resource types declared in JSON the routes are concrete.
	r = runSrcWith(t, files, func(in *Input) {
		in.Sources["config/resourceType/User.json"] = []byte(`{"name": "User", "endpoint": "/Users"}`)
		in.Sources["config/resourceType/Group.json"] = []byte(`{"name": "Group", "endpoint": "/Groups"}`)
	})
	got := routes(r)
	for _, want := range []string{"POST /scim/v2/Users", "POST /scim/v2/Groups", "GET /scim/v2/Users/{id}"} {
		if !strings.Contains(strings.Join(got, "\n"), want) {
			t.Errorf("missing %s in %v", want, got)
		}
	}
}

func TestSpringMultiPathMethodsWebFluxJaxRS(t *testing.T) {
	r := runSrc(t, map[string]string{"src/OrderController.java": `package x;
@RestController
@RequestMapping({"/api/v1", "/api/legacy"})
public class OrderController {
    @GetMapping({"/a", "/b"})
    public List<Order> list() { return null; }
    @RequestMapping(value = "/c", method = {RequestMethod.POST, RequestMethod.PUT})
    public void c() {}
    @RequestMapping("/any")
    public void any() {}
}
`, "src/UserResource.java": `package x;
@Path("/users")
public class UserResource {
    @GET
    @Path("/{id}")
    public User get() { return null; }
    @POST
    public void create() {}
}
`, "src/Routes.java": `package x;
public class Routes {
    public RouterFunction<ServerResponse> routes(Handler h) {
        return RouterFunctions.route(GET("/fn/items"), h::list).andRoute(POST("/fn/items"), h::create);
    }
    RouterFunction<ServerResponse> r2(Handler h) {
        return route().GET("/fn2/x", h::x).build();
    }
}
`, "src/ItemController.java": `package x;
@Controller("/items")
public class ItemController {
    @Get("/{id}")
    public Item show() { return null; }
}
`})
	wantSet(t, routesFW(r),
		"GET /api/v1/a [Spring]", "GET /api/v1/b [Spring]", "GET /api/legacy/a [Spring]", "GET /api/legacy/b [Spring]",
		"POST /api/v1/c [Spring]", "PUT /api/v1/c [Spring]", "POST /api/legacy/c [Spring]", "PUT /api/legacy/c [Spring]",
		"ANY /api/v1/any [Spring]", "ANY /api/legacy/any [Spring]",
		"GET /users/{id} [JAX-RS]", "POST /users [JAX-RS]",
		"GET /fn/items [Spring WebFlux]", "POST /fn/items [Spring WebFlux]", "GET /fn2/x [Spring WebFlux]",
		"GET /items/{id} [Micronaut]")
	if e := entryBy(r, "POST", "/fn/items"); e == nil || e.Handler != "create" {
		t.Errorf("WebFlux handler h::create: %+v", e)
	}
}

func TestASPNetCoreMVCLegacyAndSOAP(t *testing.T) {
	r := runSrc(t, map[string]string{"Controllers/OrdersController.cs": `using Microsoft.AspNetCore.Mvc;
namespace Shop.Controllers {
[ApiController]
[Route("api/[controller]")]
public class OrdersController : ControllerBase {
    [HttpGet("{id}")]
    public IActionResult Get(int id) { return Ok(); }
    [HttpPost]
    [Route("bulk")]
    public IActionResult Bulk() { return Ok(); }
    [AcceptVerbs("GET", "HEAD")]
    public IActionResult Ping() => Ok();
    [HttpGet, Route("[action]/{x}")]
    public IActionResult Search(string x) => Ok();
    [HttpGet("/health")]
    public IActionResult Health() => Ok();
}
}
`, "Controllers/HomeController.cs": `using System.Web.Mvc;
namespace Shop.Controllers {
public class HomeController : Controller {
    public ActionResult Index() { return View(); }
    public ActionResult About() { return View(); }
    [HttpPost]
    public ActionResult Save(Model m) { return View(); }
    [NonAction]
    public void Helper() {}
    private void Secret() {}
}
public class ValuesController : ApiController {
    public IEnumerable<string> GetAll() { return null; }
    public void PostValue(string v) {}
}
}
`, "Services/Calc.cs": `namespace Shop {
[ServiceContract]
public interface ICalc { [OperationContract] int Add(int a, int b); }
public class Calc : ICalc { public int Add(int a, int b) { return a + b; } }
public class Legacy : System.Web.Services.WebService { [WebMethod] public string Hello() { return "x"; } }
}
`})
	wantSet(t, routesFW(r),
		"GET /api/orders/{id} [ASP.NET]", "POST /api/orders/bulk [ASP.NET]", "GET /api/orders [ASP.NET]", "HEAD /api/orders [ASP.NET]",
		"GET /api/orders/search/{x} [ASP.NET]", "GET /health [ASP.NET]",
		"GET /home [ASP.NET MVC]", "GET /home/about [ASP.NET MVC]", "POST /home/save [ASP.NET]",
		"GET /api/values [ASP.NET Web API]", "POST /api/values [ASP.NET Web API]",
		"SOAP /Calc/Add [WCF]", "SOAP /Legacy.asmx/Hello [ASMX]")
	if e := entryBy(r, "SOAP", "/Calc/Add"); e == nil || !strings.Contains(e.HandlerFunc, "#Calc.Add") {
		t.Errorf("WCF handler should be the implementation: %+v", e)
	}
	if e := entryBy(r, "GET", "/home/about"); e == nil || e.Confidence != model.ConfMedium {
		t.Errorf("conventional route confidence: %+v", e)
	}
}

func TestNodeFastifyHapiKoaNest(t *testing.T) {
	r := runSrc(t, map[string]string{"server/fastify.js": `const fastify = require('fastify')()
fastify.get('/f1', async (req, reply) => {})
fastify.route({ method: 'POST', url: '/f2', handler: createF })
fastify.route({ method: ['GET', 'HEAD'], url: '/f3', handler: async () => {} })
function createF() {}
`, "server/hapi.js": `const Hapi = require('@hapi/hapi')
const server = Hapi.server({ port: 3000 })
server.route({ method: 'GET', path: '/hapi/{id}', handler: getHapi })
server.route([{ method: 'PUT', path: '/hapi2', handler: putHapi }])
function getHapi() {}
function putHapi() {}
`, "server/koa.js": `const Router = require('@koa/router')
const router = new Router({ prefix: '/k' })
router.get('/one', one)
function one() {}
`, "src/users.controller.ts": `import { Controller, Get, All } from '@nestjs/common'
@Controller('users')
export class UsersController {
  @Get(':id')
  findOne() {}
  @All('wild')
  wild() {}
}
`})
	wantSet(t, routesFW(r),
		"GET /f1 [Fastify]", "POST /f2 [Fastify]", "GET /f3 [Fastify]", "HEAD /f3 [Fastify]",
		"GET /hapi/{id} [Hapi]", "PUT /hapi2 [Hapi]", "GET /k/one [Koa]",
		"GET /users/{id} [NestJS]", "ANY /users/wild [NestJS]")
}

func TestPythonFlaskMethodViewDjangoDRFAiohttp(t *testing.T) {
	r := runSrc(t, map[string]string{"app/web.py": `from flask import Flask
from flask.views import MethodView
app = Flask(__name__)

@app.route("/items", methods=["GET", "POST"])
def items(): pass

class UserAPI(MethodView):
    def get(self, id): pass
    def delete(self, id): pass

app.add_url_rule("/users/<int:id>", view_func=UserAPI.as_view("users"))
`, "svc/aio.py": `from aiohttp import web
app = web.Application()
app.router.add_get('/aio', handler)
app.router.add_route('PATCH', '/aio/x', handler)
app.add_routes([web.post('/aio2', h2)])
def handler(r): pass
def h2(r): pass
`, "proj/urls.py": `from django.urls import path, include, re_path
from rest_framework import routers
from shop.views import AccountViewSet
router = routers.DefaultRouter()
router.register(r'accounts', AccountViewSet, basename='account')
urlpatterns = [
    path('api/', include(router.urls)),
    path('shop/', include('shop.urls')),
    path('health/', health),
]
`, "shop/urls.py": `from django.urls import path, re_path
from . import views
urlpatterns = [
    path('items/<int:pk>/', views.ItemView.as_view()),
    re_path(r'^legacy/(?P<slug>[-\w]+)/$', views.legacy),
]
`, "shop/views.py": `from rest_framework import viewsets
from rest_framework.decorators import action
class AccountViewSet(viewsets.ReadOnlyModelViewSet):
    def destroy(self, request, pk=None): pass
    @action(detail=True, methods=['post'])
    def set_password(self, request, pk=None): pass
class ItemView(View):
    def get(self, request, pk): pass
    def put(self, request, pk): pass
def legacy(request, slug): pass
def health(request): pass
`})
	wantSet(t, routesFW(r),
		"GET /items [Flask]", "POST /items [Flask]", "GET /users/{id} [Flask]", "DELETE /users/{id} [Flask]",
		"GET /aio [aiohttp]", "PATCH /aio/x [aiohttp]", "POST /aio2 [aiohttp]",
		"GET /api/accounts [Django REST framework]", "GET /api/accounts/{pk} [Django REST framework]", "DELETE /api/accounts/{pk} [Django REST framework]",
		"POST /api/accounts/{pk}/set_password [Django REST framework]",
		"GET /shop/items/{pk} [Django]", "PUT /shop/items/{pk} [Django]", "ANY /shop/legacy/{slug} [Django]", "ANY /health [Django]")
	if e := entryBy(r, "GET", "/users/{id}"); e == nil || e.HandlerFunc == "" {
		t.Errorf("MethodView handler func: %+v", e)
	}
}

func TestEntriesOnOneLineGetUniqueIDs(t *testing.T) {
	r := runSrc(t, map[string]string{"app.py": `from flask import Flask
app = Flask(__name__)
@app.route("/x", methods=["GET", "POST", "PUT"])
def x(): pass
`})
	seen := map[string]bool{}
	for _, e := range r.Entries {
		if seen[e.ID] {
			t.Fatalf("duplicate entry id %s", e.ID)
		}
		seen[e.ID] = true
	}
	if len(seen) != 3 {
		t.Fatalf("want 3 entries, got %d", len(seen))
	}
}
