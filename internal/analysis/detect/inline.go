package detect

import (
	"fmt"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// BindInlineHandlers gives a function to the entries whose handler is an
// inline closure (C# minimal APIs «app.MapGet("/x", async (Svc s) => …)»,
// Express «app.get('/x', (req, res) => …)», Go «e.GET("/x", func(c) …)»).
// The extractor records, for each call inside such a closure, the Pos of the
// registration call (Scope); here those calls get a synthetic function that
// spans them, and the entry points at it, so flows walk the handler's body
// like any other. Entries that already have a handler are left alone.
func BindInlineHandlers(facts *model.Facts, entries []model.Entry) []model.Entry {
	// registration call (path, line) -> its Pos, when calls are scoped to it
	scoped := map[int]bool{}
	for _, c := range facts.Calls {
		if c.Scope != 0 {
			scoped[c.Scope] = true
		}
	}
	type at struct {
		path string
		line int
	}
	regs := map[at][]int{}
	for _, c := range facts.Calls {
		if scoped[c.Pos] {
			regs[at{c.Path, c.Line}] = append(regs[at{c.Path, c.Line}], c.Pos)
		}
	}
	lang := map[string]string{}
	for _, f := range facts.Functions {
		lang[f.Path] = f.Lang
	}
	for i, e := range entries {
		if e.HandlerFunc != "" || e.Evidence.Path == "" {
			continue
		}
		pos := regs[at{e.Evidence.Path, e.Evidence.Line}]
		if len(pos) != 1 {
			continue // none, or two registrations on one line: ambiguous
		}
		start, end := e.Evidence.Line, e.Evidence.Line
		var idx []int
		for j, c := range facts.Calls {
			if c.Path == e.Evidence.Path && c.Scope == pos[0] {
				idx = append(idx, j)
				end = max(end, c.Line)
			}
		}
		if len(idx) == 0 {
			continue
		}
		f := model.Function{
			Name: "lambda", Path: e.Evidence.Path, Lang: lang[e.Evidence.Path],
			Start: start, End: end, Complexity: 1,
		}
		f.ID = fmt.Sprintf("%s#lambda:%d:%d", f.Path, f.Start, pos[0])
		facts.Functions = append(facts.Functions, f)
		for _, j := range idx {
			facts.Calls[j].Func = f.ID
		}
		// Handler stays empty: flow IDs and titles come from the route
		// («get-healthz»), not from a generic «lambda».
		entries[i].HandlerFunc = f.ID
	}
	return entries
}
