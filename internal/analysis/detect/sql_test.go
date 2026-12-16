package detect

import (
	"sort"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func TestSQLTables(t *testing.T) {
	cases := []struct{ sql, reads, writes string }{
		{"SELECT total_cents FROM invoices WHERE customer_id = :c", "invoices", ""},
		{"select i.id from public.invoices i join customers c on c.id = i.customer_id", "invoices,customers", ""},
		{"INSERT INTO scores (customer_id, score) VALUES (:c, :s)", "", "scores"},
		{"UPDATE invoices SET status = 'VOID' WHERE id = ?", "", "invoices"},
		{"DELETE FROM \"payments\" WHERE id = $1", "", "payments"},
		{"MERGE INTO ledger l USING staging s ON l.id = s.id", "", "ledger"},
		{"INSERT INTO archive SELECT * FROM invoices", "invoices", "archive"},
		{"WITH recent AS (SELECT id FROM orders) SELECT * FROM recent JOIN [dbo].[Items] it ON it.id = recent.id", "orders,Items", ""},
		{"Update your profile from the settings page", "", ""},
		{"from the invoices list", "", ""},
		{"Update your profile from settings", "", ""},
	}
	for _, c := range cases {
		r, w := SQLTables(c.sql)
		if strings.Join(r, ",") != c.reads || strings.Join(w, ",") != c.writes {
			t.Errorf("SQLTables(%q) = %v %v, want %q %q", c.sql, r, w, c.reads, c.writes)
		}
	}
}

func dbOuts(r Result) []string {
	var out []string
	for _, o := range r.Outbounds {
		if o.Kind == model.OutDB {
			out = append(out, o.Method+" "+o.Access+" "+strings.Join(o.Tables, ","))
		}
	}
	sort.Strings(out)
	return out
}

func TestDBTablesPythonAndGo(t *testing.T) {
	r := runSrc(t, map[string]string{
		"app/db.py": `from sqlalchemy import create_engine, text

engine = create_engine("x")


def load(c):
    with engine.connect() as conn:
        return conn.execute(text("SELECT total_cents FROM invoices WHERE customer_id = :c"), {"c": c})


def save(c, s):
    with engine.begin() as conn:
        conn.execute(text("""
            INSERT INTO scores (customer_id, score)
            VALUES (:c, :s)
        """), {"c": c, "s": s})
`,
		"store/store.go": `package store

const getInvoice = "SELECT id, total FROM invoices WHERE id = $1"

func (s *Store) Get(ctx context.Context, id string) error {
	row := s.db.QueryRowContext(ctx, getInvoice, id)
	_, err := s.db.ExecContext(ctx, ` + "`UPDATE invoices SET status = $1 WHERE id = $2`" + `, "VOID", id)
	s.db.Table("audit_log").Create(&entry)
	return row.Err()
}
`,
	})
	wantSet(t, dbOuts(r),
		"connect  ", "begin  ",
		"execute read invoices", "execute write scores",
		"QueryRowContext read invoices", "ExecContext write invoices", "Create write audit_log",
	)
}

func TestDBTablesORMs(t *testing.T) {
	r := runSrc(t, map[string]string{
		"src/main/java/x/Invoice.java": `package x;

@Entity
@Table(name = "invoices")
public class Invoice { }
`,
		"src/main/java/x/InvoiceRepository.java": `package x;

public interface InvoiceRepository extends JpaRepository<Invoice, String> { }
`,
		"src/main/java/x/InvoiceService.java": `package x;

public class InvoiceService {
    private final InvoiceRepository repository;

    public void run(Invoice i) {
        repository.findAll();
        repository.save(i);
    }
}
`,
		"Data/BillingDbContext.cs": `public class BillingDbContext : DbContext
{
    public DbSet<Payment> Payments => Set<Payment>();
}
`,
		"Handlers/Charge.cs": `public class Charge
{
    public async Task Run(Payment p)
    {
        _db.Payments.Add(p);
        await _db.SaveChangesAsync();
    }
}
`,
		"src/users.ts": `export async function create(prisma: PrismaClient) {
  await prisma.user.create({ data: {} });
  return prisma.order.findMany();
}
`,
	})
	wantSet(t, dbOuts(r),
		"findAll read invoices", "save write invoices",
		"Add write Payments", "SaveChangesAsync  ",
		"create write user", "findMany read order",
	)
}
