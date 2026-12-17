package symbols

import (
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// «const { AD_ADDR = ”, PORT: port } = process.env» at the top of a module.
var envPatternRe = regexp.MustCompile(`(?m)^(?:export\s+)?(?:const|let|var)\s*\{([^{}]*)\}\s*=\s*(?:process\.env|import\.meta\.env)\s*;?\s*$`)

// The fallback written beside an environment read: a second argument
// («getenv("X", "http://orders")») or an alternative («env.X || "…"»,
// «?? "…"», «or "…"»).
var envDefaultRe = regexp.MustCompile("(?:,\\s*|\\|\\|\\s*|\\?\\?\\s*|\\bor\\s+)[\"'`]([^\"'`\\n${}]{1,200})[\"'`]\\s*\\)?\\s*;?\\s*$")

// envDefault is the literal an environment read falls back to, "" when the
// code gives none.
func envDefault(expr string) string {
	if m := envDefaultRe.FindStringSubmatch(strings.TrimSpace(expr)); m != nil {
		return m[1]
	}
	return ""
}

var envNameRe = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

func isScript(path string) bool {
	for _, ext := range []string{".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts"} {
		if strings.HasSuffix(path, ext) {
			return true
		}
	}
	return false
}

// envPatternConsts reads the variables a module takes from the environment
// by destructuring: each local name is a constant whose value is the
// variable it was taken from.
func envPatternConsts(path string, src []byte) []model.Const {
	if !isScript(path) || len(src) > 1<<20 {
		return nil
	}
	s := string(src)
	var out []model.Const
	for _, m := range envPatternRe.FindAllStringSubmatchIndex(s, -1) {
		line := 1 + strings.Count(s[:m[0]], "\n")
		body := s[m[2]:m[3]]
		offset := 0
		for _, part := range strings.Split(body, ",") {
			at := line + strings.Count(body[:offset], "\n") + strings.Count(part[:len(part)-len(strings.TrimLeft(part, " \t\r\n"))], "\n")
			offset += len(part) + 1
			part, def, _ := strings.Cut(part, "=")
			key, local, renamed := strings.Cut(part, ":")
			key, local = strings.TrimSpace(key), strings.TrimSpace(local)
			if !renamed {
				local = key
			}
			if strings.HasPrefix(key, "...") || !envNameRe.MatchString(key) || !envNameRe.MatchString(local) || len(out) >= 200 {
				continue
			}
			c := model.Const{Name: local, Path: path, Line: at, Kind: "env", Value: key}
			if d := strings.TrimSpace(def); len(d) >= 2 && strings.ContainsRune("'\"`", rune(d[0])) && d[len(d)-1] == d[0] && !strings.Contains(d, "${") {
				c.Default = d[1 : len(d)-1]
			}
			out = append(out, c)
		}
	}
	return out
}
