package model

import (
	"regexp"
	"strings"
)

// Routes have two forms. The display form keeps the parameter names in the
// "{name}" syntax whatever the framework wrote (":id", "<int:pk>", "${id}",
// "{id:int}", "[id]" all become "{id}"), so a reader sees "/users/{id}". The
// key form replaces every parameter segment with "{}" ("/users/{}"): it is
// what routes are matched on (HTTP clients against entries of other repos),
// because a client's "${userId}" and a server's ":id" name the same segment
// differently.

var (
	routeMultiSlash = regexp.MustCompile(`/+`)
	// keyParamSegRe: a segment that holds a parameter in any syntax.
	keyParamSegRe = regexp.MustCompile(`\{[^}/]*\}|\$\{[^}]*\}|<[^>/]*>|^:[A-Za-z_]\w*`)
	// {name}, {name:constraint}, {name?}, {*name}, {**name}
	braceParamRe = regexp.MustCompile(`\{\**([A-Za-z_][\w.\-]*)?[^{}/]*\}`)
	// ${expr}: the last identifier of the expression names it.
	dollarParamRe = regexp.MustCompile(`\$\{([^{}]*)\}`)
	// <int:pk>, <pk>, <path:rest>
	angleParamRe = regexp.MustCompile(`<(?:[A-Za-z_]\w*:)?([A-Za-z_]\w*)>`)
	// :id, :id?, :id(\d+), :id+ (Express, Koa, Fastify)
	colonParamRe = regexp.MustCompile(`^:([A-Za-z_]\w*)(?:\([^/]*\))?[?*+]?$`)
	// [id], [...slug], [[...slug]] (Next.js file routes)
	bracketParamRe = regexp.MustCompile(`^\[{1,2}(?:\.\.\.)?([A-Za-z_]\w*)\]{1,2}$`)
	lastIdentRe    = regexp.MustCompile(`([A-Za-z_]\w*)\W*$`)
)

func cleanRoute(p string) string {
	p = strings.ReplaceAll(p, "${?}", "{}") // a runtime value inside a concatenation
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	return "/" + strings.Trim(routeMultiSlash.ReplaceAllString(p, "/"), "/")
}

// RouteKey returns the matching form of a route: "/v1/invoices/{id}/void",
// "/v1/invoices/:id/void" and "/v1/invoices/${id}/void" all become
// "/v1/invoices/{}/void". It is idempotent and accepts the display form.
func RouteKey(p string) string {
	p = cleanRoute(p)
	segs := strings.Split(p, "/")
	for i, s := range segs {
		if s == "" {
			continue
		}
		if keyParamSegRe.MatchString(s) || strings.HasPrefix(s, ":") || strings.HasPrefix(s, "${") || bracketParamRe.MatchString(s) {
			segs[i] = "{}"
		}
	}
	return strings.Join(segs, "/")
}

// DisplayRoute returns the display form of a route: the parameters keep
// their names in "{name}" syntax ("/users/:id" → "/users/{id}",
// "/items/<int:pk>" → "/items/{pk}", "/x/{id:int}" → "/x/{id}"). A parameter
// without a usable name stays "{}".
func DisplayRoute(p string) string {
	p = cleanRoute(p)
	segs := strings.Split(p, "/")
	for i, s := range segs {
		if s == "" {
			continue
		}
		if m := colonParamRe.FindStringSubmatch(s); m != nil {
			segs[i] = "{" + m[1] + "}"
			continue
		}
		if strings.HasPrefix(s, ":") {
			segs[i] = "{}"
			continue
		}
		if m := bracketParamRe.FindStringSubmatch(s); m != nil {
			segs[i] = "{" + m[1] + "}"
			continue
		}
		s = dollarParamRe.ReplaceAllStringFunc(s, func(x string) string {
			inner := strings.TrimSpace(x[2 : len(x)-1])
			if m := lastIdentRe.FindStringSubmatch(inner); m != nil && inner != "?" {
				return "{" + m[1] + "}"
			}
			return "{}"
		})
		s = angleParamRe.ReplaceAllString(s, "{$1}")
		s = braceParamRe.ReplaceAllStringFunc(s, func(x string) string {
			if m := braceParamRe.FindStringSubmatch(x); m != nil && m[1] != "" {
				return "{" + m[1] + "}"
			}
			return "{}"
		})
		segs[i] = s
	}
	return strings.Join(segs, "/")
}
