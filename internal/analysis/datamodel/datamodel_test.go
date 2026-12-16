package datamodel

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

// build runs Build over one or more repos given as name -> path -> source.
func build(t *testing.T, repos map[string]map[string]string, outs ...model.Outbound) DataModel {
	t.Helper()
	var rs []model.RepoResult
	srcs := map[string]map[string][]byte{}
	names := make([]string, 0, len(repos))
	for n := range repos {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		r := model.RepoResult{Repo: model.RepoRef{Name: n}}
		r.Config.Infra = []model.InfraRef{{Kind: "postgres"}}
		for _, o := range outs {
			if o.Repo == n {
				o.Kind, o.DB = model.OutDB, "postgres"
				o.Evidence.Repo = n
				r.Outbounds = append(r.Outbounds, o)
			}
		}
		srcs[n] = map[string][]byte{}
		for p, s := range repos[n] {
			srcs[n][p] = []byte(s)
		}
		rs = append(rs, r)
	}
	return Build(rs, srcs, graph.Topology{})
}

// cols renders a table's columns compactly: name:type[PK][!][U][->fk][#sens].
func cols(t *testing.T, dm DataModel, id string) string {
	t.Helper()
	for _, tb := range dm.Tables {
		if tb.ID != id {
			continue
		}
		var out []string
		for _, c := range tb.Columns {
			s := c.Name
			if c.PK {
				s += " PK"
			}
			if !c.Nullable {
				s += " !"
			}
			if c.Unique {
				s += " U"
			}
			if c.FK != nil {
				s += " ->" + c.FK.Table + "." + c.FK.Column
			}
			if c.Sensitive != "" {
				s += " #" + c.Sensitive
			}
			out = append(out, s)
		}
		return strings.Join(out, ", ")
	}
	var ids []string
	for _, tb := range dm.Tables {
		ids = append(ids, tb.ID)
	}
	t.Fatalf("no table %s (have %v)", id, ids)
	return ""
}

func rels(dm DataModel) []string {
	var out []string
	for _, r := range dm.Relations {
		out = append(out, fmt.Sprintf("%s.%s->%s.%s %s %s %s", r.From, r.FromColumn, r.To, r.ToColumn, r.Kind, r.Cardinality, r.Confidence))
	}
	return out
}

func rules(dm DataModel) []string {
	var out []string
	for _, s := range dm.Sensitive {
		out = append(out, s.Rule+" "+s.Severity+" "+s.TableID+"."+s.Column)
	}
	return out
}

func want(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func wantIn(t *testing.T, got []string, xs ...string) {
	t.Helper()
	for _, x := range xs {
		found := false
		for _, g := range got {
			if g == x {
				found = true
			}
		}
		if !found {
			t.Errorf("missing %q in\n  %s", x, strings.Join(got, "\n  "))
		}
	}
}

func TestDDL(t *testing.T) {
	dm := build(t, map[string]map[string]string{"svc": {
		"db/migration/V1__init.sql": `-- customers
CREATE TABLE IF NOT EXISTS public.customers (
    id         uuid PRIMARY KEY,
    email      varchar(255) NOT NULL UNIQUE,
    password   text,
    created_at timestamp with time zone DEFAULT now()
);
/* invoices */
CREATE TABLE "invoices" (
    id          uuid NOT NULL,
    customer_id uuid NOT NULL REFERENCES customers(id),
    total       numeric(12, 2) NOT NULL,
    CONSTRAINT pk_invoices PRIMARY KEY (id)
);
CREATE TABLE invoice_lines (
    invoice_id uuid NOT NULL,
    line_no    int NOT NULL,
    PRIMARY KEY (invoice_id, line_no),
    CONSTRAINT fk_lines FOREIGN KEY (invoice_id) REFERENCES invoices (id) ON DELETE CASCADE
);
CREATE TABLE audit_log (event text, at timestamp);
`,
		"db/migration/V2__more.sql": `ALTER TABLE customers ADD COLUMN phone varchar(32), ADD COLUMN country_id int;
ALTER TABLE ONLY invoices ADD CONSTRAINT fk_owner FOREIGN KEY (owner_id) REFERENCES customers(id);
CREATE TABLE countries (id int PRIMARY KEY, name text);
`,
	}})
	want(t, cols(t, dm, "postgres:customers"), "id PK !, email ! U #pii, password #credential, created_at, phone #pii, country_id ->postgres:countries.id")
	want(t, cols(t, dm, "postgres:invoices"), "id PK !, customer_id ! ->postgres:customers.id, total !, owner_id ->postgres:customers.id")
	want(t, cols(t, dm, "postgres:invoice_lines"), "invoice_id PK ! ->postgres:invoices.id, line_no PK !")
	for _, tb := range dm.Tables {
		if tb.ID == "postgres:invoices" && tb.Columns[2].Type != "numeric(12, 2)" {
			t.Errorf("type = %q", tb.Columns[2].Type)
		}
	}
	wantIn(t, rels(dm),
		"postgres:invoices.customer_id->postgres:customers.id fk N:1 alta",
		"postgres:invoice_lines.invoice_id->postgres:invoices.id fk N:1 alta",
		"postgres:invoices.owner_id->postgres:customers.id fk N:1 alta",
		"postgres:customers.country_id->postgres:countries.id inferred N:1 baja",
	)
	wantIn(t, rules(dm),
		"plaintext-secret alto postgres:customers.password",
		"pii-column medio postgres:customers.email",
		"no-pk medio postgres:audit_log.",
	)
	for _, s := range dm.Sensitive {
		if s.Evidence.Path == "" || s.Evidence.Line == 0 {
			t.Errorf("sensitive without evidence: %+v", s)
		}
	}
	for _, r := range dm.Relations {
		if r.Evidence.Line == 0 {
			t.Errorf("relation without line: %+v", r)
		}
	}
}

func TestDDLEmbeddedInGo(t *testing.T) {
	dm := build(t, map[string]map[string]string{"svc": {
		"migrations/001.go": "package migrations\n\nconst up = `\nCREATE TABLE sessions (\n  id bigserial PRIMARY KEY,\n  token text NOT NULL\n);`\n",
	}})
	want(t, cols(t, dm, "postgres:sessions"), "id PK !, token ! #secret")
	if dm.Tables[0].Evidence[0].Line != 4 {
		t.Errorf("evidence line = %d", dm.Tables[0].Evidence[0].Line)
	}
}

func TestJPA(t *testing.T) {
	dm := build(t, map[string]map[string]string{"svc": {
		"src/Customer.java": `package x;
@Entity
@Table(name = "customers")
public class Customer {
    @Id @GeneratedValue
    private Long id;
    @Column(name = "mail", nullable = false, unique = true)
    private String email;
    private String passwordHash;
    @OneToMany(mappedBy = "customer")
    private List<Order> orders;
    @Transient
    private String cache;
    public Long getId() { return id; }
}`,
		"src/Order.java": `package x;
@Entity
public class PurchaseOrder {
    @Id
    private String id;
    private long totalCents;
    @ManyToOne(optional = false)
    @JoinColumn(name = "buyer_id")
    private Customer buyer;
    @OneToOne
    private Address shippingAddress;
    @ManyToMany
    @JoinTable(name = "order_tags", joinColumns = @JoinColumn(name = "order_id"), inverseJoinColumns = @JoinColumn(name = "tag_id"))
    private Set<Tag> tags;
}
@Entity
class Tag { @Id private Long id; private String label; }
@Entity
class Address { @Id private Long id; private String street; }
`,
	}})
	want(t, cols(t, dm, "postgres:customers"), "id PK !, mail ! U #pii, password_hash #credential")
	want(t, cols(t, dm, "postgres:purchase_order"), "id PK !, total_cents !, buyer_id ! ->postgres:customers.id, shipping_address_id U ->postgres:address.id")
	want(t, cols(t, dm, "postgres:order_tags"), "order_id PK ! ->postgres:purchase_order.id, tag_id PK ! ->postgres:tag.id")
	wantIn(t, rels(dm),
		"postgres:purchase_order.buyer_id->postgres:customers.id orm N:1 alta",
		"postgres:purchase_order.shipping_address_id->postgres:address.id orm 1:1 media",
	)
	wantIn(t, rules(dm), "secret-column medio postgres:customers.password_hash", "pii-column medio postgres:address.street")
}

func TestEF(t *testing.T) {
	dm := build(t, map[string]map[string]string{"svc": {
		"Data/ShopContext.cs": `public class ShopContext : DbContext {
    public DbSet<Customer> Customers { get; set; }
    public DbSet<Order> Orders => Set<Order>();
    public DbSet<Card> Cards { get; set; }
    protected override void OnModelCreating(ModelBuilder b) {
        b.Entity<Card>().HasOne(c => c.Owner).WithMany().HasForeignKey(c => c.HolderRef);
    }
    protected override void OnConfiguring(DbContextOptionsBuilder o) => o.UseSqlServer("x");
}`,
		"Domain/Models.cs": `namespace Shop;
[Table("clientes")]
public class Customer {
    [Key]
    public Guid Code { get; set; }
    [Required]
    public string? Email { get; set; }
    public DateTime? BirthDate { get; set; }
    public ICollection<Order> Orders { get; set; } = new List<Order>();
}
public class Order {
    public int Id { get; set; }
    public long AmountCents { get; set; }
    public Guid CustomerId { get; set; }
    public Customer Customer { get; set; } = null!;
    [NotMapped]
    public string Display => "";
}
public class Card {
    public int CardId { get; set; }
    public string CardNumber { get; set; } = "";
    public Guid HolderRef { get; set; }
    public Customer Owner { get; set; } = null!;
}`,
	}})
	want(t, cols(t, dm, "postgres:clientes"), "Code PK !, Email ! #pii, BirthDate #pii")
	want(t, cols(t, dm, "postgres:orders"), "Id PK !, AmountCents !, CustomerId ! ->postgres:clientes.Code")
	want(t, cols(t, dm, "postgres:cards"), "CardId PK !, CardNumber ! #financial, HolderRef ! ->postgres:clientes.Code")
	wantIn(t, rels(dm), "postgres:orders.CustomerId->postgres:clientes.Code orm N:1 alta", "postgres:cards.HolderRef->postgres:clientes.Code orm N:1 alta")
	wantIn(t, rules(dm), "pii-column alto postgres:cards.CardNumber")
}

func TestEFProviderHint(t *testing.T) {
	r := model.RepoResult{Repo: model.RepoRef{Name: "svc"}}
	src := map[string]map[string][]byte{"svc": {"Ctx.cs": []byte(`class Ctx : DbContext { public DbSet<A> As { get; set; } void C(DbContextOptionsBuilder o) => o.UseSqlServer("x"); }
class A { public int Id { get; set; } }`)}}
	dm := Build([]model.RepoResult{r}, src, graph.Topology{})
	if len(dm.Tables) != 1 || dm.Tables[0].ID != "sqlserver:as" || dm.Databases[0].Label != "SQL Server" {
		t.Fatalf("tables %+v dbs %+v", dm.Tables, dm.Databases)
	}
}

func TestGORM(t *testing.T) {
	dm := build(t, map[string]map[string]string{"svc": {
		"models/models.go": "package models\n\n" +
			"type User struct {\n\tgorm.Model\n\tEmail string `gorm:\"uniqueIndex;not null\"`\n\tAPIKey string\n\tCompanyID uint\n\tCompany Company\n\tRoles []Role `gorm:\"many2many:user_roles\"`\n}\n\n" +
			"type Company struct {\n\tID uint `gorm:\"primaryKey\"`\n\tLegalName string `gorm:\"column:razon_social\"`\n}\n\n" +
			"type Role struct {\n\tID uint\n\tName string\n}\n\n" +
			"func (Company) TableName() string { return \"empresas\" }\n\n" +
			"func Migrate(db *gorm.DB) { db.AutoMigrate(&User{}, &Company{}, &Role{}) }\n",
	}})
	want(t, cols(t, dm, "postgres:users"), "id PK !, created_at, updated_at, deleted_at, email ! U #pii, api_key #secret, company_id ->postgres:empresas.id")
	want(t, cols(t, dm, "postgres:empresas"), "id PK !, razon_social")
	want(t, cols(t, dm, "postgres:user_roles"), "user_id PK ! ->postgres:users.id, role_id PK ! ->postgres:roles.id")
	wantIn(t, rels(dm), "postgres:users.company_id->postgres:empresas.id orm N:1 alta")
	wantIn(t, rules(dm), "plaintext-secret alto postgres:users.api_key")
}

func TestPrisma(t *testing.T) {
	dm := build(t, map[string]map[string]string{"svc": {
		"prisma/schema.prisma": `datasource db {
  provider = "mysql"
  url      = env("DATABASE_URL")
}

model User {
  id        Int      @id @default(autoincrement())
  email     String   @unique
  name      String?
  posts     Post[]
  profile   Profile?
  @@map("users")
}

model Post {
  id       Int    @id
  title    String
  authorId Int    @map("author_id")
  author   User   @relation(fields: [authorId], references: [id])
}

model Profile {
  id     Int  @id
  userId Int  @unique
  user   User @relation(fields: [userId], references: [id])
}
`,
	}})
	// No db outbounds or infra hints besides the test's postgres infra ref.
	want(t, cols(t, dm, "postgres:users"), "id PK !, email ! U #pii, name")
	want(t, cols(t, dm, "postgres:post"), "id PK !, title !, author_id ! ->postgres:users.id")
	wantIn(t, rels(dm), "postgres:post.author_id->postgres:users.id fk N:1 alta", "postgres:profile.userId->postgres:users.id fk 1:1 alta")
}

func TestSQLAlchemyAndAlembic(t *testing.T) {
	dm := build(t, map[string]map[string]string{"svc": {
		"app/models.py": `from sqlalchemy import Column, ForeignKey, Integer, String
from sqlalchemy.orm import Mapped, mapped_column, relationship


class Account(Base):
    __tablename__ = "accounts"
    id = Column(Integer, primary_key=True)
    iban = Column(String(34), nullable=False, unique=True)
    owner = relationship("Owner")


class Owner(Base):
    __tablename__ = "owners"
    id: Mapped[int] = mapped_column(primary_key=True)
    account_id: Mapped[int] = mapped_column(
        ForeignKey("accounts.id"),
        nullable=False,
    )
    phone: Mapped[Optional[str]] = mapped_column(String(20))
`,
		"migrations/versions/001_init.py": `def upgrade():
    op.create_table(
        "transfers",
        sa.Column("id", sa.Integer(), nullable=False),
        sa.Column("from_account", sa.Integer(), nullable=False),
        sa.ForeignKeyConstraint(["from_account"], ["accounts.id"]),
        sa.PrimaryKeyConstraint("id"),
    )
`,
	}})
	want(t, cols(t, dm, "postgres:accounts"), "id PK !, iban ! U #financial")
	want(t, cols(t, dm, "postgres:owners"), "id PK !, account_id ! ->postgres:accounts.id, phone #pii")
	want(t, cols(t, dm, "postgres:transfers"), "id PK !, from_account ! ->postgres:accounts.id")
	wantIn(t, rels(dm), "postgres:owners.account_id->postgres:accounts.id fk N:1 alta")
}

func TestDjango(t *testing.T) {
	dm := build(t, map[string]map[string]string{"svc": {
		"shop/models.py": `from django.db import models


class Customer(models.Model):
    email = models.EmailField(unique=True)
    birth_date = models.DateField(null=True)


class Order(models.Model):
    customer = models.ForeignKey(Customer, on_delete=models.CASCADE)
    total = models.DecimalField(max_digits=10, decimal_places=2)

    class Meta:
        db_table = "orders"
`,
	}})
	want(t, cols(t, dm, "postgres:shop_customer"), "id PK !, email ! U #pii, birth_date #pii")
	want(t, cols(t, dm, "postgres:orders"), "id PK !, customer_id ! ->postgres:shop_customer.id, total !")
}

func TestTypeORM(t *testing.T) {
	dm := build(t, map[string]map[string]string{"svc": {
		"src/user.entity.ts": `import { Entity, PrimaryGeneratedColumn, Column, ManyToOne, JoinColumn, OneToMany } from 'typeorm'

@Entity('app_users')
export class User {
  @PrimaryGeneratedColumn('uuid')
  id: string

  @Column({ unique: true })
  email: string

  @Column({ name: 'pwd', nullable: true })
  password?: string

  @ManyToOne(() => Team, (t) => t.users)
  @JoinColumn({ name: 'team_id' })
  team: Team

  @OneToMany(() => Post, (p) => p.user)
  posts: Post[]
}

@Entity()
export class Team {
  @PrimaryGeneratedColumn()
  id: number;
  @Column()
  name: string;
}
`,
	}})
	want(t, cols(t, dm, "postgres:app_users"), "id PK !, email ! U #pii, pwd #credential, team_id ->postgres:team.id")
	wantIn(t, rels(dm), "postgres:app_users.team_id->postgres:team.id orm N:1 alta")
}

func TestConcatSQL(t *testing.T) {
	consts := map[string]bool{"baseQuery": true}
	cases := []struct {
		name, src, method string
		line              int
		unsafe            bool
	}{
		{"go concat", "func f(id string) {\n\tdb.Query(\"SELECT * FROM users WHERE id = '\" + id + \"'\")\n}", "Query", 2, true},
		{"go sprintf", "func f(t string) {\n\tq := fmt.Sprintf(\"DELETE FROM %s WHERE id = $1\", t)\n\tdb.Exec(q, 1)\n}", "Exec", 3, true},
		{"go param", "func f(id string) {\n\tdb.Query(\"SELECT * FROM users WHERE id = $1\", id)\n}", "Query", 2, false},
		{"go const concat", "func f(id string) {\n\tdb.Query(baseQuery + \" WHERE id = ?\", id)\n}", "Query", 2, false},
		{"py fstring", "def f(conn, x):\n    conn.execute(text(f\"SELECT a FROM t WHERE b > {x}\"))\n", "execute", 2, true},
		{"py fstring var", "def f(cur, x):\n    sql = f\"\"\"\n        SELECT a FROM t\n        WHERE b = '{x}'\n    \"\"\"\n    cur.execute(sql)\n", "execute", 6, true},
		{"py percent", "def f(cur, x):\n    cur.execute(\"SELECT a FROM t WHERE b = '%s'\" % x)\n", "execute", 2, true},
		{"py param", "def f(cur, x):\n    cur.execute(\"SELECT a FROM t WHERE b = %s\", (x,))\n", "execute", 2, false},
		{"py named", "def f(conn, c):\n    conn.execute(text(\"SELECT a FROM t WHERE c = :c\"), {\"c\": c})\n", "execute", 2, false},
		{"js template", "async function f(id) {\n  await pool.query(`SELECT * FROM users WHERE id = ${id}`)\n}", "query", 2, true},
		{"js param", "async function f(id) {\n  await pool.query(`SELECT * FROM users WHERE id = $1`, [id])\n}", "query", 2, false},
		{"java concat", "void f(String n) {\n    jdbcTemplate.queryForList(\"SELECT * FROM t WHERE name = '\" + n + \"'\");\n}", "queryForList", 2, true},
		{"cs interpolation", "void F(string n) {\n    _db.Database.ExecuteSqlRaw($\"DELETE FROM t WHERE n = '{n}'\");\n}", "ExecuteSqlRaw", 2, true},
		{"cs param", "void F(string n) {\n    _db.Database.ExecuteSqlRaw(\"DELETE FROM t WHERE n = {0}\", n);\n}", "ExecuteSqlRaw", 2, false},
	}
	for _, c := range cases {
		got := concatSQL(c.src, c.line, c.method, consts)
		if (got != "") != c.unsafe {
			t.Errorf("%s: concatSQL = %q, want unsafe=%v", c.name, got, c.unsafe)
		}
	}
}

func TestQueriesSharedWriteAndRules(t *testing.T) {
	dm := build(t, map[string]map[string]string{
		"a": {
			"schema.sql": "CREATE TABLE invoices (id uuid PRIMARY KEY, status text);",
			"app/db.py":  "def mark(conn, s):\n    conn.execute(f\"UPDATE invoices SET status = '{s}'\")\n",
		},
		"b": {"Repo.java": "class R {\n  void pay(String id) {\n    jdbcTemplate.update(\"UPDATE invoices SET status = 'PAID' WHERE id = ?\", id);\n    jdbcTemplate.queryForList(\"SELECT * FROM invoices\");\n  }\n}\n"},
	},
		model.Outbound{Repo: "a", Method: "execute", Tables: []string{"invoices"}, Access: "write", SQL: "UPDATE invoices SET status = '{s}'", Evidence: model.Evidence{Path: "app/db.py", Line: 2}},
		model.Outbound{Repo: "b", Method: "update", Tables: []string{"invoices"}, Access: "write", SQL: "UPDATE invoices SET status = 'PAID' WHERE id = ?", Evidence: model.Evidence{Path: "Repo.java", Line: 3}},
		model.Outbound{Repo: "b", Method: "queryForList", Tables: []string{"invoices"}, Access: "read", SQL: "SELECT * FROM invoices", Evidence: model.Evidence{Path: "Repo.java", Line: 4}},
		model.Outbound{Repo: "b", Method: "connect", Evidence: model.Evidence{Path: "Repo.java", Line: 1}},
	)
	if len(dm.Queries) != 3 {
		t.Fatalf("queries = %+v", dm.Queries)
	}
	q := dm.Queries[1]
	if q.Op != "UPDATE" || q.ORM != "jdbc" || q.Access != "write" || q.TableIDs[0] != "postgres:invoices" || q.Evidence.Snippet == "" {
		t.Errorf("query = %+v", q)
	}
	want(t, fmt.Sprint(dm.Tables[0].Writers, dm.Tables[0].Readers, dm.Tables[0].DefinedIn), "[a b] [b] [a]")
	wantIn(t, rules(dm),
		"sql-concat alto postgres:invoices.",
		"unbounded-write alto postgres:invoices.",
		"shared-write medio postgres:invoices.",
		"select-star bajo postgres:invoices.",
	)
	n := 0
	for _, s := range dm.Sensitive {
		if s.Rule == RuleShared {
			n++
		}
	}
	if n != 2 {
		t.Errorf("shared-write points = %d, want one per writer", n)
	}
	// Filtering to repo b drops a's query and a's DDL evidence.
	f := dm.Filter(func(r string) bool { return r == "b" })
	if len(f.Queries) != 2 || len(f.Tables) != 1 || len(f.Tables[0].DefinedIn) != 0 {
		t.Errorf("filtered = %+v", f)
	}
	for _, s := range f.Sensitive {
		if s.Evidence.Repo != "b" {
			t.Errorf("leaked %+v", s)
		}
	}
}

func TestInferredRelationFromQueries(t *testing.T) {
	dm := build(t, map[string]map[string]string{
		"core":  {"schema.sql": "CREATE TABLE customers (id uuid PRIMARY KEY, email text);"},
		"score": {"db.py": "x"},
	}, model.Outbound{Repo: "score", Method: "execute", Tables: []string{"scores"}, Access: "write", SQL: "INSERT INTO scores (customer_id, score) VALUES (:c, :s)", Evidence: model.Evidence{Path: "db.py", Line: 1}})
	want(t, cols(t, dm, "postgres:scores"), "customer_id ->postgres:customers.id, score")
	wantIn(t, rels(dm), "postgres:scores.customer_id->postgres:customers.id inferred N:1 baja")
	for _, tb := range dm.Tables {
		if tb.ID == "postgres:scores" && (tb.Sources[0] != "sql" || len(tb.Evidence) == 0) {
			t.Errorf("scores = %+v", tb)
		}
	}
}

func TestClassify(t *testing.T) {
	cases := map[string]string{
		"email": "pii", "CustomerEmail": "pii", "email_verified_at": "", "phone_number": "pii", "first_name": "pii", "name": "", "tax_id": "pii",
		"ip_address": "pii", "password": "credential", "password_hash": "credential", "access_token": "secret", "token_type": "", "api_key": "secret",
		"card_number": "financial", "CardLast4": "financial", "iban": "financial", "salary": "financial", "status": "", "customer_id": "", "document_id": "",
	}
	for n, w := range cases {
		if got, _, _ := classify(n); got != w {
			t.Errorf("classify(%s) = %q, want %q", n, got, w)
		}
	}
}

func TestSnakePlural(t *testing.T) {
	for in, w := range map[string]string{"CustomerID": "customer_id", "APIKey": "api_key", "totalCents": "total_cents", "CardLast4": "card_last4", "already_snake": "already_snake"} {
		if g := snake(in); g != w {
			t.Errorf("snake(%s) = %s", in, g)
		}
	}
	for in, w := range map[string]string{"user": "users", "company": "companies", "address": "addresses", "day": "days"} {
		if g := plural(in); g != w {
			t.Errorf("plural(%s) = %s", in, g)
		}
	}
}

func TestEmptyNormalize(t *testing.T) {
	var dm DataModel
	dm.Normalize()
	if dm.Tables == nil || dm.Relations == nil || dm.Queries == nil || dm.Sensitive == nil || dm.Databases == nil {
		t.Fatal("nil lists")
	}
}
