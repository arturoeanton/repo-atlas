// Package detect turns language-neutral facts into entries (HTTP routes, gRPC
// services, consumers, crons) and outbounds (HTTP clients, gRPC stubs, topic
// producers and database access). Every rule is documented in
// docs/ARCHITECTURE.md.
package detect

import (
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// Resolver resolves identifiers, templates and env reads to string values.
type Resolver struct {
	env    map[string]string
	consts map[string][]model.Const // by name
}

// NewResolver indexes the constants of a repo.
func NewResolver(f model.Facts, cfg model.Config) *Resolver {
	r := &Resolver{env: cfg.Env, consts: map[string][]model.Const{}}
	for _, c := range f.Consts {
		r.consts[c.Name] = append(r.consts[c.Name], c)
	}
	return r
}

var placeholderRe = regexp.MustCompile(`\$\{([A-Za-z0-9_.\-:]+?)(?::([^}]*))?\}`)

func (r *Resolver) envValue(key string) (string, bool) {
	if v, ok := r.env[key]; ok {
		return r.expand(v), true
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
	pick := func(cs []model.Const) (string, bool) {
		var global *model.Const
		for i := range cs {
			c := cs[i]
			if c.Func != "" && c.Func == funcID {
				return r.constValue(c)
			}
			if c.Func == "" && global == nil {
				global = &cs[i]
			}
		}
		if global != nil {
			return r.constValue(*global)
		}
		return "", false
	}
	if v, ok := pick(r.consts[name]); ok {
		return v, true
	}
	if v, ok := pick(r.consts[lastSeg(name)]); ok {
		return v, true
	}
	return "", false
}

func (r *Resolver) constValue(c model.Const) (string, bool) {
	if c.Kind == "env" {
		if v, ok := r.envValue(c.Value); ok {
			return v, true
		}
		return "${" + c.Value + "}", false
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
	case "call":
		if k := symbols.EnvKey(a.Value); k != "" {
			if v, ok := r.envValue(k); ok {
				return v, true
			}
			return "${" + k + "}", false
		}
	case "other":
		if k := symbols.EnvKey(a.Value); k != "" {
			if v, ok := r.envValue(k); ok {
				return v, true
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
			return "", u[i+1:], baseRef
		}
	}
	if i := strings.Index(u, "://"); i >= 0 {
		rest := u[i+3:]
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
