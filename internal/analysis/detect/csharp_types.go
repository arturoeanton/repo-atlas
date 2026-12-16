package detect

import (
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/csindex"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// csDriverTypes are the .NET types through which code really reaches a
// database: ADO.NET (and Dapper, whose methods extend IDbConnection),
// the providers, EF Core and MongoDB. A call is database access only when
// its receiver, the head of its chain, or one of their base types is one of
// these: never because a variable is named «_repo» or «_db».
var csDriverTypes = map[string]bool{
	"IDbConnection": true, "DbConnection": true, "IDbCommand": true, "DbCommand": true,
	"IDbTransaction": true, "DbTransaction": true, "DbDataSource": true, "DbBatch": true,
	"NpgsqlConnection": true, "NpgsqlCommand": true, "NpgsqlDataSource": true, "NpgsqlBatch": true, "NpgsqlTransaction": true,
	"SqlConnection": true, "SqlCommand": true, "SqlTransaction": true,
	"MySqlConnection": true, "MySqlCommand": true, "MySqlTransaction": true,
	"SqliteConnection": true, "SqliteCommand": true,
	"OracleConnection": true, "OracleCommand": true,
	"DbContext": true, "DbSet": true, "IDbContextFactory": true,
	"IMongoCollection": true, "IMongoDatabase": true, "IMongoClient": true, "MongoClient": true,
}

// csVerdict is what the Roslyn index says about a call that looks like data
// access by its method name.
type csVerdict int

const (
	csUnknown  csVerdict = iota // not indexed: the syntactic rules decide
	csDriver                    // a driver/ORM type: database access
	csOwnCode                   // a type of the repo: its own wrapper
	csExternal                  // a package type that is not a driver
	csRuntime                   // a .NET runtime type that is not a driver
)

func csIsDriver(name string, bases []string) bool {
	if csDriverTypes[name] {
		return true
	}
	for _, b := range bases {
		if csDriverTypes[b] {
			return true
		}
	}
	return false
}

// csClassify decides from the resolved types of the receiver and of the
// head of the chain («_context» in «_context.Users.ToListAsync()»).
func csClassify(ci csindex.Call) (csVerdict, string) {
	if csIsDriver(ci.Recv, ci.RecvBases) || csIsDriver(ci.Root, ci.RootBases) {
		return csDriver, ci.Recv
	}
	kind, typ := ci.RecvKind, ci.Recv
	if kind == "" {
		kind, typ = ci.RootKind, ci.Root
	}
	switch kind {
	case csindex.KindRepo:
		return csOwnCode, typ
	case csindex.KindExternal:
		return csExternal, typ
	case csindex.KindFramework:
		return csRuntime, typ
	}
	return csUnknown, ""
}

// csCollectionVerbs are methods every list, set or DTO collection has.
var csCollectionVerbs = map[string]bool{"Add": true, "AddRange": true, "Remove": true, "RemoveAll": true, "Clear": true, "Contains": true, "Find": true, "Insert": true}

// csClients accumulates the external clients of a repo.
type csClients struct {
	byType map[string]*csClientAcc
}

type csClientAcc struct {
	c       model.ExternalClient
	methods map[string]bool
	usings  map[string]int // namespace -> files that import it
	files   map[string]bool
}

func (cs *csClients) add(typ string, ci csindex.Call, ev model.Evidence) {
	if cs.byType == nil {
		cs.byType = map[string]*csClientAcc{}
	}
	a := cs.byType[typ]
	if a == nil {
		a = &csClientAcc{c: model.ExternalClient{Type: typ}, methods: map[string]bool{}, usings: map[string]int{}, files: map[string]bool{}}
		cs.byType[typ] = a
	}
	a.c.Calls++
	a.methods[ci.Name] = true
	if len(a.c.Evidence) < 5 {
		a.c.Evidence = append(a.c.Evidence, ev)
	}
	if !a.files[ci.Path] {
		a.files[ci.Path] = true
		for _, u := range ci.Usings {
			a.usings[u]++
		}
	}
}

// result resolves where each client type comes from: the namespace every
// file using it imports (when exactly one package namespace is common to all
// of them), and the declared dependency whose name prefixes it.
func (cs *csClients) result(deps []model.Dependency) []model.ExternalClient {
	var out []model.ExternalClient
	for _, a := range cs.byType {
		c := a.c
		// «result.Add(x)» on a DTO, a single stray call: not a client of a
		// data service.
		onlyCollection := true
		for m := range a.methods {
			if !csCollectionVerbs[m] {
				onlyCollection = false
			}
		}
		if onlyCollection || c.Calls < 2 {
			continue
		}
		for m := range a.methods {
			c.Methods = append(c.Methods, m)
		}
		sort.Strings(c.Methods)
		var common []string
		for ns, n := range a.usings {
			if n == len(a.files) && !strings.HasPrefix(ns, "Microsoft.") {
				common = append(common, ns)
			}
		}
		if len(common) == 1 {
			c.Namespace = common[0]
			best := ""
			for _, d := range deps {
				if (c.Namespace == d.Name || strings.HasPrefix(c.Namespace, d.Name+".")) && len(d.Name) > len(best) {
					best = d.Name
				}
			}
			c.Package = best
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Calls != out[j].Calls {
			return out[i].Calls > out[j].Calls
		}
		return out[i].Type < out[j].Type
	})
	return out
}
