// Package redact hides secret material: credentials with a recognizable
// shape (AWS keys, GitHub tokens, private keys…), literal values assigned to
// secret-looking names (password = "…"), passwords in URLs and bearer/basic
// credentials. It is the one helper used wherever text leaves the process or
// is stored outside the analyzed repo itself: AI prompts and the AI cache,
// reports, API responses built from repo content, logs and stored errors.
package redact

import (
	"regexp"
	"strings"
)

// Mask replaces every secret value.
const Mask = "«redactado»"

// Shape is a credential with a recognizable format.
type Shape struct {
	Kind string
	Re   *regexp.Regexp
}

// Shapes are the credential formats detected by the «Seguridad» inspection
// and hidden by Text. The detector (internal/analysis/inspect) uses the same
// list, so whatever it reports is also what gets masked.
var Shapes = []Shape{
	{"aws-key", regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{"private-key", regexp.MustCompile(`-----BEGIN (?:RSA |EC |DSA |OPENSSH |PGP |ENCRYPTED )?PRIVATE KEY(?: BLOCK)?-----`)},
	{"github-token", regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,}\b|\bgithub_pat_[A-Za-z0-9_]{22,}`)},
	{"slack-token", regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}`)},
	{"stripe-key", regexp.MustCompile(`\b(?:sk|rk)_live_[A-Za-z0-9]{16,}`)},
	{"google-api-key", regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{35}\b`)},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`)},
}

// NamePattern matches identifiers that name a secret (password, api_key,
// client_secret…). Exported for the detector.
const NamePattern = `[\w.-]*(?:password|passwd|pwd|secret|token|api[_-]?key|apikey|access[_-]?key|private[_-]?key|client[_-]?secret|credentials?)[\w.-]*`

var (
	// The value stops at quotes, blanks, separators and angle brackets, so
	// masking never eats the markup around it (HTML, SVG, JSON quotes).
	assignRe = regexp.MustCompile(`(?i)(["']?\b` + NamePattern + `["']?\s*(?::=|=|:)\s*["']?)([^"'\s,;)}<>]{4,})`)
	// Only secret-shaped blocks of a PEM key body (base64 lines) follow the
	// BEGIN marker; the marker itself is a Shape.
	pemBodyRe = regexp.MustCompile(`(?s)(-----BEGIN [A-Z ]*PRIVATE KEY(?: BLOCK)?-----)(.*?)(-----END [A-Z ]*PRIVATE KEY(?: BLOCK)?-----)`)
	// https://user:password@host
	urlPassRe = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^/\s:@'"]+:)([^@\s/'"]+)(@)`)
	// Authorization: Bearer <token> / Basic <base64>
	bearerRe = regexp.MustCompile(`(?i)\b(bearer|basic)\s+([A-Za-z0-9._~+/=-]{16,})`)
	envName  = regexp.MustCompile(`^[A-Z][A-Z0-9_]+$`)
	// a.b.c references (req.body.password, config.secret) are not literals
	dotted = regexp.MustCompile(`^[A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)+$`)
	// type annotations (token: string, password: str) are not values
	typeNames = map[string]bool{"string": true, "str": true, "number": true, "int": true, "integer": true, "bool": true, "boolean": true,
		"any": true, "unknown": true, "object": true, "bytes": true, "byte": true, "text": true, "varchar": true, "char": true,
		"null": true, "none": true, "nil": true, "undefined": true, "true": true, "false": true, "optional": true, "required": true}
)

// Text hides secret values in s, line by line: shapes, PEM key bodies,
// passwords in URLs, bearer/basic credentials and literal values assigned
// to secret-looking names. References that are not literals (env reads,
// function calls, ${VAR}) stay readable.
func Text(s string) string {
	if s == "" {
		return s
	}
	s = pemBodyRe.ReplaceAllString(s, "${1}"+Mask+"${3}")
	for _, sh := range Shapes {
		s = sh.Re.ReplaceAllString(s, Mask)
	}
	s = urlPassRe.ReplaceAllString(s, "${1}"+Mask+"${3}")
	s = bearerRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := bearerRe.FindStringSubmatch(m)
		if strings.Contains(sub[2], Mask) {
			return m
		}
		return sub[1] + " " + Mask
	})
	return assignRe.ReplaceAllStringFunc(s, func(m string) string {
		sub := assignRe.FindStringSubmatch(m)
		v := sub[2]
		if strings.HasPrefix(v, "«") || strings.Contains(v, Mask) {
			return m
		}
		// keep obvious non-literals (env reads, function calls) readable
		if strings.Contains(v, "(") || strings.HasPrefix(v, "os.") || strings.HasPrefix(v, "process.") ||
			strings.HasPrefix(v, "${") || envName.MatchString(v) || dotted.MatchString(v) || typeNames[strings.ToLower(strings.TrimRight(v, "?![]"))] {
			return m
		}
		return sub[1] + Mask
	})
}

// Lines applies Text to each line, masks the body of PEM private keys split
// across lines, and reports how many lines changed.
func Lines(lines []string) ([]string, int) {
	out := make([]string, len(lines))
	n := 0
	inKey := false
	for i, l := range lines {
		begin := strings.Contains(l, "-----BEGIN") && strings.Contains(l, "PRIVATE KEY")
		switch {
		case begin:
			inKey = !strings.Contains(l, "-----END")
			out[i] = Text(l)
		case inKey && strings.Contains(l, "-----END"):
			inKey = false
			out[i] = l
		case inKey && strings.TrimSpace(l) != "":
			out[i] = Mask
		default:
			out[i] = Text(l)
		}
		if out[i] != l {
			n++
		}
	}
	return out, n
}

// Block hides secrets in a multi-line text (a prompt, a file excerpt),
// including the body of PEM private keys split across lines.
func Block(s string) string {
	if s == "" {
		return s
	}
	out, n := Lines(strings.Split(s, "\n"))
	if n == 0 {
		return s
	}
	return strings.Join(out, "\n")
}

// Token removes every occurrence of a known secret from s.
func Token(s, token string) string {
	if len(token) < 4 {
		return s
	}
	return strings.ReplaceAll(s, token, Mask)
}
