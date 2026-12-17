package detect

import (
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// What a .NET program registers at startup says where its clients go:
//
//	services.AddHttpClient<CatalogService>(o => o.BaseAddress = new("https+http://catalog-api"));
//	services.AddGrpcClient<Basket.BasketClient>(o => o.Address = new("http://basket-api"));
//	builder.AddNpgsqlDbContext<CatalogContext>("catalogdb");
//
// The typed client's calls («httpClient.GetAsync("api/catalog/items")»
// inside CatalogService) carry no host of their own: it is the address
// registered for the class.

var (
	csTypedHTTPRe = regexp.MustCompile(`AddHttpClient\s*<\s*(?:([\w.]+)\s*,\s*)?([\w.]+)\s*>\s*\(([^;]{0,500})`)
	csNamedHTTPRe = regexp.MustCompile(`AddHttpClient\s*\(\s*"([^"]+)"\s*,([^;]{0,500})`)
	csBaseAddrRe  = regexp.MustCompile(`(?:BaseAddress|Address)\s*=\s*new\s*(?:System\.)?(?:Uri\s*)?\(\s*([^;]{1,200}?)\s*\)\s*(?:[;,)}]|$)`)
	csCreateRe    = regexp.MustCompile(`CreateClient\s*\(\s*"([^"]+)"`)
	csGrpcRegRe   = regexp.MustCompile(`AddGrpcClient\s*<\s*([\w.]+)\s*>\s*\(([^;]{0,500})`)
	// builder.AddNpgsqlDbContext<Ctx>("catalogdb"), AddRedisClient("redis"),
	// UseNpgsql(config.GetConnectionString("Orders")): the name of the
	// connection, never a connection string written in place.
	// Registrations that connect without naming a connection.
	csCacheRegRe = regexp.MustCompile(`\.\s*Add(?:StackExchangeRedisCache|DistributedRedisCache|RedisDistributedCache|RedisOutputCache|StackExchangeRedisOutputCache)\s*\(`)
	csConnRegRe  = regexp.MustCompile(`\.\s*(?:Add(?:Keyed|Azure)?(Npgsql|Postgre\w*|SqlServer|MySql|Sqlite|Oracle|Redis|Mongo\w*|Cosmos\w*)\w*\s*(?:<[^>()]*>)?\s*\(\s*(?:connectionName:\s*)?|Use(Npgsql|SqlServer|MySql|Sqlite|Oracle)\w*\s*\(\s*[^;"]{0,120}?GetConnectionString\(\s*)"([A-Za-z][\w.\-]{0,60})"`)
	csSchemeRe   = regexp.MustCompile(`^[a-z]+\+([a-z]+://)`)
	csConnKinds  = map[string]string{"npgsql": "postgres", "postgre": "postgres", "sqlserver": "sqlserver", "mysql": "mysql", "sqlite": "sqlite", "oracle": "oracle",
		"redis": "redis", "mongo": "mongodb", "cosmos": "cosmosdb"}
)

// csAddress resolves the expression given to «new Uri(…)»: a literal, a
// constant, a setting.
func (d *detector) csAddress(expr string) string {
	expr = strings.TrimSpace(expr)
	if len(expr) >= 2 && strings.HasPrefix(expr, `"`) && strings.HasSuffix(expr, `"`) && !strings.Contains(expr[1:len(expr)-1], `"`) {
		return csSchemeRe.ReplaceAllString(expr[1:len(expr)-1], "$1") // «https+http://x»: Aspire service discovery
	}
	if k := symbols.EnvKey(expr); k != "" {
		if v, ok := d.res.envValue(k); ok {
			return csSchemeRe.ReplaceAllString(v, "$1")
		}
		return "${" + k + "}"
	}
	if csIdentRe.MatchString(expr) {
		if v, ok := d.res.Ident(expr, ""); ok {
			return csSchemeRe.ReplaceAllString(v, "$1")
		}
	}
	return ""
}

// csArgs returns the text of an argument list from just after its opening
// parenthesis to the one that closes it (bounded).
func csArgs(src string, from int) string {
	depth := 1
	for i := from; i < len(src) && i < from+3000; i++ {
		switch src[i] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return src[from:i]
			}
		}
	}
	return src[from:min(len(src), from+500)]
}

var csIdentRe = regexp.MustCompile(`^[A-Za-z_][\w.]*$`)

// csRegistrations reads the startup registrations of the C# programs: gRPC
// clients (before the calls are matched to them) and the databases each
// program connects to.
func (d *detector) csRegistrations() {
	d.csHTTP = map[string]string{}
	d.csHTTPNamed = map[string]string{}
	for p, b := range d.in.Sources {
		if !strings.HasSuffix(p, ".cs") || symbols.IsTestPath(p) || d.generated(p) {
			continue
		}
		src := string(b)
		if strings.Contains(src, "DistributedApplication.CreateBuilder") {
			continue // the Aspire host declares the deployment; it connects to nothing
		}
		line := func(off int) int { return 1 + strings.Count(src[:off], "\n") }
		for _, m := range csTypedHTTPRe.FindAllStringSubmatchIndex(src, -1) {
			// A lambda with a block has statements: the whole argument list.
			reg := csArgs(src, m[6])
			if a := csBaseAddrRe.FindStringSubmatch(reg); a != nil {
				addr := d.csAddress(a[1])
				if addr == "" {
					addr = d.csOptionAddress(a[1], reg)
				}
				if addr != "" {
					d.csHTTP[lastSeg(src[m[4]:m[5]])] = addr
					if m[2] >= 0 {
						d.csHTTP[lastSeg(src[m[2]:m[3]])] = addr
					}
				}
			}
		}
		for _, m := range csNamedHTTPRe.FindAllStringSubmatch(src, -1) {
			if a := csBaseAddrRe.FindStringSubmatch(m[2]); a != nil {
				if addr := d.csAddress(a[1]); addr != "" {
					d.csHTTPNamed[m[1]] = addr
				}
			}
		}
		for _, m := range csGrpcRegRe.FindAllStringSubmatchIndex(src, -1) {
			svc := strings.TrimSuffix(lastSeg(src[m[2]:m[3]]), "Client")
			if svc == "" || isGRPCInfra(svc) {
				continue
			}
			ev := d.ev(p, line(m[0]))
			host := ""
			if a := csBaseAddrRe.FindStringSubmatch(src[m[4]:m[5]]); a != nil {
				host, _, _ = SplitURL(d.csAddress(a[1]))
			}
			d.addClient(svc, ev)
			d.grpcHost[svc] = host
			d.addOut(model.Outbound{Kind: model.OutGRPC, Service: svc, Host: host, Resolved: true, Evidence: ev})
		}
		for _, m := range csCacheRegRe.FindAllStringIndex(src, -1) {
			d.addOut(model.Outbound{Kind: model.OutDB, DB: "redis", Method: "conexión", Resolved: true, Evidence: d.ev(p, line(m[0]))})
		}
		// The connection a program registers is a fact of its code even when
		// a framework runs the queries (ASP.NET Identity, a hosted worker).
		for _, m := range csConnRegRe.FindAllStringSubmatchIndex(src, -1) {
			what := ""
			if m[2] >= 0 {
				what = src[m[2]:m[3]]
			} else if m[4] >= 0 {
				what = src[m[4]:m[5]]
			}
			kind := ""
			for k, v := range csConnKinds {
				if strings.HasPrefix(strings.ToLower(what), k) {
					kind = v
				}
			}
			if kind == "" {
				continue
			}
			d.addOut(model.Outbound{Kind: model.OutDB, DB: kind, Method: "conexión", Store: src[m[6]:m[7]], Resolved: true, Evidence: d.ev(p, line(m[0]))})
		}
	}
}

var (
	csOptTypeRe = regexp.MustCompile(`IOptions(?:Monitor|Snapshot)?\s*<\s*([\w.]+)\s*>`)
	csOptPropRe = regexp.MustCompile(`^_?\w+(?:\s*\.\s*(?:Value|CurrentValue))?\s*\.\s*(\w+)\b`)
	// AddOptions<T>().BindConfiguration(X), Configure<T>(cfg.GetSection(X)),
	// cfg.GetSection(X).Get<T>(): the section of the settings T is read from.
	csOptBindRe = regexp.MustCompile(`(?:AddOptions|Configure)\s*<\s*([\w.]+)\s*>\s*\(\s*[^;]{0,120}?(?:BindConfiguration|GetSection)\s*\(\s*("[^"]+"|[\w.]+)\s*\)|GetSection\s*\(\s*("[^"]+"|[\w.]+)\s*\)\s*\.\s*Get\s*<\s*([\w.]+)\s*>`)
)

// csOptionSections maps each options class to the section of the settings
// the program binds it to.
func (d *detector) csOptionSections() map[string]string {
	if d.csOptSect != nil {
		return d.csOptSect
	}
	d.csOptSect = map[string]string{}
	for p, b := range d.in.Sources {
		if !strings.HasSuffix(p, ".cs") || symbols.IsTestPath(p) || d.generated(p) {
			continue
		}
		for _, m := range csOptBindRe.FindAllStringSubmatch(string(b), -1) {
			typ, sec := m[1], m[2]
			if typ == "" {
				typ, sec = m[4], m[3]
			}
			if strings.HasPrefix(sec, `"`) {
				sec = strings.Trim(sec, `"`)
			} else if v, ok := d.res.Ident(sec, ""); ok {
				sec = v // InventoryApiOptions.SectionName
			} else {
				continue
			}
			if sec != "" && !strings.ContainsAny(sec, " ${") {
				d.csOptSect[lastSeg(typ)] = sec
			}
		}
	}
	return d.csOptSect
}

// csOptionAddress resolves an address read from an options object
// («opts.BaseUrl», «_options.Value.BaseUrl») to the setting it is bound to:
// the value the settings files give, or the name of the setting when they
// only give a developer's loopback address. ctx is the code around it, which
// must name exactly one options type.
func (d *detector) csOptionAddress(expr, ctx string) string {
	m := csOptPropRe.FindStringSubmatch(strings.TrimSpace(expr))
	if m == nil {
		return ""
	}
	typ := ""
	for _, t := range csOptTypeRe.FindAllStringSubmatch(ctx, -1) {
		if n := lastSeg(t[1]); typ == "" {
			typ = n
		} else if typ != n {
			return "" // several options in sight: which one is not known
		}
	}
	if typ == "" {
		return ""
	}
	sec := d.csOptionSections()[typ]
	if sec != "" {
		if v, ok := d.res.envValue(sec + ":" + m[1]); ok {
			if host, _, _ := SplitURL(v); host != "" && !loopbackHost(host) {
				return csSchemeRe.ReplaceAllString(v, "$1")
			}
		}
	}
	// What the options class itself gives the property when nothing sets it.
	for _, c := range d.res.consts[m[1]] {
		if c.Func != "" || !d.res.classes[c.Path][strings.ToLower(typ)] {
			continue
		}
		if v, ok := d.res.constValue(c); ok {
			if host, _, _ := SplitURL(v); host != "" && !loopbackHost(host) {
				return v
			}
		}
	}
	if sec == "" {
		return ""
	}
	return "${" + sec + ":" + m[1] + "}"
}

func loopbackHost(h string) bool {
	h = stripPort(strings.ToLower(h))
	return h == "localhost" || h == "127.0.0.1" || h == "0.0.0.0" || h == "::1" || h == "[::1]" || h == "host.docker.internal"
}

// csOwnBaseAddresses reads the address a client class gives its own
// HttpClient («_httpClient.BaseAddress = new Uri(_options.Value.BaseUrl)» in
// its constructor), when no registration already said it.
func (d *detector) csOwnBaseAddresses() {
	if d.csHTTP == nil {
		d.csHTTP = map[string]string{}
	}
	byPath := map[string][]string{}
	for _, c := range d.in.Facts.Classes {
		if strings.HasSuffix(c.Path, ".cs") {
			byPath[c.Path] = append(byPath[c.Path], c.Name)
		}
	}
	for p, b := range d.in.Sources {
		if len(byPath[p]) != 1 || symbols.IsTestPath(p) || d.generated(p) {
			continue // one class per file: whose client it is, is not in doubt
		}
		src := string(b)
		if strings.Contains(src, "AddHttpClient") {
			continue // a startup file: read as registrations
		}
		a := csBaseAddrRe.FindStringSubmatch(src)
		if a == nil || d.csHTTP[byPath[p][0]] != "" {
			continue
		}
		addr := d.csAddress(a[1])
		if addr == "" {
			addr = d.csOptionAddress(a[1], src)
		}
		if addr != "" {
			d.csHTTP[byPath[p][0]] = addr
		}
	}
}

// csClientHosts gives the calls of typed and named HttpClients the address
// their registration declares.
func (d *detector) csClientHosts() {
	d.csOwnBaseAddresses()
	// A class that asks the factory for a named client uses that address.
	named := map[string]string{} // path -> address
	for p, b := range d.in.Sources {
		if !strings.HasSuffix(p, ".cs") || len(d.csHTTPNamed) == 0 {
			continue
		}
		for _, m := range csCreateRe.FindAllSubmatch(b, -1) {
			if addr := d.csHTTPNamed[string(m[1])]; addr != "" {
				named[p] = addr
			}
		}
	}
	for i := range d.out.Outbounds {
		o := &d.out.Outbounds[i]
		if o.Kind != model.OutHTTP || o.Host != "" || o.System != "" || !strings.HasSuffix(o.Evidence.Path, ".cs") {
			continue
		}
		addr := named[o.Evidence.Path]
		if f, ok := d.funcs[o.FromFunc]; ok && d.csHTTP[f.Class] != "" {
			addr = d.csHTTP[f.Class]
		}
		// «$"{_options.Value.BaseUrl}/series/{id}"»: the options the class
		// receives say which setting that is.
		opt := false
		if addr == "" && o.BaseRef != "" && csOptPropRe.MatchString(o.BaseRef) && strings.Contains(o.BaseRef, ".") {
			addr = d.csOptionAddress(o.BaseRef, string(d.in.Sources[o.Evidence.Path]))
			opt = addr != ""
		}
		if addr == "" {
			continue
		}
		host, base, ref := SplitURL(addr)
		switch {
		case host != "":
			o.Host, o.Resolved = host, true
			if opt {
				o.BaseRef = ""
			}
			if b := strings.Trim(base, "/"); b != "" && !strings.HasPrefix(strings.Trim(o.Route, "/"), b) {
				o.Route = DisplayRoute("/" + b + "/" + strings.TrimLeft(o.Route, "/"))
				o.RouteKey = NormalizeRoute(o.Route)
			}
		case ref != "" && (o.BaseRef == "" || opt):
			o.BaseRef = ref
		}
	}
}
