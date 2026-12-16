package datamodel

import (
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/arturoeanton/repo-atlas/internal/analysis/brackets"
)

// src is a source file with a line index. Text is the file with comments
// blanked (same offsets, newlines kept), so parsers never read commented code.
type src struct {
	Path string
	Raw  string
	Text string
	nl   []int
}

func newSrc(path, raw string, style byte) *src {
	s := &src{Path: path, Raw: raw, Text: blankComments(raw, style)}
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\n' {
			s.nl = append(s.nl, i)
		}
	}
	return s
}

// line returns the 1-based line of a byte offset.
func (s *src) line(off int) int { return sort.SearchInts(s.nl, off) + 1 }

// lineText returns the trimmed text of a line.
func (s *src) lineText(n int) string {
	start := 0
	if n > 1 && n-2 < len(s.nl) {
		start = s.nl[n-2] + 1
	}
	end := len(s.Raw)
	if n-1 < len(s.nl) {
		end = s.nl[n-1]
	}
	if start > end {
		return ""
	}
	return strings.TrimSpace(s.Raw[start:end])
}

// Comment styles.
const (
	styleC   = 'c' // // and /* */ (Go, Java, C#, TS, Prisma)
	styleSQL = 's' // -- and /* */
	stylePy  = 'p' // #
)

// blankComments replaces comments with spaces, keeping newlines and every
// other byte in place. String literals are respected.
func blankComments(s string, style byte) string {
	b := []byte(s)
	var quote byte
	for i := 0; i < len(b); i++ {
		c := b[i]
		if quote != 0 {
			if c == '\\' && quote != '`' && style != styleSQL {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch {
		case c == '"' || c == '\'' || (c == '`' && style != stylePy):
			quote = c
		case style == stylePy && c == '#',
			style == styleC && c == '/' && i+1 < len(b) && b[i+1] == '/',
			style == styleSQL && c == '-' && i+1 < len(b) && b[i+1] == '-':
			for ; i < len(b) && b[i] != '\n'; i++ {
				b[i] = ' '
			}
		case style != stylePy && c == '/' && i+1 < len(b) && b[i+1] == '*':
			for ; i < len(b); i++ {
				if b[i] == '*' && i+1 < len(b) && b[i+1] == '/' {
					b[i], b[i+1] = ' ', ' '
					i++
					break
				}
				if b[i] != '\n' {
					b[i] = ' '
				}
			}
		}
	}
	return string(b)
}

// matchClose returns the index of the bracket closing the one at open, or -1.
// brackets.Close keeps it linear on hostile files (thousands of unclosed
// brackets made the naive scan quadratic).
func matchClose(s string, open int) int {
	return brackets.Close(s, open, brackets.SameKind)
}

// splitTop splits s at sep outside brackets and quotes. Offsets of each part
// (relative to s) are returned too.
func splitTop(s string, sep byte) (parts []string, offs []int) {
	depth := 0
	var quote byte
	start := 0
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			switch ch {
			case '\\':
				i++
			case quote:
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'', '`':
			quote = ch
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case sep:
			if depth == 0 {
				parts, offs = append(parts, s[start:i]), append(offs, start)
				start = i + 1
			}
		}
	}
	parts, offs = append(parts, s[start:]), append(offs, start)
	return parts, offs
}

// snake converts CamelCase (acronyms included) to snake_case:
// CustomerID → customer_id, APIKey → api_key, totalCents → total_cents.
func snake(s string) string {
	r := []rune(s)
	var b strings.Builder
	for i, c := range r {
		if unicode.IsUpper(c) {
			if i > 0 && r[i-1] != '_' && (unicode.IsLower(r[i-1]) || unicode.IsDigit(r[i-1]) || (i+1 < len(r) && unicode.IsLower(r[i+1]) && unicode.IsUpper(r[i-1]))) {
				b.WriteByte('_')
			}
			b.WriteRune(unicode.ToLower(c))
			continue
		}
		b.WriteRune(c)
	}
	return b.String()
}

// plural is the English pluralization ORMs use for default table names.
func plural(s string) string {
	l := strings.ToLower(s)
	switch {
	case l == "":
		return s
	case strings.HasSuffix(l, "y") && len(l) > 1 && !strings.ContainsRune("aeiou", rune(l[len(l)-2])):
		return s[:len(s)-1] + "ies"
	case strings.HasSuffix(l, "s"), strings.HasSuffix(l, "x"), strings.HasSuffix(l, "z"), strings.HasSuffix(l, "ch"), strings.HasSuffix(l, "sh"):
		return s + "es"
	}
	return s + "s"
}

// unquoteIdent strips SQL identifier quotes and the schema prefix.
func unquoteIdent(t string) string {
	t = strings.TrimSpace(t)
	if i := lastDotOutsideQuotes(t); i >= 0 {
		t = t[i+1:]
	}
	return strings.Trim(t, "\"`[]")
}

func lastDotOutsideQuotes(t string) int {
	var quote byte
	last := -1
	for i := 0; i < len(t); i++ {
		c := t[i]
		switch {
		case quote != 0:
			if c == quote || (quote == '[' && c == ']') {
				quote = 0
			}
		case c == '"' || c == '`' || c == '[':
			quote = c
		case c == '.':
			last = i
		}
	}
	return last
}

var strArgRe = regexp.MustCompile(`^\s*(?:[rubfRUBF]{0,2})?(?:"""([\s\S]*?)"""|'''([\s\S]*?)'''|"((?:[^"\\]|\\.)*)"|'((?:[^'\\]|\\.)*)'|` + "`([^`]*)`" + `)\s*$`)

// strValue returns the content of a string literal, or "" when s is not one.
func strValue(s string) (string, bool) {
	m := strArgRe.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	for _, g := range m[1:] {
		if g != "" {
			return g, true
		}
	}
	return "", true
}

// kwArg returns the value of key=value / key: value in an argument list.
func kwArg(args, key string) (string, bool) {
	parts, _ := splitTop(args, ',')
	for _, p := range parts {
		p = strings.TrimSpace(p)
		for _, sep := range []string{"=", ":"} {
			if k, v, ok := strings.Cut(p, sep); ok && strings.TrimSpace(k) == key {
				v = strings.TrimSpace(v)
				if sv, ok := strValue(v); ok {
					return sv, true
				}
				return v, true
			}
		}
	}
	return "", false
}

// posArgs returns the positional arguments (those without key=).
func posArgs(args string) []string {
	parts, _ := splitTop(args, ',')
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if k, _, ok := strings.Cut(p, "="); ok && identRe.MatchString(strings.TrimSpace(k)) && !strings.Contains(p, "==") && !strings.Contains(p, "=>") {
			continue
		}
		out = append(out, p)
	}
	return out
}

var identRe = regexp.MustCompile(`^[A-Za-z_]\w*$`)

func isTrue(v string) bool { return strings.EqualFold(strings.TrimSpace(v), "true") }

func addUniq(xs []string, x string) []string {
	if x == "" {
		return xs
	}
	for _, y := range xs {
		if y == x {
			return xs
		}
	}
	return append(xs, x)
}

// naturalLess compares strings with digit runs as numbers: V2__x < V10__x.
func naturalLess(a, b string) bool {
	for a != "" && b != "" {
		da, db := digitRun(a), digitRun(b)
		if da > 0 && db > 0 {
			na, nb := strings.TrimLeft(a[:da], "0"), strings.TrimLeft(b[:db], "0")
			if len(na) != len(nb) {
				return len(na) < len(nb)
			}
			if na != nb {
				return na < nb
			}
			a, b = a[da:], b[db:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func digitRun(s string) int {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i
}
