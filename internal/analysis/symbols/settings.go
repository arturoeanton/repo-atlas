package symbols

import (
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// A program that keeps its settings in a map writes them once and reads
// them everywhere:
//
//	app.config["ORDERS_URI"] = 'http://{}/orders'.format(os.environ.get('ORDERS_ADDR'))
//	requests.get(app.config["ORDERS_URI"])
//
// The assignment is the value of the setting.
var (
	settingSetRe = regexp.MustCompile(`(?m)^[ \t]*[\w.]*(?:config|settings|Config|Settings)\[\s*["']([A-Za-z_]\w*)["']\s*\]\s*=[ \t]*([^\n]{1,200})`)
	settingStrRe = regexp.MustCompile(`^(?:"([^"\n]*)"|'([^'\n]*)')\s*(?:\.\s*format\s*\(((?s:.{0,300}))\)\s*)?$`)
	settingFStr  = regexp.MustCompile(`^f(?:"([^"\n]*)"|'([^'\n]*)')\s*$`)
	formatSlotRe = regexp.MustCompile(`\{(\d*)\}`)
	fstrSlotRe   = regexp.MustCompile(`\{([^{}]+)\}`)
	plainNameRe  = regexp.MustCompile(`^[A-Za-z_][\w.]*$`)
)

// settingPart renders an expression as a part of a template.
func settingPart(expr string) string {
	expr = strings.TrimSpace(expr)
	if len(expr) >= 2 && (expr[0] == '"' || expr[0] == '\'') && expr[len(expr)-1] == expr[0] && strings.Count(expr, expr[:1]) == 2 {
		return expr[1 : len(expr)-1] // a literal
	}
	if k := EnvKey(expr); k != "" {
		return "${env:" + k + "}"
	}
	if plainNameRe.MatchString(expr) {
		return "${" + expr + "}"
	}
	return "${?}"
}

// splitArgs splits the arguments of a call at its top-level commas.
func splitArgs(s string) []string {
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			depth--
		case c == ',' && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	if strings.TrimSpace(s[start:]) != "" {
		out = append(out, s[start:])
	}
	return out
}

// formatTemplate renders a Python string expression as a template:
// 'http://{}/x'.format(os.environ.get('A')) and f'{base}/x' are
// «http://${env:A}/x» and «${base}/x». Kind is "string" for a plain literal.
func formatTemplate(val string) (kind, value string) {
	val = strings.TrimSpace(val)
	if sm := settingStrRe.FindStringSubmatch(val); sm != nil {
		lit := sm[1] + sm[2]
		if !strings.Contains(val[len(lit)+2:], "format") {
			return "string", lit
		}
		args := splitArgs(sm[3])
		next := 0
		return "template", formatSlotRe.ReplaceAllStringFunc(lit, func(slot string) string {
			i := next
			if n := slot[1 : len(slot)-1]; n != "" {
				i = int(n[0] - '0')
			} else {
				next++
			}
			if i < 0 || i >= len(args) {
				return "${?}"
			}
			return settingPart(args[i])
		})
	}
	if sm := settingFStr.FindStringSubmatch(val); sm != nil {
		return "template", fstrSlotRe.ReplaceAllStringFunc(sm[1]+sm[2], func(slot string) string { return settingPart(slot[1 : len(slot)-1]) })
	}
	return "", ""
}

// settingConsts reads the settings a file assigns by key.
func settingConsts(path string, src []byte) []model.Const {
	if !strings.HasSuffix(path, ".py") || len(src) > 1<<20 {
		return nil
	}
	s := string(src)
	var out []model.Const
	for _, m := range settingSetRe.FindAllStringSubmatchIndex(s, -1) {
		if len(out) >= 200 {
			break
		}
		name, val := s[m[2]:m[3]], s[m[4]:m[5]]
		// A call left open goes on in the next lines.
		rest := s[m[5]:]
		for n := 0; n < 4 && strings.Count(val, "(") > strings.Count(val, ")") && strings.HasPrefix(rest, "\n"); n++ {
			end := strings.Index(rest[1:], "\n")
			if end < 0 {
				end = len(rest) - 1
			}
			val += rest[:end+1]
			rest = rest[end+1:]
		}
		c := model.Const{Name: name, Path: path, Line: 1 + strings.Count(s[:m[0]], "\n")}
		if c.Kind, c.Value = formatTemplate(val); c.Kind == "" {
			if k := EnvKey(val); k != "" {
				c.Kind, c.Value = "env", k
			}
		}
		if c.Kind == "" || len(c.Value) > 300 || c.Kind == "env" && c.Value == name {
			continue
		}
		out = append(out, c)
	}
	return out
}
