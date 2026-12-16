package classes

import (
	"path"
	"regexp"
	"strings"
	"time"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// parseBudget bounds the parse of one file (pathological inputs).
const parseBudget = 2 * time.Second

type tsFile struct {
	b    *builder
	repo string
	path string
	key  string // symbols language key
	lang string
	src  []byte
}

func (f *tsFile) text(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	return string(f.src[n.StartByte():n.EndByte()])
}

func line(n *sitter.Node) int { return int(n.StartPosition().Row) + 1 }

var spaceRe = regexp.MustCompile(`\s+`)

func compact(s string, max int) string {
	s = strings.TrimSpace(spaceRe.ReplaceAllString(s, " "))
	if len(s) > max {
		s = s[:max-1] + "…"
	}
	return s
}

// parseTS adds the types of one file parsed with tree-sitter.
func (b *builder) parseTS(repo, p, key string, src []byte) {
	l, err := symbols.GetLang(key)
	if err != nil || l == nil {
		return
	}
	ps := sitter.NewParser()
	defer ps.Close()
	if ps.SetLanguage(l.TSLanguage()) != nil {
		return
	}
	deadline := time.Now().Add(parseBudget)
	n := len(src)
	tree := ps.ParseWithOptions(func(i int, _ sitter.Point) []byte {
		if i < n {
			return src[i:]
		}
		return []byte{}
	}, nil, &sitter.ParseOptions{ProgressCallback: func(sitter.ParseState) bool { return time.Now().After(deadline) }})
	if tree == nil {
		b.skip(repo, p)
		return
	}
	defer tree.Close()
	f := &tsFile{b: b, repo: repo, path: p, key: key, lang: l.Name, src: src}
	f.walk(tree.RootNode(), 0)
}

func (f *tsFile) walk(n *sitter.Node, depth int) {
	if n == nil || depth > 60 {
		return
	}
	if c := f.decl(n); c != nil {
		f.b.add(c)
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		f.walk(n.NamedChild(i), depth+1)
	}
}

func (f *tsFile) newClass(n *sitter.Node, name, kind string) *Class {
	return &Class{Name: name, Kind: kind, Repo: f.repo, Lang: f.lang, Evidence: model.Evidence{Repo: f.repo, Path: f.path, Line: line(n)}, FieldsKnown: true, pkgDir: path.Dir(f.path)}
}

// modifiers returns the text of the modifier children of a declaration.
func (f *tsFile) modifiers(n *sitter.Node) string {
	var parts []string
	for i := uint(0); i < n.ChildCount(); i++ {
		ch := n.Child(i)
		if ch == nil {
			continue
		}
		switch ch.Kind() {
		case "modifiers", "modifier", "accessibility_modifier", "visibility_modifier", "member_modifier", "inheritance_modifier", "class_modifier", "function_modifier", "property_modifier", "static", "abstract", "readonly", "override_modifier":
			parts = append(parts, f.text(ch))
		}
	}
	return " " + strings.Join(parts, " ") + " "
}

func vis(mods, def string) string {
	switch {
	case strings.Contains(mods, " private ") || strings.Contains(mods, "private "):
		return "-"
	case strings.Contains(mods, "protected"):
		return "#"
	case strings.Contains(mods, "internal"):
		return "~"
	case strings.Contains(mods, "public"):
		return "+"
	}
	return def
}

func pyVis(name string) string {
	switch {
	case strings.HasPrefix(name, "__") && !strings.HasSuffix(name, "__"):
		return "-"
	case strings.HasPrefix(name, "_"):
		return "#"
	}
	return "+"
}

func typeText(f *tsFile, n *sitter.Node) string {
	t := strings.TrimSpace(f.text(n))
	t = strings.TrimPrefix(t, ":")
	return compact(t, 60)
}

// decl recognizes a type declaration node of the file's language.
func (f *tsFile) decl(n *sitter.Node) *Class {
	switch f.key {
	case "java":
		return f.java(n)
	case "csharp":
		return f.csharp(n)
	case "typescript", "tsx", "javascript":
		return f.ts(n)
	case "python":
		return f.python(n)
	case "kotlin":
		return f.kotlin(n)
	}
	return nil
}

// ---- Java ----

func (f *tsFile) java(n *sitter.Node) *Class {
	var c *Class
	name := f.text(n.ChildByFieldName("name"))
	switch n.Kind() {
	case "class_declaration":
		c = f.newClass(n, name, KindClass)
		c.Abstract = strings.Contains(f.modifiers(n), "abstract")
		if s := n.ChildByFieldName("superclass"); s != nil {
			f.typesIn(s, func(t *sitter.Node) {
				c.bases = append(c.bases, base{name: f.text(t), kind: RelExtends, line: line(t)})
			})
		}
		if s := n.ChildByFieldName("interfaces"); s != nil {
			f.typesIn(s, func(t *sitter.Node) {
				c.bases = append(c.bases, base{name: f.text(t), kind: RelImplements, line: line(t)})
			})
		}
	case "interface_declaration":
		c = f.newClass(n, name, KindInterface)
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if ch := n.NamedChild(i); ch != nil && ch.Kind() == "extends_interfaces" {
				f.typesIn(ch, func(t *sitter.Node) {
					c.bases = append(c.bases, base{name: f.text(t), kind: RelExtends, line: line(t)})
				})
			}
		}
	case "enum_declaration":
		c = f.newClass(n, name, KindEnum)
		if s := n.ChildByFieldName("interfaces"); s != nil {
			f.typesIn(s, func(t *sitter.Node) {
				c.bases = append(c.bases, base{name: f.text(t), kind: RelImplements, line: line(t)})
			})
		}
	case "record_declaration":
		c = f.newClass(n, name, KindRecord)
		if ps := n.ChildByFieldName("parameters"); ps != nil {
			for i := uint(0); i < ps.NamedChildCount(); i++ {
				p := ps.NamedChild(i)
				if p == nil || p.Kind() != "formal_parameter" {
					continue
				}
				f.field(c, f.text(p.ChildByFieldName("name")), p.ChildByFieldName("type"), "+", line(p), false)
			}
		}
		if s := n.ChildByFieldName("interfaces"); s != nil {
			f.typesIn(s, func(t *sitter.Node) {
				c.bases = append(c.bases, base{name: f.text(t), kind: RelImplements, line: line(t)})
			})
		}
	default:
		return nil
	}
	if name == "" {
		return nil
	}
	body := n.ChildByFieldName("body")
	f.javaBody(c, body, c.Kind == KindInterface)
	return c
}

func (f *tsFile) javaBody(c *Class, body *sitter.Node, iface bool) {
	if body == nil {
		return
	}
	def := "~"
	if iface {
		def = "+"
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		m := body.NamedChild(i)
		if m == nil {
			continue
		}
		switch m.Kind() {
		case "enum_constant":
			c.Values = append(c.Values, f.text(m.ChildByFieldName("name")))
		case "enum_body_declarations":
			f.javaBody(c, m, false)
		case "field_declaration", "constant_declaration":
			mods := f.modifiers(m)
			typ := m.ChildByFieldName("type")
			for j := uint(0); j < m.NamedChildCount(); j++ {
				d := m.NamedChild(j)
				if d != nil && d.Kind() == "variable_declarator" {
					f.field(c, f.text(d.ChildByFieldName("name")), typ, vis(mods, def), line(d), strings.Contains(mods, "static"))
				}
			}
		case "method_declaration":
			mods := f.modifiers(m)
			c.Methods = append(c.Methods, Member{
				Name: f.text(m.ChildByFieldName("name")), Type: typeText(f, m.ChildByFieldName("type")), Params: paramsText(f, m.ChildByFieldName("parameters")),
				Visibility: vis(mods, def), Static: strings.Contains(mods, "static"), Abstract: iface && !strings.Contains(mods, "default") || strings.Contains(mods, "abstract"), Line: line(m),
			})
		}
	}
}

func paramsText(f *tsFile, n *sitter.Node) string {
	if n == nil {
		return ""
	}
	t := strings.TrimSpace(f.text(n))
	t = strings.TrimSuffix(strings.TrimPrefix(t, "("), ")")
	return compact(t, 70)
}

// typesIn calls fn for each top-level type node under n (lists of supertypes).
func (f *tsFile) typesIn(n *sitter.Node, fn func(*sitter.Node)) {
	for i := uint(0); i < n.NamedChildCount(); i++ {
		ch := n.NamedChild(i)
		if ch == nil {
			continue
		}
		switch ch.Kind() {
		case "type_list", "interface_type_list", "superclass", "super_interfaces", "extends_interfaces", "base_list", "class_heritage", "extends_clause", "implements_clause", "extends_type_clause":
			f.typesIn(ch, fn)
		case "type_arguments", "type_argument_list", "argument_list", "arguments", "keyword_argument", "comment":
		default:
			fn(ch)
		}
	}
}

// field records a field and the reference its type makes.
func (f *tsFile) field(c *Class, name string, typ *sitter.Node, visibility string, ln int, static bool) {
	if name == "" {
		return
	}
	t := ""
	if typ != nil {
		t = typeText(f, typ)
	}
	c.Fields = append(c.Fields, Member{Name: name, Type: t, Visibility: visibility, Static: static, Line: ln})
	if t != "" && !static {
		c.refs = append(c.refs, fieldRef{field: name, typ: t, line: ln})
	}
}

// ---- C# ----

func (f *tsFile) csharp(n *sitter.Node) *Class {
	var c *Class
	name := f.text(n.ChildByFieldName("name"))
	switch n.Kind() {
	case "class_declaration":
		c = f.newClass(n, name, KindClass)
		c.Abstract = strings.Contains(f.modifiers(n), "abstract")
	case "interface_declaration":
		c = f.newClass(n, name, KindInterface)
	case "struct_declaration":
		c = f.newClass(n, name, KindStruct)
	case "record_declaration", "record_struct_declaration":
		c = f.newClass(n, name, KindRecord)
	case "enum_declaration":
		c = f.newClass(n, name, KindEnum)
	default:
		return nil
	}
	if name == "" {
		return nil
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		ch := n.NamedChild(i)
		if ch == nil {
			continue
		}
		switch ch.Kind() {
		case "base_list":
			// C# does not say which base is the class: decided by the target's kind.
			f.typesIn(ch, func(t *sitter.Node) { c.bases = append(c.bases, base{name: f.text(t), line: line(t)}) })
		case "parameter_list": // record primary constructor
			for j := uint(0); j < ch.NamedChildCount(); j++ {
				p := ch.NamedChild(j)
				if p != nil && p.Kind() == "parameter" {
					f.field(c, f.text(p.ChildByFieldName("name")), p.ChildByFieldName("type"), "+", line(p), false)
				}
			}
		}
	}
	body := n.ChildByFieldName("body")
	if body == nil {
		return c
	}
	def := "-"
	if c.Kind == KindInterface {
		def = "+"
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		m := body.NamedChild(i)
		if m == nil {
			continue
		}
		mods := f.modifiers(m)
		switch m.Kind() {
		case "enum_member_declaration":
			c.Values = append(c.Values, f.text(m.ChildByFieldName("name")))
		case "field_declaration":
			for j := uint(0); j < m.NamedChildCount(); j++ {
				vd := m.NamedChild(j)
				if vd == nil || vd.Kind() != "variable_declaration" {
					continue
				}
				typ := vd.ChildByFieldName("type")
				for k := uint(0); k < vd.NamedChildCount(); k++ {
					d := vd.NamedChild(k)
					if d != nil && d.Kind() == "variable_declarator" {
						nm := d.ChildByFieldName("name")
						if nm == nil && d.NamedChildCount() > 0 {
							nm = d.NamedChild(0)
						}
						f.field(c, f.text(nm), typ, vis(mods, def), line(d), strings.Contains(mods, "static") || strings.Contains(mods, "const"))
					}
				}
			}
		case "property_declaration":
			f.field(c, f.text(m.ChildByFieldName("name")), m.ChildByFieldName("type"), vis(mods, def), line(m), strings.Contains(mods, "static"))
		case "method_declaration":
			ret := m.ChildByFieldName("returns")
			if ret == nil {
				ret = m.ChildByFieldName("type")
			}
			c.Methods = append(c.Methods, Member{
				Name: f.text(m.ChildByFieldName("name")), Type: typeText(f, ret), Params: paramsText(f, m.ChildByFieldName("parameters")),
				Visibility: vis(mods, def), Static: strings.Contains(mods, "static"), Abstract: c.Kind == KindInterface || strings.Contains(mods, "abstract"), Line: line(m),
			})
		}
	}
	return c
}

// ---- TypeScript / JavaScript ----

func (f *tsFile) ts(n *sitter.Node) *Class {
	var c *Class
	name := f.text(n.ChildByFieldName("name"))
	switch n.Kind() {
	case "class_declaration", "abstract_class_declaration":
		c = f.newClass(n, name, KindClass)
		c.Abstract = n.Kind() == "abstract_class_declaration"
		if f.key == "javascript" {
			c.FieldsKnown = true
		}
	case "interface_declaration":
		c = f.newClass(n, name, KindInterface)
	case "enum_declaration":
		c = f.newClass(n, name, KindEnum)
	default:
		return nil
	}
	if name == "" {
		return nil
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		ch := n.NamedChild(i)
		if ch == nil {
			continue
		}
		switch ch.Kind() {
		case "class_heritage":
			for j := uint(0); j < ch.NamedChildCount(); j++ {
				cl := ch.NamedChild(j)
				if cl == nil {
					continue
				}
				switch cl.Kind() {
				case "extends_clause":
					if v := cl.ChildByFieldName("value"); v != nil {
						c.bases = append(c.bases, base{name: f.text(v), kind: RelExtends, line: line(v)})
					}
				case "implements_clause":
					f.typesIn(cl, func(t *sitter.Node) {
						c.bases = append(c.bases, base{name: f.text(t), kind: RelImplements, line: line(t)})
					})
				default: // JavaScript: class A extends B → (class_heritage (identifier))
					c.bases = append(c.bases, base{name: f.text(cl), kind: RelExtends, line: line(cl)})
				}
			}
		case "extends_type_clause":
			f.typesIn(ch, func(t *sitter.Node) {
				c.bases = append(c.bases, base{name: f.text(t), kind: RelExtends, line: line(t)})
			})
		}
	}
	body := n.ChildByFieldName("body")
	if body == nil {
		return c
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		m := body.NamedChild(i)
		if m == nil {
			continue
		}
		mods := f.modifiers(m)
		switch m.Kind() {
		case "property_identifier": // enum member
			c.Values = append(c.Values, f.text(m))
		case "enum_assignment":
			c.Values = append(c.Values, f.text(m.ChildByFieldName("name")))
		case "public_field_definition", "property_signature", "field_definition":
			nm := m.ChildByFieldName("name")
			if nm == nil {
				nm = m.ChildByFieldName("property")
			}
			name := f.text(nm)
			v := vis(mods, "+")
			if strings.HasPrefix(name, "#") {
				v = "-"
			}
			f.field(c, name, m.ChildByFieldName("type"), v, line(m), strings.Contains(mods, "static"))
		case "method_definition", "method_signature", "abstract_method_signature":
			name := f.text(m.ChildByFieldName("name"))
			if name == "constructor" {
				f.ctorParams(c, m)
				continue
			}
			v := vis(mods, "+")
			if strings.HasPrefix(name, "#") {
				v = "-"
			}
			c.Methods = append(c.Methods, Member{
				Name: name, Type: typeText(f, m.ChildByFieldName("return_type")), Params: paramsText(f, m.ChildByFieldName("parameters")),
				Visibility: v, Static: strings.Contains(mods, "static"), Abstract: m.Kind() != "method_definition", Line: line(m),
			})
		}
	}
	return c
}

// ctorParams reads the fields a constructor declares: TypeScript parameter
// properties (constructor(private repo: Repo)) and JavaScript this.x = ….
func (f *tsFile) ctorParams(c *Class, m *sitter.Node) {
	params := map[string]*sitter.Node{}
	if ps := m.ChildByFieldName("parameters"); ps != nil {
		for i := uint(0); i < ps.NamedChildCount(); i++ {
			p := ps.NamedChild(i)
			if p == nil || (p.Kind() != "required_parameter" && p.Kind() != "optional_parameter") {
				continue
			}
			pat := f.text(p.ChildByFieldName("pattern"))
			params[pat] = p.ChildByFieldName("type")
			if mods := f.modifiers(p); strings.TrimSpace(mods) != "" {
				f.field(c, pat, p.ChildByFieldName("type"), vis(mods, "+"), line(p), false)
			}
		}
	}
	body := m.ChildByFieldName("body")
	if body == nil {
		return
	}
	seen := map[string]bool{}
	for _, fl := range c.Fields {
		seen[fl.Name] = true
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		st := body.NamedChild(i)
		if st == nil || st.Kind() != "expression_statement" || st.NamedChildCount() == 0 {
			continue
		}
		as := st.NamedChild(0)
		if as == nil || as.Kind() != "assignment_expression" {
			continue
		}
		left := as.ChildByFieldName("left")
		if left == nil || left.Kind() != "member_expression" || f.text(left.ChildByFieldName("object")) != "this" {
			continue
		}
		name := f.text(left.ChildByFieldName("property"))
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		f.field(c, name, params[f.text(as.ChildByFieldName("right"))], "+", line(as), false)
	}
}

// ---- Python ----

func (f *tsFile) python(n *sitter.Node) *Class {
	if n.Kind() != "class_definition" {
		return nil
	}
	name := f.text(n.ChildByFieldName("name"))
	if name == "" {
		return nil
	}
	c := f.newClass(n, name, KindClass)
	if sc := n.ChildByFieldName("superclasses"); sc != nil {
		f.typesIn(sc, func(t *sitter.Node) {
			b := f.text(t)
			if b == "object" || t.Kind() == "keyword_argument" {
				return
			}
			if strings.HasSuffix(b, "Enum") || b == "IntEnum" || b == "StrEnum" {
				c.Kind = KindEnum
			}
			if b == "ABC" || b == "abc.ABC" || b == "Protocol" || b == "typing.Protocol" {
				c.Abstract = true
				if strings.HasSuffix(b, "Protocol") {
					c.Kind = KindInterface
				}
				return
			}
			c.bases = append(c.bases, base{name: b, kind: RelExtends, line: line(t)})
		})
	}
	body := n.ChildByFieldName("body")
	if body == nil {
		return c
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		st := body.NamedChild(i)
		if st == nil {
			continue
		}
		fn := st
		if st.Kind() == "decorated_definition" {
			fn = st.ChildByFieldName("definition")
			if fn == nil {
				continue
			}
		}
		switch fn.Kind() {
		case "expression_statement":
			if fn.NamedChildCount() == 0 {
				continue
			}
			as := fn.NamedChild(0)
			if as == nil || as.Kind() != "assignment" {
				continue
			}
			left := as.ChildByFieldName("left")
			if left == nil || left.Kind() != "identifier" {
				continue
			}
			nm := f.text(left)
			if c.Kind == KindEnum {
				c.Values = append(c.Values, nm)
				continue
			}
			typ := as.ChildByFieldName("type")
			// A class attribute without annotation is a constant or an ORM
			// field (models.CharField(…), db.Column(…), db.relationship('X')).
			if r := as.ChildByFieldName("right"); typ == nil && r != nil && r.Kind() == "call" {
				f.ormField(c, nm, r, line(as))
				continue
			}
			f.field(c, nm, typ, pyVis(nm), line(as), false)
		case "function_definition":
			nm := f.text(fn.ChildByFieldName("name"))
			if nm == "__init__" {
				f.pyInit(c, fn)
				continue
			}
			if strings.HasPrefix(nm, "__") && strings.HasSuffix(nm, "__") {
				continue
			}
			deco := ""
			if st.Kind() == "decorated_definition" {
				deco = f.text(st)
			}
			params := paramsText(f, fn.ChildByFieldName("parameters"))
			params = strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(params, "self, "), "self"), "cls, ")
			if params == "cls" {
				params = ""
			}
			c.Methods = append(c.Methods, Member{
				Name: nm, Type: typeText(f, fn.ChildByFieldName("return_type")), Params: params, Visibility: pyVis(nm),
				Static: strings.Contains(deco, "@staticmethod") || strings.Contains(deco, "@classmethod"), Abstract: strings.Contains(deco, "abstractmethod"), Line: line(fn),
			})
		}
	}
	return c
}

// pyInit reads self.x = … in __init__; the type comes from the annotation,
// or from the annotated parameter assigned.
func (f *tsFile) pyInit(c *Class, fn *sitter.Node) {
	params := map[string]*sitter.Node{}
	if ps := fn.ChildByFieldName("parameters"); ps != nil {
		for i := uint(0); i < ps.NamedChildCount(); i++ {
			p := ps.NamedChild(i)
			if p == nil {
				continue
			}
			if p.Kind() == "typed_parameter" || p.Kind() == "typed_default_parameter" {
				nm := p.ChildByFieldName("name")
				if nm == nil && p.NamedChildCount() > 0 {
					nm = p.NamedChild(0)
				}
				params[f.text(nm)] = p.ChildByFieldName("type")
			}
		}
	}
	body := fn.ChildByFieldName("body")
	if body == nil {
		return
	}
	seen := map[string]bool{}
	for _, x := range c.Fields {
		seen[x.Name] = true
	}
	var visit func(n *sitter.Node, depth int)
	visit = func(n *sitter.Node, depth int) {
		if n == nil || depth > 6 {
			return
		}
		if n.Kind() == "assignment" {
			left := n.ChildByFieldName("left")
			if left != nil && left.Kind() == "attribute" && f.text(left.ChildByFieldName("object")) == "self" {
				nm := f.text(left.ChildByFieldName("attribute"))
				if nm != "" && !seen[nm] {
					seen[nm] = true
					typ := n.ChildByFieldName("type")
					if typ == nil {
						if r := n.ChildByFieldName("right"); r != nil {
							if r.Kind() == "identifier" {
								typ = params[f.text(r)]
							} else if r.Kind() == "call" {
								typ = r.ChildByFieldName("function")
							}
						}
					}
					f.field(c, nm, typ, pyVis(nm), line(n), false)
				}
			}
			return
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			visit(n.NamedChild(i), depth+1)
		}
	}
	visit(body, 0)
}

// ---- Kotlin ----

func (f *tsFile) kotlin(n *sitter.Node) *Class {
	var c *Class
	switch n.Kind() {
	case "class_declaration", "object_declaration":
	default:
		return nil
	}
	name := f.text(n.ChildByFieldName("name"))
	if name == "" {
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if ch := n.NamedChild(i); ch != nil && (ch.Kind() == "type_identifier" || ch.Kind() == "identifier") {
				name = f.text(ch)
				break
			}
		}
	}
	if name == "" {
		return nil
	}
	head := f.text(n)
	if i := strings.Index(head, "{"); i >= 0 {
		head = head[:i]
	}
	switch {
	case n.Kind() == "object_declaration":
		c = f.newClass(n, name, KindObject)
	case regexp.MustCompile(`\binterface\b`).MatchString(head):
		c = f.newClass(n, name, KindInterface)
	case regexp.MustCompile(`\benum\s+class\b`).MatchString(head):
		c = f.newClass(n, name, KindEnum)
	case regexp.MustCompile(`\bdata\s+class\b`).MatchString(head):
		c = f.newClass(n, name, KindRecord)
	default:
		c = f.newClass(n, name, KindClass)
		c.Abstract = strings.Contains(head, "abstract ")
	}
	var walk func(x *sitter.Node, depth int)
	walk = func(x *sitter.Node, depth int) {
		if x == nil || depth > 4 {
			return
		}
		for i := uint(0); i < x.NamedChildCount(); i++ {
			ch := x.NamedChild(i)
			if ch == nil {
				continue
			}
			switch ch.Kind() {
			case "class_parameter":
				if t := f.text(ch); strings.Contains(t, "val ") || strings.Contains(t, "var ") {
					f.field(c, f.firstKind(ch, "identifier", "simple_identifier"), f.childKind(ch, "user_type", "nullable_type"), vis(f.modifiers(ch), "+"), line(ch), false)
				}
			case "delegation_specifier":
				if inv := f.childKind(ch, "constructor_invocation"); inv != nil {
					c.bases = append(c.bases, base{name: f.text(f.childKind(inv, "user_type")), kind: RelExtends, line: line(ch)})
				} else if t := f.childKind(ch, "user_type"); t != nil {
					c.bases = append(c.bases, base{name: f.text(t), kind: RelImplements, line: line(ch)})
				}
			case "property_declaration":
				if vd := f.childKind(ch, "variable_declaration"); vd != nil {
					f.field(c, f.firstKind(vd, "identifier", "simple_identifier"), f.childKind(vd, "user_type", "nullable_type"), vis(f.modifiers(ch), "+"), line(ch), false)
				}
			case "function_declaration":
				nm := f.text(ch.ChildByFieldName("name"))
				if nm == "" {
					nm = f.firstKind(ch, "identifier", "simple_identifier")
				}
				c.Methods = append(c.Methods, Member{Name: nm, Params: paramsText(f, f.childKind(ch, "function_value_parameters")), Type: typeText(f, f.childKind(ch, "user_type", "nullable_type")), Visibility: vis(f.modifiers(ch), "+"), Abstract: c.Kind == KindInterface, Line: line(ch)})
			case "enum_entry":
				c.Values = append(c.Values, f.firstKind(ch, "identifier", "simple_identifier"))
			case "class_declaration", "object_declaration":
				// nested types are visited by the main walk
			default:
				walk(ch, depth+1)
			}
		}
	}
	walk(n, 0)
	return c
}

func (f *tsFile) childKind(n *sitter.Node, kinds ...string) *sitter.Node {
	if n == nil {
		return nil
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		ch := n.NamedChild(i)
		if ch == nil {
			continue
		}
		for _, k := range kinds {
			if ch.Kind() == k {
				return ch
			}
		}
	}
	return nil
}

func (f *tsFile) firstKind(n *sitter.Node, kinds ...string) string {
	return f.text(f.childKind(n, kinds...))
}

// pyRelFuncs are the ORM calls whose first argument names the related model.
var pyRelFuncs = map[string]string{
	"relationship": "", "ForeignKey": "", "OneToOneField": "", "ManyToManyField": "*", "ReferenceField": "", "ListField": "*",
	"RelatedField": "", "EmbeddedDocumentField": "", "ForeignKeyField": "", "ManyToManyFieldDescriptor": "*",
}

// ormField records a Python ORM attribute: its type is the call
// (db.Column(db.Integer), models.CharField(max_length=80)) and, for
// relation calls, the model named by the first argument is referenced.
func (f *tsFile) ormField(c *Class, name string, call *sitter.Node, ln int) {
	fn := f.text(call.ChildByFieldName("function"))
	short := fn
	if i := strings.LastIndex(short, "."); i >= 0 {
		short = short[i+1:]
	}
	args := call.ChildByFieldName("arguments")
	mult, rel := pyRelFuncs[short]
	typ := short
	if (short == "Column" || short == "mapped_column") && args != nil {
		// db.Column('user_id', db.Integer(), …) → Integer; db.String(80) → String(80).
		for i := uint(0); i < args.NamedChildCount(); i++ {
			a := args.NamedChild(i)
			if a.Kind() == "call" || a.Kind() == "attribute" || a.Kind() == "identifier" {
				t := f.text(a)
				if j := strings.LastIndex(strings.SplitN(t, "(", 2)[0], "."); j >= 0 {
					t = t[j+1:]
				}
				typ = strings.TrimSuffix(t, "()")
				break
			}
		}
	}
	c.Fields = append(c.Fields, Member{Name: name, Type: compact(typ, 40), Visibility: pyVis(name), Line: ln})
	if !rel || args == nil || args.NamedChildCount() == 0 {
		return
	}
	a := args.NamedChild(0)
	target := ""
	switch a.Kind() {
	case "identifier", "attribute":
		target = f.text(a)
	case "string":
		target = strings.Trim(f.text(a), `"'`)
		if strings.Contains(target, ".") && !strings.Contains(target, " ") { // 'app.Model' (Django) / 'user.id' (a column, not a model)
			if short == "ForeignKey" && f.key == "python" && strings.ToLower(target) == target {
				return
			}
			target = target[strings.LastIndex(target, ".")+1:]
		}
	}
	if target == "" || target == "self" {
		if target == "self" {
			target = c.Name
		} else {
			return
		}
	}
	c.Fields[len(c.Fields)-1].Type = compact(short+" → "+target, 40)
	c.refs = append(c.refs, fieldRef{field: name, typ: target + map[string]string{"*": "[]"}[mult], line: ln})
}
