package summary

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// ---- README ----

// ReadmePath is the root README of a repo ("" without one).
func ReadmePath(src map[string][]byte) string {
	best := ""
	for p := range src {
		if strings.Contains(p, "/") {
			continue
		}
		l := strings.ToLower(p)
		stem := strings.TrimSuffix(l, path.Ext(l))
		if stem != "readme" {
			continue
		}
		// README.md beats README.rst/README.txt/README.
		if best == "" || strings.HasSuffix(l, ".md") && !strings.HasSuffix(strings.ToLower(best), ".md") || len(p) < len(best) && strings.HasSuffix(l, ".md") == strings.HasSuffix(strings.ToLower(best), ".md") {
			best = p
		}
	}
	return best
}

var (
	mdLinkRe  = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	mdRefRe   = regexp.MustCompile(`\[([^\]]+)\]\[[^\]]*\]`)
	htmlTagRe = regexp.MustCompile(`<[^>]+>`)
	spacesRe  = regexp.MustCompile(`\s+`)
)

// skipLine is markdown noise before the first paragraph: badges, html,
// tables, rules, front matter, reference links.
func skipLine(t string) bool {
	return strings.HasPrefix(t, "[!") || strings.HasPrefix(t, "![") || strings.HasPrefix(t, "<") || strings.HasPrefix(t, "|") ||
		strings.HasPrefix(t, "---") || strings.HasPrefix(t, "===") || strings.HasPrefix(t, "***") || strings.HasPrefix(t, "[") && strings.Contains(t, "]:") ||
		strings.HasPrefix(t, "..") || strings.HasPrefix(t, "{%") || strings.HasPrefix(t, "-->")
}

// CleanMarkdown turns a markdown line into plain text.
func CleanMarkdown(s string) string {
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = mdRefRe.ReplaceAllString(s, "$1")
	s = htmlTagRe.ReplaceAllString(s, "")
	s = strings.NewReplacer("**", "", "__", "", "`", "").Replace(s)
	return strings.TrimSpace(spacesRe.ReplaceAllString(s, " "))
}

func (b *builder) readme() *Readme {
	p := ReadmePath(b.in.Sources)
	if p == "" {
		return nil
	}
	s := b.src(p)
	lines := strings.Split(s, "\n")
	rd := &Readme{Path: p, Lines: len(lines), Evidence: b.ev(p, 1)}
	inFence, inComment := false, false
	var para []string
	start := 0
	for i, raw := range lines {
		t := strings.TrimSpace(raw)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			inFence = !inFence
			if len(para) > 0 {
				break
			}
			continue
		}
		if strings.HasPrefix(t, "<!--") {
			inComment = !strings.Contains(t, "-->")
			continue
		}
		if inComment {
			inComment = !strings.Contains(t, "-->")
			continue
		}
		if inFence {
			continue
		}
		if strings.HasPrefix(t, "#") {
			if len(para) > 0 {
				break
			}
			if rd.Title == "" {
				rd.Title = CleanMarkdown(strings.TrimLeft(t, "# "))
			}
			continue
		}
		if t == "" {
			if len(para) > 0 {
				break
			}
			continue
		}
		if skipLine(t) || (len(para) == 0 && (strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") || strings.HasPrefix(t, "1."))) {
			if len(para) > 0 {
				break
			}
			continue
		}
		if len(para) == 0 {
			start = i + 1
		}
		para = append(para, strings.TrimPrefix(t, "> "))
	}
	text := CleanMarkdown(strings.Join(para, " "))
	if text != "" {
		rd.Paragraph = truncateSentence(text, 420)
		rd.Evidence = b.ev(p, start)
		rd.Useful = len([]rune(text)) >= 40 && strings.Count(text, " ") >= 5
	}
	return rd
}

// truncateSentence cuts at the last sentence end before n runes.
func truncateSentence(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	cut := string(r[:n])
	if i := strings.LastIndexAny(cut, ".!?"); i > n/3 {
		return cut[:i+1]
	}
	return truncate(s, n)
}

// FirstSentence is the first sentence of a paragraph (≤ n runes).
func FirstSentence(s string, n int) string {
	for i, ch := range s {
		if (ch == '.' || ch == '!' || ch == '?') && (i+1 == len(s) || s[i+1] == ' ') && i > 20 {
			return truncate(s[:i+1], n)
		}
	}
	return truncate(s, n)
}

// ReadmeExcerpt returns up to n README lines without badges, html or code
// fences, prefixed by their line numbers ("12| text").
func ReadmeExcerpt(src string, n int) string {
	var out []string
	inFence := false
	for i, raw := range strings.Split(src, "\n") {
		t := strings.TrimSpace(raw)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || t == "" || skipLine(t) {
			continue
		}
		out = append(out, fmt.Sprintf("%d| %s", i+1, truncate(t, 220)))
		if len(out) >= n {
			break
		}
	}
	return strings.Join(out, "\n")
}

// ---- license ----

var licenses = []struct{ needle, id string }{
	{"mit license", "MIT"}, {"permission is hereby granted, free of charge", "MIT"},
	{"apache license", "Apache-2.0"}, {"gnu affero general public license", "AGPL-3.0"},
	{"gnu lesser general public license", "LGPL"}, {"gnu general public license", "GPL"},
	{"mozilla public license", "MPL-2.0"}, {"bsd 3-clause", "BSD-3-Clause"}, {"bsd 2-clause", "BSD-2-Clause"},
	{"redistribution and use in source and binary forms", "BSD"}, {"the unlicense", "Unlicense"}, {"this is free and unencumbered software", "Unlicense"},
	{"isc license", "ISC"}, {"eclipse public license", "EPL"}, {"business source license", "BUSL-1.1"},
}

var licenseFieldRe = regexp.MustCompile(`(?m)^\s*"?license"?\s*[:=]\s*(?:\{[^}]*text\s*=\s*)?["']([^"']+)["']`)

func (b *builder) license() *Fact {
	for _, p := range sortedKeys(b.in.Sources) {
		if strings.Contains(p, "/") {
			continue
		}
		l := strings.ToLower(p)
		stem := strings.TrimSuffix(l, path.Ext(l))
		if stem != "license" && stem != "licence" && stem != "copying" {
			continue
		}
		s := b.src(p)
		low := strings.ToLower(s)
		for _, x := range licenses {
			if i := strings.Index(low, x.needle); i >= 0 {
				id := x.id
				if id == "GPL" || id == "LGPL" {
					if strings.Contains(low, "version 3") {
						id += "-3.0"
					} else if strings.Contains(low, "version 2") {
						id += "-2.0"
					}
				}
				return &Fact{Label: id, Detail: p, Evidence: b.ev(p, lineAt(s, i))}
			}
		}
		return &Fact{Label: "Licencia propia", Detail: p, Evidence: b.ev(p, 1)}
	}
	for _, m := range b.in.Repo.Inventory.Manifests {
		base := path.Base(m)
		if strings.Contains(m, "/") || (base != "package.json" && base != "pyproject.toml" && base != "setup.py") {
			continue
		}
		s := b.src(m)
		if base == "package.json" {
			var pj struct {
				License string `json:"license"`
			}
			if json.Unmarshal([]byte(s), &pj) == nil && pj.License != "" {
				return &Fact{Label: pj.License, Detail: m, Evidence: b.ev(m, lineAt(s, strings.Index(s, `"license"`)))}
			}
			continue
		}
		if loc := licenseFieldRe.FindStringSubmatchIndex(s); loc != nil {
			return &Fact{Label: s[loc[2]:loc[3]], Detail: m, Evidence: b.ev(m, lineAt(s, loc[0]))}
		}
	}
	return nil
}

// ---- domain vocabulary ----

var stopTerms = map[string]bool{
	"id": true, "data": true, "item": true, "base": true, "util": true, "utils": true, "helper": true, "common": true, "main": true, "app": true,
	"api": true, "index": true, "test": true, "error": true, "config": true, "setting": true, "option": true, "response": true, "request": true,
	"result": true, "context": true, "handler": true, "static": true, "asset": true, "css": true, "js": true, "html": true, "ui": true, "health": true,
	"healthz": true, "readyz": true, "livez": true, "metric": true, "doc": true, "swagger": true, "openapi": true, "auth": true, "login": true,
	"logout": true, "server": true, "client": true, "service": true, "controller": true, "router": true, "model": true, "entity": true,
	"store": true, "repository": true, "manager": true, "factory": true, "builder": true, "provider": true, "middleware": true, "type": true,
	"value": true, "info": true, "list": true, "map": true, "node": true, "state": true, "status": true, "event": true, "message": true,
	"default": true, "impl": true, "interface": true, "abstract": true, "program": true, "startup": true, "application": true, "module": true,
	"component": true, "page": true, "view": true, "layout": true, "props": true, "dto": true, "args": true, "params": true, "param": true,
	"query": true, "filter": true, "sort": true, "page_size": true, "token": true, "session": true, "cache": true, "log": true, "logger": true,
	"exception": true, "migration": true, "schema_migration": true, "goose_db_version": true, "alembic_version": true, "__efmigrationshistory": true,
	"/": true, "favicon.ico": true, "robots.txt": true, "sitemap.xml": true, "admin": true, "root": true, "home": true, "version": true, "ping": true,
}

var classSuffixes = []string{"Controller", "Service", "Handler", "Handlers", "Repository", "Repo", "Store", "Model", "Entity", "Dto", "DTO", "Request",
	"Response", "Config", "Options", "Impl", "Manager", "Factory", "Exception", "Error", "Listener", "Visitor", "Client", "Server", "Router",
	"Middleware", "Resource", "Schema", "Serializer", "View", "ViewSet", "Form", "Props", "Args", "Input", "Output", "Spec", "Base", "Mixin"}

// termKey normalizes a term for counting: lowercase singular.
func termKey(s string) string {
	s = strings.ToLower(strings.Trim(s, "_-./ "))
	switch {
	case strings.HasSuffix(s, "ies") && len(s) > 4:
		return s[:len(s)-3] + "y"
	case strings.HasSuffix(s, "sses") || strings.HasSuffix(s, "xes") || strings.HasSuffix(s, "ches") || strings.HasSuffix(s, "shes"):
		return s[:len(s)-2]
	case strings.HasSuffix(s, "s") && !strings.HasSuffix(s, "ss") && !strings.HasSuffix(s, "us") && !strings.HasSuffix(s, "is") && len(s) > 3:
		return s[:len(s)-1]
	}
	return s
}

func stripSuffix(name string) string {
	for _, suf := range classSuffixes {
		if strings.HasSuffix(name, suf) && len(name) > len(suf)+2 {
			return name[:len(name)-len(suf)]
		}
	}
	return name
}

// splitWords splits CamelCase and snake_case into lowercase words.
func splitWords(s string) []string {
	var words []string
	var cur []rune
	rs := []rune(s)
	for i, r := range rs {
		if r == '_' || r == '-' || r == ' ' || r == '.' {
			if len(cur) > 0 {
				words = append(words, strings.ToLower(string(cur)))
				cur = nil
			}
			continue
		}
		if unicode.IsUpper(r) && len(cur) > 0 && (unicode.IsLower(cur[len(cur)-1]) || i+1 < len(rs) && unicode.IsLower(rs[i+1])) {
			words = append(words, strings.ToLower(string(cur)))
			cur = nil
		}
		cur = append(cur, r)
	}
	if len(cur) > 0 {
		words = append(words, strings.ToLower(string(cur)))
	}
	return words
}

func (b *builder) vocabulary(x Exposes) []Term {
	type acc struct {
		forms   map[string]int
		sources map[string]bool
		score   int
		count   int
		ev      model.Evidence
		evRank  int
		order   int
	}
	m := map[string]*acc{}
	rank := map[string]int{"tabla": 0, "ruta": 1, "proto": 2, "entidad": 3}
	add := func(form, source string, weight int, e model.Evidence) {
		form = strings.Trim(form, "_-./ ")
		k := termKey(form)
		if len(k) < 3 || stopTerms[k] || stopTerms[strings.ToLower(form)] || strings.ContainsAny(k, "{}:$<>*") || isNumeric(k) {
			return
		}
		a := m[k]
		if a == nil {
			a = &acc{forms: map[string]int{}, sources: map[string]bool{}, evRank: 99, order: len(m)}
			m[k] = a
		}
		a.forms[form] += 10 - 2*rank[source] // tables name things best, then routes
		a.sources[source] = true
		a.score += weight
		a.count++
		if rank[source] < a.evRank && e.Path != "" {
			a.ev, a.evRank = b.ev(e.Path, e.Line), rank[source]
		}
	}
	for _, t := range b.tables() {
		var e model.Evidence
		for _, x := range t.Evidence {
			if x.Repo == b.repo {
				e = x
				break
			}
		}
		if e.Path == "" && len(t.Evidence) > 0 {
			e = t.Evidence[0]
			if e.Repo != b.repo {
				continue
			}
		}
		add(t.Name, "tabla", 4, e)
	}
	// Route resources: every HTTP route counts.
	for _, e := range b.in.Repo.Entries {
		if e.Kind != model.EntryHTTP {
			continue
		}
		segs := strings.Split(strings.Trim(e.Route, "/"), "/")
		for i, s := range segs {
			if s == "" || isParam(s) || prefixSegments[strings.ToLower(s)] || opsSegments[strings.ToLower(s)] || strings.HasPrefix(s, ".") || strings.Contains(s, ".") {
				continue
			}
			if i+1 < len(segs) && prefixSegments[strings.ToLower(segs[i+1])] {
				continue // "scim" in /scim/v2/…: a prefix, not a resource
			}
			add(s, "ruta", 2, e.Evidence)
		}
	}
	for _, pf := range b.in.Repo.Facts.Protos {
		for _, msg := range pf.Messages {
			n := msg
			for _, suf := range []string{"Request", "Response", "Reply", "Event"} {
				n = strings.TrimSuffix(n, suf)
			}
			add(n, "proto", 2, model.Evidence{Path: pf.Path, Line: 1})
		}
	}
	for _, c := range b.in.Repo.Facts.Classes {
		if symbolsTest(c.Path) || generated(c.Path) || !unicode.IsUpper(firstRune(c.Name)) {
			continue
		}
		n := stripSuffix(c.Name)
		ws := splitWords(n)
		if len(ws) == 0 || len(ws) > 2 {
			continue // long compound names are implementation types, not vocabulary
		}
		add(n, "entidad", 1, model.Evidence{Path: c.Path, Line: c.Line})
	}
	type kv struct {
		k string
		a *acc
	}
	var all []kv
	for k, a := range m {
		// A single weak mention (one class) is noise.
		if a.score < 2 {
			continue
		}
		all = append(all, kv{k, a})
	}
	sort.Slice(all, func(i, j int) bool {
		si := all[i].a.score + 2*len(all[i].a.sources)
		sj := all[j].a.score + 2*len(all[j].a.sources)
		if si != sj {
			return si > sj
		}
		return all[i].a.order < all[j].a.order
	})
	var out []Term
	for _, x := range all {
		if len(out) >= MaxTerms {
			break
		}
		best, n := "", -1
		for f, c := range x.a.forms {
			if c > n || c == n && f < best {
				best, n = f, c
			}
		}
		var srcs []string
		for _, s := range []string{"tabla", "ruta", "proto", "entidad"} {
			if x.a.sources[s] {
				srcs = append(srcs, s)
			}
		}
		out = append(out, Term{Term: best, Sources: srcs, Count: x.a.count, Evidence: x.a.ev})
	}
	_ = x
	return out
}

func firstRune(s string) rune {
	for _, r := range s {
		return r
	}
	return 0
}

func isNumeric(s string) bool {
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return s != ""
}
