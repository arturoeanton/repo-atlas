// Package detect turns language-neutral facts into entries (HTTP routes, gRPC
// services, consumers, crons) and outbounds (HTTP clients, gRPC stubs, topic
// producers and database access). Every rule is documented in
// docs/ARCHITECTURE.md.
package detect

import (
	"path"
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// Resolver resolves identifiers, templates and env reads to string values.
type Resolver struct {
	depth  int
	env    map[string]string
	consts map[string][]model.Const // by name
	// classes: file -> the classes it declares, lowercased.
	classes map[string]map[string]bool
	// File is the file whose code is being read, and Declared what the
	// deployment files declare for a variable read there.
	File     string
	Declared func(file, key string) string
	// Defaults records the fallbacks used because nothing sets the
	// variable: value -> variable.
	Defaults map[string]string
}

// usableDefault says whether a fallback names somewhere: a loopback address
// only says where a developer runs things.
func usableDefault(v string) bool {
	h, _, _ := SplitURL(v)
	if h == "" && !strings.Contains(v, "://") {
		h, _, _ = SplitURL("http://" + v)
	}
	if i := strings.LastIndex(h, ":"); i >= 0 {
		h = h[:i]
	}
	switch strings.ToLower(h) {
	case "", "localhost", "127.0.0.1", "0.0.0.0", "::1", "[::1]", "host.docker.internal":
		return false
	}
	return true
}

func (r *Resolver) noteDefault(v, key string) {
	if r.Defaults == nil {
		r.Defaults = map[string]string{}
	}
	if _, ok := r.Defaults[v]; !ok {
		r.Defaults[v] = key
	}
}

// NewResolver indexes the constants of a repo.
func NewResolver(f model.Facts, cfg model.Config) *Resolver {
	r := &Resolver{env: cfg.Env, consts: map[string][]model.Const{}, classes: map[string]map[string]bool{}}
	for _, c := range f.Classes {
		if r.classes[c.Path] == nil {
			r.classes[c.Path] = map[string]bool{}
		}
		r.classes[c.Path][strings.ToLower(c.Name)] = true
	}
	for _, c := range f.Consts {
		r.consts[c.Name] = append(r.consts[c.Name], c)
	}
	return r
}

var placeholderRe = regexp.MustCompile(`\$\{([A-Za-z0-9_.\-:]+?)(?::([^}]*))?\}`)

func (r *Resolver) envValue(key string) (string, bool) {
	// What the deployment declares for the program that reads it comes
	// before what any other file of the repo says.
	if r.Declared != nil && r.File != "" {
		if v := r.Declared(r.File, key); v != "" {
			return r.expand(v), true
		}
	}
	if v, ok := r.env[key]; ok {
		return r.expand(v), true
	}
	// .NET settings: «A:B» is A__B in the environment, and the other way.
	for _, alt := range []string{strings.ReplaceAll(key, ":", "__"), strings.ReplaceAll(key, "__", ":"), strings.ReplaceAll(key, ".", ":")} {
		if alt != key {
			if v, ok := r.env[alt]; ok {
				return r.expand(v), true
			}
		}
	}
	// A setting the code assigns itself: app.config["ORDERS_URI"] = …
	if r.depth < 4 {
		for _, c := range r.consts[key] {
			if c.Func == "" && (c.Kind != "env" || c.Value != key) {
				r.depth++
				v, ok := r.constValue(c)
				r.depth--
				if v != "" {
					return v, ok
				}
			}
		}
	}
	return "", false
}

// expand resolves ${key} / ${key:default} placeholders (Spring style).
func (r *Resolver) expand(s string) string {
	return placeholderRe.ReplaceAllStringFunc(s, func(m string) string {
		sm := placeholderRe.FindStringSubmatch(m)
		if v, ok := r.env[sm[1]]; ok {
			return v
		}
		if sm[2] != "" {
			r.noteDefault(sm[2], sm[1])
			return sm[2]
		}
		return m
	})
}

func lastSeg(s string) string {
	if i := strings.LastIndexAny(s, ".:"); i >= 0 {
		return s[i+1:]
	}
	return s
}

// Ident resolves an identifier in the scope of a function.
func (r *Resolver) Ident(name, funcID string) (string, bool) {
	name = strings.TrimSpace(name)
	if k := symbols.EnvKey(name); k != "" {
		if v, ok := r.envValue(k); ok {
			return v, true
		}
		return "${" + k + "}", false
	}
	file, _, _ := strings.Cut(funcID, "#")
	pick := func(cs []model.Const, member bool) (string, bool) {
		// The value assigned in the same function, then the one declared in
		// the same file (two classes may each have their own «baseUrl»), then
		// the repo's.
		var global, local *model.Const
		for i := range cs {
			c := cs[i]
			// «credentials.url» is not the local «url» of the function.
			if c.Func != "" && c.Func == funcID && !member {
				return r.constValue(c)
			}
			// «_options.Value.BaseUrl» is not the «BaseUrl» another class
			// of the repo declares: a constant of another file is reached
			// through its owner («Config.BaseUrl», «settings.API_URL»).
			if c.Func == "" && global == nil && (!member || r.owner(name, c.Path)) {
				global = &cs[i]
			}
			if c.Func == "" && local == nil && file != "" && c.Path == file {
				local = &cs[i]
			}
		}
		if local != nil {
			return r.constValue(*local)
		}
		if global != nil {
			return r.constValue(*global)
		}
		return "", false
	}
	partial := ""
	for _, n := range []string{name, lastSeg(name)} {
		if n != name && strings.HasSuffix(file, ".dart") && !dartConstOwner(name) {
			break // «invoice.id» is a field of an object, not the constant «id»
		}
		v, ok := pick(r.consts[n], n != name)
		if ok {
			return v, true
		}
		if partial == "" {
			partial = v // known in part: «api/items/${id}», «${CATALOG_URL}»
		}
	}
	return partial, false
}

// owner reports whether the qualifier of «Owner.name» is what holds the
// constants of a file: a class it declares, the file itself (a module of
// Python or JavaScript) or its directory (a package of Go).
func (r *Resolver) owner(name, file string) bool {
	i := strings.LastIndexAny(name, ".:")
	if i <= 0 {
		return false
	}
	q := strings.ToLower(strings.TrimLeft(lastSeg(strings.TrimRight(name[:i], ":.")), "_"))
	if q == "" {
		return false
	}
	if q == "this" || q == "self" || r.classes[file][q] {
		return true
	}
	dir, base := path.Split(file)
	stem := strings.ToLower(strings.TrimSuffix(base, path.Ext(base)))
	return q == stem || q == strings.ToLower(path.Base(strings.TrimRight(dir, "/")))
}

// dartConstOwner reports whether the qualifier of «Owner.name» can hold a
// constant in Dart: a type (UpperCamel by the language's convention), the
// object itself or its widget.
func dartConstOwner(name string) bool {
	i := strings.LastIndexByte(name, '.')
	if i <= 0 {
		return false
	}
	q := lastSeg(name[:i])
	q = strings.TrimLeft(q, "_")
	return q == "this" || q == "widget" || q == "super" || q != "" && q[0] >= 'A' && q[0] <= 'Z'
}

func (r *Resolver) constValue(c model.Const) (string, bool) {
	if c.Kind == "env" {
		if v, ok := r.envValue(c.Value); ok {
			return v, true
		}
		if c.Default != "" && usableDefault(c.Default) {
			r.noteDefault(c.Default, c.Value)
			return c.Default, true
		}
		return "${" + c.Value + "}", false
	}
	if c.Kind == "template" {
		// Each ${name} is another value of the code, followed a few steps.
		if r.depth >= 4 {
			return c.Value, false
		}
		r.depth++
		defer func() { r.depth-- }()
		all := true
		v := tmplRe.ReplaceAllStringFunc(c.Value, func(m string) string {
			inner := strings.TrimSpace(m[2 : len(m)-1])
			if k, ok := strings.CutPrefix(inner, "env:"); ok {
				if ev, ok := r.envValue(k); ok {
					return ev
				}
				all = false
				return "${" + k + "}"
			}
			// «url = credentials.url + "/x"»: the field of another value
			// that shares the constant's name is not the constant.
			if inner == "?" || inner == c.Name || lastSeg(inner) == c.Name {
				all = false
				return m
			}
			if rv, ok := r.Ident(inner, c.Func); ok {
				return rv
			} else if strings.HasPrefix(rv, "${") {
				all = false
				return rv // an unresolved environment read keeps its name
			}
			all = false
			return m
		})
		return v, all
	}
	return r.expand(c.Value), !strings.Contains(r.expand(c.Value), "${")
}

var tmplRe = regexp.MustCompile(`\$\{([^}]+)\}`)

// Arg resolves an argument. ok is false if any part stayed unresolved.
func (r *Resolver) Arg(a model.Arg, funcID string) (string, bool) {
	switch a.Kind {
	case "string":
		v := r.expand(a.Value)
		return v, !strings.Contains(v, "${")
	case "template":
		all := true
		v := tmplRe.ReplaceAllStringFunc(a.Value, func(m string) string {
			inner := strings.TrimSpace(m[2 : len(m)-1])
			if rv, ok := r.Ident(inner, funcID); ok {
				return rv
			}
			all = false
			return "${" + inner + "}"
		})
		return v, all
	case "ident":
		if v, ok := r.Ident(a.Value, funcID); ok {
			return v, true
		} else if v != "" {
			return v, false
		}
		return "${" + a.Value + "}", false
	case "concat":
		var sb strings.Builder
		all := true
		for _, p := range a.Parts {
			v, ok := r.Arg(p, funcID)
			if !ok {
				all = false
			}
			if v == "" {
				v = "${?}" // e.g. a call whose value is only known at runtime
			}
			sb.WriteString(v)
		}
		return sb.String(), all
	case "call", "other":
		if k := symbols.EnvKey(a.Value); k != "" {
			if v, ok := r.envValue(k); ok {
				return v, true
			} else if v != "" {
				return v, false // known in part: «http://${ORDERS_ADDR}/orders»
			}
			return "${" + k + "}", false
		}
	}
	return "", false
}

// NormalizeRoute returns the matching form of a route ("/v1/invoices/:id"
// → "/v1/invoices/{}"); see model.RouteKey.
func NormalizeRoute(p string) string { return model.RouteKey(p) }

// DisplayRoute returns the display form of a route ("/v1/invoices/:id" →
// "/v1/invoices/{id}"); see model.DisplayRoute.
func DisplayRoute(p string) string { return model.DisplayRoute(p) }

// SplitURL separates a resolved URL into host, path and the unresolved base
// reference (e.g. "API_BASE" in "${API_BASE}/v1/invoices").
func SplitURL(u string) (host, path, baseRef string) {
	u = strings.TrimSpace(u)
	if strings.HasPrefix(u, "${") {
		if i := strings.Index(u, "}"); i > 0 {
			baseRef = u[2:i]
			rest := u[i+1:]
			if strings.HasPrefix(rest, "&") || strings.HasPrefix(rest, "?") {
				rest = "" // only a query string is appended to the base
			}
			return "", rest, baseRef
		}
	}
	if i := strings.Index(u, "://"); i >= 0 {
		rest := u[i+3:]
		// «http://${ORDERS_ADDR}/orders»: the address is a variable, the
		// route is written.
		if strings.HasPrefix(rest, "${") {
			if k := strings.Index(rest, "}"); k > 0 {
				tail := rest[k+1:]
				if j := strings.IndexAny(tail, "/?"); j >= 0 {
					tail = tail[j:]
				} else {
					tail = "/"
				}
				return "", tail, rest[2:k]
			}
		}
		j := strings.IndexAny(rest, "/?")
		if j < 0 {
			return stripPort(rest), "/", ""
		}
		return stripPort(rest[:j]), rest[j:], ""
	}
	if strings.HasPrefix(u, "/") {
		return "", u, ""
	}
	return "", "", ""
}

func stripPort(h string) string {
	if i := strings.LastIndex(h, ":"); i >= 0 {
		return h[:i]
	}
	return h
}
