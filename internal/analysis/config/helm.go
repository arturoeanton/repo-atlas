package config

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	helmActionRe = regexp.MustCompile(`\{\{-?\s*(.*?)\s*-?\}\}`)
	helmCtlRe    = regexp.MustCompile(`^\s*\{\{-?\s*(if|else if|else|end|with|range|define|template|include|toYaml|tpl|/\*)\b?(.*?)-?\}\}\s*$`)
)

// helmChart is the chart directory of a template («chart/templates/x.yaml»
// → «chart»), "" when the file is not a template.
func helmChart(p string) string {
	i := strings.LastIndex("/"+p, "/templates/")
	if i < 0 {
		return ""
	}
	return strings.Trim(("/" + p)[:i], "/")
}

// renderHelm fills a chart template with the chart's own values.yaml, as
// far as a reader can without running anything: «{{ .Values.a.b }}» becomes
// the declared default, «if»/«else» blocks are kept or dropped by those
// values, and what depends on the release (name, namespace) gets the
// chart's name. A file that is not a template of a chart with values comes
// back as it is.
func renderHelm(p string, src map[string][]byte) []byte {
	b := src[p]
	chart := helmChart(p)
	if !strings.Contains(string(b), "{{") {
		return b
	}
	var values map[string]any
	for _, name := range []string{"values.yaml", "values.yml"} {
		if v, ok := src[path.Join(chart, name)]; ok {
			_ = yaml.Unmarshal(v, &values)
			break
		}
	}
	name := path.Base(chart)
	chartMeta := map[string]string{}
	if c, ok := src[path.Join(chart, "Chart.yaml")]; ok {
		var meta struct {
			Name       string `yaml:"name"`
			Version    string `yaml:"version"`
			AppVersion string `yaml:"appVersion"`
		}
		if yaml.Unmarshal(c, &meta) == nil {
			if meta.Name != "" {
				name = meta.Name
			}
			chartMeta[".Chart.Version"], chartMeta[".Chart.AppVersion"] = meta.Version, meta.AppVersion
		}
	}
	chartMeta[".Chart.Name"], chartMeta[".Release.Name"], chartMeta[".Release.Namespace"] = name, name, "default"
	h := helm{values: values, name: name, meta: chartMeta}
	var out []string
	var stack []bool // one per open block: is it shown?
	shown := func() bool {
		for _, s := range stack {
			if !s {
				return false
			}
		}
		return true
	}
	for _, ln := range strings.Split(string(b), "\n") {
		if m := helmCtlRe.FindStringSubmatch(ln); m != nil {
			arg := strings.TrimSpace(m[2])
			switch m[1] {
			case "if":
				stack = append(stack, h.truthy(arg))
			case "with":
				stack = append(stack, h.truthy(arg))
			case "range", "define":
				stack = append(stack, false) // its body speaks of «.», unknown here
			case "else if":
				if n := len(stack); n > 0 {
					stack[n-1] = !stack[n-1] && h.truthy(arg)
				}
			case "else":
				if n := len(stack); n > 0 {
					stack[n-1] = !stack[n-1]
				}
			case "end":
				if n := len(stack); n > 0 {
					stack = stack[:n-1]
				}
			}
			continue // toYaml, include, comments: a line of their own, dropped
		}
		if !shown() {
			continue
		}
		if strings.Contains(ln, "{{") {
			ln = helmActionRe.ReplaceAllStringFunc(ln, func(a string) string {
				return h.value(helmActionRe.FindStringSubmatch(a)[1])
			})
		}
		out = append(out, ln)
	}
	return []byte(strings.Join(out, "\n"))
}

type helm struct {
	values map[string]any
	name   string
	meta   map[string]string // .Chart.* and .Release.*
}

// scalar reads a value or a field of the chart as text.
func (h helm) scalar(ref string) (string, bool) {
	if v, ok := h.meta[ref]; ok {
		return v, v != ""
	}
	if v, ok := h.lookup(ref); ok && !empty(v) {
		switch v.(type) {
		case map[string]any, []any:
			return "", false
		}
		return fmt.Sprint(v), true
	}
	return "", false
}

// lookup reads «.Values.a.b».
func (h helm) lookup(ref string) (any, bool) {
	if !strings.HasPrefix(ref, ".Values.") {
		return nil, false
	}
	var cur any = h.values
	for _, k := range strings.Split(strings.TrimPrefix(ref, ".Values."), ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = m[k]; !ok {
			return nil, false
		}
	}
	return cur, true
}

// truthy evaluates the conditions charts write most: a value, «not» a
// value, «eq»/«ne» of a value and a literal. Anything else is taken as
// true: the block is shown rather than hidden on a guess.
func (h helm) truthy(cond string) bool {
	f := strings.Fields(cond)
	switch {
	case len(f) == 1:
		v, ok := h.lookup(f[0])
		if !ok {
			return !strings.HasPrefix(f[0], ".Values.") // an unset value is false
		}
		return !empty(v)
	case len(f) == 2 && f[0] == "not":
		return !h.truthy(f[1])
	case len(f) == 3 && (f[0] == "eq" || f[0] == "ne"):
		v, ok := h.lookup(f[1])
		if !ok {
			return f[0] == "ne"
		}
		return (fmt.Sprint(v) == strings.Trim(f[2], `"`)) == (f[0] == "eq")
	}
	return true
}

func empty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case bool:
		return !x
	case string:
		return x == ""
	case int:
		return x == 0
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

// value renders an inline action: a value with its «default», the
// release's name and namespace. What it cannot know becomes empty.
func (h helm) value(expr string) string {
	parts := strings.Split(expr, "|")
	head := strings.TrimSpace(parts[0])
	out, known := "", false
	switch {
	case strings.HasPrefix(head, ".Values."), strings.HasPrefix(head, ".Chart."), strings.HasPrefix(head, ".Release."):
		out, known = h.scalar(head)
	case strings.HasPrefix(head, "include "):
		out, known = h.name, true
	case strings.HasPrefix(head, `"`) && strings.HasSuffix(head, `"`) && len(head) >= 2:
		out, known = strings.Trim(head, `"`), true
	}
	for _, p := range parts[1:] {
		f := strings.Fields(p)
		if len(f) == 2 && f[0] == "default" && !known {
			if strings.HasPrefix(f[1], `"`) {
				out, known = strings.Trim(f[1], `"`), true
			} else {
				out, known = h.scalar(f[1])
			}
		}
	}
	return out
}
