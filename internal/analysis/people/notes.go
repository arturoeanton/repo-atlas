package people

import (
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/inspect"
)

// maxNotes caps the intent comments kept per repo.
const maxNotes = 60

// A marker counts only inside a comment: after //, #, /*, a leading *,
// <!--, -- or ; on the same line. TODO/FIXME/HACK/XXX/NOTE are matched in
// upper case (as written by convention); "deprecated" in any case.
var (
	noteRe       = regexp.MustCompile(`(?:^|\s|;)(?://+|#+|/\*+|\*|<!--|--|;+)\s*(?:@)?(TODO|FIXME|HACK|XXX|NOTE|[Dd]eprecated|DEPRECATED)\b(?:\([^)]{0,40}\))?[:\s\-–]*(.*)$`)
	leadStarRe   = regexp.MustCompile(`^\s*\*\s*@?(?:TODO|FIXME|HACK|XXX|NOTE|[Dd]eprecated)\b`)
	annotationRe = regexp.MustCompile(`^\s*(?:@Deprecated\b|\[Obsolete(?:\("([^"]{0,200})"\))?\]|#\[deprecated)`)
	closeRe      = regexp.MustCompile(`\s*(?:\*/|-->)\s*$`)
)

type rawNote struct {
	path string
	line int
	kind string
	text string
}

var kindRank = map[string]int{"fixme": 0, "hack": 1, "todo": 2, "deprecated": 3, "note": 4}

// scanNotes finds intent comments in the analyzed sources.
func scanNotes(sources map[string][]byte, isTest func(string) bool) []rawNote {
	paths := make([]string, 0, len(sources))
	for p := range sources {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var out []rawNote
	for _, p := range paths {
		if isTest(p) || !commentable(p) {
			continue
		}
		b := sources[p]
		if len(b) > 1<<20 {
			continue
		}
		for i, l := range strings.Split(string(b), "\n") {
			if len(l) > 400 {
				l = l[:400]
			}
			kind, text := matchNote(l)
			if kind == "" {
				continue
			}
			out = append(out, rawNote{path: p, line: i + 1, kind: kind, text: text})
		}
	}
	// Keep the most actionable ones when there are too many.
	sort.SliceStable(out, func(i, j int) bool { return kindRank[out[i].kind] < kindRank[out[j].kind] })
	if len(out) > maxNotes {
		out = out[:maxNotes]
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].path != out[j].path {
			return out[i].path < out[j].path
		}
		return out[i].line < out[j].line
	})
	return out
}

func matchNote(l string) (kind, text string) {
	if m := annotationRe.FindStringSubmatch(l); m != nil {
		return "deprecated", cleanNote(m[1])
	}
	m := noteRe.FindStringSubmatch(l)
	if m == nil {
		if !leadStarRe.MatchString(l) {
			return "", ""
		}
		m = noteRe.FindStringSubmatch(" " + strings.TrimLeft(l, " \t"))
		if m == nil {
			return "", ""
		}
	}
	kind = strings.ToLower(m[1])
	if kind == "xxx" {
		kind = "fixme"
	}
	text = cleanNote(m[2])
	if text == "" && kind != "deprecated" {
		return "", ""
	}
	return kind, text
}

func cleanNote(s string) string {
	s = closeRe.ReplaceAllString(s, "")
	s = strings.TrimSpace(strings.Trim(s, "\"'"))
	return trimText(inspect.RedactText(s), 200)
}

// commentable limits notes to source and config files (not data or docs).
func commentable(p string) bool {
	low := strings.ToLower(p)
	for _, ext := range []string{".md", ".txt", ".json", ".lock", ".svg", ".csv", ".min.js", ".map", ".snap"} {
		if strings.HasSuffix(low, ext) {
			return false
		}
	}
	return true
}
