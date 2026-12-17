package symbols

import (
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// «const { AD_ADDR = ”, PORT: port } = process.env» at the top of a module.
var envPatternRe = regexp.MustCompile(`(?m)^(?:export\s+)?(?:const|let|var)\s*\{([^{}]*)\}\s*=\s*(?:process\.env|import\.meta\.env)\s*;?\s*$`)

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
			part, _, _ = strings.Cut(part, "=") // the default says nothing about where it comes from
			key, local, renamed := strings.Cut(part, ":")
			key, local = strings.TrimSpace(key), strings.TrimSpace(local)
			if !renamed {
				local = key
			}
			if strings.HasPrefix(key, "...") || !envNameRe.MatchString(key) || !envNameRe.MatchString(local) || len(out) >= 200 {
				continue
			}
			out = append(out, model.Const{Name: local, Path: path, Line: at, Kind: "env", Value: key})
		}
	}
	return out
}
