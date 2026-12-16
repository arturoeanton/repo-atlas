package classes

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func goVis(name string) string {
	if r, _ := utf8.DecodeRuneInString(name); unicode.IsUpper(r) {
		return "+"
	}
	return "-"
}

var qualRe = regexp.MustCompile(`\b[A-Za-z_]\w*\.`)

// normSig is a method signature without package qualifiers, to compare a
// method set with an interface declared in another package.
func normSig(ft *ast.FuncType) string {
	var b strings.Builder
	list := func(fl *ast.FieldList) {
		b.WriteByte('(')
		if fl != nil {
			for _, f := range fl.List {
				n := max(1, len(f.Names))
				t := qualRe.ReplaceAllString(types.ExprString(f.Type), "")
				for range n {
					b.WriteString(t)
					b.WriteByte(',')
				}
			}
		}
		b.WriteByte(')')
	}
	list(ft.Params)
	list(ft.Results)
	return b.String()
}

func fieldList(fl *ast.FieldList) string {
	if fl == nil {
		return ""
	}
	var parts []string
	for _, f := range fl.List {
		t := types.ExprString(f.Type)
		if len(f.Names) == 0 {
			parts = append(parts, t)
			continue
		}
		var ns []string
		for _, n := range f.Names {
			ns = append(ns, n.Name)
		}
		parts = append(parts, strings.Join(ns, ", ")+" "+t)
	}
	return strings.Join(parts, ", ")
}

func results(fl *ast.FieldList) string {
	if fl == nil || len(fl.List) == 0 {
		return ""
	}
	s := fieldList(fl)
	if len(fl.List) > 1 || len(fl.List[0].Names) > 0 {
		return "(" + s + ")"
	}
	return s
}

// goModule reads the module path of each go.mod (dir → module).
func goModules(files map[string][]byte) map[string]string {
	out := map[string]string{}
	for p, b := range files {
		if path.Base(p) != "go.mod" {
			continue
		}
		for _, ln := range strings.Split(string(b), "\n") {
			if f := strings.Fields(ln); len(f) >= 2 && f[0] == "module" {
				out[path.Dir(p)] = strings.Trim(f[1], `"`)
				break
			}
		}
	}
	return out
}

// goTypeRef unwraps a field type to the named type it refers to.
func goTypeRef(e ast.Expr) (qual, name string, pointer bool, mult string) {
	for {
		switch t := e.(type) {
		case *ast.StarExpr:
			pointer = true
			e = t.X
		case *ast.ArrayType:
			mult = "*"
			e = t.Elt
		case *ast.MapType:
			mult = "*"
			e = t.Value
		case *ast.Ellipsis:
			mult = "*"
			e = t.Elt
		case *ast.IndexExpr:
			e = t.X
		case *ast.IndexListExpr:
			e = t.X
		case *ast.Ident:
			return "", t.Name, pointer, mult
		case *ast.SelectorExpr:
			if x, ok := t.X.(*ast.Ident); ok {
				return x.Name, t.Sel.Name, pointer, mult
			}
			return "", "", pointer, mult
		default:
			return "", "", pointer, mult
		}
	}
}

// parseGo adds the types of one Go file. Methods are attached later, by
// receiver name, because they may live in another file of the package.
func (b *builder) parseGo(repo, p string, src []byte) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, p, src, parser.SkipObjectResolution)
	if err != nil && f == nil {
		b.skip(repo, p)
		return
	}
	dir := path.Dir(p)
	line := func(pos token.Pos) int { return fset.Position(pos).Line }
	imports := map[string]string{} // local name → import path
	for _, im := range f.Imports {
		ip, _ := strconv.Unquote(im.Path.Value)
		name := path.Base(ip)
		if im.Name != nil {
			name = im.Name.Name
		}
		imports[name] = ip
	}
	ev := func(n int) model.Evidence { return model.Evidence{Repo: repo, Path: p, Line: n} }
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.GenDecl:
			switch d.Tok {
			case token.TYPE:
				for _, s := range d.Specs {
					ts := s.(*ast.TypeSpec)
					c := &Class{Name: ts.Name.Name, Repo: repo, Lang: "Go", Evidence: ev(line(ts.Pos())), FieldsKnown: true, imp: imports, pkgDir: dir, sigs: map[string]string{}}
					switch t := ts.Type.(type) {
					case *ast.StructType:
						c.Kind = KindStruct
						for _, fl := range t.Fields.List {
							q, n, ptr, mult := goTypeRef(fl.Type)
							ref := fieldRef{typ: qualName(q, n), line: line(fl.Pos()), pointer: ptr, mult: mult}
							if len(fl.Names) == 0 {
								ref.embedded = true
								ref.field = n
								c.Fields = append(c.Fields, Member{Name: types.ExprString(fl.Type), Visibility: goVis(n), Line: ref.line, Type: "«embebido»"})
							}
							for _, nm := range fl.Names {
								c.Fields = append(c.Fields, Member{Name: nm.Name, Type: types.ExprString(fl.Type), Visibility: goVis(nm.Name), Line: line(nm.Pos())})
								r := ref
								r.field = nm.Name
								if n != "" {
									c.refs = append(c.refs, r)
								}
							}
							if ref.embedded && n != "" {
								c.refs = append(c.refs, ref)
							}
						}
					case *ast.InterfaceType:
						c.Kind = KindInterface
						for _, m := range t.Methods.List {
							if ft, ok := m.Type.(*ast.FuncType); ok && len(m.Names) > 0 {
								nm := m.Names[0].Name
								c.Methods = append(c.Methods, Member{Name: nm, Params: fieldList(ft.Params), Type: results(ft.Results), Visibility: goVis(nm), Abstract: true, Line: line(m.Pos())})
								c.sigs[nm] = normSig(ft)
								continue
							}
							// Embedded interface (or a type-set term of a constraint).
							if q, n, _, _ := goTypeRef(m.Type); n != "" {
								c.bases = append(c.bases, base{name: qualName(q, n), kind: RelExtends, line: line(m.Pos())})
								c.iface = append(c.iface, qualName(q, n))
							}
						}
					default:
						c.Kind = KindType
						c.Fields = nil
					}
					b.add(c)
				}
			case token.CONST:
				// Typed constant groups are Go's enums (iota continues the type).
				last := ""
				for _, s := range d.Specs {
					vs := s.(*ast.ValueSpec)
					switch {
					case vs.Type != nil:
						if id, ok := vs.Type.(*ast.Ident); ok {
							last = id.Name
						} else {
							last = ""
						}
					case len(vs.Values) > 0:
						last = ""
					}
					if last == "" {
						continue
					}
					for _, n := range vs.Names {
						if n.Name != "_" {
							b.goConsts[repo+":"+dir+":"+last] = append(b.goConsts[repo+":"+dir+":"+last], n.Name)
						}
					}
				}
			}
		case *ast.FuncDecl:
			if d.Recv == nil || len(d.Recv.List) == 0 {
				continue
			}
			_, recv, _, _ := goTypeRef(d.Recv.List[0].Type)
			if recv == "" {
				continue
			}
			nm := d.Name.Name
			b.goMethods[repo+":"+dir+":"+recv] = append(b.goMethods[repo+":"+dir+":"+recv], goMethod{
				m:   Member{Name: nm, Params: fieldList(d.Type.Params), Type: results(d.Type.Results), Visibility: goVis(nm), Line: line(d.Pos())},
				sig: normSig(d.Type),
			})
		}
	}
}

type goMethod struct {
	m   Member
	sig string
}

func qualName(q, n string) string {
	if q == "" {
		return n
	}
	return q + "." + n
}

// finishGo attaches methods and enum values to their types, drops named
// types that are neither enums nor have methods (func types, aliases…), and
// resolves embedded interfaces into full method sets.
func (b *builder) finishGo() {
	for _, c := range b.classes {
		if c.Lang != "Go" {
			continue
		}
		key := c.ID
		for _, gm := range b.goMethods[key] {
			c.Methods = append(c.Methods, gm.m)
			c.sigs[gm.m.Name] = gm.sig
		}
		if vals := b.goConsts[key]; len(vals) >= 2 && c.Kind == KindType {
			c.Kind = KindEnum
			c.Values = vals
		}
		if c.Kind == KindType && len(c.Methods) == 0 {
			c.drop = true
		}
	}
}

// goResolve finds the type a Go reference names: same package when
// unqualified; through the file's imports and the repo's go.mod otherwise.
func (b *builder) goResolve(c *Class, ref string) *Class {
	q, n, ok := strings.Cut(ref, ".")
	if !ok {
		return b.byKey[c.Repo+":"+c.pkgDir+":"+ref]
	}
	ip := c.imp[q]
	if ip == "" {
		return nil
	}
	for modDir, mod := range b.goMods[c.Repo] {
		if ip == mod || strings.HasPrefix(ip, mod+"/") {
			dir := path.Join(modDir, strings.TrimPrefix(strings.TrimPrefix(ip, mod), "/"))
			return b.byKey[c.Repo+":"+dir+":"+n]
		}
	}
	return nil
}

// goMethodSet returns the methods of an interface, embedded ones included.
func (b *builder) goMethodSet(c *Class, seen map[string]bool) map[string]string {
	if seen[c.ID] {
		return nil
	}
	seen[c.ID] = true
	out := map[string]string{}
	for k, v := range c.sigs {
		out[k] = v
	}
	for _, e := range c.iface {
		t := b.goResolve(c, e)
		if t == nil {
			return nil // embeds an external interface (io.Reader…): its methods are unknown
		}
		for k, v := range b.goMethodSet(t, seen) {
			out[k] = v
		}
	}
	return out
}

// goImplements adds «implements» from every Go type whose method set
// contains all the methods of an interface of the same repo (same names and
// signatures, package qualifiers aside). Go has no "implements" keyword: this
// is what the compiler would check, done on the declarations.
func (b *builder) goImplements() {
	byRepo := map[string][]*Class{}
	for _, c := range b.classes {
		if c.Lang == "Go" && !c.drop {
			byRepo[c.Repo] = append(byRepo[c.Repo], c)
		}
	}
	for _, cs := range byRepo {
		type iface struct {
			c  *Class
			ms map[string]string
		}
		var ifs []iface
		for _, c := range cs {
			if c.Kind == KindInterface {
				if ms := b.goMethodSet(c, map[string]bool{}); len(ms) > 0 {
					ifs = append(ifs, iface{c, ms})
				}
			}
		}
		for _, t := range cs {
			if t.Kind == KindInterface || len(t.sigs) == 0 {
				continue
			}
			for _, i := range ifs {
				ok := true
				for nm, sig := range i.ms {
					if t.sigs[nm] != sig {
						ok = false
						break
					}
				}
				if ok {
					b.rel(t, i.c, RelImplements, "", "", t.Evidence)
				}
			}
		}
	}
}
