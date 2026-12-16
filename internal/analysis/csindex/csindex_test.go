package csindex

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// The real tool (make csindex) on a tiny repo: a NuGet client stays
// "external" with its namespace, ADO.NET is "framework", a repo type knows
// its unresolved bases. Skipped when the tool is not built.
func TestRunRoslyn(t *testing.T) {
	bin := Find()
	if bin == "" {
		t.Skip("repoatlas-csindex no está construido")
	}
	dir := t.TempDir()
	write := func(p, s string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, p), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("Api/C.cs", `using System.Data;
using Acme.Contracts.Transport;
namespace Api;
public class C {
    private readonly IRepositoryClient _repo;
    private readonly IDbConnection _cn;
    private readonly AppDb _db;
    public async Task Run() {
        await _repo.QueryAsync("x");
        _cn.Open();
        await _db.Users.ToListAsync();
    }
}
public class AppDb : DbContext { public object Users => null; }`)
	write("bin/Ignored.cs", `this is not C#`)
	ix, err := Run(context.Background(), bin, dir)
	if err != nil {
		t.Fatal(err)
	}
	if ix.Files != 1 {
		t.Fatalf("archivos %d (bin/ debe ignorarse)", ix.Files)
	}
	q, ok := ix.Lookup("Api/C.cs", 9, "QueryAsync")
	if !ok || q.Recv != "IRepositoryClient" || q.RecvKind != KindExternal || len(q.Usings) != 1 || q.Usings[0] != "Acme.Contracts.Transport" {
		t.Fatalf("QueryAsync: %+v", q)
	}
	if o, ok := ix.Lookup("Api/C.cs", 10, "Open"); !ok || o.Recv != "IDbConnection" || o.RecvKind != KindFramework {
		t.Fatalf("Open: %+v", o)
	}
	l, ok := ix.Lookup("Api/C.cs", 11, "ToListAsync")
	if !ok || l.Root != "AppDb" || l.RootKind != KindRepo || len(l.RootBases) == 0 || l.RootBases[0] != "DbContext" {
		t.Fatalf("ToListAsync: %+v", l)
	}
}

func TestParseRejectsUnknownVersion(t *testing.T) {
	if _, err := Parse([]byte(`{"version":2}`)); err == nil {
		t.Fatal("versión desconocida aceptada")
	}
	if _, err := Run(context.Background(), "", "."); err != ErrUnavailable {
		t.Fatalf("sin binario: %v", err)
	}
}
