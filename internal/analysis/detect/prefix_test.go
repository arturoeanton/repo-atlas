package detect

import "testing"

func TestJoinPrefix(t *testing.T) {
	cases := [][3]string{
		{"", "", ""}, {"/v1", "", "/v1"}, {"", "x", "/x"}, {"/v1/", "/x", "/v1/x"}, {"v1", "x/", "/v1/x"}, {"/", "/", ""},
	}
	for _, c := range cases {
		if got := joinPrefix(c[0], c[1]); got != c[2] {
			t.Errorf("joinPrefix(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestPrefixChiRouteAndMount(t *testing.T) {
	r := runSrc(t, map[string]string{"main.go": `package main

import "github.com/go-chi/chi/v5"

func main() {
	r := chi.NewRouter()
	r.Get("/health", health)
	r.Route("/v1", func(r chi.Router) {
		r.Post("/invoices", create)
		r.Route("/payments/", func(r chi.Router) {
			r.Get("/{id}", getPayment)
		})
	})
	r.Mount("/admin", adminRouter())
}

func adminRouter() chi.Router {
	r := chi.NewRouter()
	r.Get("/users", listUsers)
	return r
}
`})
	wantSet(t, routes(r), "GET /health", "POST /v1/invoices", "GET /v1/payments/{id}", "GET /admin/users")
}

func TestPrefixGinGroups(t *testing.T) {
	r := runSrc(t, map[string]string{"main.go": `package main

import "github.com/gin-gonic/gin"

func main() {
	r := gin.Default()
	api := r.Group("/api")
	v1 := api.Group("v1/")
	{
		v1.GET("/invoices", list)
		v1.POST("/invoices", create)
	}
	r.GET("/ping", ping)
	registerAdmin(api)
}

func registerAdmin(g *gin.RouterGroup) {
	g.DELETE("/cache", flush)
}
`})
	wantSet(t, routes(r), "GET /api/v1/invoices", "POST /api/v1/invoices", "GET /ping", "DELETE /api/cache")
}

func TestPrefixEchoFiberGroup(t *testing.T) {
	r := runSrc(t, map[string]string{"main.go": `package main

func main() {
	e := echo.New()
	g := e.Group("/admin")
	g.GET("/stats", stats)
	app := fiber.New()
	app.Group("/v2").Get("/items", items)
}
`})
	wantSet(t, routes(r), "GET /admin/stats", "GET /v2/items")
}

func TestPrefixExpressRouters(t *testing.T) {
	r := runSrc(t, map[string]string{
		"src/app.js": `const express = require('express');
const invoices = require('./routes/invoices');
import payments from './routes/payments';
const app = express();
const health = express.Router();
health.get('/live', (req, res) => res.send('ok'));
app.use('/v1/invoices', auth, invoices);
app.use('/v1/payments', payments);
app.use('/health', health);
app.get('/', home);
`,
		"src/routes/invoices.js": `const express = require('express');
const router = express.Router();
router.get('/', list);
router.post('/:id/void', voidInvoice);
module.exports = router;
`,
		"src/routes/payments.ts": `import { Router } from 'express';
const router = Router();
router.post('/', pay);
export default router;
`,
	})
	wantSet(t, routes(r), "GET /v1/invoices", "POST /v1/invoices/{id}/void", "POST /v1/payments", "GET /health/live", "GET /")
}

func TestPrefixFastAPI(t *testing.T) {
	r := runSrc(t, map[string]string{
		"app/main.py": `from fastapi import FastAPI
from app.routers import invoices
from app.routers.users import router as users_router

app = FastAPI()
app.include_router(invoices.router, prefix="/api")
app.include_router(users_router)
`,
		"app/routers/invoices.py": `from fastapi import APIRouter

router = APIRouter(prefix="/invoices", tags=["invoices"])


@router.get("/{invoice_id}")
def get_invoice(invoice_id: str):
    return {}


@router.post("")
def create_invoice():
    return {}
`,
		"app/routers/users.py": `from fastapi import APIRouter

router = APIRouter(prefix="/users")


@router.get("/me")
def me():
    return {}
`,
	})
	wantSet(t, routes(r), "GET /api/invoices/{invoice_id}", "POST /api/invoices", "GET /users/me")
}

func TestPrefixFlaskBlueprint(t *testing.T) {
	r := runSrc(t, map[string]string{
		"app.py": `from flask import Flask
from views.billing import bp as billing
from views.admin import admin_bp

app = Flask(__name__)
app.register_blueprint(billing, url_prefix="/v2/billing")
app.register_blueprint(admin_bp)
`,
		"views/billing.py": `from flask import Blueprint

bp = Blueprint("billing", __name__, url_prefix="/billing")


@bp.route("/charges", methods=["POST"])
def charge():
    return ""
`,
		"views/admin.py": `from flask import Blueprint

admin_bp = Blueprint("admin", __name__, url_prefix="/admin")


@admin_bp.route("/users")
def users():
    return ""
`,
	})
	wantSet(t, routes(r), "POST /v2/billing/charges", "GET /admin/users")
}

func TestPrefixASPNetMapGroup(t *testing.T) {
	r := runSrc(t, map[string]string{"Program.cs": `var app = builder.Build();
var api = app.MapGroup("/api");
var v1 = api.MapGroup("v1");
v1.MapGet("/invoices/{id}", (string id) => Results.Ok());
app.MapGroup("/admin").MapPost("/flush", () => Results.Ok());
app.MapGet("/healthz", () => Results.Ok("ok"));
`})
	wantSet(t, routes(r), "GET /api/v1/invoices/{id}", "POST /admin/flush", "GET /healthz")
}

func TestPrefixSpringClassMapping(t *testing.T) {
	r := runSrc(t, map[string]string{
		"src/main/java/A.java": `package x;

@RestController
@RequestMapping({"/api/a"})
public class A {
    @GetMapping("/{id}")
    public String get(String id) { return ""; }

    @PostMapping
    public String create() { return ""; }
}
`,
		"src/main/java/B.java": `package x;

@RestController
@RequestMapping(value = "/api/b", produces = "application/json")
public class B {
    @RequestMapping(value = "/x", method = RequestMethod.DELETE)
    public void del() { }
}
`,
		"src/main/java/C.java": `package x;

@RestController
@RequestMapping(path = {"/api/c"})
public class C {
    @PutMapping(path = "items")
    public void put() { }
}
`,
	})
	wantSet(t, routes(r), "GET /api/a/{id}", "POST /api/a", "DELETE /api/b/x", "PUT /api/c/items")
}

func TestPrefixNestGlobal(t *testing.T) {
	r := runSrc(t, map[string]string{
		"src/main.ts": `async function bootstrap() {
  const app = await NestFactory.create(AppModule);
  app.setGlobalPrefix('api');
  await app.listen(3000);
}
`,
		"src/users.controller.ts": `@Controller('users')
export class UsersController {
  @Get(':id')
  findOne() { return 1; }
}
`,
		"src/orders.controller.ts": `@Controller({ path: 'orders', version: '1' })
export class OrdersController {
  @Post()
  create() { return 1; }
}
`,
	})
	wantSet(t, routes(r), "GET /api/users/{id}", "POST /api/orders")
}

func TestPrefixNestGlobalPerApp(t *testing.T) {
	r := runSrc(t, map[string]string{
		"apps/api/src/main.ts": `async function bootstrap() {
  const app = await NestFactory.create(AppModule);
  app.setGlobalPrefix('v1');
}
`,
		"apps/api/src/users.controller.ts": `@Controller('users')
export class UsersController {
  @Get()
  list() { return 1; }
}
`,
		"apps/admin/src/audit.controller.ts": `@Controller('audit')
export class AuditController {
  @Get()
  list() { return 1; }
}
`,
	})
	wantSet(t, routes(r), "GET /v1/users", "GET /audit")
}

func TestPrefixNoFalseCompositions(t *testing.T) {
	r := runSrc(t, map[string]string{"main.go": `package main

func main() {
	r := chi.NewRouter()
	r.Group(func(r chi.Router) {
		r.Use(auth)
		r.Get("/private", private)
	})
	r.Mount("/debug", middleware.Profiler())
	r.Get("/", home)
}
`})
	wantSet(t, routes(r), "GET /private", "GET /")
}
