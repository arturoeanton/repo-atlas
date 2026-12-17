package gotypes

import (
	"go/ast"
	"go/token"
	"path"
	"strconv"
	"strings"
)

// String values the code gives to constants, struct fields, locals and the
// results of functions. An HTTP call written «s.apiURL + "/preapproval"»
// goes to the host the code assigns to apiURL («apiURL:
// "https://api.mercadopago.com"»): that assignment is what Strings reads.

// strVal is a string literal or the name of a constant to look up.
type strVal struct {
	lit   string
	ident string
	dir   string
}

type strIndex struct {
	consts map[string]map[string]string   // dir -> const/var -> literal
	fields map[string]map[string][]strVal // own type -> field -> values assigned
	locals map[string]map[string][]strVal // path|func|recv -> local -> values assigned
	rets   map[string][]strVal            // dir|recv|func -> values returned
}

func strLit(e ast.Expr) (string, bool) {
	if b, ok := e.(*ast.BasicLit); ok && b.Kind == token.STRING {
		if s, err := strconv.Unquote(b.Value); err == nil {
			return s, true
		}
	}
	return "", false
}

func valOf(e ast.Expr, dir string) (strVal, bool) {
	if s, ok := strLit(e); ok {
		return strVal{lit: s}, true
	}
	if id, ok := e.(*ast.Ident); ok && id.Name != "nil" && id.Name != "_" {
		return strVal{ident: id.Name, dir: dir}, true
	}
	return strVal{}, false
}

func retKey(dir, recv, fn string) string { return dir + "|" + recv + "|" + fn }

func (g *Index) buildStrings(files []parsedFile) {
	x := &g.str
	x.consts, x.fields = map[string]map[string]string{}, map[string]map[string][]strVal{}
	x.locals, x.rets = map[string]map[string][]strVal{}, map[string][]strVal{}
	addField := func(typ, field string, v strVal) {
		if x.fields[typ] == nil {
			x.fields[typ] = map[string][]strVal{}
		}
		x.fields[typ][field] = append(x.fields[typ][field], v)
	}
	for _, pf := range files {
		dir := path.Dir(pf.path)
		for _, decl := range pf.f.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				for _, sp := range d.Specs {
					s, ok := sp.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for i, n := range s.Names {
						if i < len(s.Values) {
							if v, ok := strLit(s.Values[i]); ok {
								if x.consts[dir] == nil {
									x.consts[dir] = map[string]string{}
								}
								x.consts[dir][n.Name] = v
							}
						}
					}
				}
			case *ast.FuncDecl:
				if d.Body == nil {
					continue
				}
				recv := ""
				if d.Recv != nil && len(d.Recv.List) > 0 {
					recv = baseType(d.Recv.List[0].Type)
				}
				key := localKey(pf.path, d.Name.Name, recv)
				own := g.locals[key]
				loc := map[string][]strVal{}
				ast.Inspect(d.Body, func(n ast.Node) bool {
					switch s := n.(type) {
					case *ast.CompositeLit: // T{field: "…"}
						typ := baseType(s.Type)
						if typ == "" {
							return true
						}
						for _, el := range s.Elts {
							kv, ok := el.(*ast.KeyValueExpr)
							if !ok {
								continue
							}
							if k, ok := kv.Key.(*ast.Ident); ok {
								if v, ok := valOf(kv.Value, dir); ok {
									addField(typ, k.Name, v)
								}
							}
						}
					case *ast.AssignStmt:
						for i, l := range s.Lhs {
							if i >= len(s.Rhs) || len(s.Lhs) != len(s.Rhs) {
								break
							}
							v, ok := valOf(s.Rhs[i], dir)
							if !ok {
								continue
							}
							switch t := l.(type) {
							case *ast.Ident:
								loc[t.Name] = append(loc[t.Name], v)
							case *ast.SelectorExpr: // x.field = "…"
								if id, ok := t.X.(*ast.Ident); ok && own[id.Name] != "" {
									addField(own[id.Name], t.Sel.Name, v)
								}
							}
						}
					case *ast.ReturnStmt:
						if len(s.Results) > 0 {
							if v, ok := valOf(s.Results[0], dir); ok {
								x.rets[retKey(dir, recv, d.Name.Name)] = append(x.rets[retKey(dir, recv, d.Name.Name)], v)
							}
						}
					}
					return true
				})
				if len(loc) > 0 {
					x.locals[key] = loc
				}
			}
		}
	}
}

// resolveVals turns values into literals: constants are looked up, locals of
// the same function are followed once.
func (g *Index) resolveVals(vs []strVal, key string, seen map[string]bool) []string {
	var out []string
	for _, v := range vs {
		if v.ident == "" {
			out = append(out, v.lit)
			continue
		}
		if c, ok := g.str.consts[v.dir][v.ident]; ok {
			out = append(out, c)
			continue
		}
		if key != "" && !seen[v.ident] {
			seen[v.ident] = true
			out = append(out, g.resolveVals(g.str.locals[key][v.ident], key, seen)...)
		}
	}
	return out
}

// Strings lists the string literals the code assigns to the expression expr
// («baseURL», «s.apiURL», «c.base()») read in function fn (receiver type
// recv) of file p. Empty when the value comes from outside the code
// (configuration, a parameter).
func (g *Index) Strings(p, fn, recv, expr string) []string {
	if g == nil {
		return nil
	}
	expr = strings.TrimSpace(expr)
	call := strings.HasSuffix(expr, "()")
	expr = strings.TrimSuffix(expr, "()")
	if expr == "" || strings.ContainsAny(expr, "()[]{} +") {
		return nil
	}
	dir := path.Dir(p)
	key := localKey(p, fn, recv)
	parts := strings.Split(expr, ".")
	last := parts[len(parts)-1]
	if len(parts) == 1 {
		if call {
			return g.resolveVals(g.str.rets[retKey(dir, "", last)], "", nil)
		}
		if vs := g.resolveVals(g.str.locals[key][last], key, map[string]bool{last: true}); len(vs) > 0 {
			return vs
		}
		if c, ok := g.str.consts[dir][last]; ok {
			return []string{c}
		}
		return nil
	}
	// pkg.Const of another package of this repo
	if imp := g.ext.imports[p][parts[0]]; imp != "" && len(parts) == 2 && g.locals[key][parts[0]] == "" {
		if d := g.ext.ownDir(imp); d != "" {
			if call {
				return g.resolveVals(g.str.rets[retKey(d, "", last)], "", nil)
			}
			if c, ok := g.str.consts[d][last]; ok {
				return []string{c}
			}
		}
		return nil
	}
	t := g.locals[key][parts[0]]
	if t == "" {
		t = g.vars[dir][parts[0]]
	}
	for _, f := range parts[1 : len(parts)-1] {
		if t == "" {
			return nil
		}
		t = g.structs[t][f]
	}
	if t == "" {
		return nil
	}
	if call {
		return g.resolveVals(g.str.rets[retKey(g.typeDir[t], t, last)], "", nil)
	}
	return g.resolveVals(g.str.fields[t][last], "", nil)
}
