package datamodel

import (
	"regexp"
	"strings"
)

// ann is an annotation / decorator / attribute: @Column(name = "x").
type ann struct {
	Name string // last segment, e.g. Column
	Args string // text between the parentheses
}

// member is a declaration inside a class body with its annotations.
type member struct {
	Anns []ann
	Decl string
	Off  int // offset of Decl in the file
}

func (m member) has(name string) bool {
	_, ok := m.ann(name)
	return ok
}

func (m member) ann(names ...string) (ann, bool) {
	for _, a := range m.Anns {
		for _, n := range names {
			if a.Name == n {
				return a, true
			}
		}
	}
	return ann{}, false
}

// Member scanning languages.
const (
	langJava = iota
	langCS
	langTS
)

// members splits a class body (text[from:to], comments blanked) into
// declarations: annotations are collected, a declaration ends at ';' or at a
// block (method bodies, C# accessors); in TS a newline also ends it.
func members(text string, from, to int, lang int) []member {
	var out []member
	var anns []ann
	i := from
	for i < to {
		c := text[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ';' {
			i++
			continue
		}
		if c == '@' && lang != langCS {
			j := i + 1
			for j < to && (isWord(text[j]) || text[j] == '.') {
				j++
			}
			a := ann{Name: lastDotSeg(text[i+1 : j])}
			k := j
			for k < to && (text[k] == ' ' || text[k] == '\t') {
				k++
			}
			if k < to && text[k] == '(' {
				if e := matchClose(text, k); e > 0 && e < to {
					a.Args = text[k+1 : e]
					j = e + 1
				}
			}
			anns = append(anns, a)
			i = j
			continue
		}
		if c == '[' && lang == langCS {
			e := matchClose(text, i)
			if e < 0 || e > to {
				break
			}
			parts, _ := splitTop(text[i+1:e], ',')
			for _, p := range parts {
				p = strings.TrimSpace(p)
				name, args := p, ""
				if k := strings.IndexByte(p, '('); k >= 0 && strings.HasSuffix(p, ")") {
					name, args = p[:k], p[k+1:len(p)-1]
				}
				if strings.Contains(name, ":") { // [return: X]
					name = strings.TrimSpace(name[strings.Index(name, ":")+1:])
				}
				anns = append(anns, ann{Name: strings.TrimSuffix(lastDotSeg(strings.TrimSpace(name)), "Attribute"), Args: args})
			}
			i = e + 1
			continue
		}
		start := i
		end := to
		depth := 0
		var quote byte
	scan:
		for j := i; j < to; j++ {
			ch := text[j]
			if quote != 0 {
				switch ch {
				case '\\':
					j++
				case quote:
					quote = 0
				}
				continue
			}
			switch ch {
			case '"', '\'', '`':
				quote = ch
			case '(', '[':
				depth++
			case ')', ']':
				depth--
			case ';':
				if depth == 0 {
					end = j
					break scan
				}
			case '\n':
				if depth == 0 && lang == langTS {
					t := strings.TrimSpace(text[start:j])
					if t != "" && !strings.ContainsAny(t[len(t)-1:], ",(=:|&<") {
						end = j
						break scan
					}
				}
			case '{':
				if depth != 0 {
					continue
				}
				e := matchClose(text, j)
				if e < 0 || e >= to {
					end = to
					break scan
				}
				end = e + 1
				if lang == langCS { // { get; set; } = "";
					k := e + 1
					for k < to && (text[k] == ' ' || text[k] == '\t') {
						k++
					}
					if k < to && text[k] == '=' {
						if semi := strings.IndexByte(text[k:to], ';'); semi >= 0 {
							end = k + semi
						}
					}
				}
				break scan
			}
		}
		out = append(out, member{Anns: anns, Decl: text[start:end], Off: start})
		anns = nil
		i = end + 1
	}
	return out
}

func isWord(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func lastDotSeg(s string) string {
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		return s[i+1:]
	}
	return s
}

// classBody finds "class Name" after off and returns its name and the
// offsets of its body (between the braces).
var classDeclRe = regexp.MustCompile(`\bclass\s+(\w+)[^{;]*\{`)

func classAt(text string, off int) (name string, open, closeIdx int, ok bool) {
	m := classDeclRe.FindStringSubmatchIndex(text[off:])
	if m == nil || m[0] > 600 {
		return "", 0, 0, false
	}
	open = off + m[1] - 1
	closeIdx = matchClose(text, open)
	if closeIdx < 0 {
		return "", 0, 0, false
	}
	return text[off+m[2] : off+m[3]], open, closeIdx, true
}

// genericArg returns T from List<T> / ICollection<T> / Set<T>, or "".
var genericRe = regexp.MustCompile(`^[\w.]+\s*<\s*([\w.]+)\s*>$`)

func genericArg(t string) string {
	if m := genericRe.FindStringSubmatch(strings.TrimSpace(t)); m != nil {
		return lastDotSeg(m[1])
	}
	return ""
}
