package datamodel_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/pipeline"
)

// Accuracy corpus: small hand-written repos in the style of public projects
// (testdata/corpus/<name>/) with an expected model written by hand from the
// fixture (testdata/corpus/<name>.expected.json), never from the extractor's
// output. The test runs the whole pipeline over each repo and measures
// precision and recall of tables, columns and relations, the accuracy of the
// column attributes (PK, nullable, unique, FK) and the sensitive points.
//
// Expected format:
//
//	"tables":    {"<table>": {"<column>": "pk !null null unique fk=<table>.<column>"}}
//	             (no null/!null: nullability is not checked for that column)
//	"relations": ["<table>.<column>-><table>.<column> <cardinality>"]
//	"queries":   {"read": n, "write": n}
//	"sensitive": ["<rule> <table>.<column>" | "<rule> <table>"]
//	"engine":    expected database kind of every table ("" = not checked)
//	"engines":   per-table override of engine
//	"keys":      Redis key patterns ["<pattern> ttl|nottl"]

type expected struct {
	Engine    string                       `json:"engine"`
	Engines   map[string]string            `json:"engines"`
	Tables    map[string]map[string]string `json:"tables"`
	Relations []string                     `json:"relations"`
	Queries   map[string]int               `json:"queries"`
	Sensitive []string                     `json:"sensitive"`
	Keys      []string                     `json:"keys"`
}

// pr is a precision/recall counter.
type pr struct{ tp, fp, fn int }

func (p pr) P() float64 {
	if p.tp+p.fp == 0 {
		return 1
	}
	return float64(p.tp) / float64(p.tp+p.fp)
}

func (p pr) R() float64 {
	if p.tp+p.fn == 0 {
		return 1
	}
	return float64(p.tp) / float64(p.tp+p.fn)
}

func (p pr) String() string { return fmt.Sprintf("%.2f/%.2f", p.P(), p.R()) }

func (p *pr) add(o pr) { p.tp += o.tp; p.fp += o.fp; p.fn += o.fn }

// compareSets fills a pr from expected/got key sets and lists the misses.
func compareSets(want, got map[string]bool) (pr, []string) {
	var out pr
	var diff []string
	for k := range want {
		if got[k] {
			out.tp++
		} else {
			out.fn++
			diff = append(diff, "falta "+k)
		}
	}
	for k := range got {
		if !want[k] {
			out.fp++
			diff = append(diff, "sobra "+k)
		}
	}
	sort.Strings(diff)
	return out, diff
}

type score struct {
	name                         string
	tables, cols, rels, sens     pr
	attrOK, attrAll              int
	qRead, qWrite, wRead, wWrite int
	diffs                        []string
}

func analyze(t *testing.T, dir string) datamodel.DataModel {
	t.Helper()
	name := filepath.Base(dir)
	ws, err := pipeline.Run(context.Background(), []pipeline.RepoInput{{Ref: model.RepoRef{ID: 1, Name: name, FullName: "corpus/" + name}, Dir: dir}}, pipeline.Options{Now: time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return ws.DataModel
}

func scoreRepo(name string, dm datamodel.DataModel, ex expected) score {
	sc := score{name: name}
	byName := map[string]datamodel.Table{}
	idName := map[string]string{}
	gotT := map[string]bool{}
	for _, tb := range dm.Tables {
		n := strings.ToLower(tb.Name)
		byName[n] = tb
		idName[tb.ID] = n
		gotT[n] = true
	}
	wantT := map[string]bool{}
	for n := range ex.Tables {
		wantT[strings.ToLower(n)] = true
	}
	var d []string
	sc.tables, d = compareSets(wantT, gotT)
	sc.diffs = append(sc.diffs, d...)
	// Columns (of every table, expected or not: extra tables add false positives).
	wantC, gotC := map[string]bool{}, map[string]bool{}
	for tn, cs := range ex.Tables {
		for cn := range cs {
			wantC[strings.ToLower(tn+"."+cn)] = true
		}
	}
	for _, tb := range dm.Tables {
		for _, c := range tb.Columns {
			gotC[strings.ToLower(tb.Name+"."+c.Name)] = true
		}
	}
	sc.cols, d = compareSets(wantC, gotC)
	sc.diffs = append(sc.diffs, d...)
	// Attributes of the matched columns and engines of the matched tables.
	for tn, cs := range ex.Tables {
		tb, ok := byName[strings.ToLower(tn)]
		if !ok {
			continue
		}
		eng := ex.Engine
		if e, ok := ex.Engines[tn]; ok {
			eng = e
		}
		if eng != "" {
			sc.attrAll++
			if tb.DB == "infra:"+eng {
				sc.attrOK++
			} else {
				sc.diffs = append(sc.diffs, fmt.Sprintf("motor %s: %s, quiero %s", tn, tb.DB, eng))
			}
		}
		for cn, flags := range cs {
			var col *datamodel.Column
			for i := range tb.Columns {
				if strings.EqualFold(tb.Columns[i].Name, cn) {
					col = &tb.Columns[i]
				}
			}
			if col == nil {
				continue
			}
			f := " " + flags + " "
			check := func(what string, want, got bool) {
				sc.attrAll++
				if want == got {
					sc.attrOK++
				} else {
					sc.diffs = append(sc.diffs, fmt.Sprintf("%s.%s %s=%v, quiero %v", tn, cn, what, got, want))
				}
			}
			check("pk", strings.Contains(f, " pk "), col.PK)
			check("unique", strings.Contains(f, " unique "), col.Unique && !col.PK)
			switch {
			case strings.Contains(f, " !null "), strings.Contains(f, " pk "):
				check("nullable", false, col.Nullable)
			case strings.Contains(f, " null "):
				check("nullable", true, col.Nullable)
			}
			wantFK := ""
			if i := strings.Index(f, " fk="); i >= 0 {
				wantFK = strings.Fields(f[i+4:])[0]
			}
			gotFK := ""
			if col.FK != nil {
				gotFK = idName[col.FK.Table] + "." + col.FK.Column
				if idName[col.FK.Table] == "" {
					gotFK = col.FK.Table + "." + col.FK.Column
				}
			}
			sc.attrAll++
			if strings.EqualFold(wantFK, gotFK) {
				sc.attrOK++
			} else {
				sc.diffs = append(sc.diffs, fmt.Sprintf("%s.%s fk=%q, quiero %q", tn, cn, gotFK, wantFK))
			}
		}
	}
	// Relations (cardinality is an attribute).
	wantR, gotR := map[string]bool{}, map[string]bool{}
	wantCard := map[string]string{}
	for _, r := range ex.Relations {
		f := strings.Fields(r)
		k := strings.ToLower(f[0])
		wantR[k] = true
		if len(f) > 1 {
			wantCard[k] = f[1]
		}
	}
	gotCard := map[string]string{}
	for _, r := range dm.Relations {
		k := strings.ToLower(fmt.Sprintf("%s.%s->%s.%s", idName[r.From], r.FromColumn, idName[r.To], r.ToColumn))
		gotR[k] = true
		gotCard[k] = r.Cardinality
	}
	sc.rels, d = compareSets(wantR, gotR)
	sc.diffs = append(sc.diffs, d...)
	for k, c := range wantCard {
		if gotR[k] {
			sc.attrAll++
			if gotCard[k] == c {
				sc.attrOK++
			} else {
				sc.diffs = append(sc.diffs, fmt.Sprintf("cardinalidad %s: %s, quiero %s", k, gotCard[k], c))
			}
		}
	}
	// Sensitive points.
	wantS, gotS := map[string]bool{}, map[string]bool{}
	for _, s := range ex.Sensitive {
		wantS[strings.ToLower(s)] = true
	}
	for _, s := range dm.Sensitive {
		k := s.Rule + " " + idName[s.TableID]
		if s.Column != "" {
			k += "." + s.Column
		}
		if s.TableID == "" && s.Column == "" {
			// key patterns and queries without a table
			k = s.Rule + " " + strings.TrimPrefix(strings.TrimPrefix(s.ID, s.Rule+":"), "redis:")
			if s.Rule != "redis-no-ttl" {
				k = s.Rule
			}
		}
		gotS[strings.ToLower(strings.TrimSpace(k))] = true
	}
	sc.sens, d = compareSets(wantS, gotS)
	sc.diffs = append(sc.diffs, d...)
	// Redis key patterns count as tables-like items (precision/recall on patterns).
	if ex.Keys != nil {
		wantK, gotK := map[string]bool{}, map[string]bool{}
		for _, k := range ex.Keys {
			wantK[k] = true
		}
		for _, k := range dm.KeyPatterns {
			ttl := "nottl"
			if k.TTL {
				ttl = "ttl"
			}
			gotK[k.Pattern+" "+ttl] = true
		}
		kp, d := compareSets(wantK, gotK)
		sc.tables.add(kp)
		sc.diffs = append(sc.diffs, d...)
	}
	for _, q := range dm.Queries {
		if q.Access == "write" {
			sc.qWrite++
		} else {
			sc.qRead++
		}
	}
	sc.wRead, sc.wWrite = ex.Queries["read"], ex.Queries["write"]
	if sc.qRead != sc.wRead || sc.qWrite != sc.wWrite {
		var qs []string
		for _, q := range dm.Queries {
			qs = append(qs, fmt.Sprintf("%s %s %s:%d %v", q.Access, q.Op, q.Evidence.Path, q.Evidence.Line, q.TableIDs))
		}
		sc.diffs = append(sc.diffs, fmt.Sprintf("consultas r/w %d/%d, quiero %d/%d: %s", sc.qRead, sc.qWrite, sc.wRead, sc.wWrite, strings.Join(qs, "; ")))
	}
	return sc
}

// TestCorpusAccuracy scores every corpus repo. CORPUS_REPORT=1 prints the
// table and the differences; the thresholds below keep the gains.
func TestCorpusAccuracy(t *testing.T) {
	if testing.Short() {
		t.Skip("corpus: lento")
	}
	root := filepath.Join("testdata", "corpus")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var rows []score
	var total score
	total.name = "TOTAL"
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(root, e.Name()+".expected.json"))
		if err != nil {
			t.Fatalf("%s: %v", e.Name(), err)
		}
		var ex expected
		if err := json.Unmarshal(b, &ex); err != nil {
			t.Fatalf("%s: %v", e.Name(), err)
		}
		dir, _ := filepath.Abs(filepath.Join(root, e.Name()))
		sc := scoreRepo(e.Name(), analyze(t, dir), ex)
		rows = append(rows, sc)
		total.tables.add(sc.tables)
		total.cols.add(sc.cols)
		total.rels.add(sc.rels)
		total.sens.add(sc.sens)
		total.attrOK += sc.attrOK
		total.attrAll += sc.attrAll
		total.qRead += sc.qRead
		total.qWrite += sc.qWrite
		total.wRead += sc.wRead
		total.wWrite += sc.wWrite
	}
	report := os.Getenv("CORPUS_REPORT") != ""
	var b strings.Builder
	fmt.Fprintf(&b, "| repo | tablas P/R | columnas P/R | relaciones P/R | atributos | sensibles P/R | consultas r/w (esperadas) |\n|---|---|---|---|---|---|---|\n")
	for _, sc := range append(rows, total) {
		attr := 1.0
		if sc.attrAll > 0 {
			attr = float64(sc.attrOK) / float64(sc.attrAll)
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %.2f | %s | %d/%d (%d/%d) |\n", sc.name, sc.tables, sc.cols, sc.rels, attr, sc.sens, sc.qRead, sc.qWrite, sc.wRead, sc.wWrite)
	}
	if report {
		fmt.Println(b.String())
		for _, sc := range rows {
			if len(sc.diffs) > 0 {
				fmt.Printf("## %s\n  %s\n", sc.name, strings.Join(sc.diffs, "\n  "))
			}
		}
	}
	// Thresholds (after the hardening session 6).
	for _, sc := range rows {
		var bad []string
		for _, w := range []struct {
			what string
			p    pr
		}{{"tablas", sc.tables}, {"columnas", sc.cols}, {"relaciones", sc.rels}} {
			if w.p.P() < 0.95 || w.p.R() < 0.95 {
				bad = append(bad, w.what+" "+w.p.String())
			}
		}
		if len(bad) > 0 {
			t.Errorf("%s: P/R < 0.95 en %s\n  %s", sc.name, strings.Join(bad, ", "), strings.Join(sc.diffs, "\n  "))
		}
	}
	if attr := float64(total.attrOK) / float64(max(1, total.attrAll)); attr < 0.95 {
		t.Errorf("atributos %.2f (< 0.95)", attr)
	}
	if total.sens.P() < 0.9 || total.sens.R() < 0.9 {
		t.Errorf("sensibles P/R %s (< 0.90)", total.sens)
	}
	if !report {
		t.Log("\n" + b.String())
	}
}
