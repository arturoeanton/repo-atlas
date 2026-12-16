package inspect

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

// The labeled corpus lives in testdata/corpus/<lang>/<case>/: every case is
// one small repo written by hand. Expected findings are written next to the
// code BEFORE running the rules:
//
//   - a `want: rule[, rule]` marker in a comment of the line that must be
//     reported (`// want: sql-injection`, `# want: hardcoded-password`);
//   - for files without comments (JSON), a want.txt in the case directory with
//     `path:line rule` lines.
//
// Every finding of Security and Quality that is not expected is a false
// positive; every expected one that is missing is a false negative.
// testdata/corpus/known.txt lists the accepted misses (documented limits of a
// syntactic analysis), one per line: `lang/case path:line rule FP|FN reason`.
// The test fails on any other mismatch and on a known miss that no longer
// happens, so the list stays honest. CORPUS_OUT=<file> writes the table.

var wantRe = regexp.MustCompile(`want:\s*([a-z0-9-]+(?:\s*,\s*[a-z0-9-]+)*)`)

type corpusHit struct {
	lang, cas, path, rule string
	line                  int
}

func (h corpusHit) key() string {
	return fmt.Sprintf("%s/%s %s:%d %s", h.lang, h.cas, h.path, h.line, h.rule)
}

func loadCase(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if rel == "want.txt" {
			return nil
		}
		b, err := os.ReadFile(p)
		files[rel] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func expectedOf(t *testing.T, lang, cas, dir string, files map[string]string) map[string]corpusHit {
	t.Helper()
	out := map[string]corpusHit{}
	for p, src := range files {
		for i, l := range strings.Split(src, "\n") {
			for _, m := range wantRe.FindAllStringSubmatch(l, -1) {
				for _, r := range strings.Split(m[1], ",") {
					h := corpusHit{lang, cas, p, strings.TrimSpace(r), i + 1}
					out[h.key()] = h
				}
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "want.txt")); err == nil {
		sc := bufio.NewScanner(strings.NewReader(string(b)))
		for sc.Scan() {
			f := strings.Fields(sc.Text())
			if len(f) != 2 {
				continue
			}
			i := strings.LastIndex(f[0], ":")
			n, err := strconv.Atoi(f[0][i+1:])
			if i < 0 || err != nil {
				t.Fatalf("want.txt: %q", sc.Text())
			}
			h := corpusHit{lang, cas, f[0][:i], f[1], n}
			out[h.key()] = h
		}
	}
	return out
}

type prCount struct{ tp, fp, fn int }

func (c prCount) precision() float64 {
	if c.tp+c.fp == 0 {
		return 1
	}
	return float64(c.tp) / float64(c.tp+c.fp)
}

func (c prCount) recall() float64 {
	if c.tp+c.fn == 0 {
		return 1
	}
	return float64(c.tp) / float64(c.tp+c.fn)
}

func TestCorpus(t *testing.T) {
	root := filepath.Join("testdata", "corpus")
	known := map[string]string{}
	if b, err := os.ReadFile(filepath.Join(root, "known.txt")); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			l = strings.TrimSpace(l)
			if l == "" || strings.HasPrefix(l, "#") {
				continue
			}
			f := strings.Fields(l)
			if len(f) < 4 {
				t.Fatalf("known.txt: %q", l)
			}
			known[f[0]+" "+f[1]+" "+f[2]] = f[3]
		}
	}
	langs, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	byRule := map[string]*prCount{} // "rule\tlang"
	seenKnown := map[string]bool{}
	var unexpected []string
	for _, ld := range langs {
		if !ld.IsDir() {
			continue
		}
		lang := ld.Name()
		cases, _ := os.ReadDir(filepath.Join(root, lang))
		for _, cd := range cases {
			if !cd.IsDir() {
				continue
			}
			cas := cd.Name()
			dir := filepath.Join(root, lang, cas)
			files := loadCase(t, dir)
			want := expectedOf(t, lang, cas, dir, files)
			repos, src := repoNamed(t, cas, files)
			dm := datamodel.Build(repos, src, graph.Build(repos))
			got := map[string]corpusHit{}
			sec := Security(repos, src, dm)
			if os.Getenv("CORPUS_DEBUG") == cas {
				for _, e := range repos[0].Entries {
					t.Logf("entry %s %s %s handler=%s @ %s:%d", e.Kind, e.Method, e.Route, e.HandlerFunc, e.Evidence.Path, e.Evidence.Line)
				}
				for _, p := range sec.AttackSurface.PublicEntries {
					t.Logf("auth %s = %s", p.Trigger, p.Auth)
				}
			}
			for _, in := range []Inspection{sec, Quality(repos, src)} {
				for _, f := range in.Findings {
					h := corpusHit{lang, cas, f.Evidence.Path, f.Rule, f.Evidence.Line}
					got[h.key()] = h
				}
			}
			count := func(rule string) *prCount {
				k := rule + "\t" + lang
				if byRule[k] == nil {
					byRule[k] = &prCount{}
				}
				return byRule[k]
			}
			for k, h := range got {
				if _, ok := want[k]; ok {
					count(h.rule).tp++
					continue
				}
				count(h.rule).fp++
				if known[k] == "FP" {
					seenKnown[k] = true
				} else {
					unexpected = append(unexpected, "FP "+k)
				}
			}
			for k, h := range want {
				if _, ok := got[k]; ok {
					continue
				}
				count(h.rule).fn++
				if known[k] == "FN" {
					seenKnown[k] = true
				} else {
					unexpected = append(unexpected, "FN "+k)
				}
			}
		}
	}
	keys := make([]string, 0, len(byRule))
	for k := range byRule {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	fmt.Fprintf(&b, "%-26s %-5s %4s %4s %4s %6s %6s\n", "regla", "leng", "TP", "FP", "FN", "prec", "recall")
	var total prCount
	for _, k := range keys {
		c := byRule[k]
		f := strings.Split(k, "\t")
		fmt.Fprintf(&b, "%-26s %-5s %4d %4d %4d %6.2f %6.2f\n", f[0], f[1], c.tp, c.fp, c.fn, c.precision(), c.recall())
		total.tp += c.tp
		total.fp += c.fp
		total.fn += c.fn
	}
	fmt.Fprintf(&b, "%-26s %-5s %4d %4d %4d %6.2f %6.2f\n", "TOTAL", "", total.tp, total.fp, total.fn, total.precision(), total.recall())
	t.Log("\n" + b.String())
	if out := os.Getenv("CORPUS_OUT"); out != "" {
		sort.Strings(unexpected)
		_ = os.WriteFile(out, []byte(b.String()+"\n"+strings.Join(unexpected, "\n")+"\n"), 0o644)
	}
	sort.Strings(unexpected)
	for _, u := range unexpected {
		t.Errorf("inesperado: %s", u)
	}
	for k := range known {
		if !seenKnown[k] {
			t.Errorf("known.txt lista %q, que ya no ocurre: quítalo", k)
		}
	}
}
