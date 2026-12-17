package gotypes

import (
	"go/ast"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Types of imported packages. The index knows, for every struct field,
// package variable, parameter and local, the import path of its type when
// the code names one («rdb *redis.Client», «coll := db.Collection("x")»,
// «client := s3.New(…)»). That is what tells a Redis call from a method of
// the repo's own code: the type the code declares, not the variable's name.
//
// Nothing is built or downloaded: only the import path matters, so the
// packages themselves are never read. A value returned by a function of
// package P, or by a method of a value of P, is taken as a value of P (an
// SDK's client, its transactions, its collections).

// Ext is a type of an imported package. Type is "" when only the package is
// known (the result of a call into it).
type Ext struct {
	Pkg  string // import path
	Type string
}

type parsedFile struct {
	path string
	f    *ast.File
}

type extIndex struct {
	imports map[string]map[string]string // file -> name in the file -> import path
	fields  map[string]map[string]Ext    // own type -> field -> ext type
	vars    map[string]map[string]Ext    // dir -> package var -> ext type
	locals  map[string]map[string]Ext    // path|func|recv -> name -> ext type
	funcs   map[string]map[string]Ext    // dir -> function -> ext type of its first result
	meths   map[string]map[string]Ext    // own type -> method -> ext type of its first result
	dirs    []string                     // package dirs of the repo
	isDir   map[string]bool
	modules map[string]string // module path -> the folder it is rooted at
}

var (
	majorRe  = regexp.MustCompile(`^v\d+$`)
	gopkgVer = regexp.MustCompile(`\.v\d+$`)
)

// importNames are the names an import path may have in a file with no alias:
// the package name is usually the last path element, without the major
// version («…/go-redis/v9» → redis) and the go- / -go decorations.
func importNames(p string) []string {
	parts := strings.Split(p, "/")
	last := parts[len(parts)-1]
	if majorRe.MatchString(last) && len(parts) > 1 {
		last = parts[len(parts)-2]
	}
	last = gopkgVer.ReplaceAllString(last, "")
	names := []string{last}
	for _, t := range []string{strings.TrimPrefix(last, "go-"), strings.TrimSuffix(last, "-go"), strings.TrimSuffix(last, ".go"), strings.TrimPrefix(last, "go")} {
		if t != "" && t != last {
			names = append(names, t)
		}
	}
	for i, n := range names {
		names[i] = strings.ReplaceAll(n, "-", "_")
	}
	return names
}

func fileImports(f *ast.File) map[string]string {
	out := map[string]string{}
	for _, im := range f.Imports {
		p, err := strconv.Unquote(im.Path.Value)
		if err != nil || p == "" {
			continue
		}
		if im.Name != nil {
			if im.Name.Name != "_" && im.Name.Name != "." {
				out[im.Name.Name] = p
			}
			continue
		}
		for _, n := range importNames(p) {
			if _, taken := out[n]; !taken {
				out[n] = p
			}
		}
	}
	return out
}

// typeExt is the imported type a type expression names (*redis.Client).
func typeExt(e ast.Expr, imports map[string]string) (Ext, bool) {
	switch t := e.(type) {
	case *ast.StarExpr:
		return typeExt(t.X, imports)
	case *ast.IndexExpr:
		return typeExt(t.X, imports)
	case *ast.SelectorExpr:
		if id, ok := t.X.(*ast.Ident); ok {
			if p, ok := imports[id.Name]; ok {
				return Ext{Pkg: p, Type: t.Sel.Name}, true
			}
		}
	}
	return Ext{}, false
}

// ownDir is the repo directory an import path refers to ("" when the import
// is not a package of this repo).
func (x *extIndex) ownDir(imp string) string {
	best := ""
	for _, d := range x.dirs {
		if d != "." && (imp == d || strings.HasSuffix(imp, "/"+d)) && len(d) > len(best) {
			best = d
		}
	}
	if best != "" {
		return best
	}
	// A module that lives in a folder of the repo: «poc/settings» is
	// go_service/settings when the module «poc» is rooted at go_service.
	for mod, root := range x.modules {
		if rest, ok := strings.CutPrefix(imp, mod+"/"); ok {
			if d := path.Join(root, rest); x.isDir[d] {
				return d
			}
		}
	}
	return ""
}

// findModules infers where the repo's Go modules are rooted from its own
// imports: a module path is a prefix that, put in place of one folder, turns
// at least two different imports into package folders of the repo. go.mod is
// not among the sources; the imports say the same.
func (x *extIndex) findModules() {
	x.isDir, x.modules = map[string]bool{}, map[string]string{}
	for _, d := range x.dirs {
		x.isDir[d] = true
	}
	imps := map[string]bool{}
	for _, m := range x.imports {
		for _, imp := range m {
			if strings.Contains(imp, "/") {
				imps[imp] = true
			}
		}
	}
	type pair struct{ mod, root string }
	votes := map[pair]map[string]bool{}
	for imp := range imps {
		is := strings.Split(imp, "/")
		for _, d := range x.dirs {
			if d == "." {
				continue
			}
			ds := strings.Split(d, "/")
			n := 0
			for n < len(is)-1 && n < len(ds) && is[len(is)-1-n] == ds[len(ds)-1-n] {
				n++
			}
			if n == 0 || n == len(ds) && n == len(is) {
				continue
			}
			pr := pair{strings.Join(is[:len(is)-n], "/"), strings.Join(ds[:len(ds)-n], "/")}
			if votes[pr] == nil {
				votes[pr] = map[string]bool{}
			}
			votes[pr][strings.Join(is[len(is)-n:], "/")] = true
		}
	}
	best := map[string]int{}
	for pr, v := range votes {
		if len(v) < 2 || pr.root == "" {
			continue // a single coincidence of names, or the plain suffix rule
		}
		if cur, ok := x.modules[pr.mod]; len(v) > best[pr.mod] || len(v) == best[pr.mod] && ok && pr.root < cur {
			best[pr.mod], x.modules[pr.mod] = len(v), pr.root
		}
	}
}

func (g *Index) buildExt(files []parsedFile) {
	x := &g.ext
	x.imports, x.fields, x.vars = map[string]map[string]string{}, map[string]map[string]Ext{}, map[string]map[string]Ext{}
	x.locals, x.funcs, x.meths = map[string]map[string]Ext{}, map[string]map[string]Ext{}, map[string]map[string]Ext{}
	seen := map[string]bool{}
	for _, pf := range files {
		x.imports[pf.path] = fileImports(pf.f)
		if d := path.Dir(pf.path); !seen[d] {
			seen[d] = true
			x.dirs = append(x.dirs, d)
		}
	}
	x.findModules()
	put := func(m map[string]map[string]Ext, k, name string, e Ext) {
		if m[k] == nil {
			m[k] = map[string]Ext{}
		}
		m[k][name] = e
	}
	// Declared types: fields, package variables, results.
	for _, pf := range files {
		imports, dir := x.imports[pf.path], path.Dir(pf.path)
		for _, decl := range pf.f.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				for _, sp := range d.Specs {
					switch s := sp.(type) {
					case *ast.TypeSpec:
						st, ok := s.Type.(*ast.StructType)
						if !ok {
							continue
						}
						for _, fl := range st.Fields.List {
							e, ok := typeExt(fl.Type, imports)
							if !ok {
								continue
							}
							for _, n := range fl.Names {
								put(x.fields, s.Name.Name, n.Name, e)
							}
							if len(fl.Names) == 0 { // embedded: *redis.Client
								put(x.fields, s.Name.Name, e.Type, e)
							}
						}
					case *ast.ValueSpec:
						for _, n := range s.Names {
							if e, ok := typeExt(s.Type, imports); ok {
								put(x.vars, dir, n.Name, e)
							}
						}
					}
				}
			case *ast.FuncDecl:
				if d.Type.Results == nil || len(d.Type.Results.List) == 0 {
					continue
				}
				e, ok := typeExt(d.Type.Results.List[0].Type, imports)
				if !ok {
					continue
				}
				if d.Recv != nil && len(d.Recv.List) > 0 {
					put(x.meths, baseType(d.Recv.List[0].Type), d.Name.Name, e)
				} else {
					put(x.funcs, dir, d.Name.Name, e)
				}
			}
		}
	}
	// Initializers: package variables, then the locals of each function.
	for _, pf := range files {
		imports, dir := x.imports[pf.path], path.Dir(pf.path)
		for _, decl := range pf.f.Decls {
			switch d := decl.(type) {
			case *ast.GenDecl:
				for _, sp := range d.Specs {
					s, ok := sp.(*ast.ValueSpec)
					if !ok || s.Type != nil {
						continue
					}
					for i, n := range s.Names {
						if i < len(s.Values) {
							if e, ok := g.exprExt(s.Values[i], pf.path, imports, nil); ok {
								put(x.vars, dir, n.Name, e)
							}
						}
					}
				}
			case *ast.FuncDecl:
				recv := ""
				loc := map[string]Ext{}
				own := map[string]string{} // names with a type of this repo
				if d.Recv != nil && len(d.Recv.List) > 0 {
					recv = baseType(d.Recv.List[0].Type)
				}
				for n, t := range g.locals[localKey(pf.path, d.Name.Name, recv)] {
					own[n] = t
				}
				params := func(ft *ast.FuncType) {
					if ft.Params == nil {
						return
					}
					for _, fl := range ft.Params.List {
						if e, ok := typeExt(fl.Type, imports); ok {
							for _, n := range fl.Names {
								loc[n.Name] = e
							}
						}
					}
				}
				params(d.Type)
				if d.Body != nil {
					ast.Inspect(d.Body, func(n ast.Node) bool {
						switch s := n.(type) {
						case *ast.FuncLit:
							params(s.Type)
						case *ast.AssignStmt:
							for i, l := range s.Lhs {
								id, ok := l.(*ast.Ident)
								if !ok || id.Name == "_" {
									continue
								}
								var rhs ast.Expr
								switch {
								case len(s.Rhs) == len(s.Lhs):
									rhs = s.Rhs[i]
								case len(s.Rhs) == 1 && i == 0: // v, err := f()
									rhs = s.Rhs[0]
								}
								if rhs == nil {
									continue
								}
								if id.Name == "err" || id.Name == "ok" {
									continue
								}
								if e, ok := g.exprExt(rhs, pf.path, imports, loc); ok {
									loc[id.Name] = e
								} else if e, ok := g.ownExt(rhs, pf.path, own); ok {
									loc[id.Name] = e
								}
							}
						case *ast.ValueSpec:
							for i, id := range s.Names {
								if e, ok := typeExt(s.Type, imports); ok {
									loc[id.Name] = e
								} else if i < len(s.Values) {
									if e, ok := g.exprExt(s.Values[i], pf.path, imports, loc); ok {
										loc[id.Name] = e
									}
								}
							}
						}
						return true
					})
				}
				if len(loc) > 0 {
					x.locals[localKey(pf.path, d.Name.Name, recv)] = loc
				}
			}
		}
	}
}

// exprExt is the imported type of an initializer: &pkg.T{…}, pkg.F(…),
// x.M(…) where x is already known to be of an imported package.
func (g *Index) exprExt(e ast.Expr, file string, imports map[string]string, loc map[string]Ext) (Ext, bool) {
	switch t := e.(type) {
	case *ast.ParenExpr:
		return g.exprExt(t.X, file, imports, loc)
	case *ast.UnaryExpr:
		return g.exprExt(t.X, file, imports, loc)
	case *ast.CompositeLit:
		return typeExt(t.Type, imports)
	case *ast.Ident: // c := client
		x, ok := loc[t.Name]
		return x, ok
	case *ast.CallExpr:
		sel, ok := t.Fun.(*ast.SelectorExpr)
		if !ok {
			// f(…) of this package
			if id, ok := t.Fun.(*ast.Ident); ok {
				if r, ok := g.ext.funcs[path.Dir(file)][id.Name]; ok {
					return r, true
				}
			}
			return Ext{}, false
		}
		root := sel.X
		for {
			switch r := root.(type) {
			case *ast.CallExpr:
				root = r.Fun
				continue
			case *ast.SelectorExpr:
				root = r.X
				continue
			case *ast.ParenExpr:
				root = r.X
				continue
			}
			break
		}
		id, ok := root.(*ast.Ident)
		if !ok {
			return Ext{}, false
		}
		if x, ok := loc[id.Name]; ok {
			return Ext{Pkg: x.Pkg}, true // a method of an SDK value returns an SDK value
		}
		p, ok := imports[id.Name]
		if !ok {
			return Ext{}, false
		}
		if d := g.ext.ownDir(p); d != "" {
			// pkg.F(…) of this repo: its declared result
			if direct, ok := sel.X.(*ast.Ident); ok && direct == id {
				if r, ok := g.ext.funcs[d][sel.Sel.Name]; ok {
					return r, true
				}
				if r, ok := g.ext.vars[d][sel.Sel.Name]; ok {
					return Ext{Pkg: r.Pkg}, true
				}
			}
			return Ext{}, false
		}
		return Ext{Pkg: p}, true
	}
	return Ext{}, false
}

// ownExt is the imported type behind a value of this repo: a field read
// («c := s.rdb») or the declared result of one of its methods
// («db := s.store.DB()» where DB() returns *sql.DB).
func (g *Index) ownExt(e ast.Expr, file string, own map[string]string) (Ext, bool) {
	method := ""
	if call, ok := e.(*ast.CallExpr); ok {
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return Ext{}, false
		}
		method, e = sel.Sel.Name, sel.X
	}
	var chain []string
	for {
		switch c := e.(type) {
		case *ast.SelectorExpr:
			chain = append([]string{c.Sel.Name}, chain...)
			e = c.X
			continue
		case *ast.Ident:
			chain = append([]string{c.Name}, chain...)
		default:
			return Ext{}, false
		}
		break
	}
	t := own[chain[0]]
	if t == "" {
		t = g.vars[path.Dir(file)][chain[0]]
	}
	for _, f := range chain[1:] {
		if t == "" {
			return Ext{}, false
		}
		if x, ok := g.ext.fields[t][f]; ok {
			if method != "" {
				return Ext{Pkg: x.Pkg}, true
			}
			return x, true
		}
		t = g.structs[t][f]
	}
	if t == "" || method == "" {
		return Ext{}, false
	}
	r, ok := g.ext.meths[t][method]
	return r, ok
}

// Import is the import path a name stands for in a file («redis» →
// github.com/redis/go-redis/v9), or "".
func (g *Index) Import(file, name string) string {
	if g == nil {
		return ""
	}
	return g.ext.imports[file][name]
}

// ExtType resolves the receiver of the call «a.b.M» (or the chain
// «a.b.X(…).M») written in function fn (receiver type recv) of file p to the
// imported package its type comes from. ok is false when the receiver is of
// a type of this repo, a package name, or unknown.
func (g *Index) ExtType(p, fn, recv, callee string) (Ext, bool) {
	if g == nil {
		return Ext{}, false
	}
	chained := false
	if i := strings.IndexAny(callee, "([{"); i >= 0 {
		callee, chained = callee[:i], true
	}
	parts := strings.Split(callee, ".")
	if len(parts) < 2 {
		return Ext{}, false
	}
	parts = parts[:len(parts)-1] // the receiver expression
	key := localKey(p, fn, recv)
	dir := path.Dir(p)
	done := func(e Ext, rest []string) (Ext, bool) {
		if len(rest) > 0 || chained {
			e.Type = "" // a field or a result of an SDK value: same package
		}
		return e, true
	}
	root := parts[0]
	if e, ok := g.ext.locals[key][root]; ok {
		return done(e, parts[1:])
	}
	t := g.locals[key][root]
	if t == "" {
		if e, ok := g.ext.vars[dir][root]; ok {
			return done(e, parts[1:])
		}
		t = g.vars[dir][root]
	}
	if t == "" {
		// pkg.Var… of another package of this repo
		imp := g.ext.imports[p][root]
		if imp == "" || len(parts) < 2 {
			return Ext{}, false
		}
		d := g.ext.ownDir(imp)
		if d == "" {
			return Ext{}, false
		}
		if e, ok := g.ext.vars[d][parts[1]]; ok {
			return done(e, parts[2:])
		}
		t = g.vars[d][parts[1]]
		parts = parts[1:]
		if t == "" {
			return Ext{}, false
		}
	}
	for i, f := range parts[1:] {
		if e, ok := g.ext.fields[t][f]; ok {
			return done(e, parts[i+2:])
		}
		// a promoted field of an embedded struct
		next := g.structs[t][f]
		if next == "" {
			for ef, et := range g.structs[t] {
				if ef != et {
					continue
				}
				if e, ok := g.ext.fields[et][f]; ok {
					return done(e, parts[i+2:])
				}
				if n := g.structs[et][f]; n != "" {
					next = n
					break
				}
			}
		}
		if next == "" {
			return Ext{}, false
		}
		t = next
	}
	return Ext{}, false
}

// PackageOf says what package the name pkg stands for in file p when the
// function fn (receiver type recv) writes «pkg.F(…)»: a directory of this
// repo, or an external package (dir ""). ok is false when pkg is not an
// import there, or a local of that name shadows it.
func (g *Index) PackageOf(p, fn, recv, pkg string) (dir string, external, ok bool) {
	if g == nil {
		return "", false, false
	}
	imp := g.ext.imports[p][pkg]
	if imp == "" {
		return "", false, false
	}
	key := localKey(p, fn, recv)
	if g.locals[key][pkg] != "" {
		return "", false, false
	}
	if _, shadow := g.ext.locals[key][pkg]; shadow {
		return "", false, false
	}
	d := g.ext.ownDir(imp)
	return d, d == "", true
}
