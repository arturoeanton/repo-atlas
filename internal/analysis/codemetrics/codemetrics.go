// Package codemetrics computes stage 8 metrics that come from the code
// itself: lines, cyclomatic complexity (counted from tree-sitter decision
// nodes) and duplication (hashes of token windows).
package codemetrics

import (
	"fmt"
	"hash/fnv"
	"math"
	"regexp"
	"sort"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// Window is the number of tokens in a duplication window.
const Window = 50

var tokenRe = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*|\d+|"[^"\n]*"|'[^'\n]*'|[^\sA-Za-z0-9_]`)

// Compute fills LOC, complexity and duplication. Coverage and outdated
// dependencies are left nil unless a real source provides them.
func Compute(files []model.FileInfo, facts model.Facts, src map[string][]byte) model.CodeMetrics {
	m := model.CodeMetrics{FileComplexity: map[string]int{}}
	for _, f := range files {
		if f.Lang != "Protobuf" {
			m.LOC += f.Lines
		}
	}
	total := 0
	for _, f := range facts.Functions {
		if f.Test {
			continue
		}
		m.Functions++
		total += f.Complexity
		if f.Complexity > m.MaxComplexity {
			m.MaxComplexity = f.Complexity
		}
		m.FileComplexity[f.Path] += f.Complexity
	}
	if m.Functions > 0 {
		m.AvgComplexity = math.Round(float64(total)/float64(m.Functions)*10) / 10
	}
	m.DuplicationPct = duplication(files, src)
	return m
}

func duplication(files []model.FileInfo, src map[string][]byte) float64 {
	type loc struct {
		file string
		pos  int
	}
	seen := map[uint64]loc{}
	dupTokens := 0
	totalTokens := 0
	paths := make([]string, 0, len(files))
	for _, f := range files {
		if f.Test || symbols.LangKeyForPath(f.Path) == "" {
			continue
		}
		paths = append(paths, f.Path)
	}
	sort.Strings(paths)
	for _, p := range paths {
		toks := tokenRe.FindAllString(string(src[p]), -1)
		totalTokens += len(toks)
		covered := make([]bool, len(toks))
		for i := 0; i+Window <= len(toks); i++ {
			h := fnv.New64a()
			for _, t := range toks[i : i+Window] {
				_, _ = h.Write([]byte(t))
				_, _ = h.Write([]byte{0})
			}
			k := h.Sum64()
			if first, ok := seen[k]; ok && (first.file != p || i-first.pos >= Window) {
				for j := i; j < i+Window; j++ {
					covered[j] = true
				}
			} else if !ok {
				seen[k] = loc{p, i}
			}
		}
		for _, c := range covered {
			if c {
				dupTokens++
			}
		}
	}
	if totalTokens == 0 {
		return 0
	}
	return math.Round(float64(dupTokens)/float64(totalTokens)*1000) / 10
}

// Health penalties for findings: alto 8, medio 4, bajo 1. Each rule
// subtracts at most HealthRuleCap times its worst penalty, so one pattern
// repeated 25 times counts as one problem with weight, not as 25 (the same
// rule as the Seguridad and Calidad scores); low findings subtract at most
// HealthLowCap in total, so a tail of minor notes cannot sink the score.
const (
	HealthRuleCap = 3
	HealthLowCap  = 10
)

func findingPenalty(sev string) int {
	switch sev {
	case model.SevHigh:
		return 8
	case model.SevMedium:
		return 4
	case model.SevLow:
		return 1
	}
	return 0
}

// Health turns metrics and findings into a 0-100 score. The formula is
// documented in docs/ARCHITECTURE.md.
func Health(m model.CodeMetrics, git model.GitStats, findings []model.Finding) (int, []string) {
	score := 100
	var why []string
	pen := func(n int, reason string) {
		score -= n
		why = append(why, reason)
	}
	switch {
	case m.AvgComplexity > 8:
		pen(15, "complejidad media > 8")
	case m.AvgComplexity > 6:
		pen(8, "complejidad media > 6")
	}
	switch {
	case m.DuplicationPct > 10:
		pen(12, "duplicación > 10 %")
	case m.DuplicationPct > 5:
		pen(6, "duplicación > 5 %")
	}
	if git.BusFactor != nil && *git.BusFactor <= 1 && git.Commits >= 20 {
		pen(8, "bus factor 1")
	}
	type acc struct{ n, sum, worst int }
	byRule := map[string]*acc{}
	var rules []string
	for _, f := range findings {
		p := findingPenalty(f.Severity)
		if p == 0 {
			continue
		}
		a := byRule[f.Rule]
		if a == nil {
			a = &acc{}
			byRule[f.Rule] = a
			rules = append(rules, f.Rule)
		}
		a.n++
		a.sum += p
		a.worst = max(a.worst, p)
	}
	sort.Strings(rules)
	low := 0
	for _, r := range rules {
		a := byRule[r]
		v := min(a.sum, HealthRuleCap*a.worst)
		if a.worst == 1 {
			v = min(v, HealthLowCap-low)
			low += v
		}
		if v <= 0 {
			continue
		}
		reason := r
		if a.n > 1 {
			reason = fmt.Sprintf("%s ×%d", r, a.n)
		}
		pen(v, fmt.Sprintf("%s (−%d)", reason, v))
	}
	if score < 0 {
		score = 0
	}
	return score, why
}
