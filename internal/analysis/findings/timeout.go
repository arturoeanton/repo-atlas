package findings

import (
	"path"
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/detect"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// The «HTTP sin timeout» rule reports a call only when the code shows that
// the client it uses has no timeout: the client was built without one, or it
// is the library's default one and the library has none. A client built
// somewhere the analysis cannot see (injected, a field set elsewhere) is not
// reported: it may well have one, and a guess is a false alarm.

type timeoutVerdict int

const (
	timeoutUnknown timeoutVerdict = iota // cannot tell: not reported
	timeoutSet                           // the client or the call has one
	timeoutMissing                       // the code shows there is none
)

var (
	// Go: the package-level helpers and DefaultClient have no timeout.
	goDefaultClientRe = regexp.MustCompile(`^http\.(Get|Post|Head|PostForm|DefaultClient\.\w+)$`)
	goClientLitRe     = regexp.MustCompile(`&?http\.Client\s*\{`)
	// JS/TS: per-call options and axios defaults.
	jsCallTimeoutRe = regexp.MustCompile(`\b(timeout|signal)\s*:`)
	axiosDefaultsRe = regexp.MustCompile(`axios\.defaults\.timeout\s*=`)
	pyTimeoutArgRe  = regexp.MustCompile(`\btimeout\s*=`)
	browserGlobalRe = regexp.MustCompile(`\b(document|window|localStorage|sessionStorage|navigator)\.\w`)
	nodeOnlyRe      = regexp.MustCompile(`\brequire\(\s*['"](?:node:)?(?:http|https|fs|path|child_process|express|axios|node-fetch)['"]|\bprocess\.env\b|from\s+['"](?:node:|express|fastify|@nestjs/)`)
)

// isBrowserScript reports whether a JS/TS file runs in the browser. A Go or
// Python service often serves such files from static/ or public/: they are
// the service's web page, not its outbound calls. A script with no
// package.json above it belongs to no Node project, so the browser loads it
// (jQuery plugins, a hand-written app.js); inside a Node project it is
// browser code when it uses the DOM globals and nothing only Node has.
func isBrowserScript(p string, src []byte, nodeRoots []string) bool {
	switch path.Ext(p) {
	case ".js", ".mjs", ".jsx", ".ts", ".tsx":
	default:
		return false
	}
	s := string(src)
	if nodeOnlyRe.MatchString(s) {
		return false
	}
	inNode := false
	for _, r := range nodeRoots {
		if r == "" || strings.HasPrefix(p, r+"/") {
			inNode = true
			break
		}
	}
	return !inNode || browserGlobalRe.MatchString(s)
}

// callAt finds the call an outbound comes from.
func callAt(calls []model.Call, ev model.Evidence) (model.Call, bool) {
	var best model.Call
	found := false
	for _, c := range calls {
		if c.Path != ev.Path || c.Line != ev.Line {
			continue
		}
		// Prefer the HTTP verb or Do over a nested call on the same line.
		if !found || httpCallNames[c.Name] && !httpCallNames[best.Name] {
			best, found = c, true
		}
	}
	return best, found
}

var httpCallNames = map[string]bool{"Do": true, "Get": true, "Post": true, "Head": true, "PostForm": true, "fetch": true,
	"get": true, "post": true, "put": true, "patch": true, "delete": true, "request": true, "head": true}

// timeoutOf decides, from the code, whether the client of an HTTP call has a
// timeout. body is the source of the calling function; repo is every source.
func timeoutOf(c model.Call, body string, src map[string][]byte) timeoutVerdict {
	switch path.Ext(c.Path) {
	case ".go":
		return goTimeout(c, body, src)
	case ".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx", ".mts", ".cts":
		return jsTimeout(c, src)
	case ".py":
		return pyTimeout(c, src)
	case ".cs":
		return timeoutSet // HttpClient: 100 s unless set otherwise
	case ".java", ".kt":
		return jvmTimeout(src)
	}
	return timeoutUnknown
}

// goTimeout follows the receiver of «x.Do(req)» to the http.Client literal
// that built it: in the same function («client := &http.Client{…}») or in a
// field assignment anywhere in the repo («httpClient: &http.Client{…}»,
// «c.HTTP = &http.Client{…}»). The client has a timeout when that literal
// sets Timeout, or the code later assigns «x.Timeout = …».
func goTimeout(c model.Call, body string, src map[string][]byte) timeoutVerdict {
	if strings.HasPrefix(c.Name, "NewRequest") {
		return timeoutUnknown // the caller resolves the Do of that request
	}
	if goDefaultClientRe.MatchString(c.Callee) {
		return timeoutMissing
	}
	recv := strings.TrimSuffix(c.Callee, "."+c.Name)
	if recv == c.Callee || recv == "" {
		return timeoutUnknown
	}
	name := recv
	if i := strings.LastIndex(recv, "."); i >= 0 {
		name = recv[i+1:]
	}
	if name == "" || !isIdent(name) {
		return timeoutUnknown
	}
	assign := regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\s*(?::=|=|:)\s*`)
	setLater := regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\.Timeout\s*=`)
	verdict := timeoutUnknown
	look := func(s string) {
		if setLater.MatchString(s) {
			verdict = timeoutSet
			return
		}
		for _, m := range assign.FindAllStringIndex(s, -1) {
			rest := s[m[1]:]
			loc := goClientLitRe.FindStringIndex(rest)
			if loc == nil || loc[0] != 0 {
				continue
			}
			lit := braced(rest[loc[1]-1:])
			if regexp.MustCompile(`\bTimeout\s*:`).MatchString(lit) {
				verdict = timeoutSet
				return
			}
			if verdict == timeoutUnknown {
				verdict = timeoutMissing
			}
		}
	}
	if !strings.Contains(recv, ".") {
		look(body) // a local client
	} else {
		for p, b := range src {
			if strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") {
				look(string(b))
				if verdict == timeoutSet {
					break
				}
			}
		}
	}
	return verdict
}

// jsTimeout: fetch and axios have no timeout by default. A call passes one
// in its options ({ timeout }, { signal }); an axios instance gets one from
// axios.create({ timeout }) or axios.defaults.timeout.
func jsTimeout(c model.Call, src map[string][]byte) timeoutVerdict {
	if jsCallTimeoutRe.MatchString(detect.CallText(src[c.Path], c.Line, c.Name)) {
		return timeoutSet
	}
	recv := strings.TrimSuffix(c.Callee, "."+c.Name)
	switch {
	case c.Callee == "fetch":
		return timeoutMissing
	case recv == "axios" || c.Callee == "axios":
		for p, b := range src {
			if isJSPath(p) && axiosDefaultsRe.Match(b) {
				return timeoutSet
			}
		}
		return timeoutMissing
	}
	name := recv
	if i := strings.LastIndex(recv, "."); i >= 0 {
		name = recv[i+1:]
	}
	if !isIdent(name) {
		return timeoutUnknown
	}
	create := regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\s*=\s*axios\.create\(`)
	for p, b := range src {
		if !isJSPath(p) {
			continue
		}
		s := string(b)
		if loc := create.FindStringIndex(s); loc != nil {
			if jsCallTimeoutRe.MatchString(parenthesized(s[loc[1]-1:])) || axiosDefaultsRe.MatchString(s) {
				return timeoutSet
			}
			return timeoutMissing
		}
	}
	return timeoutUnknown
}

// pyTimeout: requests has no timeout unless the call passes timeout=;
// httpx (5 s) and aiohttp (5 min) have one by default.
func pyTimeout(c model.Call, src map[string][]byte) timeoutVerdict {
	if pyTimeoutArgRe.MatchString(detect.CallText(src[c.Path], c.Line, c.Name)) {
		return timeoutSet
	}
	if strings.HasPrefix(c.Callee, "requests.") {
		return timeoutMissing
	}
	if strings.HasPrefix(c.Callee, "httpx.") || strings.Contains(c.Callee, "aiohttp") {
		return timeoutSet
	}
	return timeoutUnknown
}

func isJSPath(p string) bool {
	switch path.Ext(p) {
	case ".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx", ".mts", ".cts":
		return true
	}
	return false
}

func isIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		letter := r == '_' || r == '$' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
		digit := i > 0 && r >= '0' && r <= '9'
		if !letter && !digit {
			return false
		}
	}
	return true
}

// braced returns s from its first «{» to the matching «}» (bounded).
func braced(s string) string { return balanced(s, '{', '}') }

// parenthesized returns s from its first «(» to the matching «)» (bounded).
func parenthesized(s string) string { return balanced(s, '(', ')') }

func balanced(s string, open, close byte) string {
	i := strings.IndexByte(s, open)
	if i < 0 {
		return ""
	}
	depth := 0
	for j := i; j < len(s) && j < i+4000; j++ {
		switch s[j] {
		case open:
			depth++
		case close:
			depth--
			if depth == 0 {
				return s[i : j+1]
			}
		}
	}
	return s[i:min(len(s), i+4000)]
}

var (
	jvmTimeoutCfgRe = regexp.MustCompile(`(?i)(setReadTimeout|setConnectTimeout|readTimeout|connectTimeout|responseTimeout|ReadTimeoutHandler|callTimeout)`)
	newRestTemplate = regexp.MustCompile(`new\s+RestTemplate\s*\(\s*\)`)
)

// jvmTimeout: a repo that configures read/connect timeouts (RestTemplate
// factory, WebClient, OkHttp, Feign properties) has them; one that builds a
// bare «new RestTemplate()» has none (its default is infinite).
func jvmTimeout(src map[string][]byte) timeoutVerdict {
	bare := false
	for p, b := range src {
		switch path.Ext(p) {
		case ".java", ".kt", ".yml", ".yaml", ".properties":
		default:
			continue
		}
		if jvmTimeoutCfgRe.Match(b) {
			return timeoutSet
		}
		bare = bare || newRestTemplate.Match(b)
	}
	if bare {
		return timeoutMissing
	}
	return timeoutUnknown
}

var goCtxArgRe = regexp.MustCompile(`^context\.(Background|TODO)\(\)$`)

// httpCallOf is the call that sends an outbound's request. In Go the
// outbound points at http.NewRequest(…): the request is sent by the next
// «x.Do(req)» of the same function. A request built with a context the
// caller passes may carry the caller's deadline: that is not knowable here,
// so it is not reported (context.Background() and TODO() carry none).
func httpCallOf(calls []model.Call, o model.Outbound) (model.Call, bool) {
	c, ok := callAt(calls, o.Evidence)
	if !ok || !strings.HasSuffix(c.Path, ".go") || !strings.HasPrefix(c.Name, "NewRequest") {
		return c, ok
	}
	if c.Name == "NewRequestWithContext" && (len(c.Args) == 0 || !goCtxArgRe.MatchString(strings.ReplaceAll(c.Args[0].Value, " ", ""))) {
		return model.Call{}, false
	}
	var next model.Call
	found := false
	for _, d := range calls {
		if d.Path == c.Path && d.Func == c.Func && d.Name == "Do" && d.Line >= c.Line && (!found || d.Line < next.Line) {
			next, found = d, true
		}
	}
	return next, found
}
