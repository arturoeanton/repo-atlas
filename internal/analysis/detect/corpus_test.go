package detect_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/pipeline"
)

// Accuracy corpus: testdata/corpus/<name>/ are small hand-written repos, one
// per framework family, with tricky but idiomatic routing. expected.json was
// written by hand from the framework's semantics before running the
// extractor. The test measures endpoint precision/recall (method + route with
// parameters normalized), handler accuracy and the recall of the key steps of
// the flows, and fails below the thresholds.

type corpusExpected struct {
	Framework string `json:"framework"`
	Endpoints []struct {
		Method  string `json:"method"`
		Route   string `json:"route"`
		Handler string `json:"handler"`
	} `json:"endpoints"`
	Flows []struct {
		Endpoint string   `json:"endpoint"`
		Steps    []string `json:"steps"`
	} `json:"flows"`
}

var corpusParamRe = regexp.MustCompile(`\{[^}/]*\}`)

// corpusKey normalizes a route on its own (the harness also runs against
// older versions of the detector).
func corpusKey(method, route string) string {
	r := "/" + strings.Trim(route, "/")
	segs := strings.Split(r, "/")
	for i, s := range segs {
		if corpusParamRe.MatchString(s) || strings.HasPrefix(s, ":") {
			segs[i] = "{}"
		}
	}
	return strings.ToUpper(method) + " " + strings.ToLower(strings.Join(segs, "/")) // routing is case-insensitive in ASP.NET, Express…
}

type corpusScore struct {
	name                     string
	tp, fp, fn               int
	handlerOK, handlerTotal  int
	stepsOK, stepsTotal      int
	falsePos, falseNeg, bads []string
}

func stepTokens(fl pipelineFlow) []string {
	var out []string
	for _, s := range fl.steps {
		switch {
		case strings.HasPrefix(s.to, "infra:") && s.kind == "call":
			out = append(out, "DB")
		default:
			l := strings.TrimPrefix(s.label, "alt: ")
			l = strings.TrimSuffix(l, "()")
			out = append(out, l)
		}
	}
	return out
}

type pipelineFlow struct {
	steps []struct{ to, kind, label string }
}

func tokMatch(exp, tok string) bool {
	if exp == tok {
		return true
	}
	ls := func(s string) string {
		if i := strings.LastIndex(s, "."); i >= 0 {
			return s[i+1:]
		}
		return s
	}
	if ls(exp) != ls(tok) {
		return false
	}
	return !strings.Contains(exp, ".") || !strings.Contains(tok, ".") ||
		// JS module objects (userService.getUser) vs free functions
		strings.ToLower(exp[:1]) == exp[:1]
}

func scoreCorpus(t *testing.T, dir string) corpusScore {
	t.Helper()
	name := filepath.Base(dir)
	raw, err := os.ReadFile(filepath.Join(dir, "expected.json"))
	if err != nil {
		t.Fatal(err)
	}
	var exp corpusExpected
	if err := json.Unmarshal(raw, &exp); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	ws, err := pipeline.Run(context.Background(), []pipeline.RepoInput{{Ref: model.RepoRef{ID: 1, Name: name, FullName: "corpus/" + name}, Dir: dir}},
		pipeline.Options{Now: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), MaxCommits: 1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := ws.Repos[0]
	funcs := map[string]model.Function{}
	for _, f := range r.Facts.Functions {
		funcs[f.ID] = f
	}
	got := map[string][]model.Entry{}
	for _, e := range r.Entries {
		switch e.Kind {
		case model.EntryHTTP:
			k := corpusKey(e.Method, e.Route)
			got[k] = append(got[k], e)
		case model.EntryGRPC:
			k := corpusKey("GRPC", e.Service+"/"+e.RPC)
			got[k] = append(got[k], e)
		}
	}
	sc := corpusScore{name: name}
	want := map[string]bool{}
	for _, x := range exp.Endpoints {
		k := corpusKey(x.Method, x.Route)
		want[k] = true
		es, ok := got[k]
		if !ok {
			sc.fn++
			sc.falseNeg = append(sc.falseNeg, k)
			continue
		}
		sc.tp++
		if x.Handler == "" {
			continue
		}
		sc.handlerTotal++
		ok = false
		for _, e := range es {
			h := e.Handler
			if f, found := funcs[e.HandlerFunc]; found {
				h = f.Name
				if f.Class != "" {
					h = f.Class + "." + f.Name
				}
			}
			if h == x.Handler || !strings.Contains(x.Handler, ".") && strings.HasSuffix(h, "."+x.Handler) {
				ok = true
			}
		}
		if ok {
			sc.handlerOK++
		} else {
			sc.bads = append(sc.bads, fmt.Sprintf("handler %s: got %s (%s)", k, es[0].Handler, es[0].HandlerFunc))
		}
	}
	for k := range got {
		if !want[k] {
			sc.fp++
			sc.falsePos = append(sc.falsePos, k)
		}
	}
	for _, xf := range exp.Flows {
		sc.stepsTotal += len(xf.Steps)
		sp := strings.SplitN(xf.Endpoint, " ", 2)
		if len(sp) != 2 {
			continue
		}
		k := corpusKey(sp[0], sp[1])
		var best []string
		bestN := -1
		for _, fl := range ws.Flows {
			if fl.Kind != model.EntryHTTP && fl.Kind != model.EntryGRPC {
				continue
			}
			fk := corpusKey(fl.Method, fl.Route)
			if fl.Kind == model.EntryGRPC {
				fk = corpusKey("GRPC", fl.Route)
			}
			if fk != k {
				continue
			}
			var pf pipelineFlow
			for _, s := range fl.Steps {
				pf.steps = append(pf.steps, struct{ to, kind, label string }{s.To, s.Kind, s.Label})
			}
			toks := stepTokens(pf)
			n, i := 0, 0
			for _, st := range xf.Steps {
				for j := i; j < len(toks); j++ {
					if tokMatch(st, toks[j]) {
						n, i = n+1, j+1
						break
					}
				}
			}
			if n > bestN {
				bestN, best = n, toks
			}
		}
		if bestN < 0 {
			bestN = 0
		}
		sc.stepsOK += bestN
		if bestN < len(xf.Steps) {
			sc.bads = append(sc.bads, fmt.Sprintf("flow %s: want %v, got %v", k, xf.Steps, best))
		}
	}
	sort.Strings(sc.falsePos)
	sort.Strings(sc.falseNeg)
	return sc
}

func ratio(a, b int) float64 {
	if b == 0 {
		return 1
	}
	return float64(a) / float64(b)
}

func TestAccuracyCorpus(t *testing.T) {
	dirs, _ := filepath.Glob(filepath.Join("testdata", "corpus", "*"))
	if len(dirs) == 0 {
		t.Skip("no corpus")
	}
	sort.Strings(dirs)
	var tot corpusScore
	var sb strings.Builder
	sb.WriteString("| fixture | precision | recall | handlers | flow steps |\n|---|---|---|---|---|\n")
	for _, d := range dirs {
		if _, err := os.Stat(filepath.Join(d, "expected.json")); err != nil {
			continue
		}
		sc := scoreCorpus(t, d)
		fmt.Fprintf(&sb, "| %s | %.2f | %.2f | %d/%d | %d/%d |\n", sc.name, ratio(sc.tp, sc.tp+sc.fp), ratio(sc.tp, sc.tp+sc.fn), sc.handlerOK, sc.handlerTotal, sc.stepsOK, sc.stepsTotal)
		for _, x := range sc.falsePos {
			t.Logf("%s FP %s", sc.name, x)
		}
		for _, x := range sc.falseNeg {
			t.Logf("%s FN %s", sc.name, x)
		}
		for _, x := range sc.bads {
			t.Logf("%s %s", sc.name, x)
		}
		tot.tp += sc.tp
		tot.fp += sc.fp
		tot.fn += sc.fn
		tot.handlerOK += sc.handlerOK
		tot.handlerTotal += sc.handlerTotal
		tot.stepsOK += sc.stepsOK
		tot.stepsTotal += sc.stepsTotal
	}
	p, r := ratio(tot.tp, tot.tp+tot.fp), ratio(tot.tp, tot.tp+tot.fn)
	h, s := ratio(tot.handlerOK, tot.handlerTotal), ratio(tot.stepsOK, tot.stepsTotal)
	fmt.Fprintf(&sb, "| TOTAL | %.2f | %.2f | %.2f | %.2f |\n", p, r, h, s)
	t.Log("\n" + sb.String())
	if os.Getenv("RA_CORPUS_REPORT") != "" {
		return // measuring only (e.g. an older detector)
	}
	if p < corpusMinPrecision || r < corpusMinRecall || h < corpusMinHandlers || s < corpusMinSteps {
		t.Errorf("accuracy below thresholds: precision %.2f (min %.2f) recall %.2f (min %.2f) handlers %.2f (min %.2f) steps %.2f (min %.2f)",
			p, corpusMinPrecision, r, corpusMinRecall, h, corpusMinHandlers, s, corpusMinSteps)
	}
}

// Thresholds: raise them when the detector improves, never lower them to
// make a change pass.
const (
	corpusMinPrecision = 0.95
	corpusMinRecall    = 0.95
	corpusMinHandlers  = 0.95
	corpusMinSteps     = 0.90
)
