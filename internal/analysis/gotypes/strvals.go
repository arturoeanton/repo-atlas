package gotypes

import (
	"go/ast"
	"go/token"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// String values the code gives to constants, struct fields, locals and the
// results of functions. An HTTP call written «s.apiURL + "/preapproval"»
// goes to the host the code assigns to apiURL («apiURL:
// "https://api.mercadopago.com"»): that assignment is what Strings reads.

// strVal is a string literal, or where to look one up: a constant or local
// (ident, in function key), a field of an own type, an environment variable.
// suffix is what the code appends to it («base + "/api"»).
type strVal struct {
	lit    string
	ident  string
	dir    string
	key    string // function the ident is a local of
	typ    string // own type of a field reference «cfg.BaseURL»
	field  string
	env    string // os.Getenv("NAME"), getEnv("NAME", "default")
	suffix string
}

// Value is a string the code gives to an expression. Env is set when it is
// read from an environment variable: Lit is then the default the code
// falls back to ("" when it has none).
type Value struct {
	Lit string
	Env string
	// Suffix is what the code appends to a value read from the environment.
	Suffix string
}

type strIndex struct {
	consts map[string]map[string]string   // dir -> const/var -> literal
	fields map[string]map[string][]strVal // own type -> field -> values assigned
	locals map[string]map[string][]strVal // path|func|recv -> local -> values assigned
	rets   map[string][]strVal            // dir|recv|func -> values returned
	params map[string][]string            // dir|recv|func -> parameter names
	args   map[string][][]strVal          // dir|recv|func -> per parameter, the values calls pass
	fnKey  map[string]string              // path|func|recv -> dir|recv|func
	// pkgVals are the package variables whose value is not a literal:
	// «var Topic = getTopic()», «var addr = os.Getenv("ADDR")».
	pkgVals  map[string]map[string]strVal // dir -> var -> value
	pkgCalls map[string]map[string]string // dir -> var -> function of the package it is the result of
}

func strLit(e ast.Expr) (string, bool) {
	if b, ok := e.(*ast.BasicLit); ok && b.Kind == token.STRING {
		if s, err := strconv.Unquote(b.Value); err == nil {
			return s, true
		}
	}
	return "", false
}

var envCallRe = regexp.MustCompile(`(?i)env|^GetString$|^MustGet`)
var envNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.]{2,80}$`)

// valCtx is where an expression is written.
type valCtx struct {
	dir, key string
	own      map[string]string // local -> own type
	vars     map[string]string // package var -> own type
}

// valOf reads what an expression says about a string: a literal, a name to
// look up, a field of a value of this repo, an environment lookup, or one of
// those with something appended (a + "/x", fmt.Sprintf("%s/x", a)).
func valOf(e ast.Expr, c valCtx) (strVal, bool) {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return valOf(x.X, c)
	case *ast.BasicLit:
		if s, ok := strLit(x); ok {
			return strVal{lit: s}, true
		}
	case *ast.Ident:
		if x.Name != "nil" && x.Name != "_" {
			return strVal{ident: x.Name, dir: c.dir, key: c.key}, true
		}
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			t := c.own[id.Name]
			if t == "" {
				t = c.vars[id.Name]
			}
			if t != "" {
				return strVal{typ: t, field: x.Sel.Name}, true
			}
		}
	case *ast.BinaryExpr:
		if x.Op == token.ADD {
			if v, ok := valOf(x.X, c); ok {
				if s, ok := strLit(x.Y); ok {
					v.suffix += s
				} else {
					v.suffix += "{}"
				}
				return v, true
			}
		}
	case *ast.CallExpr:
		name := ""
		switch f := x.Fun.(type) {
		case *ast.Ident:
			name = f.Name
		case *ast.SelectorExpr:
			name = f.Sel.Name
		}
		if len(x.Args) == 0 {
			return strVal{}, false
		}
		first, isLit := strLit(x.Args[0])
		switch {
		case name == "Sprintf" && isLit && strings.HasPrefix(first, "%s") && len(x.Args) >= 2:
			if v, ok := valOf(x.Args[1], c); ok {
				v.suffix += sprintfRest.ReplaceAllString(first[2:], "{}")
				return v, true
			}
		case name == "TrimRight" || name == "TrimSuffix" || name == "TrimSpace":
			return valOf(x.Args[0], c)
		case isLit && envCallRe.MatchString(name) && envNameRe.MatchString(first):
			v := strVal{env: first}
			if len(x.Args) >= 2 {
				v.lit, _ = strLit(x.Args[1])
			}
			return v, true
		}
	}
	return strVal{}, false
}

func callName(c *ast.CallExpr) string {
	switch f := c.Fun.(type) {
	case *ast.Ident:
		return f.Name
	case *ast.SelectorExpr:
		return f.Sel.Name
	}
	return ""
}

var sprintfRest = regexp.MustCompile(`%[-+# 0-9.]*[a-zA-Z]`)

func retKey(dir, recv, fn string) string { return dir + "|" + recv + "|" + fn }

func (g *Index) buildStrings(files []parsedFile) {
	x := &g.str
	x.pkgVals, x.pkgCalls = map[string]map[string]strVal{}, map[string]map[string]string{}
	x.consts, x.fields = map[string]map[string]string{}, map[string]map[string][]strVal{}
	x.locals, x.rets = map[string]map[string][]strVal{}, map[string][]strVal{}
	x.params, x.args, x.fnKey = map[string][]string{}, map[string][][]strVal{}, map[string]string{}
	addField := func(typ, field string, v strVal) {
		if x.fields[typ] == nil {
			x.fields[typ] = map[string][]strVal{}
		}
		x.fields[typ][field] = append(x.fields[typ][field], v)
	}
	// What each function returns first: «cfg, err := config.Load()» makes
	// cfg a *Config.
	retType := map[string]string{}
	for _, pf := range files {
		dir := path.Dir(pf.path)
		for _, decl := range pf.f.Decls {
			if d, ok := decl.(*ast.FuncDecl); ok && d.Type.Results != nil && len(d.Type.Results.List) > 0 {
				recv := ""
				if d.Recv != nil && len(d.Recv.List) > 0 {
					recv = baseType(d.Recv.List[0].Type)
				}
				if t := baseType(d.Type.Results.List[0].Type); t != "" && g.typeDir[t] != "" {
					retType[retKey(dir, recv, d.Name.Name)] = t
				}
			}
		}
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
							} else if c, ok := s.Values[i].(*ast.CallExpr); ok {
								if fn, ok := c.Fun.(*ast.Ident); ok && len(c.Args) == 0 {
									if x.pkgCalls[dir] == nil {
										x.pkgCalls[dir] = map[string]string{}
									}
									x.pkgCalls[dir][n.Name] = fn.Name
								} else if v, ok := valOf(c, valCtx{dir: dir}); ok && v.env != "" {
									if x.pkgVals[dir] == nil {
										x.pkgVals[dir] = map[string]strVal{}
									}
									x.pkgVals[dir][n.Name] = v
								}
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
				own := map[string]string{}
				for k, v := range g.locals[key] {
					own[k] = v
				}
				callee := func(e ast.Expr) string {
					c, ok := e.(*ast.CallExpr)
					if !ok {
						return ""
					}
					switch f := c.Fun.(type) {
					case *ast.Ident:
						return retKey(dir, "", f.Name)
					case *ast.SelectorExpr:
						if id, ok := f.X.(*ast.Ident); ok {
							if t := own[id.Name]; t != "" && g.typeDir[t] != "" {
								return retKey(g.typeDir[t], t, f.Sel.Name)
							}
							if imp := g.ext.imports[pf.path][id.Name]; imp != "" {
								if od := g.ext.ownDir(imp); od != "" {
									return retKey(od, "", f.Sel.Name)
								}
							}
						}
					}
					return ""
				}
				// callees are the functions a call may run: the one it names,
				// or the implementations of the interface method it calls
				// («s.publisher.Publish(…)»).
				callees := func(c *ast.CallExpr) []string {
					if k := callee(c); k != "" && len(g.ifaces[strings.Split(k, "|")[1]]) == 0 {
						return []string{k}
					}
					sel, ok := c.Fun.(*ast.SelectorExpr)
					if !ok {
						return nil
					}
					var chain []string
					e := sel.X
					for {
						if s2, ok := e.(*ast.SelectorExpr); ok {
							chain = append([]string{s2.Sel.Name}, chain...)
							e = s2.X
							continue
						}
						break
					}
					id, ok := e.(*ast.Ident)
					if !ok {
						return nil
					}
					t := own[id.Name]
					for _, f := range chain {
						if t == "" {
							return nil
						}
						t = g.structs[t][f]
					}
					if t == "" {
						return nil
					}
					if ms, ok := g.ifaces[t]; ok {
						var out []string
						for _, im := range g.implementers(t, ms) {
							if g.methods[im][sel.Sel.Name] && len(out) < 4 {
								out = append(out, retKey(g.typeDir[im], im, sel.Sel.Name))
							}
						}
						return out
					}
					if g.typeDir[t] != "" {
						return []string{retKey(g.typeDir[t], t, sel.Sel.Name)}
					}
					return nil
				}
				ast.Inspect(d.Body, func(n ast.Node) bool {
					if a, ok := n.(*ast.AssignStmt); ok && len(a.Rhs) == 1 && len(a.Lhs) >= 1 {
						if id, ok := a.Lhs[0].(*ast.Ident); ok && own[id.Name] == "" {
							if t := retType[callee(a.Rhs[0])]; t != "" {
								own[id.Name] = t
							}
						}
					}
					return true
				})
				loc := map[string][]strVal{}
				ctx := valCtx{dir: dir, key: key, own: own, vars: g.vars[dir]}
				rk := retKey(dir, recv, d.Name.Name)
				x.fnKey[key] = rk
				var names []string
				for _, f := range d.Type.Params.List {
					if len(f.Names) == 0 {
						names = append(names, "_")
					}
					for _, n := range f.Names {
						names = append(names, n.Name)
					}
				}
				x.params[rk] = names
				ast.Inspect(d.Body, func(n ast.Node) bool {
					switch s := n.(type) {
					case *ast.CallExpr: // f(a, b): what each parameter receives
						if len(s.Args) == 0 || len(s.Args) > 12 {
							break
						}
						// mustMapEnv(&svc.shippingAddr, "SHIPPING_ADDR"): the
						// function fills the pointed field from the environment.
						if name := callName(s); len(s.Args) >= 2 && envCallRe.MatchString(name) {
							env, def, target := "", "", ast.Expr(nil)
							for _, a := range s.Args {
								if u, ok := a.(*ast.UnaryExpr); ok && u.Op == token.AND {
									target = u.X
								} else if lit, ok := strLit(a); ok {
									if env == "" && envNameRe.MatchString(lit) {
										env = lit
									} else if def == "" {
										def = lit
									}
								}
							}
							if env != "" && target != nil {
								v := strVal{env: env, lit: def}
								switch t := target.(type) {
								case *ast.Ident:
									loc[t.Name] = append(loc[t.Name], v)
								case *ast.SelectorExpr:
									if id, ok := t.X.(*ast.Ident); ok && own[id.Name] != "" {
										addField(own[id.Name], t.Sel.Name, v)
									}
								}
							}
						}
						for _, target := range callees(s) {
							row := x.args[target]
							for len(row) < len(s.Args) {
								row = append(row, nil)
							}
							for i, a := range s.Args {
								if v, ok := valOf(a, ctx); ok && len(row[i]) < 16 {
									row[i] = append(row[i], v)
								}
							}
							x.args[target] = row
						}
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
								if v, ok := valOf(kv.Value, ctx); ok {
									addField(typ, k.Name, v)
								}
							}
						}
					case *ast.AssignStmt:
						for i, l := range s.Lhs {
							if i >= len(s.Rhs) || len(s.Lhs) != len(s.Rhs) {
								break
							}
							v, ok := valOf(s.Rhs[i], ctx)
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
							if v, ok := valOf(s.Results[0], ctx); ok {
								x.rets[rk] = append(x.rets[rk], v)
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

// resolveVals turns values into what the code says they are: constants are
// looked up, locals and parameters followed to what is assigned or passed
// to them, fields to what the code stores in them.
func (g *Index) resolveVals(vs []strVal, key string, seen map[string]bool) []Value {
	var out []Value
	emit := func(v strVal, rs []Value) {
		for _, r := range rs {
			switch {
			case r.Env != "":
				r.Suffix += v.suffix
				out = append(out, r)
			case r.Lit != "":
				r.Lit += v.suffix
				out = append(out, r)
			}
		}
	}
	for _, v := range vs {
		if len(seen) > 64 || len(out) > 32 {
			break
		}
		switch {
		case v.env != "":
			out = append(out, Value{Lit: v.lit, Env: v.env, Suffix: v.suffix})
		case v.typ != "":
			id := "f:" + v.typ + "." + v.field
			if !seen[id] {
				seen[id] = true
				emit(v, g.resolveVals(g.str.fields[v.typ][v.field], "", seen))
			}
		case v.ident == "":
			out = append(out, Value{Lit: v.lit + v.suffix})
		default:
			if c, ok := g.str.consts[v.dir][v.ident]; ok {
				out = append(out, Value{Lit: c + v.suffix})
				continue
			}
			if pv, ok := g.pkgValue(v.dir, v.ident, seen); ok {
				emit(v, pv)
				continue
			}
			k := v.key
			if k == "" {
				k = key
			}
			id := "l:" + k + "." + v.ident
			if k == "" || seen[id] {
				continue
			}
			seen[id] = true
			emit(v, g.resolveVals(g.str.locals[k][v.ident], k, seen))
			// a parameter: what the calls of the function pass to it
			rk := g.str.fnKey[k]
			for i, n := range g.str.params[rk] {
				if n == v.ident && i < len(g.str.args[rk]) {
					emit(v, g.resolveVals(g.str.args[rk][i], "", seen))
				}
			}
		}
	}
	return out
}

// pkgValue is what a package variable holds when it is not a literal: the
// environment variable it is read from, or what the function that
// initializes it returns.
func (g *Index) pkgValue(dir, name string, seen map[string]bool) ([]Value, bool) {
	if v, ok := g.str.pkgVals[dir][name]; ok {
		return g.resolveVals([]strVal{v}, "", seen), true
	}
	if fn, ok := g.str.pkgCalls[dir][name]; ok {
		id := "p:" + dir + "." + name
		if seen[id] {
			return nil, true
		}
		seen[id] = true
		return g.resolveVals(g.str.rets[retKey(dir, "", fn)], "", seen), true
	}
	return nil, false
}

// Strings lists the string literals the code assigns to the expression expr
// («baseURL», «s.apiURL», «c.base()») read in function fn (receiver type
// recv) of file p. Empty when the value comes from outside the code
// (configuration, a parameter no call of this repo fills).
func (g *Index) Strings(p, fn, recv, expr string) []string {
	var out []string
	for _, v := range g.Values(p, fn, recv, expr) {
		if v.Env == "" {
			out = append(out, v.Lit)
		}
	}
	return out
}

// Values is Strings with the values read from the environment too
// («getEnv("OLLAMA_BASE_URL", "https://ollama.com")»): the variable's name
// and the default the code gives it.
func (g *Index) Values(p, fn, recv, expr string) []Value {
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
			return g.resolveVals(g.str.rets[retKey(dir, "", last)], "", map[string]bool{})
		}
		return g.resolveVals([]strVal{{ident: last, dir: dir, key: key}}, key, map[string]bool{})
	}
	// pkg.Const of another package of this repo
	if imp := g.ext.imports[p][parts[0]]; imp != "" && len(parts) == 2 && g.locals[key][parts[0]] == "" {
		if d := g.ext.ownDir(imp); d != "" {
			if call {
				return g.resolveVals(g.str.rets[retKey(d, "", last)], "", map[string]bool{})
			}
			if c, ok := g.str.consts[d][last]; ok {
				return []Value{{Lit: c}}
			}
			if pv, ok := g.pkgValue(d, last, map[string]bool{}); ok {
				return pv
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
		return g.resolveVals(g.str.rets[retKey(g.typeDir[t], t, last)], "", map[string]bool{})
	}
	return g.resolveVals(g.str.fields[t][last], "", map[string]bool{})
}
