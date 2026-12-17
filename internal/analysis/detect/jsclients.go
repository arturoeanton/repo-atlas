package detect

import (
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// A front end rarely calls fetch with a whole URL. It has a client of its
// own, and the address is written once:
//
//	const api = axios.create({ baseURL: import.meta.env.VITE_API_URL })
//	api.get("/users")                                   // an instance
//	client.post({ url: "/api/v1/items", ...options })   // a generated OpenAPI client
//	__request(OpenAPI, { method: "GET", url: "/api/v1/users" })
//	function api(path, opts) { return fetch(BASE + path, opts) }
//	api("/orders")                                      // a wrapper of fetch
//
// The call is the instance's, the generated client's or the wrapper's; the
// route is what the code passes, on the base the code declares.

var (
	jsInstRe    = regexp.MustCompile(`(?:const|let|var)\s+(\w+)\s*(?::[^=]{1,60})?=\s*(?:axios|ky|got|wretch)\s*\.\s*(?:create|extend)\s*\(\s*\{([^;]{0,400})`)
	jsBaseRe    = regexp.MustCompile(`\b(?:baseURL|baseUrl|prefixUrl|BASE)\s*[:=]\s*([^,\n}]{1,160})`)
	jsSetCfgRe  = regexp.MustCompile(`\b(\w+)\s*\.\s*setConfig\s*\(\s*\{([^;]{0,400})`)
	jsOpenAPIRe = regexp.MustCompile(`\bOpenAPI\s*\.\s*BASE\s*=\s*([^;\n]{1,160})`)
	jsURLPropRe = regexp.MustCompile("\\burl\\s*:\\s*(?:\"([^\"]*)\"|'([^']*)'|`([^`]*)`)")
	jsOrEmptyRe = regexp.MustCompile(`\s*(?:\?\?|\|\|)\s*(?:""|''|` + "``" + `)\s*$`)
	jsParamsRe  = regexp.MustCompile(`\(([^()]{0,300})\)`)
	jsClientish = regexp.MustCompile(`(?i)(client|http|api|axios|request|fetch)`)
)

// jsWrapper is a function of the repo that makes the request for its
// callers: the URL is its parameter on a base it knows.
type jsWrapper struct {
	arg    int    // index of the parameter that carries the route
	param  string // its name
	tmpl   string // the URL the wrapper requests, with ${param} in it
	method string // the method it always uses, if it says one
	fn     string // the wrapper's function ID
}

// jsBase resolves the expression a client is given as its base address.
func (d *detector) jsBase(expr string) string {
	expr = strings.TrimSpace(jsOrEmptyRe.ReplaceAllString(strings.TrimSpace(expr), ""))
	expr = strings.TrimRight(expr, " ,")
	return d.csAddress(strings.ReplaceAll(expr, "'", `"`))
}

// jsClients reads the clients the JS/TS code declares.
func (d *detector) jsClients() {
	d.jsInst = map[string]string{}
	d.jsWrap = map[string]jsWrapper{}
	instFiles := map[string]int{}
	for p, b := range d.in.Sources {
		if !isJSPath(p) || symbols.IsTestPath(p) {
			continue
		}
		src := string(b)
		for _, m := range jsInstRe.FindAllStringSubmatch(src, -1) {
			base := ""
			if bm := jsBaseRe.FindStringSubmatch(m[2]); bm != nil {
				base = d.jsBase(bm[1])
			}
			instFiles[m[1]]++
			d.jsInst[m[1]] = base
		}
		// The generated client gets its address where the app starts.
		for _, m := range jsSetCfgRe.FindAllStringSubmatch(src, -1) {
			if bm := jsBaseRe.FindStringSubmatch(m[2]); bm != nil {
				if base := d.jsBase(bm[1]); base != "" {
					d.jsGenBase = base
				}
			}
		}
		if m := jsOpenAPIRe.FindStringSubmatch(src); m != nil {
			if base := d.jsBase(m[1]); base != "" {
				d.jsGenBase = base
			}
		}
	}
	for name, n := range instFiles {
		if n > 1 {
			d.jsInst[name] = "" // two clients of the same name: the name does not say which base
		}
	}
	d.jsWrappers()
}

// jsParams returns the parameter names of a function, from its signature.
func (d *detector) jsParams(f model.Function) []string {
	lines := strings.Split(string(d.in.Sources[f.Path]), "\n")
	if f.Start < 1 || f.Start > len(lines) {
		return nil
	}
	end := min(f.Start+3, len(lines))
	m := jsParamsRe.FindStringSubmatch(strings.Join(lines[f.Start-1:end], " "))
	if m == nil {
		return nil
	}
	var out []string
	for _, p := range strings.Split(m[1], ",") {
		p = strings.TrimSpace(p)
		p = strings.TrimLeft(p, ".{[ ")
		if i := strings.IndexAny(p, ":=? "); i >= 0 {
			p = p[:i]
		}
		out = append(out, p)
	}
	return out
}

// jsWrappers finds the functions that make a request with a URL built from
// one of their parameters: their callers are the ones that call the API.
func (d *detector) jsWrappers() {
	names := map[string]int{}
	for _, f := range d.in.Facts.Functions {
		if isJSPath(f.Path) && !f.Test {
			names[f.Name]++
		}
	}
	for _, c := range d.in.Facts.Calls {
		if !isJSPath(c.Path) || len(c.Args) == 0 {
			continue
		}
		f, ok := d.funcs[c.Func]
		if !ok || f.Test || names[f.Name] != 1 || f.Name == "" {
			continue
		}
		recv := receiverOf(c.Callee)
		_, inst := d.jsInst[recv]
		isFetch := c.Callee == "fetch" || c.Callee == "window.fetch" || c.Callee == "globalThis.fetch"
		isAxios := c.Callee == "axios" || strings.HasPrefix(c.Callee, "axios.") || inst && (httpVerbs[strings.ToLower(c.Name)] != "" || c.Callee == recv)
		if !isFetch && !isAxios {
			continue
		}
		u, _ := d.res.Arg(c.Args[0], c.Func)
		if u == "" {
			continue
		}
		params := d.jsParams(f)
		for i, p := range params {
			// The parameter carries the route when it is the end of the URL
			// («${BASE}${path}»); «/invoices/${id}/void» has an id in it.
			if p == "" || !strings.HasSuffix(u, "${"+p+"}") {
				continue
			}
			w := jsWrapper{arg: i, param: p, tmpl: u, fn: f.ID}
			if inst && d.jsInst[recv] != "" && !strings.Contains(u, "://") {
				w.tmpl = strings.TrimRight(d.jsInst[recv], "/") + "/" + strings.TrimLeft(u, "/")
			}
			if v := httpVerbs[strings.ToLower(c.Name)]; v != "" && !isFetch {
				w.method = v
			} else if len(c.Args) > 1 {
				if m := methodInOpts.FindStringSubmatch(c.Args[1].Value); m != nil {
					w.method = strings.ToUpper(m[1])
				}
			}
			d.jsWrap[f.Name] = w
			break
		}
	}
	// …and it is a wrapper when a caller hands it a route: api("/orders").
	// getUser(id) passes an id to a function that knows its own route.
	routed := map[string]bool{}
	for _, c := range d.in.Facts.Calls {
		w, ok := d.jsWrap[c.Name]
		if !ok || !isJSPath(c.Path) || len(c.Args) <= w.arg {
			continue
		}
		if a := c.Args[w.arg]; (a.Kind == "string" || a.Kind == "template") && strings.Contains(a.Value, "/") {
			routed[c.Name] = true
		}
	}
	for name := range d.jsWrap {
		if !routed[name] {
			delete(d.jsWrap, name)
		}
	}
}

// jsClientCall reads a call made through one of the repo's own clients.
// It returns the URL argument, the method and the base to put before it.
func (d *detector) jsClientCall(c model.Call, recv string) (arg model.Arg, method, base string, ok bool) {
	lname := strings.ToLower(c.Name)
	objURL := func(a model.Arg) (model.Arg, bool) {
		if a.Kind != "object" {
			return model.Arg{}, false
		}
		m := jsURLPropRe.FindStringSubmatch(a.Value)
		if m == nil {
			return model.Arg{}, false
		}
		if m[3] != "" {
			return model.Arg{Kind: "template", Value: m[3]}, true
		}
		return model.Arg{Kind: "string", Value: m[1] + m[2]}, true
	}
	optMethod := func(a model.Arg) string {
		if m := methodInOpts.FindStringSubmatch(a.Value); m != nil {
			return strings.ToUpper(m[1])
		}
		return ""
	}
	instBase, inst := d.jsInst[recv]
	if !inst && c.Callee != "" && !strings.Contains(c.Callee, ".") {
		instBase, inst = d.jsInst[c.Callee] // api({ url, method })
	}
	switch {
	// A wrapper of the repo: api("/orders"), http.request("/x", { method })
	case d.jsWrap[c.Name].fn != "" && d.jsWrap[c.Name].fn != c.Func && (c.Callee == c.Name || recv == "this" || jsClientish.MatchString(recv)):
		w := d.jsWrap[c.Name]
		if len(c.Args) <= w.arg {
			return arg, "", "", false
		}
		v, _ := d.res.Arg(c.Args[w.arg], c.Func)
		if v == "" {
			v = "${" + c.Args[w.arg].Value + "}"
		}
		method = w.method
		for _, a := range c.Args {
			if m := optMethod(a); m != "" && a.Kind == "object" {
				method = m
			}
		}
		return model.Arg{Kind: "string", Value: strings.ReplaceAll(w.tmpl, "${"+w.param+"}", v)}, method, "", true
	// An instance: api.get("/users"), api({ url: "/users", method: "post" })
	case inst && len(c.Args) > 0 && (httpVerbs[lname] != "" || lname == "request" || c.Callee == recv || !strings.Contains(c.Callee, ".")):
		method = httpVerbs[lname]
		if a, found := objURL(c.Args[0]); found {
			if m := optMethod(c.Args[0]); m != "" {
				method = m
			}
			return a, method, instBase, true
		}
		if c.Args[0].Kind == "object" {
			return arg, "", "", false
		}
		if method == "" && len(c.Args) > 1 {
			method = optMethod(c.Args[1])
		}
		return c.Args[0], method, instBase, true
	// A generated client: client.post({ url: "/api/v1/items" }),
	// __request(OpenAPI, { method: "GET", url: "/api/v1/users" })
	case len(c.Args) > 0 && len(c.Args) <= 3:
		for _, a := range c.Args {
			u, found := objURL(a)
			if !found {
				continue
			}
			method = httpVerbs[lname]
			if m := optMethod(a); m != "" {
				method = m
			}
			if method == "" || !d.generated(c.Path) && !jsClientish.MatchString(c.Callee) {
				return arg, "", "", false
			}
			return u, method, d.jsGenBase, true
		}
	}
	return arg, "", "", false
}
