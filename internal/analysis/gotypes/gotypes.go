// Package gotypes is a per-repo index of Go declarations parsed with
// go/parser (parsing only, nothing is built or executed). It resolves the
// receiver of a call or a handler expression ("h.svc.Do", "s.projects.Create")
// to the types that implement the method. Detection uses it for handler
// expressions; flows use it for dispatch.
package gotypes

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// Index holds struct fields, interface method sets, method receivers,
// package-level variables and the declared/inferred types of each function's
// parameters and locals.
type Index struct {
	structs  map[string]map[string]string // type -> field -> type
	ifaces   map[string][]string          // interface -> methods
	methods  map[string]map[string]bool   // type -> methods
	typeDir  map[string]string            // type -> package dir
	vars     map[string]map[string]string // dir -> package var -> type
	locals   map[string]map[string]string // path|func|recv -> name -> type
	dirNames map[string][]string          // package dir base -> dirs
	msigs    map[string]map[string]string // type -> method -> signature
	isigs    map[string]map[string]string // interface -> method -> signature
	ext      extIndex                     // types of imported packages (ext.go)
	str      strIndex                     // string values the code assigns (strvals.go)
	// Two packages may declare a struct and an interface under one name
	// (services.AuthService, ports.AuthService): where each lives, and
	// how each field names its type, tell them apart.
	ifaceDir  map[string]string   // interface -> package dir
	structDir map[string]string   // type with methods or fields -> package dir
	fieldRef  map[string]fieldRef // owner.field -> how the field names its type
}

// fieldRef is how a struct field names its type: «*services.AuthService» is
// a pointer, qualified by «services», written in the owner's directory.
type fieldRef struct {
	ptr  bool
	qual string
	dir  string
}

func refOf(e ast.Expr, dir string) fieldRef {
	r := fieldRef{dir: dir}
	for {
		switch t := e.(type) {
		case *ast.StarExpr:
			r.ptr, e = true, t.X
			continue
		case *ast.IndexExpr:
			e = t.X
			continue
		case *ast.SelectorExpr:
			if id, ok := t.X.(*ast.Ident); ok {
				r.qual = id.Name
			}
		}
		return r
	}
}

// concrete says whether a field whose type name is both an interface and a
// struct of the repo means the struct: a pointer is to the struct (nobody
// points to an interface), and otherwise the package it is taken from
// decides. When the code does not tell, it is not the struct.
func (g *Index) concrete(t string, r fieldRef) bool {
	if r.ptr {
		return true
	}
	sd, id := g.structDir[t], g.ifaceDir[t]
	if sd == "" || sd == id {
		return false
	}
	if r.qual == "" {
		return r.dir == sd
	}
	return path.Base(sd) == r.qual && path.Base(id) != r.qual
}

// signature renders a method's parameter and result types without package
// qualifiers («(Context,string,TenantStatus)(error)»): what decides whether
// a type's method satisfies an interface's.
func signature(ft *ast.FuncType) string {
	list := func(fl *ast.FieldList) string {
		if fl == nil {
			return "()"
		}
		var b strings.Builder
		b.WriteByte('(')
		first := true
		for _, f := range fl.List {
			n := max(len(f.Names), 1)
			for i := 0; i < n; i++ {
				if !first {
					b.WriteByte(',')
				}
				first = false
				b.WriteString(typeString(f.Type))
			}
		}
		b.WriteByte(')')
		return b.String()
	}
	if ft == nil {
		return ""
	}
	return list(ft.Params) + list(ft.Results)
}

func typeString(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.SelectorExpr:
		return t.Sel.Name
	case *ast.StarExpr:
		return "*" + typeString(t.X)
	case *ast.ArrayType:
		if t.Len == nil {
			return "[]" + typeString(t.Elt)
		}
		return "[n]" + typeString(t.Elt)
	case *ast.MapType:
		return "map[" + typeString(t.Key) + "]" + typeString(t.Value)
	case *ast.Ellipsis:
		return "..." + typeString(t.Elt)
	case *ast.ChanType:
		return "chan " + typeString(t.Value)
	case *ast.FuncType:
		return "func" + signature(t)
	case *ast.InterfaceType:
		return "interface{}"
	case *ast.StructType:
		return "struct{}"
	case *ast.IndexExpr:
		return typeString(t.X) + "[" + typeString(t.Index) + "]"
	case *ast.IndexListExpr:
		parts := make([]string, len(t.Indices))
		for i, x := range t.Indices {
			parts[i] = typeString(x)
		}
		return typeString(t.X) + "[" + strings.Join(parts, ",") + "]"
	case *ast.ParenExpr:
		return typeString(t.X)
	}
	return "?"
}

// BaseType is the named type of a type expression (*pkg.T[X] → T).
func BaseType(e ast.Expr) string { return baseType(e) }

func baseType(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return baseType(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.SelectorExpr:
		return t.Sel.Name
	case *ast.IndexExpr: // generics: Repo[T]
		return baseType(t.X)
	}
	return ""
}

// exprType infers the type of an initializer: &T{}, T{}, NewT(...), pkg.NewT(...).
func exprType(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.UnaryExpr:
		return exprType(t.X)
	case *ast.CompositeLit:
		return baseType(t.Type)
	case *ast.CallExpr:
		n := baseType(t.Fun)
		if id, ok := t.Fun.(*ast.Ident); ok && id.Name == "new" && len(t.Args) == 1 {
			return baseType(t.Args[0]) // new(T)
		}
		if strings.HasPrefix(n, "New") && len(n) > 3 {
			return n[3:]
		}
	}
	return ""
}

func localKey(p, fn, recv string) string { return p + "|" + fn + "|" + recv }

// Build indexes the Go files of a repo (tests excluded).
func Build(src map[string][]byte) *Index {
	g := &Index{
		structs: map[string]map[string]string{}, ifaces: map[string][]string{}, methods: map[string]map[string]bool{},
		typeDir: map[string]string{}, vars: map[string]map[string]string{}, locals: map[string]map[string]string{}, dirNames: map[string][]string{},
		msigs: map[string]map[string]string{}, isigs: map[string]map[string]string{},
		ifaceDir: map[string]string{}, structDir: map[string]string{}, fieldRef: map[string]fieldRef{},
	}
	paths := make([]string, 0, len(src))
	for p := range src {
		if strings.HasSuffix(p, ".go") && !symbols.IsTestPath(p) {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	seenDir := map[string]bool{}
	var parsed []parsedFile
	defer func() { g.buildExt(parsed); g.buildStrings(parsed) }()
	for _, p := range paths {
		fset := token.NewFileSet()
		f, _ := parser.ParseFile(fset, p, src[p], parser.SkipObjectResolution)
		if f == nil {
			continue
		}
		parsed = append(parsed, parsedFile{p, f})
		dir := path.Dir(p)
		if !seenDir[dir] {
			seenDir[dir] = true
			g.dirNames[path.Base(dir)] = append(g.dirNames[path.Base(dir)], dir)
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				for _, sp := range d.Specs {
					switch s := sp.(type) {
					case *ast.TypeSpec:
						g.typeDir[s.Name.Name] = dir
						switch t := s.Type.(type) {
						case *ast.StructType:
							fields := map[string]string{}
							for _, fl := range t.Fields.List {
								bt := baseType(fl.Type)
								for _, n := range fl.Names {
									fields[n.Name] = bt
									g.fieldRef[s.Name.Name+"."+n.Name] = refOf(fl.Type, dir)
								}
								if len(fl.Names) == 0 && bt != "" { // embedded
									fields[bt] = bt
								}
							}
							g.structs[s.Name.Name] = fields
							g.structDir[s.Name.Name] = dir
						case *ast.InterfaceType:
							var ms []string
							sigs := map[string]string{}
							for _, m := range t.Methods.List {
								for _, n := range m.Names {
									ms = append(ms, n.Name)
									if ft, ok := m.Type.(*ast.FuncType); ok {
										sigs[n.Name] = signature(ft)
									}
								}
							}
							g.ifaces[s.Name.Name] = ms
							g.ifaceDir[s.Name.Name] = dir
							if s.TypeParams == nil { // Repo[T]: T is not compared textually
								g.isigs[s.Name.Name] = sigs
							}
						}
					case *ast.ValueSpec:
						if d.Tok != token.VAR {
							continue
						}
						for i, n := range s.Names {
							t := baseType(s.Type)
							if t == "" && i < len(s.Values) {
								t = exprType(s.Values[i])
							}
							if t != "" {
								if g.vars[dir] == nil {
									g.vars[dir] = map[string]string{}
								}
								g.vars[dir][n.Name] = t
							}
						}
					}
				}
			case *ast.FuncDecl:
				recv := ""
				loc := map[string]string{}
				if d.Recv != nil && len(d.Recv.List) > 0 {
					recv = baseType(d.Recv.List[0].Type)
					for _, n := range d.Recv.List[0].Names {
						loc[n.Name] = recv
					}
					if g.methods[recv] == nil {
						g.methods[recv] = map[string]bool{}
					}
					g.methods[recv][d.Name.Name] = true
					if g.msigs[recv] == nil {
						g.msigs[recv] = map[string]string{}
					}
					g.msigs[recv][d.Name.Name] = signature(d.Type)
				}
				if d.Type.Params != nil {
					for _, fl := range d.Type.Params.List {
						for _, n := range fl.Names {
							loc[n.Name] = baseType(fl.Type)
						}
					}
				}
				if d.Body != nil {
					ast.Inspect(d.Body, func(n ast.Node) bool {
						switch x := n.(type) {
						case *ast.AssignStmt:
							for i, l := range x.Lhs {
								if id, ok := l.(*ast.Ident); ok && i < len(x.Rhs) && len(x.Lhs) == len(x.Rhs) {
									if t := exprType(x.Rhs[i]); t != "" {
										loc[id.Name] = t
									}
								}
							}
						case *ast.ValueSpec:
							for i, id := range x.Names {
								if t := baseType(x.Type); t != "" {
									loc[id.Name] = t
								} else if i < len(x.Values) {
									if t := exprType(x.Values[i]); t != "" {
										loc[id.Name] = t
									}
								}
							}
						case *ast.FuncLit:
							if x.Type.Params != nil {
								for _, fl := range x.Type.Params.List {
									for _, n := range fl.Names {
										loc[n.Name] = baseType(fl.Type)
									}
								}
							}
						}
						return true
					})
				}
				g.locals[localKey(p, d.Name.Name, recv)] = loc
			}
		}
	}
	return g
}

// TypeOf is the declared or inferred type of a name inside a function (a
// parameter, a local, a package variable), "" when the code does not say.
func (g *Index) TypeOf(p, fn, recv, name string) string {
	if g == nil {
		return ""
	}
	if t := g.locals[localKey(p, fn, recv)][name]; t != "" {
		return t
	}
	return g.vars[path.Dir(p)][name]
}

// Target is a dispatch target: the type that owns the method and how sure
// the resolution is ("alta", "media" with one implementation of an
// interface, "baja" with several).
type Target struct {
	Type  string
	Iface string // the interface called, when dispatched
	Conf  string
}

// Resolve returns the candidate receiver types of a Go call or method value
// "a.b.M" written in function fn (receiver type recv) of file p.
func (g *Index) Resolve(p, fn, recv, callee string) []Target {
	if g == nil || strings.ContainsAny(callee, "()[]") {
		return nil
	}
	parts := strings.Split(callee, ".")
	if len(parts) < 2 {
		return nil
	}
	method := parts[len(parts)-1]
	dir := path.Dir(p)
	t := g.locals[localKey(p, fn, recv)][parts[0]]
	if t == "" {
		t = g.vars[dir][parts[0]]
	}
	if t == "" {
		// pkg.Var.M() — a package-level variable of another package.
		if len(parts) >= 3 {
			for _, d := range g.dirNames[parts[0]] {
				if vt := g.vars[d][parts[1]]; vt != "" {
					t, parts = vt, parts[1:]
					break
				}
			}
		}
	}
	if t == "" {
		return nil
	}
	var last *fieldRef
	for _, field := range parts[1 : len(parts)-1] {
		ft := g.structs[t][field]
		if ft == "" {
			return nil
		}
		if r, ok := g.fieldRef[t+"."+field]; ok {
			last = &r
		} else {
			last = nil
		}
		t = ft
	}
	if _, both := g.ifaces[t]; both && last != nil && g.methods[t][method] && g.concrete(t, *last) {
		return []Target{{Type: t, Conf: "alta"}}
	}
	if ms, ok := g.ifaces[t]; ok {
		impls := g.implementers(t, ms)
		var out []Target
		conf := "media"
		if len(impls) > 1 {
			conf = "baja"
		}
		for _, im := range impls {
			if g.methods[im][method] {
				out = append(out, Target{Type: im, Iface: t, Conf: conf})
			}
		}
		return out
	}
	if g.methods[t][method] {
		return []Target{{Type: t, Conf: "alta"}}
	}
	// Embedded struct promoting the method.
	for f, ft := range g.structs[t] {
		if f == ft && g.methods[ft][method] {
			return []Target{{Type: ft, Conf: "alta"}}
		}
	}
	return nil
}

// implementers lists the struct types whose method set covers an interface
// (by method name), excluding mocks and fakes.
func (g *Index) implementers(iface string, ms []string) []string {
	if len(ms) == 0 {
		return nil
	}
	var out []string
	for t, have := range g.methods {
		if t == iface {
			continue
		}
		if _, isIface := g.ifaces[t]; isIface {
			continue
		}
		l := strings.ToLower(t)
		if strings.Contains(l, "mock") || strings.Contains(l, "fake") || strings.Contains(l, "stub") {
			continue
		}
		// A type implements the interface when it has every method with the
		// same signature (Go's rule). Names alone made AppointmentRepo an
		// «implementation» of a TenantStatusStore because both have an
		// UpdateStatus method, with different parameters.
		ok := true
		for _, m := range ms {
			if !have[m] {
				ok = false
				break
			}
			if want, got := g.isigs[iface][m], g.msigs[t][m]; want != "" && got != "" && want != got {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out
}
