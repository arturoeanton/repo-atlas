package classes

import (
	"context"
	"strings"
	"testing"
)

var fixture = map[string]map[string][]byte{
	"shop": {
		"go.mod": []byte("module example.com/shop\n\ngo 1.22\n"),
		"internal/order/order.go": []byte(`package order

import "example.com/shop/internal/customer"

type Status int

const (
	Pending Status = iota
	Paid
	Shipped
)

type Payable interface {
	Pay(amount int) error
	Lister
}

type Lister interface{ List() []Item }

type Item struct{ SKU string }

type Base struct{ ID int64 }

type Order struct {
	Base
	Items    []Item
	Customer *customer.Customer
	status   Status
}

func (o *Order) Pay(amount int) error { return nil }
func (o Order) List() []Item          { return o.Items }
func (o *Order) total() int           { return 0 }
`),
		"internal/order/order_test.go":  []byte("package order\ntype Fake struct{}\n"),
		"internal/customer/customer.go": []byte("package customer\n\ntype Customer struct{ Name string }\n"),
	},
	"billing": {
		"src/main/java/b/Invoice.java": []byte(`package b;
public abstract class Invoice extends Document implements Payable {
    private final List<Line> lines;
    protected Customer customer;
    public static int COUNT = 0;
    public Money total(int x) { return null; }
}
interface Payable { Money pay(int a); }
class Document {}
class Line {}
class Customer {}
enum Status { OPEN, CLOSED }
record Money(long cents, String currency) {}
`),
		"Svc/Order.cs": []byte(`namespace Svc { public class Order : Entity, IOrder { private readonly List<OrderLine> _lines; public Customer Buyer { get; set; } public decimal Total(int x) { return 0; } } public interface IOrder { decimal Total(int x); } public class Entity {} public class OrderLine {} public class Customer {} }`),
	},
	"web": {
		"src/app/user.service.ts": []byte(`export class UserService extends BaseService implements Loader {
  private cache: Map<string, User> = new Map()
  constructor(private repo: UserRepo, readonly log: Logger) { super() }
  async load(id: string): Promise<User> { return null }
}
export interface Loader { load(id: string): Promise<User> }
export interface User { id: string; profile?: Profile }
export interface Profile { bio: string }
export class BaseService {}
export class UserRepo {}
export class Logger {}
export enum Role { Admin, Guest = 'g' }
`),
		"app/models.py": []byte(`from enum import Enum

class Base:
    pass

class Customer(Base):
    name: str = ""
    email = db.Column('email', db.String(80), unique=True)

class Order(Base):
    items: list[Item] = []

    def __init__(self, customer: Customer):
        self.customer = customer
        self._total: int = 0

    def pay(self, amount) -> bool:
        return True

    @staticmethod
    def build():
        pass

class Item:
    order = db.relationship('Order', backref='items')
    tags = models.ManyToManyField(Customer)

class Color(Enum):
    RED = 1
    GREEN = 2
`),
	},
}

func find(t *testing.T, m *Model, repo, name string) *Class {
	t.Helper()
	for _, c := range m.Classes {
		if c.Repo == repo && c.Name == name {
			return c
		}
	}
	t.Fatalf("no class %s/%s", repo, name)
	return nil
}

func hasRel(m *Model, from, to *Class, kind string) *Relation {
	for i, r := range m.Relations {
		if r.From == from.ID && r.To == to.ID && r.Kind == kind {
			return &m.Relations[i]
		}
	}
	return nil
}

func names(ms []Member) string {
	var s []string
	for _, x := range ms {
		s = append(s, x.Visibility+x.Name+":"+x.Type)
	}
	return strings.Join(s, " ")
}

func TestBuild(t *testing.T) {
	m := Build(context.Background(), fixture)
	for _, c := range m.Classes {
		if c.Name == "Fake" {
			t.Fatal("test files must be skipped")
		}
	}
	// Go
	order := find(t, m, "shop", "Order")
	if order.Kind != KindStruct || !strings.Contains(names(order.Fields), "+Items:[]Item") || !strings.Contains(names(order.Fields), "-status:Status") {
		t.Errorf("go fields: %s", names(order.Fields))
	}
	if !strings.Contains(names(order.Methods), "-total") || !strings.Contains(names(order.Methods), "+Pay:error") {
		t.Errorf("go methods: %s", names(order.Methods))
	}
	st := find(t, m, "shop", "Status")
	if st.Kind != KindEnum || strings.Join(st.Values, ",") != "Pending,Paid,Shipped" {
		t.Errorf("go enum: %+v", st)
	}
	payable, lister, item := find(t, m, "shop", "Payable"), find(t, m, "shop", "Lister"), find(t, m, "shop", "Item")
	if hasRel(m, order, payable, RelImplements) == nil || hasRel(m, order, lister, RelImplements) == nil {
		t.Error("Order implements Payable (with embedded Lister) and Lister")
	}
	if hasRel(m, payable, lister, RelExtends) == nil {
		t.Error("Payable embeds Lister")
	}
	if r := hasRel(m, order, item, RelComposition); r == nil || r.Mult != "*" || r.Label != "Items" {
		t.Errorf("Order ◆ Item[*]: %+v", r)
	}
	if r := hasRel(m, order, find(t, m, "shop", "Customer"), RelAssociation); r == nil || r.Evidence.Path != "internal/order/order.go" {
		t.Errorf("Order → customer.Customer through the import: %+v", r)
	}
	if hasRel(m, order, find(t, m, "shop", "Base"), RelEmbeds) == nil {
		t.Error("Order embeds Base")
	}
	if hasRel(m, item, payable, RelImplements) != nil {
		t.Error("Item has no methods")
	}
	// Java
	inv := find(t, m, "billing", "Invoice")
	if !inv.Abstract || hasRel(m, inv, find(t, m, "billing", "Document"), RelExtends) == nil || hasRel(m, inv, find(t, m, "billing", "Payable"), RelImplements) == nil {
		t.Errorf("java inheritance: %+v", inv)
	}
	if r := hasRel(m, inv, find(t, m, "billing", "Line"), RelAssociation); r == nil || r.Mult != "*" {
		t.Errorf("java List<Line>: %+v", r)
	}
	if !strings.Contains(names(inv.Fields), "-lines:List<Line>") || !strings.Contains(names(inv.Fields), "#customer:Customer") || !strings.Contains(names(inv.Methods), "+total:Money") {
		t.Errorf("java members: %s | %s", names(inv.Fields), names(inv.Methods))
	}
	if e := find(t, m, "billing", "Status"); e.Kind != KindEnum || len(e.Values) != 2 {
		t.Errorf("java enum %+v", e)
	}
	if r := find(t, m, "billing", "Money"); r.Kind != KindRecord || len(r.Fields) != 2 {
		t.Errorf("java record %+v", r)
	}
	// C#
	co := find(t, m, "billing", "Order")
	if hasRel(m, co, find(t, m, "billing", "Entity"), RelExtends) == nil || hasRel(m, co, find(t, m, "billing", "IOrder"), RelImplements) == nil {
		t.Error("c# base_list: Entity extends, IOrder implements")
	}
	if !strings.Contains(names(co.Fields), "-_lines") || !strings.Contains(names(co.Fields), "+Buyer:Customer") {
		t.Errorf("c# fields %s", names(co.Fields))
	}
	// TypeScript
	us := find(t, m, "web", "UserService")
	if hasRel(m, us, find(t, m, "web", "BaseService"), RelExtends) == nil || hasRel(m, us, find(t, m, "web", "Loader"), RelImplements) == nil {
		t.Error("ts heritage")
	}
	if hasRel(m, us, find(t, m, "web", "UserRepo"), RelAssociation) == nil || !strings.Contains(names(us.Fields), "-repo:UserRepo") {
		t.Errorf("ts parameter properties: %s", names(us.Fields))
	}
	if r := hasRel(m, find(t, m, "web", "User"), find(t, m, "web", "Profile"), RelAssociation); r == nil {
		t.Error("ts interface property → Profile")
	}
	// Python
	po := find(t, m, "web", "Order")
	if hasRel(m, po, find(t, m, "web", "Base"), RelExtends) == nil {
		t.Error("py extends")
	}
	if r := hasRel(m, po, find(t, m, "web", "Customer"), RelAssociation); r == nil || r.Label != "customer" {
		t.Errorf("py self.customer = customer (annotated param): %+v %s", r, names(po.Fields))
	}
	if !strings.Contains(names(po.Fields), "#_total:int") || !strings.Contains(names(po.Methods), "+pay:bool") {
		t.Errorf("py members %s | %s", names(po.Fields), names(po.Methods))
	}
	if !strings.Contains(names(find(t, m, "web", "Customer").Fields), "+email:String(80)") {
		t.Errorf("db.Column type: %s", names(find(t, m, "web", "Customer").Fields))
	}
	it := find(t, m, "web", "Item")
	if !strings.Contains(names(it.Fields), "+order:relationship → Order") {
		t.Errorf("relationship type: %s", names(it.Fields))
	}
	if hasRel(m, it, po, RelAssociation) == nil {
		t.Error("db.relationship('Order')")
	}
	if r := hasRel(m, it, find(t, m, "web", "Customer"), RelAssociation); r == nil || r.Mult != "*" {
		t.Errorf("ManyToManyField(Customer): %+v", r)
	}
	if c := find(t, m, "web", "Color"); c.Kind != KindEnum || len(c.Values) != 2 {
		t.Errorf("py enum %+v", c)
	}
}

func TestView(t *testing.T) {
	m := Build(context.Background(), fixture)
	v := m.View("shop:internal/order", "", "")
	if v.Package != "shop:internal/order" || len(v.Classes) == 0 {
		t.Fatalf("view %+v", v.Package)
	}
	ghost := false
	for _, g := range v.Ghosts {
		if g.Name == "Customer" && g.Repo == "shop" && len(g.Fields) == 0 {
			ghost = true
		}
	}
	if !ghost {
		t.Error("customer.Customer is a ghost of the order package")
	}
	f := m.View("", "shop:internal/order:Item", "")
	if f.Focus == "" || len(f.Classes) < 2 {
		t.Errorf("focus view: %+v", f.Classes)
	}
	if d := m.View("nope", "", ""); d.Package == "" {
		t.Error("unknown package falls back to the default one")
	}
}
