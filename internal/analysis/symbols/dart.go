package symbols

import (
	"fmt"
	"regexp"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Dart is read by walking the tree instead of with a query: its grammar has
// no node for a call or for a function. A call is a primary followed by
// selector siblings («http», «.get», «(…)»), and a function is a signature
// followed by a function_body sibling.

var dartSignatures = map[string]bool{
	"function_signature": true, "getter_signature": true, "setter_signature": true,
	"constructor_signature": true, "factory_constructor_signature": true,
}

var dartClassKinds = map[string]bool{
	"class_definition": true, "mixin_declaration": true, "extension_declaration": true, "enum_declaration": true,
}

func (e *extractor) runDart(root *sitter.Node) {
	e.dartFuncs(root, 0)
	if e.timedOut {
		return
	}
	// Outer functions first: enclosingFunc picks the innermost by size.
	e.dartWalk(root, 0)
}

func (e *extractor) dartTick(steps *int) bool {
	*steps++
	if e.expired != nil && *steps%512 == 0 && e.expired() {
		e.timedOut = true
	}
	return e.timedOut
}

// dartName is the declared name of a class-like node.
func (e *extractor) dartName(n *sitter.Node) string {
	if nm := n.ChildByFieldName("name"); nm != nil {
		return e.text(nm)
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if ch := n.NamedChild(i); ch != nil && ch.Kind() == "identifier" {
			return e.text(ch)
		}
	}
	return ""
}

func (e *extractor) dartClassOf(n *sitter.Node) string {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if dartClassKinds[p.Kind()] {
			return e.dartName(p)
		}
	}
	return ""
}

func (e *extractor) dartFuncs(n *sitter.Node, depth int) {
	steps := 0
	var walk func(n *sitter.Node, depth int)
	walk = func(n *sitter.Node, depth int) {
		if depth > 400 || e.dartTick(&steps) {
			return
		}
		if dartSignatures[n.Kind()] {
			e.dartFunction(n)
		}
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if ch := n.NamedChild(i); ch != nil {
				walk(ch, depth+1)
			}
		}
	}
	walk(n, depth)
}

// dartFunction records a signature that has a body.
func (e *extractor) dartFunction(sig *sitter.Node) {
	outer := sig
	if p := sig.Parent(); p != nil && p.Kind() == "method_signature" {
		outer = p
	}
	body := outer.NextNamedSibling()
	for body != nil && body.Kind() == "initializers" {
		body = body.NextNamedSibling()
	}
	if body == nil || body.Kind() != "function_body" {
		return // abstract, external, or a constructor that only assigns
	}
	class := e.dartClassOf(sig)
	var name string
	switch sig.Kind() {
	case "constructor_signature", "factory_constructor_signature":
		var ids []string
		for i := uint(0); i < sig.NamedChildCount(); i++ {
			if ch := sig.NamedChild(i); ch != nil && ch.Kind() == "identifier" {
				ids = append(ids, e.text(ch))
			}
		}
		if len(ids) == 0 {
			return
		}
		name = ids[len(ids)-1] // «Repo» or the «named» of Repo.named
	default:
		name = e.text(sig.ChildByFieldName("name"))
	}
	if name == "" {
		return
	}
	full := name
	if class != "" {
		full = class + "." + name
	}
	f := model.Function{
		Name: name, Class: class, Path: e.path, Lang: e.lang.Name,
		Start: line(outer), End: int(body.EndPosition().Row) + 1,
		Complexity: e.complexity(body), Test: IsTestPath(e.path),
	}
	f.ID = fmt.Sprintf("%s#%s:%d", e.path, full, f.Start)
	e.facts.Functions = append(e.facts.Functions, f)
	e.funcs = append(e.funcs, funcRange{start: outer.StartByte(), end: body.EndByte(), id: f.ID})
	e.byNodeStart[outer.StartByte()] = f.ID
}

func (e *extractor) dartWalk(root *sitter.Node, depth int) {
	steps := 0
	var walk func(n *sitter.Node, depth int)
	walk = func(n *sitter.Node, depth int) {
		if depth > 400 || e.dartTick(&steps) {
			return
		}
		switch n.Kind() {
		case "library_import":
			e.dartImport(n)
			return
		case "class_definition", "mixin_declaration", "extension_declaration":
			e.dartClass(n)
		case "enum_declaration":
			e.dartEnum(n)
		case "static_final_declaration", "initialized_identifier", "initialized_variable_definition":
			e.dartConst(n)
		case "annotation":
			e.dartAnnotation(n)
		case "new_expression", "const_object_expression":
			e.dartNew(n)
		}
		e.dartCalls(n)
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if ch := n.NamedChild(i); ch != nil {
				walk(ch, depth+1)
			}
		}
	}
	walk(root, depth)
}

// dartArgsOf returns the arguments node of a selector that is a call.
func dartArgsOf(sel *sitter.Node) *sitter.Node {
	for i := uint(0); i < sel.NamedChildCount(); i++ {
		ch := sel.NamedChild(i)
		if ch == nil {
			continue
		}
		if ch.Kind() == "arguments" {
			return ch
		}
		if ch.Kind() == "argument_part" {
			return dartArgsOf(ch)
		}
	}
	return nil
}

var dartCalleeNoise = strings.NewReplacer("?.", ".", "!", "", " ", "", "\n", "", "\t", "", "\r", "")

func (e *extractor) dartCallee(from, to uint) string {
	if to <= from || int(to) > len(e.src) {
		return ""
	}
	s := string(e.src[from:to])
	s = strings.TrimPrefix(strings.TrimSpace(s), "await ")
	return clip(genericRe.ReplaceAllString(dartCalleeNoise.Replace(s), ""))
}

// dartCalls records the calls among the children of n: each selector with
// arguments calls what the chain before it names.
func (e *extractor) dartCalls(n *sitter.Node) {
	var prim *sitter.Node
	var end uint // where the chain ends so far
	for i := uint(0); i < n.ChildCount(); i++ {
		ch := n.Child(i)
		if ch == nil || !ch.IsNamed() {
			continue
		}
		switch ch.Kind() {
		case "selector":
			if prim == nil {
				continue
			}
			if args := dartArgsOf(ch); args != nil {
				e.dartCall(ch, e.dartCallee(prim.StartByte(), end), args, false)
			}
			end = ch.EndByte()
		case "cascade_section":
			if prim == nil {
				continue
			}
			var sel string
			var args *sitter.Node
			for j := uint(0); j < ch.NamedChildCount(); j++ {
				c := ch.NamedChild(j)
				if c == nil {
					continue
				}
				switch c.Kind() {
				case "cascade_selector":
					if sel == "" {
						sel = dartCalleeNoise.Replace(e.text(c))
					}
				case "argument_part":
					if args == nil {
						args = dartArgsOf(c)
					}
				}
			}
			if sel != "" && args != nil {
				e.dartCall(ch, clip(e.dartCallee(prim.StartByte(), end)+"."+sel), args, false)
			}
		case "comment", "documentation_comment":
		default:
			prim, end = ch, ch.EndByte()
		}
	}
}

func (e *extractor) dartCall(at *sitter.Node, callee string, args *sitter.Node, isNew bool) {
	if callee == "" || strings.HasPrefix(callee, "(") {
		return
	}
	// A bare «Widget(…)» creates an object: Dart has no «new» to say so.
	if !isNew && !strings.Contains(callee, ".") && callee[0] >= 'A' && callee[0] <= 'Z' {
		isNew = true
	}
	c := model.Call{
		Path: e.path, Line: line(at), Func: e.enclosingFunc(at.StartByte()),
		Callee: callee, Name: lastSegment(callee), New: isNew,
		Pos: int(at.StartByte()) + 1, Assign: e.dartAssign(at),
	}
	if args != nil {
		c.Args = e.dartArgs(args)
	}
	e.facts.Calls = append(e.facts.Calls, c)
}

func (e *extractor) dartNew(n *sitter.Node) {
	var args *sitter.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if ch := n.NamedChild(i); ch != nil && ch.Kind() == "arguments" {
			args = ch
		}
	}
	if args == nil {
		return
	}
	s := strings.TrimSpace(string(e.src[n.StartByte():args.StartByte()]))
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(s, "new "), "const "))
	e.dartCall(n, clip(genericRe.ReplaceAllString(dartCalleeNoise.Replace(s), "")), args, true)
}

// dartAssign is the variable a call's result is given to.
func (e *extractor) dartAssign(n *sitter.Node) string {
	for p, k := n.Parent(), 0; p != nil && k < 4; p, k = p.Parent(), k+1 {
		switch p.Kind() {
		case "initialized_variable_definition":
			return e.text(p.ChildByFieldName("name"))
		case "static_final_declaration", "initialized_identifier":
			return e.dartName(p)
		case "unary_expression", "await_expression":
		default:
			return ""
		}
	}
	return ""
}

func (e *extractor) dartArgs(list *sitter.Node) []model.Arg {
	var out []model.Arg
	for i := uint(0); i < list.NamedChildCount() && len(out) < 8; i++ {
		ch := list.NamedChild(i)
		if ch == nil {
			continue
		}
		switch ch.Kind() {
		case "argument":
			out = append(out, e.dartGroup(dartNamed(ch)))
		case "named_argument":
			var key string
			var rest []*sitter.Node
			for _, c := range dartNamed(ch) {
				if c.Kind() == "label" {
					key = strings.TrimSuffix(strings.TrimSpace(e.text(c)), ":")
					key = strings.TrimSpace(key)
					continue
				}
				rest = append(rest, c)
			}
			a := e.dartGroup(rest)
			a.Key = key
			out = append(out, a)
		}
	}
	return out
}

func dartNamed(n *sitter.Node) []*sitter.Node {
	var out []*sitter.Node
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if ch := n.NamedChild(i); ch != nil && !strings.Contains(ch.Kind(), "comment") {
			out = append(out, ch)
		}
	}
	return out
}

var dartInterp = regexp.MustCompile(`\$([A-Za-z_]\w*)`)

// dartGroup turns an expression, given as a primary and its selectors, into
// an argument: a literal, a name («Config.baseUrl»), a string with its
// variable parts as ${name}, a concatenation or a call with its own
// arguments («Uri.parse(…)»).
func (e *extractor) dartGroup(ns []*sitter.Node) model.Arg {
	if len(ns) == 0 {
		return model.Arg{Kind: "other"}
	}
	t := clip(string(e.src[ns[0].StartByte():ns[len(ns)-1].EndByte()]))
	if len(ns) > 1 {
		last := ns[len(ns)-1]
		if last.Kind() == "selector" {
			if args := dartArgsOf(last); args != nil {
				return model.Arg{Kind: "call", Value: t, Parts: e.dartArgs(args)}
			}
			for _, x := range ns {
				if x.Kind() == "selector" && dartArgsOf(x) != nil {
					return model.Arg{Kind: "other", Value: t} // a.b().c
				}
			}
			return model.Arg{Kind: "ident", Value: e.dartCallee(ns[0].StartByte(), last.EndByte())}
		}
		return model.Arg{Kind: "other", Value: t}
	}
	n := ns[0]
	switch n.Kind() {
	case "string_literal":
		v := unquote(e.text(n))
		for i := uint(0); i < n.NamedChildCount(); i++ {
			if ch := n.NamedChild(i); ch != nil && ch.Kind() == "template_substitution" {
				return model.Arg{Kind: "template", Value: dartInterp.ReplaceAllString(v, "$${$1}")}
			}
		}
		return model.Arg{Kind: "string", Value: v}
	case "identifier":
		return model.Arg{Kind: "ident", Value: t}
	case "additive_expression":
		var parts []model.Arg
		var cur []*sitter.Node
		flush := func() {
			if len(cur) == 0 {
				return
			}
			a := e.dartGroup(cur)
			if a.Kind == "concat" {
				parts = append(parts, a.Parts...)
			} else {
				parts = append(parts, a)
			}
			cur = nil
		}
		for _, ch := range dartNamed(n) {
			if ch.Kind() == "additive_operator" {
				if e.text(ch) != "+" {
					return model.Arg{Kind: "other", Value: t}
				}
				flush()
				continue
			}
			cur = append(cur, ch)
		}
		flush()
		return model.Arg{Kind: "concat", Value: t, Parts: parts}
	case "unary_expression", "await_expression", "parenthesized_expression":
		return e.dartGroup(dartNamed(n))
	case "set_or_map_literal":
		return model.Arg{Kind: "object", Value: t}
	case "list_literal":
		return model.Arg{Kind: "list", Value: t}
	case "new_expression", "const_object_expression":
		return model.Arg{Kind: "call", Value: t}
	}
	return model.Arg{Kind: "other", Value: t}
}

func (e *extractor) dartImport(n *sitter.Node) {
	var mod, alias string
	var find func(x *sitter.Node, depth int)
	find = func(x *sitter.Node, depth int) {
		if depth > 5 {
			return
		}
		for i := uint(0); i < x.NamedChildCount(); i++ {
			ch := x.NamedChild(i)
			if ch == nil {
				continue
			}
			switch ch.Kind() {
			case "string_literal":
				if mod == "" {
					mod = unquote(e.text(ch))
				}
			case "identifier":
				if x.Kind() == "import_specification" && alias == "" {
					alias = e.text(ch)
				}
			case "combinator":
			default:
				find(ch, depth+1)
			}
		}
	}
	find(n, 0)
	if mod == "" {
		return
	}
	im := model.Import{Path: e.path, Line: line(n), Module: clip(mod)}
	if alias != "" {
		im.Names = []string{"* as " + alias}
	}
	e.facts.Imports = append(e.facts.Imports, im)
}

func (e *extractor) dartClass(n *sitter.Node) {
	c := model.Class{Name: e.dartName(n), Path: e.path, Line: line(n)}
	if c.Name == "" {
		return
	}
	seen := map[string]bool{c.Name: true}
	var bases func(x *sitter.Node, depth int)
	bases = func(x *sitter.Node, depth int) {
		for i := uint(0); i < x.NamedChildCount(); i++ {
			ch := x.NamedChild(i)
			if ch == nil {
				continue
			}
			switch ch.Kind() {
			case "type_identifier":
				if b := e.text(ch); !seen[b] {
					seen[b] = true
					c.Bases = append(c.Bases, b)
				}
			case "superclass", "interfaces", "mixins":
				if depth < 3 {
					bases(ch, depth+1)
				}
			}
		}
	}
	if n.Kind() != "extension_declaration" { // «extension X on String» does not inherit
		bases(n, 0)
	}
	e.facts.Classes = append(e.facts.Classes, c)
}

func (e *extractor) dartEnum(n *sitter.Node) {
	en := model.Enum{Name: e.dartName(n), Path: e.path, Line: line(n)}
	body := n.ChildByFieldName("body")
	if en.Name == "" || body == nil {
		return
	}
	for i := uint(0); i < body.NamedChildCount(); i++ {
		if ch := body.NamedChild(i); ch != nil && ch.Kind() == "enum_constant" {
			if nm := e.dartName(ch); nm != "" {
				en.Members = append(en.Members, nm)
			}
		}
	}
	if len(en.Members) > 0 {
		e.facts.Enums = append(e.facts.Enums, en)
	}
}

// dartConst records «const base = '/api'», a string built from other values,
// and a setting read at build time («String.fromEnvironment('API_URL')»).
func (e *extractor) dartConst(n *sitter.Node) {
	var name string
	var val []*sitter.Node
	if n.Kind() == "initialized_variable_definition" {
		name = e.text(n.ChildByFieldName("name"))
		// The value is a primary and its selectors, each under the field.
		for i := uint(0); i < n.ChildCount(); i++ {
			if ch := n.Child(i); ch != nil && ch.IsNamed() && n.FieldNameForChild(uint32(i)) == "value" {
				val = append(val, ch)
			}
		}
	} else {
		for _, ch := range dartNamed(n) {
			if name == "" && ch.Kind() == "identifier" {
				name = e.text(ch)
				continue
			}
			val = append(val, ch)
		}
	}
	if name == "" || len(val) == 0 {
		return
	}
	a := e.dartGroup(val)
	c := model.Const{Name: name, Path: e.path, Line: line(n), Func: e.enclosingFunc(n.StartByte())}
	switch a.Kind {
	case "string":
		c.Kind, c.Value = "string", a.Value
	case "template":
		c.Kind, c.Value = "template", a.Value
	case "concat":
		v, ok := e.dartTemplate(a)
		if !ok {
			return
		}
		c.Kind, c.Value = "template", v
	case "call":
		callee := dartCalleeNoise.Replace(a.Value)
		if strings.HasPrefix(callee, "Uri.parse(") && len(a.Parts) > 0 {
			// «final url = Uri.parse('$base/users')»: the address it holds.
			switch p := a.Parts[0]; p.Kind {
			case "string":
				c.Kind, c.Value = "string", p.Value
			case "template":
				c.Kind, c.Value = "template", p.Value
			case "concat":
				v, ok := e.dartTemplate(p)
				if !ok {
					return
				}
				c.Kind, c.Value = "template", v
			default:
				return
			}
			break
		}
		if !strings.HasPrefix(callee, "String.fromEnvironment(") && !strings.HasPrefix(callee, "constString.fromEnvironment(") || len(a.Parts) == 0 || a.Parts[0].Kind != "string" {
			return
		}
		c.Kind, c.Value = "env", a.Parts[0].Value
		for _, p := range a.Parts[1:] {
			if p.Key == "defaultValue" && p.Kind == "string" {
				c.Default = p.Value
			}
		}
	default:
		return
	}
	if c.Value == "" || len(c.Value) > 300 {
		return
	}
	e.facts.Consts = append(e.facts.Consts, c)
}

// dartTemplate renders a concatenation as text with ${name} parts.
func (e *extractor) dartTemplate(a model.Arg) (string, bool) {
	var b strings.Builder
	lit := false
	for _, p := range a.Parts {
		switch p.Kind {
		case "string", "template":
			b.WriteString(p.Value)
			lit = true
		case "ident":
			b.WriteString("${" + p.Value + "}")
		default:
			return "", false
		}
	}
	return b.String(), lit
}

func (e *extractor) dartAnnotation(n *sitter.Node) {
	a := model.Annotation{Path: e.path, Line: line(n), Name: clip(e.text(n.ChildByFieldName("name"))), TargetKind: "other"}
	if a.Name == "" {
		return
	}
	for i := uint(0); i < n.NamedChildCount(); i++ {
		if ch := n.NamedChild(i); ch != nil && ch.Kind() == "arguments" {
			a.Args = e.dartArgs(ch)
		}
	}
	a.Class = e.dartClassOf(n)
	if p := n.Parent(); p != nil && dartClassKinds[p.Kind()] {
		a.TargetKind, a.Target, a.Class = "class", e.dartName(p), e.dartName(p)
	} else {
		next := n.NextNamedSibling()
		for next != nil && next.Kind() == "annotation" {
			next = next.NextNamedSibling()
		}
		if next != nil && (next.Kind() == "method_signature" || dartSignatures[next.Kind()]) {
			if id := e.byNodeStart[next.StartByte()]; id != "" {
				a.TargetKind, a.TargetFunc = "function", id
				if i := strings.LastIndexByte(id, '#'); i >= 0 {
					a.Target = lastSegment(strings.SplitN(id[i+1:], ":", 2)[0])
				}
			}
		} else if next != nil && dartClassKinds[next.Kind()] {
			a.TargetKind, a.Target, a.Class = "class", e.dartName(next), e.dartName(next)
		}
	}
	e.facts.Annotations = append(e.facts.Annotations, a)
}
