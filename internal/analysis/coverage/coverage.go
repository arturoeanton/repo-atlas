// Package coverage reads line coverage from the standard report formats:
// lcov, Cobertura, JaCoCo, a Go cover profile, Istanbul's summary and a
// plain JSON document. A report is a file a test run wrote; it is read as
// data and never executed.
package coverage

import (
	"bufio"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	lcovLF      = regexp.MustCompile(`(?m)^LF:(\d+)`)
	lcovLH      = regexp.MustCompile(`(?m)^LH:(\d+)`)
	coberturaRe = regexp.MustCompile(`<coverage[^>]*\sline-rate="([0-9.]+)"`)
	// The report-level LINE counter is the last one of the document.
	jacocoRe  = regexp.MustCompile(`<counter type="LINE" missed="(\d+)" covered="(\d+)"\s*/>`)
	goModeRe  = regexp.MustCompile(`^mode: (set|count|atomic)\s*$`)
	goBlockRe = regexp.MustCompile(`^\S+:\d+\.\d+,\d+\.\d+ (\d+) (\d+)$`)
)

// Formats names what Parse understands, for messages and documentation.
const Formats = "lcov (.info), Cobertura (XML), JaCoCo (XML), perfil de Go (coverage.out), resumen de Istanbul (coverage-summary.json) o JSON {\"line_rate\": 0.83}"

func round(v float64) *float64 {
	if v < 0 {
		v = 0
	}
	if v > 100 {
		v = 100
	}
	v = float64(int(v*10+0.5)) / 10
	return &v
}

// Parse returns the line coverage (0–100) of one report, nil when the
// document is not a coverage report it knows.
func Parse(name string, b []byte) *float64 {
	s := string(b)
	trimmed := strings.TrimSpace(s)
	switch {
	case strings.HasPrefix(trimmed, "{"):
		return parseJSON([]byte(trimmed))
	case goModeRe.MatchString(firstLine(trimmed)):
		return parseGo(trimmed)
	}
	if strings.HasSuffix(name, ".info") || strings.Contains(s, "\nLF:") || strings.HasPrefix(s, "LF:") {
		lf, lh := 0, 0
		for _, m := range lcovLF.FindAllStringSubmatch(s, -1) {
			n, _ := strconv.Atoi(m[1])
			lf += n
		}
		for _, m := range lcovLH.FindAllStringSubmatch(s, -1) {
			n, _ := strconv.Atoi(m[1])
			lh += n
		}
		if lf > 0 {
			return round(float64(lh) * 100 / float64(lf))
		}
	}
	if m := coberturaRe.FindStringSubmatch(s); m != nil {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			return round(v * 100)
		}
	}
	if ms := jacocoRe.FindAllStringSubmatch(s, -1); len(ms) > 0 && strings.Contains(s, "<report") {
		m := ms[len(ms)-1]
		missed, _ := strconv.Atoi(m[1])
		covered, _ := strconv.Atoi(m[2])
		if missed+covered > 0 {
			return round(float64(covered) * 100 / float64(missed+covered))
		}
	}
	return nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimRight(s[:i], "\r")
	}
	return s
}

// parseGo reads a Go cover profile: statements covered over statements. A
// block listed twice (merged profiles) counts once, covered if any run hit it.
func parseGo(s string) *float64 {
	stmts := map[string]int{}
	hit := map[string]bool{}
	sc := bufio.NewScanner(strings.NewReader(s))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		m := goBlockRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		key := line[:strings.IndexByte(line, ' ')]
		n, _ := strconv.Atoi(m[1])
		c, _ := strconv.Atoi(m[2])
		stmts[key] = n
		hit[key] = hit[key] || c > 0
	}
	total, covered := 0, 0
	for k, n := range stmts {
		total += n
		if hit[k] {
			covered += n
		}
	}
	if total == 0 {
		return nil
	}
	return round(float64(covered) * 100 / float64(total))
}

// parseJSON reads Istanbul's coverage-summary.json ({"total":{"lines":
// {"pct":83.2}}}) and the plain forms {"line_rate":0.83}, {"coverage":83}
// and {"lines":{"covered":830,"total":1000}}.
func parseJSON(b []byte) *float64 {
	type counter struct {
		Pct     *float64 `json:"pct"`
		Covered *float64 `json:"covered"`
		Total   *float64 `json:"total"`
	}
	var d struct {
		Total *struct {
			Lines *counter `json:"lines"`
		} `json:"total"`
		Lines    *counter `json:"lines"`
		LineRate *float64 `json:"line_rate"`
		Coverage *float64 `json:"coverage"`
	}
	if json.Unmarshal(b, &d) != nil {
		return nil
	}
	of := func(c *counter) *float64 {
		switch {
		case c == nil:
			return nil
		case c.Pct != nil:
			return round(*c.Pct)
		case c.Covered != nil && c.Total != nil && *c.Total > 0:
			return round(*c.Covered * 100 / *c.Total)
		}
		return nil
	}
	if d.Total != nil {
		if v := of(d.Total.Lines); v != nil {
			return v
		}
	}
	if v := of(d.Lines); v != nil {
		return v
	}
	if d.LineRate != nil && *d.LineRate >= 0 && *d.LineRate <= 1 {
		return round(*d.LineRate * 100)
	}
	if d.Coverage != nil && *d.Coverage >= 0 && *d.Coverage <= 100 {
		return round(*d.Coverage)
	}
	return nil
}

// reportNames are the file names coverage tools write by default.
var reportNames = map[string]bool{
	"lcov.info": true, "coverage.info": true, "coverage.lcov": true,
	"coverage.xml": true, "cobertura.xml": true, "cobertura-coverage.xml": true, "coverage.cobertura.xml": true,
	"jacoco.xml": true, "jacocotestreport.xml": true,
	"coverage.out": true, "cover.out": true, "coverage.txt": true, "c.out": true,
	"coverage-summary.json": true,
}

var skipDirs = map[string]bool{".git": true, "node_modules": true, "vendor": true, ".venv": true, "venv": true, "bin": true, "obj": true, ".idea": true, ".vscode": true}

// Limits of a search: a report is small and near the root.
const (
	maxDepth  = 5
	maxFiles  = 20000
	maxReport = 20 << 20
)

// Find looks for a coverage report in a checked-out repo and returns the
// line coverage of the one nearest the root, with its path. Symbolic links
// are not followed.
func Find(dir string) (*float64, string) {
	if dir == "" {
		return nil, ""
	}
	var cands []string
	seen := 0
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		if d.IsDir() {
			if skipDirs[d.Name()] || strings.Count(filepath.ToSlash(rel), "/") >= maxDepth {
				return filepath.SkipDir
			}
			return nil
		}
		if seen++; seen > maxFiles {
			return filepath.SkipAll
		}
		if d.Type().IsRegular() && reportNames[strings.ToLower(d.Name())] {
			cands = append(cands, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Slice(cands, func(i, j int) bool {
		if a, b := strings.Count(cands[i], "/"), strings.Count(cands[j], "/"); a != b {
			return a < b
		}
		return cands[i] < cands[j]
	})
	for _, rel := range cands {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		st, err := os.Lstat(full)
		if err != nil || !st.Mode().IsRegular() || st.Size() > maxReport {
			continue
		}
		b, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		if v := Parse(rel, b); v != nil {
			return v, rel
		}
	}
	return nil, ""
}
