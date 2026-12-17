package detect

import (
	"regexp"
	"strings"
)

// Spring injects the address of what a program calls into a field or a
// constructor parameter:
//
//	@Value("http://${BALANCES_API_ADDR}/balances") String balancesApiUri
//	...
//	restTemplate.exchange(balancesApiUri + "/" + acct, HttpMethod.GET, ...)
//
// The annotation is the value of that name: the call goes to the address in
// BALANCES_API_ADDR, route /balances/{acct}.

var (
	springValueRe   = regexp.MustCompile(`@(?:param:|field:)?Value\(\s*(?:value\s*=\s*)?"((?:[^"\\]|\\.)+)"\s*\)\s*(?:(?:private|protected|public|final|static|lateinit|val|var|const)\s+)*(?:([A-Za-z_][\w.<>\[\]?, ]*?)\s+([A-Za-z_]\w*)\s*[;,)=]|([A-Za-z_]\w*)\s*:)`)
	springAssignRe  = regexp.MustCompile(`(?m)^\s*(?:this\.)?([A-Za-z_]\w*)\s*=\s*([A-Za-z_]\w*)\s*;?\s*$`)
	springDefaultRe = regexp.MustCompile(`\$\{([^}:]+):[^}]*\}`)
)

// springValues maps the names of a Java or Kotlin file to the @Value
// template injected into them.
func springValues(src []byte) map[string]string {
	if !strings.Contains(string(src), "Value(") {
		return nil
	}
	out := map[string]string{}
	for _, m := range springValueRe.FindAllStringSubmatch(string(src), -1) {
		name := m[3]
		if name == "" {
			name = m[4] // Kotlin: «@Value("…") val name: String»
		}
		// «${X:default}» is X; Kotlin escapes the dollar.
		tpl := springDefaultRe.ReplaceAllString(strings.ReplaceAll(m[1], `\$`, "$"), "${$1}")
		if _, dup := out[name]; !dup {
			out[name] = tpl
		}
	}
	if len(out) == 0 {
		return nil
	}
	// «this.balancesApiUri = uri»: the field is the injected parameter.
	for _, m := range springAssignRe.FindAllStringSubmatch(string(src), -1) {
		if tpl, ok := out[m[2]]; ok {
			if _, has := out[m[1]]; !has {
				out[m[1]] = tpl
			}
		}
	}
	return out
}

// springURL replaces the name a JVM call takes its base from by the @Value
// template injected into it.
func (d *detector) springURL(file, u, base string) (string, bool) {
	if !strings.HasSuffix(file, ".java") && !strings.HasSuffix(file, ".kt") {
		return "", false
	}
	vals, seen := d.springVals[file]
	if !seen {
		if d.springVals == nil {
			d.springVals = map[string]map[string]string{}
		}
		vals = springValues(d.in.Sources[file])
		d.springVals[file] = vals
	}
	tpl, ok := vals[lastSeg(base)]
	if !ok || !strings.HasPrefix(u, "${"+base+"}") {
		return "", false
	}
	return strings.TrimRight(tpl, "/") + u[len("${"+base+"}"):], true
}
