package config

import (
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// serviceAddrRe: a value that addresses a service (http://…, grpc://…,
// host:port).
var serviceAddrRe = regexp.MustCompile(`^(?i)(https?|grpcs?)://\S+$|^[A-Za-z0-9.-]+:\d{2,5}$`)

// IsServiceAddress reports whether a configuration value is a service address.
func IsServiceAddress(v string) bool {
	return serviceAddrRe.MatchString(strings.Trim(strings.TrimSpace(v), `"'`))
}

// Section is the first section of a configuration key: «DataGateway» in
// «DataGateway:BaseUri», «DataGateway__BaseUri» or «datagateway.base-url».
func Section(key string) string {
	s := key
	for _, sep := range []string{":", "__", "."} {
		if i := strings.Index(s, sep); i > 0 {
			s = s[:i]
		}
	}
	return s
}

var codeExts = map[string]bool{".cs": true, ".java": true, ".kt": true, ".go": true, ".py": true, ".js": true, ".ts": true, ".mjs": true, ".cjs": true, ".tsx": true, ".jsx": true, ".rb": true, ".php": true}

// usedSections finds, for the sections of the keys that hold a service
// address, the first place the repo's own code (tests excluded) reads them:
// GetSection("DataGateway"), config["DataGateway:BaseUri"],
// os.Getenv("DATAGATEWAY_URL"), @Value("${datagateway.url}"), or an options
// class named after it (DataGatewayOptions, DataGatewaySettings). That is
// what ties an address in a settings file to code that calls it.
func usedSections(c model.Config, src map[string][]byte) map[string]model.Evidence {
	secs := map[string]bool{}
	for k, v := range c.Env {
		if IsServiceAddress(v) {
			if s := Section(k); len(s) >= 3 {
				secs[s] = true
			}
		}
	}
	if len(secs) == 0 {
		return nil
	}
	paths := make([]string, 0, len(src))
	for p := range src {
		if codeExts[strings.ToLower(filepath.Ext(p))] && !symbols.IsTestPath(p) {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	out := map[string]model.Evidence{}
	for s := range secs {
		q := regexp.QuoteMeta(s)
		q2 := "[\"'`]"
		// Strongest first: the key path, a type named after the section with
		// a client/options role, an address env var, the bare section name.
		levels := []*regexp.Regexp{
			regexp.MustCompile(`(?i)` + q2 + `(?:\$\{)?` + q + `(?::|__|\.)\w`),
			regexp.MustCompile(`(?i)\b` + q + `(?:Options|Settings|Config|Configuration|Client|HttpClient|HealthCheck|Proxy|Api|Service)\b`),
			regexp.MustCompile(`(?i)` + q2 + q + `_(?:URL|URI|HOST|ADDR|ADDRESS|ENDPOINT|BASE_?URL|BASE_?URI)` + q2),
			regexp.MustCompile(`(?i)` + q2 + q + q2),
		}
	search:
		for _, re := range levels {
			for _, p := range paths {
				if ev, ok := firstCodeMatch(re, src[p]); ok {
					ev.Path = p
					out[strings.ToLower(s)] = ev
					break search
				}
			}
		}
	}
	return out
}

// firstCodeMatch is the first line matching re that is not a comment.
func firstCodeMatch(re *regexp.Regexp, b []byte) (model.Evidence, bool) {
	if !re.Match(b) {
		return model.Evidence{}, false
	}
	for n, l := range strings.Split(string(b), "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "//") || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "*") || strings.HasPrefix(t, "/*") {
			continue
		}
		if re.MatchString(l) {
			if len(t) > 200 {
				t = t[:200]
			}
			return model.Evidence{Line: n + 1, Snippet: t}, true
		}
	}
	return model.Evidence{}, false
}
