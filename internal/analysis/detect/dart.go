package detect

import (
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// dartHTTPRecv: receivers that are an HTTP client in Dart («http» of
// package:http, a Dio instance, a client field).
var dartHTTPRecv = regexp.MustCompile(`(?i)(http|dio|client|api|chopper)$`)

// dartURL returns the URL argument of an HTTP call of Dart: «http.get(
// Uri.parse('$base/users'))», «dio.post('/orders', data: …)», «client.get(
// Uri.https('api.acme.com', '/v1/items'))».
func dartURL(c model.Call, recv string) (model.Arg, bool) {
	if httpVerbs[strings.ToLower(c.Name)] == "" || len(c.Args) == 0 || !dartHTTPRecv.MatchString(recv) {
		return model.Arg{}, false
	}
	return dartURI(c.Args[0])
}

// dartURI unwraps the Uri constructors around an address.
func dartURI(a model.Arg) (model.Arg, bool) {
	switch a.Kind {
	case "string", "template", "concat", "ident":
		return a, true
	case "call":
		callee := strings.Join(strings.Fields(a.Value), "")
		switch {
		case strings.HasPrefix(callee, "Uri.parse(") && len(a.Parts) > 0:
			return dartURI(a.Parts[0])
		case (strings.HasPrefix(callee, "Uri.https(") || strings.HasPrefix(callee, "Uri.http(")) && len(a.Parts) > 0:
			scheme := "https://"
			if strings.HasPrefix(callee, "Uri.http(") {
				scheme = "http://"
			}
			host, path := a.Parts[0], model.Arg{Kind: "string"}
			if len(a.Parts) > 1 && a.Parts[1].Key == "" {
				path = a.Parts[1]
			}
			if path.Kind != "string" && path.Kind != "template" {
				path = model.Arg{Kind: "string"}
			}
			sep := ""
			if path.Value != "" && !strings.HasPrefix(path.Value, "/") {
				sep = "/"
			}
			switch host.Kind {
			case "string":
				kind := "string"
				if path.Kind == "template" {
					kind = "template"
				}
				return model.Arg{Kind: kind, Value: scheme + host.Value + sep + path.Value}, true
			case "ident":
				// The host is a constant or a setting: its value decides.
				return model.Arg{Kind: "template", Value: "${" + host.Value + "}" + sep + path.Value}, true
			}
		}
	}
	return model.Arg{}, false
}
