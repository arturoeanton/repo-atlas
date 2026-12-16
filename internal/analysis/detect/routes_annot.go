package detect

import (
	"path/filepath"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Annotation-declared routes: Spring MVC, JAX-RS, Micronaut, ASP.NET Core and
// legacy ASP.NET MVC / Web API, WCF/ASMX, NestJS, FastAPI and Flask.

var jaxrsVerbs = map[string]bool{"GET": true, "POST": true, "PUT": true, "DELETE": true, "PATCH": true, "HEAD": true, "OPTIONS": true}

func isJVM(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".java", ".kt", ".kts", ".groovy":
		return true
	}
	return false
}

// funcAnnotations returns the annotations of a function (by TargetFunc).
func (d *detector) funcAnnotations(fid string) []model.Annotation {
	if d.annByFunc == nil {
		d.annByFunc = map[string][]model.Annotation{}
		for _, a := range d.in.Facts.Annotations {
			if a.TargetKind == "function" && a.TargetFunc != "" {
				d.annByFunc[a.TargetFunc] = append(d.annByFunc[a.TargetFunc], a)
			}
		}
	}
	return d.annByFunc[fid]
}

// allStrings returns every string of the matching arguments: "/a",
// {"/a", "/b"}, ["/a"], constants.
func allStrings(r *Resolver, args []model.Arg, funcID string, keys ...string) []string {
	want := map[string]bool{}
	for _, k := range keys {
		want[k] = true
	}
	var out []string
	for _, a := range args {
		if !want[a.Key] {
			continue
		}
		switch a.Kind {
		case "string", "ident", "template", "concat":
			if v, _ := r.Arg(a, funcID); v != "" && !strings.HasPrefix(v, "${") {
				out = append(out, v)
			}
		case "list":
			if qs := quotedAllRe.FindAllStringSubmatch(a.Value, -1); len(qs) > 0 {
				for _, q := range qs {
					out = append(out, q[1])
				}
				continue
			}
			for _, part := range strings.Split(strings.Trim(a.Value, "{}[]() "), ",") {
				if v, ok := r.Ident(strings.TrimSpace(part), funcID); ok {
					out = append(out, v)
				}
			}
		}
	}
	return out
}

func orRoot(xs []string) []string {
	if len(xs) == 0 {
		return []string{""}
	}
	return xs
}

// classPrefixes returns every prefix declared by a class annotation
// (@RequestMapping({"/a", "/b"}), [Route("x")] repeated).
func (d *detector) classPrefixes(path, class string, annots ...string) []string {
	var out []string
	for _, ca := range d.classAnnotations(path, class) {
		for _, an := range annots {
			if lastSeg(ca.Name) == an {
				out = append(out, allStrings(d.res, ca.Args, "", "", "value", "path", "Template")...)
			}
		}
	}
	return out
}

// classesNamed returns the class declarations with a name (several files may
// declare partial classes or homonyms).
func (d *detector) classesNamed(name string) []model.Class {
	if d.classByName == nil {
		d.classByName = map[string][]model.Class{}
		d.subclasses = map[string][]model.Class{}
		for _, c := range d.in.Facts.Classes {
			d.classByName[c.Name] = append(d.classByName[c.Name], c)
			for _, b := range c.Bases {
				d.subclasses[lastSeg(b)] = append(d.subclasses[lastSeg(b)], c)
			}
		}
	}
	return d.classByName[name]
}

// inheritedPrefixes returns the route prefixes declared on the nearest base
// class or interface of a class (Spring @RequestMapping on an interface the
// controller implements, ASP.NET [Route] on an abstract base controller).
func (d *detector) inheritedPrefixes(class string, depth int, annots ...string) []string {
	if depth > 4 {
		return nil
	}
	for _, c := range d.classesNamed(class) {
		for _, b := range c.Bases {
			for _, bc := range d.classesNamed(lastSeg(b)) {
				if ps := d.classPrefixes(bc.Path, bc.Name, annots...); len(ps) > 0 {
					return ps
				}
			}
			if ps := d.inheritedPrefixes(lastSeg(b), depth+1, annots...); len(ps) > 0 {
				return ps
			}
		}
	}
	return nil
}

// concreteSubclasses lists the classes that extend or implement a class,
// following abstract intermediates (classes that are themselves extended).
func (d *detector) concreteSubclasses(class string, depth int) []model.Class {
	d.classesNamed(class)
	if depth > 4 {
		return nil
	}
	var out []model.Class
	for _, sc := range d.subclasses[class] {
		if sc.Name == class {
			continue
		}
		if deeper := d.concreteSubclasses(sc.Name, depth+1); len(deeper) > 0 {
			out = append(out, deeper...)
			continue
		}
		out = append(out, sc)
	}
	return out
}

// methodOf finds the method of a class by name (an override), or "".
func (d *detector) methodOf(class, name string) string {
	for _, f := range d.byName[strings.ToLower(name)] {
		if f.Class == class && f.Name == name && !f.Test {
			return f.ID
		}
	}
	return ""
}

// annotationRoute handles the HTTP route annotations. It reports whether the
// annotation was a route annotation.
func (d *detector) annotationRoute(a model.Annotation) bool {
	name := lastSeg(a.Name)
	full := a.Name
	ev := d.ev(a.Path, a.Line)
	add := func(method, route, fw, conf string) {
		d.addEntry(model.Entry{Kind: model.EntryHTTP, Method: method, Route: DisplayRoute(route), Handler: a.Target, HandlerFunc: a.TargetFunc, Framework: fw, Confidence: conf, Evidence: ev})
	}
	switch {
	// Spring @GetMapping/@PostMapping/@RequestMapping (multiple paths and methods)
	case strings.HasSuffix(name, "Mapping") && !strings.HasSuffix(a.Path, ".cs"):
		var methods []string
		if name == "RequestMapping" {
			for _, x := range a.Args {
				if x.Key == "method" {
					for _, part := range strings.Split(strings.Trim(x.Value, "{}[] "), ",") {
						if v := httpVerbs[strings.ToLower(lastSeg(strings.TrimSpace(part)))]; v != "" {
							methods = append(methods, v)
						}
					}
				}
			}
			if len(methods) == 0 {
				methods = []string{"ANY"}
			}
		} else if v := verbFromName(name); v != "" {
			methods = []string{v}
		} else {
			return false
		}
		paths := orRoot(allStrings(d.res, a.Args, a.TargetFunc, "", "value", "path"))
		// Mappings declared on an interface or an abstract base controller
		// are served by the concrete controllers that inherit them, under
		// their own @RequestMapping (or the inherited one).
		if subs := d.concreteSubclasses(a.Class, 0); len(subs) > 0 {
			own := d.classPrefixes(a.Path, a.Class, "RequestMapping")
			for _, sc := range subs {
				pres := d.classPrefixes(sc.Path, sc.Name, "RequestMapping")
				if len(pres) == 0 {
					pres = own
				}
				hf, h := d.methodOf(sc.Name, a.Target), sc.Name+"."+a.Target
				if hf == "" {
					hf, h = a.TargetFunc, a.Class+"."+a.Target
				}
				for _, pre := range orRoot(pres) {
					for _, p := range paths {
						for _, m := range methods {
							d.addEntry(model.Entry{Kind: model.EntryHTTP, Method: m, Route: DisplayRoute(joinRoute(pre, p)), Handler: h, HandlerFunc: hf, Framework: "Spring", Evidence: ev})
						}
					}
				}
			}
			return true
		}
		pres := d.classPrefixes(a.Path, a.Class, "RequestMapping")
		if len(pres) == 0 {
			pres = d.inheritedPrefixes(a.Class, 0, "RequestMapping")
		}
		for _, pre := range orRoot(pres) {
			for _, p := range paths {
				for _, m := range methods {
					add(m, joinRoute(pre, p), "Spring", "")
				}
			}
		}
		return true
	// JAX-RS / Quarkus / Jersey: @GET + @Path on the method and the class.
	case isJVM(a.Path) && jaxrsVerbs[name]:
		sub := ""
		for _, x := range d.funcAnnotations(a.TargetFunc) {
			if lastSeg(x.Name) == "Path" {
				sub, _ = firstString(d.res, x.Args, a.TargetFunc, "", "value")
			}
		}
		app := ""
		for _, x := range d.in.Facts.Annotations {
			if x.TargetKind == "class" && lastSeg(x.Name) == "ApplicationPath" {
				app, _ = firstString(d.res, x.Args, "", "", "value")
			}
		}
		for _, pre := range orRoot(d.classPrefixes(a.Path, a.Class, "Path")) {
			add(name, joinPrefix(joinPrefix(app, pre), sub), "JAX-RS", "")
		}
		return true
	// ASP.NET Core [HttpGet("x")], [AcceptVerbs("GET", "HEAD")]
	case strings.HasSuffix(a.Path, ".cs") && (strings.HasPrefix(name, "Http") && verbFromName(name) != "" || name == "AcceptVerbs"):
		methods := []string{verbFromName(name)}
		if name == "AcceptVerbs" {
			methods = nil
			for _, v := range allStrings(d.res, a.Args, a.TargetFunc, "") {
				methods = append(methods, strings.ToUpper(v))
			}
		}
		var tmpls []string
		if name == "AcceptVerbs" {
			tmpls = allStrings(d.res, a.Args, a.TargetFunc, "Route")
		} else {
			tmpls = allStrings(d.res, a.Args, a.TargetFunc, "", "template", "Template")
		}
		if len(tmpls) == 0 {
			for _, x := range d.funcAnnotations(a.TargetFunc) {
				if lastSeg(x.Name) == "Route" {
					tmpls = append(tmpls, allStrings(d.res, x.Args, a.TargetFunc, "", "template", "Template")...)
				}
			}
		}
		for _, r := range d.aspnetRoutes(a.Path, a.Class, a.Target, tmpls) {
			for _, m := range methods {
				add(m, r, "ASP.NET", "")
			}
		}
		return true
	// ASP.NET [Route("x")] on an action without a verb attribute: any verb.
	case strings.HasSuffix(a.Path, ".cs") && name == "Route":
		for _, x := range d.funcAnnotations(a.TargetFunc) {
			n := lastSeg(x.Name)
			if strings.HasPrefix(n, "Http") && verbFromName(n) != "" || n == "AcceptVerbs" {
				return true // the verb attribute emits it
			}
		}
		for _, r := range d.aspnetRoutes(a.Path, a.Class, a.Target, allStrings(d.res, a.Args, a.TargetFunc, "", "template", "Template")) {
			add("ANY", r, "ASP.NET", "")
		}
		return true
	// WCF [OperationContract] and ASMX [WebMethod]: SOAP operations.
	case strings.HasSuffix(a.Path, ".cs") && (name == "OperationContract" || name == "WebMethod"):
		if name == "WebMethod" {
			add("SOAP", "/"+a.Class+".asmx/"+a.Target, "ASMX", "")
			return true
		}
		svc := strings.TrimPrefix(a.Class, "I")
		e := model.Entry{Kind: model.EntryHTTP, Method: "SOAP", Route: DisplayRoute("/" + svc + "/" + a.Target), Handler: a.Target, HandlerFunc: a.TargetFunc, Framework: "WCF", Evidence: ev}
		// The implementation of the contract method (class : IContract).
		for _, cl := range d.in.Facts.Classes {
			for _, b := range cl.Bases {
				if lastSeg(b) == a.Class {
					for _, f := range d.byName[strings.ToLower(a.Target)] {
						if f.Class == cl.Name {
							e.HandlerFunc, e.Handler = f.ID, cl.Name+"."+f.Name
						}
					}
				}
			}
		}
		d.addEntry(e)
		return true
	// NestJS @Get(':id') in @Controller('users'); Micronaut @Get in @Controller("/x").
	case !strings.Contains(full, ".") && (httpVerbs[strings.ToLower(name)] != "" || name == "All") && name != strings.ToLower(name):
		p, _ := firstString(d.res, a.Args, a.TargetFunc, "", "value", "uri")
		m := httpVerbs[strings.ToLower(name)]
		if name == "All" {
			m = "ANY"
		}
		if isJVM(a.Path) {
			add(m, joinRoute(d.classPrefix(a.Path, a.Class, "Controller"), p), "Micronaut", "")
			return true
		}
		gp, exclude := d.nestGlobal(a.Path)
		local := joinRoute(d.classPrefix(a.Path, a.Class, "Controller"), p)
		if exclude[strings.Trim(local, "/")] {
			gp = ""
		}
		vers := []string{""}
		if d.nestURIVersioning(a.Path) {
			if vs := d.nestVersions(a); len(vs) > 0 {
				vers = vs
			}
		}
		for _, v := range vers {
			pre := gp
			if v != "" {
				pre = joinPrefix(gp, "v"+v)
			}
			add(m, joinRoute(pre, local), "NestJS", "")
		}
		return true
	// FastAPI / Flask: @app.get("/x"), @router.post, @app.route("/x", methods=[...])
	case strings.Contains(full, ".") && strings.HasSuffix(a.Path, ".py") && (httpVerbs[strings.ToLower(name)] != "" || name == "route" || name == "api_route"):
		p, _ := firstString(d.res, a.Args, a.TargetFunc, "", "path", "rule")
		pre := d.px.decoratorPrefix(a)
		if p == "" && pre == "" {
			return true
		}
		p = joinPrefix(pre, p)
		methods := []string{httpVerbs[strings.ToLower(name)]}
		fw := d.pyFramework(a.Path)
		if name == "route" || name == "api_route" {
			methods = pyMethodsKw(a.Args)
			if len(methods) == 0 {
				methods = []string{"GET"}
			}
			if name == "route" && fw == "FastAPI" {
				fw = "Flask"
			}
		}
		for _, m := range methods {
			add(m, p, fw, "")
		}
		return true
	}
	return false
}

// pyFramework names the Python web framework imported by a file.
func (d *detector) pyFramework(p string) string {
	fw := "FastAPI"
	for _, im := range d.in.Facts.Imports {
		if im.Path != p {
			continue
		}
		m := strings.ToLower(im.Module)
		switch {
		case m == "fastapi" || strings.HasPrefix(m, "fastapi."):
			return "FastAPI"
		case m == "flask" || strings.HasPrefix(m, "flask"):
			fw = "Flask"
		case strings.HasPrefix(m, "sanic"):
			fw = "Sanic"
		case strings.HasPrefix(m, "litestar"), strings.HasPrefix(m, "starlette"):
			fw = "Starlette"
		}
	}
	return fw
}

// aspnetRoutes composes an action's routes: class [Route] prefixes (with the
// [controller]/[action] tokens), "/" or "~/" templates that ignore them, and
// the conventional {controller}/{action} route when the controller has no
// attribute route.
func (d *detector) aspnetRoutes(path, class, action string, tmpls []string) []string {
	ctrl := strings.ToLower(strings.TrimSuffix(class, "Controller"))
	tok := strings.NewReplacer("[controller]", ctrl, "[Controller]", ctrl, "[action]", strings.ToLower(action), "[Action]", strings.ToLower(action))
	pres := d.classPrefixes(path, class, "Route", "RoutePrefix")
	if len(pres) == 0 {
		pres = d.inheritedPrefixes(class, 0, "Route", "RoutePrefix")
	}
	var out []string
	if len(tmpls) == 0 {
		if len(pres) == 0 {
			return []string{conventionalRoute(ctrl, action)}
		}
		for _, p := range pres {
			out = append(out, tok.Replace(joinRoute(p, "")))
		}
		return out
	}
	for _, t := range tmpls {
		if strings.HasPrefix(t, "/") || strings.HasPrefix(t, "~/") {
			out = append(out, tok.Replace("/"+strings.TrimLeft(strings.TrimPrefix(t, "~"), "/")))
			continue
		}
		if len(pres) == 0 {
			// No controller route: the template is relative to the root.
			out = append(out, tok.Replace(joinRoute("", t)))
			continue
		}
		for _, p := range pres {
			out = append(out, tok.Replace(joinRoute(p, t)))
		}
	}
	return out
}

func conventionalRoute(ctrl, action string) string {
	if strings.EqualFold(action, "Index") {
		return "/" + ctrl
	}
	return "/" + ctrl + "/" + strings.ToLower(action)
}

var mvcBases = map[string]string{"Controller": "ASP.NET MVC", "AsyncController": "ASP.NET MVC", "ApiController": "ASP.NET Web API"}

// aspnetConventional adds the actions of controllers routed by convention
// (legacy System.Web.Mvc, MapControllerRoute / MapRoute "{controller}/{action}"
// and Web API 2 "api/{controller}"): public methods without route attributes.
// MVC actions answer GET unless they carry a verb attribute (emitted by
// annotationRoute); Web API actions take the verb from the name prefix.
func (d *detector) aspnetConventional() {
	for _, cl := range d.in.Facts.Classes {
		if !strings.HasSuffix(cl.Path, ".cs") || !strings.HasSuffix(cl.Name, "Controller") || len(d.classPrefixes(cl.Path, cl.Name, "Route", "RoutePrefix")) > 0 || len(d.inheritedPrefixes(cl.Name, 0, "Route", "RoutePrefix")) > 0 {
			continue
		}
		fw := ""
		for _, b := range cl.Bases {
			if f, ok := mvcBases[lastSeg(b)]; ok {
				fw = f
			}
		}
		if fw == "" {
			continue
		}
		ctrl := strings.ToLower(strings.TrimSuffix(cl.Name, "Controller"))
		lines := strings.Split(string(d.in.Sources[cl.Path]), "\n")
		for _, f := range d.in.Facts.Functions {
			if f.Path != cl.Path || f.Class != cl.Name || f.Name == cl.Name || f.Test || !publicMethod(lines, f) {
				continue
			}
			skip := false
			for _, x := range d.funcAnnotations(f.ID) {
				n := lastSeg(x.Name)
				if n == "NonAction" || n == "Route" || n == "AcceptVerbs" || strings.HasPrefix(n, "Http") && verbFromName(n) != "" || n == "ChildActionOnly" {
					skip = true
				}
			}
			if skip || f.Name == "Dispose" {
				continue
			}
			e := model.Entry{Kind: model.EntryHTTP, Method: "GET", Route: DisplayRoute(conventionalRoute(ctrl, f.Name)), Handler: f.Name, HandlerFunc: f.ID, Framework: fw, Confidence: model.ConfMedium, Evidence: d.ev(f.Path, f.Start)}
			if fw == "ASP.NET Web API" {
				e.Method = "POST"
				for _, v := range []string{"Get", "Post", "Put", "Delete", "Patch"} {
					if strings.HasPrefix(f.Name, v) {
						e.Method = strings.ToUpper(v)
					}
				}
				e.Route = DisplayRoute("/api/" + ctrl)
			}
			d.addEntry(e)
		}
	}
}

// publicMethod reports whether a C# method's signature line is public (and
// not an override of a framework hook).
func publicMethod(lines []string, f model.Function) bool {
	for i := f.Start - 1; i < f.End && i < len(lines) && i < f.Start+8; i++ {
		l := lines[i]
		if !strings.Contains(l, f.Name+"(") && !strings.Contains(l, f.Name+"<") {
			continue
		}
		return strings.Contains(" "+l, " public ") && !strings.Contains(l, " override ") && !strings.Contains(l, " static ")
	}
	return false
}
