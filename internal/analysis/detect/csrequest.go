package detect

import (
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// csRequestMessage recognizes an HTTP request built by hand in .NET:
//
//	new HttpRequestMessage(HttpMethod.Get, $"api/items/{id}")
//
// and the same through a function of the repo that builds the message from
// its parameters («CreateRequest(HttpMethod.Put, path)», which adds the
// headers every request carries): the call that names the method and the
// address is the request.
func (d *detector) csRequestMessage(c model.Call) (model.Arg, string, bool) {
	if len(c.Args) < 2 || c.Args[0].Kind != "ident" || !strings.HasPrefix(c.Args[0].Value, "HttpMethod.") {
		return model.Arg{}, "", false
	}
	method := strings.ToUpper(strings.TrimPrefix(c.Args[0].Value, "HttpMethod."))
	if httpVerbs[strings.ToLower(method)] == "" {
		return model.Arg{}, "", false
	}
	if (!c.New || c.Name != "HttpRequestMessage") && !d.csRequestMaker(c.Name) {
		return model.Arg{}, "", false
	}
	switch u := c.Args[1]; u.Kind {
	case "string", "template", "concat", "ident":
		return u, method, true
	}
	return model.Arg{}, "", false
}

// csRequestMaker reports whether a function of the repo with that name
// creates an HttpRequestMessage.
func (d *detector) csRequestMaker(name string) bool {
	if d.csReqMakers == nil {
		d.csReqMakers = map[string]bool{}
		for _, c := range d.in.Facts.Calls {
			if c.New && c.Name == "HttpRequestMessage" && strings.HasSuffix(c.Path, ".cs") {
				if f, ok := d.funcs[c.Func]; ok && !f.Test {
					d.csReqMakers[f.Name] = true
				}
			}
		}
	}
	return d.csReqMakers[name]
}
