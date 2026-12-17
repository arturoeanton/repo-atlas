package detect

import (
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/csindex"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// What the C# compiler knows and a name does not: which handler a message
// handed to a mediator reaches, and which entity a LINQ query is over.

// efOps are the calls that run an Entity Framework query or change a set:
// the ones that reach the database. Where, Include or OrderBy only build it.
var efOps = map[string]string{
	"ToListAsync": "read", "ToList": "read", "ToArrayAsync": "read", "ToArray": "read", "ToDictionaryAsync": "read", "ToDictionary": "read",
	"FirstAsync": "read", "FirstOrDefaultAsync": "read", "First": "read", "FirstOrDefault": "read",
	"SingleAsync": "read", "SingleOrDefaultAsync": "read", "Single": "read", "SingleOrDefault": "read",
	"LastAsync": "read", "LastOrDefaultAsync": "read",
	"AnyAsync": "read", "AllAsync": "read", "Any": "read", "CountAsync": "read", "LongCountAsync": "read", "Count": "read", "LongCount": "read",
	"MaxAsync": "read", "MinAsync": "read", "SumAsync": "read", "AverageAsync": "read", "ContainsAsync": "read",
	"FindAsync": "read", "Find": "read", "LoadAsync": "read", "Load": "read", "AsAsyncEnumerable": "read", "ForEachAsync": "read",
	"Add": "write", "AddAsync": "write", "AddRange": "write", "AddRangeAsync": "write", "Update": "write", "UpdateRange": "write",
	"Remove": "write", "RemoveRange": "write", "Attach": "write",
	"ExecuteDeleteAsync": "write", "ExecuteDelete": "write", "ExecuteUpdateAsync": "write", "ExecuteUpdate": "write",
}

// efAccess records a database access when the call runs a query over an
// entity of the repo: a DbSet<T>, or an IQueryable<T> whose T some DbSet of
// the repo holds (a query kept in a variable or returned by a method).
func (d *detector) efAccess(c model.Call, ci csindex.Call, repoDB string, ev model.Evidence) bool {
	if ci.Elem == "" {
		return false
	}
	set := ""
	for prop, ent := range d.db.dbSets {
		if ent == ci.Elem && (set == "" || prop < set) {
			set = prop
		}
	}
	if set == "" && ci.ElemVia != "DbSet" {
		return false // IQueryable over something that is not a mapped entity
	}
	access := efOps[c.Name]
	if ci.ElemVia != "DbSet" && access == "write" {
		return false // Add/Remove on a query is not a thing: a list
	}
	table := set
	if t, ok := d.db.entities[ci.Elem]; ok {
		table = t
	}
	if table == "" {
		table = ci.Elem
	}
	d.addOut(model.Outbound{Kind: model.OutDB, DB: repoDB, Method: c.Name, Tables: []string{table}, Access: access, FromFunc: c.Func, Resolved: repoDB != "db", Evidence: ev})
	return true
}

// dispatchNames are the methods a dispatcher takes a message with.
var dispatchNames = map[string]bool{
	"Send": true, "SendAsync": true, "Publish": true, "PublishAsync": true, "Dispatch": true, "DispatchAsync": true,
	"Execute": true, "ExecuteAsync": true, "Invoke": true, "InvokeAsync": true, "Query": true, "QueryAsync": true,
	"Ask": true, "Request": true, "RequestAsync": true, "Raise": true, "RaiseAsync": true,
}

// handlerMethods are the methods a handler receives its message in.
var handlerMethods = []string{"Handle", "HandleAsync", "Consume", "ConsumeAsync", "Execute", "ExecuteAsync"}

// csDispatches links «mediator.Send(command)» to the handler declared for
// the command's type: a class that implements a handler interface generic
// over it (IRequestHandler<CancelOrderCommand, bool>). The handler exists in
// the repo and is declared for that type, or there is no link.
func (d *detector) csDispatches() {
	if d.in.CS == nil {
		return
	}
	// message type (as written in the generic argument) -> handler classes
	handlers := map[string][]string{}
	bases := map[string][]string{}
	for _, t := range d.in.CS.Types {
		bases[t.Name] = t.Bases
		for _, g := range t.Generic {
			name, args := splitGeneric(g)
			if len(args) == 0 || !strings.Contains(name, "Handler") && !strings.Contains(name, "Consumer") || t.Kind != "class" {
				continue
			}
			if !containsStr(handlers[args[0]], t.Name) {
				handlers[args[0]] = append(handlers[args[0]], t.Name)
			}
		}
	}
	if len(handlers) == 0 {
		return
	}
	// class -> its handler method (the function id), its own or inherited
	method := func(class string) string {
		for depth := 0; class != "" && depth < 6; depth++ {
			for _, m := range handlerMethods {
				for _, f := range d.byName[strings.ToLower(m)] {
					if f.Class == class && f.Name == m && !f.Test {
						return f.ID
					}
				}
			}
			next := ""
			for _, b := range bases[class] {
				if _, ok := bases[b]; ok && !strings.HasPrefix(b, "I") {
					next = b
					break
				}
			}
			class = next
		}
		return ""
	}
	for _, c := range d.in.Facts.Calls {
		if !strings.HasSuffix(c.Path, ".cs") || !dispatchNames[c.Name] || c.Func == "" {
			continue
		}
		ci, ok := d.in.CS.Lookup(c.Path, c.Line, c.Name)
		if !ok || ci.Arg0 == "" {
			continue
		}
		var to []string
		conf := model.ConfHigh
		add := func(classes []string) {
			sort.Strings(classes)
			for _, cl := range classes {
				if id := method(cl); id != "" && id != c.Func && !containsStr(to, id) {
					to = append(to, id)
				}
			}
		}
		add(append([]string(nil), handlers[ci.Arg0]...))
		// A wrapper («IdentifiedCommand<CancelOrderCommand, bool>»): its
		// handler hands the wrapped command on, typed by a parameter the
		// compiler cannot follow. The command's own handler is the one
		// declared for that argument.
		if _, args := splitGeneric(ci.Arg0); len(args) > 0 {
			n := len(to)
			for _, a := range args {
				add(append([]string(nil), handlers[a]...))
			}
			if len(to) > n && n == 0 {
				conf = model.ConfMedium
			}
		}
		if len(to) == 0 {
			continue
		}
		if ci.RecvKind == csindex.KindRepo {
			conf = model.ConfMedium // the repo's own dispatcher: what it does with the message is its code
		}
		d.out.Dispatches = append(d.out.Dispatches, model.Dispatch{FromFunc: c.Func, Path: c.Path, Line: c.Line, Message: ci.Arg0, Via: ci.Recv, To: to, Confidence: conf})
	}
}

// splitGeneric splits «Name<A,B<C,D>>» into the name and its top-level arguments.
func splitGeneric(s string) (string, []string) {
	i := strings.IndexByte(s, '<')
	if i < 0 || !strings.HasSuffix(s, ">") {
		return s, nil
	}
	var args []string
	depth, start := 0, i+1
	for j := i + 1; j < len(s)-1; j++ {
		switch s[j] {
		case '<':
			depth++
		case '>':
			depth--
		case ',':
			if depth == 0 {
				args = append(args, s[start:j])
				start = j + 1
			}
		}
	}
	return s[:i], append(args, s[start:len(s)-1])
}

func containsStr(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}
