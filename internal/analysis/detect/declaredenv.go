package detect

import (
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// A program reads the address of what it calls from its environment, and
// the deployment files say what each program is started with:
//
//	requests.post(app.config["TRANSACTIONS_URI"])    # http://{TRANSACTIONS_API_ADDR}/transactions
//	TRANSACTIONS_API_ADDR: "ledgerwriter:8080"       # the ConfigMap of the frontend
//
// The value is the one declared for the program whose code makes the call;
// when no declaration can be tied to that code, the one every declaration
// agrees on.

// declaredValue returns what the deployment declares for a variable read
// in a file.
func (d *detector) declaredValue(file, key string) string {
	best, bestLen := "", -1
	all := map[string]bool{}
	for _, s := range d.in.Config.Services {
		v := s.Env[key]
		if v == "" {
			continue
		}
		all[v] = true
		n := -1
		if s.Dir != "" && (strings.HasPrefix(file, s.Dir+"/")) {
			n = len(s.Dir)
		} else if s.Dir == "" {
			// A manifest names the program; its code is the directory of that name.
			for _, name := range append([]string{s.Name}, s.Aliases...) {
				if i := strings.Index("/"+file, "/"+name+"/"); i >= 0 && i+len(name) > n {
					n = i + len(name)
				}
			}
		}
		if n > bestLen {
			best, bestLen = v, n
		}
	}
	if bestLen >= 0 {
		return best
	}
	if len(all) == 1 {
		for v := range all {
			return v
		}
	}
	return ""
}

// hostOrigins marks the calls whose host is the fallback of a variable no
// configuration sets: the code says where it would go by default, not where
// it goes once deployed.
func (d *detector) hostOrigins() {
	if len(d.res.Defaults) == 0 {
		return
	}
	byHost := map[string]string{}
	vals := make([]string, 0, len(d.res.Defaults))
	for v := range d.res.Defaults {
		vals = append(vals, v)
	}
	sort.Strings(vals)
	for _, v := range vals {
		u := v
		if !strings.Contains(u, "://") {
			u = "http://" + u
		}
		if h, _, _ := SplitURL(u); h != "" {
			if _, ok := byHost[h]; !ok {
				byHost[h] = d.res.Defaults[v]
			}
		}
	}
	for i := range d.out.Outbounds {
		o := &d.out.Outbounds[i]
		if key, ok := byHost[o.Host]; ok && o.Host != "" {
			o.HostFrom = "valor por defecto de " + key
		}
	}
}

// declaredEnv resolves the calls whose address is a variable of the
// program's declared environment.
func (d *detector) declaredEnv() {
	if len(d.in.Config.Services) == 0 {
		return
	}
	for i := range d.out.Outbounds {
		o := &d.out.Outbounds[i]
		if o.Kind != model.OutHTTP && o.Kind != model.OutGRPC || o.Host != "" || o.System != "" || o.BaseRef == "" {
			continue
		}
		v := d.declaredValue(o.Evidence.Path, lastSeg(o.BaseRef))
		if v == "" || strings.Contains(v, "${") {
			continue
		}
		if !strings.Contains(v, "://") {
			v = "http://" + v
		}
		host, base, _ := SplitURL(v)
		if host == "" {
			continue
		}
		o.Host, o.Resolved, o.BaseRef = host, true, ""
		if o.Kind == model.OutHTTP {
			if b := strings.Trim(base, "/"); b != "" && !strings.HasPrefix(strings.Trim(o.Route, "/"), b) {
				o.Route = DisplayRoute("/" + b + "/" + strings.TrimLeft(o.Route, "/"))
			}
			if o.Route == "" {
				o.Route = "/"
			}
			o.RouteKey = NormalizeRoute(o.Route)
		}
	}
}
