// Package codemetrics computes stage 8 metrics that come from the code
// itself: lines, cyclomatic complexity (counted from tree-sitter decision
// nodes) and duplication (hashes of token windows).
package codemetrics

import (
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
	for _, f := range findings {
		switch f.Severity {
		case model.SevHigh:
			pen(8, f.Rule)
		case model.SevMedium:
			pen(4, f.Rule)
		case model.SevLow:
			pen(1, f.Rule)
		}
	}
	if score < 0 {
		score = 0
	}
	return score, why
}
