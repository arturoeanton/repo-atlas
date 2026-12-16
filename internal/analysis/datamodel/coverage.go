package datamodel

import (
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// Coverage says how much of the data-related code the deterministic
// extraction understood. Files with signals that define data (ORM imports and
// annotations, CREATE TABLE, schema builders…) but that produced no table are
// gaps; an AI completion may fill them (see docs/DATA_MODEL_CONTRACT.md).
type Coverage struct {
	DataFiles    int            `json:"data_files"`    // files with data signals (definitions or data paths)
	CoveredFiles int            `json:"covered_files"` // of them, files cited by a table, column or relation
	GapFiles     int            `json:"gap_files"`     // files that define data but produced no table
	Gaps         []CoverageGap  `json:"gaps"`          // the most relevant gap files (capped)
	QueryOnly    []string       `json:"query_only"`    // table ids seen only in queries, without columns
	UnlinkedFKs  []string       `json:"unlinked_fks"`  // "<table id>.<column>" named like a FK without relation
	NeedsAI      bool           `json:"needs_ai"`
	Repos        []RepoCoverage `json:"repos"`
}

// RepoCoverage holds the per-repo counts (so the totals follow visibility).
type RepoCoverage struct {
	Repo         string `json:"repo"`
	DataFiles    int    `json:"data_files"`
	CoveredFiles int    `json:"covered_files"`
	GapFiles     int    `json:"gap_files"`
}

// CoverageGap is a file with data-definition signals and no extracted table.
type CoverageGap struct {
	Repo    string   `json:"repo"`
	Path    string   `json:"path"`
	Line    int      `json:"line"` // first signal
	Lines   int      `json:"lines"`
	Signals []string `json:"signals"`
	Score   int      `json:"score"`
}

// MaxGaps caps the gap files listed in Coverage.Gaps.
const MaxGaps = 40

type signal struct {
	label string
	re    *regexp.Regexp
	exts  string // space-separated extensions ("" = any)
	// registry signals (DbSet<…>, AutoMigrate…) only list entities defined
	// elsewhere: they are not a gap when the repo already has ORM tables.
	registry bool
}

var defSignals = []signal{
	{label: "CREATE TABLE", re: regexp.MustCompile(`(?i)\bCREATE\s+TABLE\b`)},
	{label: "@Entity", re: regexp.MustCompile(`@(?:[\w.]+\.)?Entity\b`), exts: ".java .kt .ts .js"},
	{label: "@Table", re: regexp.MustCompile(`@(?:[\w.]+\.)?Table\s*\(`), exts: ".java .kt"},
	{label: "@Document", re: regexp.MustCompile(`@Document\s*\(`), exts: ".java .kt"},
	{label: "DbSet<>", re: regexp.MustCompile(`\bDbSet<`), exts: ".cs", registry: true},
	{label: "modelBuilder.Entity", re: regexp.MustCompile(`modelBuilder\.Entity\b`), exts: ".cs"},
	{label: "[Table]", re: regexp.MustCompile(`\[Table\(`), exts: ".cs"},
	{label: "IEntityTypeConfiguration", re: regexp.MustCompile(`IEntityTypeConfiguration<`), exts: ".cs"},
	{label: "gorm", re: regexp.MustCompile("gorm:\"|\\bgorm\\.Model\\b"), exts: ".go"},
	{label: "AutoMigrate", re: regexp.MustCompile(`\.AutoMigrate\(`), exts: ".go", registry: true},
	{label: "db tags", re: regexp.MustCompile("`[^`\\n]*\\bdb:\"\\w+\""), exts: ".go"},
	{label: "Couchbase", re: regexp.MustCompile(`\bgocb\.Connect\(|\.Bucket\(`), exts: ".go"},
	{label: "bson tags", re: regexp.MustCompile("`[^`\\n]*\\bbson:\"\\w+"), exts: ".go"},
	{label: "SQLAlchemy", re: regexp.MustCompile(`\bdb\.Model\b|declarative_base\(|\bDeclarativeBase\b|\bmapped_column\(|\b(?:sa|sqlalchemy|db)\.Column\(|^\s*\w+\s*=\s*Column\(`), exts: ".py"},
	{label: "Django models", re: regexp.MustCompile(`\bmodels\.Model\b`), exts: ".py"},
	{label: "SQLModel", re: regexp.MustCompile(`SQLModel\s*,\s*table\s*=\s*True`), exts: ".py"},
	{label: "Alembic", re: regexp.MustCompile(`\bop\.create_table\(`), exts: ".py"},
	{label: "Peewee/Mongo", re: regexp.MustCompile(`\(\s*(?:peewee\.)?Model\s*\)|\bmongoengine\b`), exts: ".py"},
	{label: "Sequelize", re: regexp.MustCompile(`\bsequelize\.define\(|\.init\(\s*\{[^}]*\bDataTypes\.`), exts: ".ts .js .mjs .cjs"},
	{label: "Mongoose", re: regexp.MustCompile(`new\s+(?:mongoose\.)?Schema\s*\(|mongoose\.model\(`), exts: ".ts .js .mjs .cjs"},
	{label: "Drizzle", re: regexp.MustCompile(`\b(?:pg|mysql|sqlite)Table\s*\(`), exts: ".ts .js .mjs .cjs"},
	{label: "Knex", re: regexp.MustCompile(`\.createTable\(`), exts: ".ts .js .mjs .cjs"},
	{label: "Prisma model", re: regexp.MustCompile(`(?m)^\s*model\s+\w+\s*\{`), exts: ".prisma"},
	{label: "Rails", re: regexp.MustCompile(`\bcreate_table\b|<\s*(?:ApplicationRecord|ActiveRecord::Base)\b`), exts: ".rb"},
	{label: "Hibernate XML", re: regexp.MustCompile(`<hibernate-mapping`), exts: ".xml"},
	{label: "Liquibase", re: regexp.MustCompile(`\bcreateTable\b`), exts: ".xml .yaml .yml"},
}

var dataDirs = map[string]bool{
	"model": true, "models": true, "entity": true, "entities": true, "domain": true, "migrations": true, "migration": true,
	"schema": true, "schemas": true, "repository": true, "repositories": true, "repo": true, "dao": true, "daos": true,
	"persistence": true, "db": true, "database": true, "orm": true, "store": true, "storage": true,
}

var codeExts = map[string]bool{".java": true, ".kt": true, ".cs": true, ".go": true, ".py": true, ".ts": true, ".js": true, ".mjs": true, ".cjs": true, ".rb": true, ".php": true, ".sql": true, ".prisma": true}

func pathSignal(p string) bool {
	if !codeExts[strings.ToLower(path.Ext(p))] {
		return false
	}
	for _, seg := range strings.Split(strings.ToLower(path.Dir(p)), "/") {
		if dataDirs[seg] {
			return true
		}
	}
	base := strings.ToLower(strings.TrimSuffix(path.Base(p), path.Ext(p)))
	return base == "models" || base == "schema" || base == "entities" || strings.HasSuffix(base, "repository") || strings.HasSuffix(base, "dbcontext")
}

// fileSignals returns the definition signals of a file and the line of the first one.
func fileSignals(p, text string) (labels []string, regs []bool, line int) {
	ext := strings.ToLower(path.Ext(p))
	first := -1
	for _, sg := range defSignals {
		if sg.exts != "" && !strings.Contains(" "+sg.exts+" ", " "+ext+" ") {
			continue
		}
		loc := sg.re.FindStringIndex(text)
		if loc == nil {
			continue
		}
		labels, regs = append(labels, sg.label), append(regs, sg.registry)
		if first < 0 || loc[0] < first {
			first = loc[0]
		}
	}
	if first >= 0 {
		line = strings.Count(text[:first], "\n") + 1
	}
	return labels, regs, line
}

// coverage computes the deterministic coverage of a built model.
func coverage(repoNames []string, sources map[string]map[string][]byte, dm *DataModel) *Coverage {
	cited := map[string]bool{} // repo/path
	ormRepo := map[string]bool{}
	for _, t := range dm.Tables {
		if len(t.DefinedIn) == 0 {
			continue // only seen in queries: its evidence is a call site
		}
		for _, e := range t.Evidence {
			cited[e.Repo+"/"+e.Path] = true
		}
		for _, r := range t.DefinedIn {
			ormRepo[r] = true
		}
	}
	for _, r := range dm.Relations {
		cited[r.Evidence.Repo+"/"+r.Evidence.Path] = true
	}
	cov := &Coverage{}
	var gaps []CoverageGap
	for _, repo := range repoNames {
		rc := RepoCoverage{Repo: repo}
		paths := make([]string, 0, len(sources[repo]))
		for p := range sources[repo] {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		for _, p := range paths {
			if symbols.IsTestPath(p) {
				continue
			}
			text := string(sources[repo][p])
			labels, regs, line := fileSignals(p, text)
			ps := pathSignal(p)
			if len(labels) == 0 && !ps {
				continue
			}
			rc.DataFiles++
			if cited[repo+"/"+p] {
				rc.CoveredFiles++
				continue
			}
			onlyRegistry := len(labels) > 0
			for _, r := range regs {
				onlyRegistry = onlyRegistry && r
			}
			if len(labels) == 0 || onlyRegistry && ormRepo[repo] {
				continue
			}
			rc.GapFiles++
			n := strings.Count(text, "\n") + 1
			score := 10*len(labels) + min(n/40, 5)
			if ps {
				score += 5
			}
			gaps = append(gaps, CoverageGap{Repo: repo, Path: p, Line: line, Lines: n, Signals: labels, Score: score})
		}
		cov.Repos = append(cov.Repos, rc)
	}
	sort.SliceStable(gaps, func(i, j int) bool { return gaps[i].Score > gaps[j].Score })
	if len(gaps) > MaxGaps {
		gaps = gaps[:MaxGaps]
	}
	cov.Gaps = gaps
	for _, t := range dm.Tables {
		if len(t.DefinedIn) == 0 && len(t.Columns) == 0 {
			cov.QueryOnly = append(cov.QueryOnly, t.ID)
		}
		for _, c := range t.Columns {
			sn := strings.ToLower(snake(c.Name))
			if c.FK == nil && strings.HasSuffix(sn, "_id") && len(sn) > 3 && (!c.PK || len(t.Columns) != 1) {
				cov.UnlinkedFKs = append(cov.UnlinkedFKs, t.ID+"."+c.Name)
			}
		}
	}
	cov.totals()
	return cov
}

// totals recomputes the sums and needs_ai from the per-repo counts.
func (c *Coverage) totals() {
	c.DataFiles, c.CoveredFiles, c.GapFiles = 0, 0, 0
	for _, r := range c.Repos {
		c.DataFiles += r.DataFiles
		c.CoveredFiles += r.CoveredFiles
		c.GapFiles += r.GapFiles
	}
	c.NeedsAI = c.GapFiles > 0 || len(c.QueryOnly) > 0
	c.normalize()
}

func (c *Coverage) normalize() {
	if c.Gaps == nil {
		c.Gaps = []CoverageGap{}
	}
	for i := range c.Gaps {
		if c.Gaps[i].Signals == nil {
			c.Gaps[i].Signals = []string{}
		}
	}
	if c.QueryOnly == nil {
		c.QueryOnly = []string{}
	}
	if c.UnlinkedFKs == nil {
		c.UnlinkedFKs = []string{}
	}
	if c.Repos == nil {
		c.Repos = []RepoCoverage{}
	}
}

// filter keeps what visible repos and kept tables justify.
func (c *Coverage) filter(visible func(string) bool, kept map[string]bool) *Coverage {
	if c == nil {
		return nil
	}
	out := &Coverage{}
	for _, r := range c.Repos {
		if visible(r.Repo) {
			out.Repos = append(out.Repos, r)
		}
	}
	for _, g := range c.Gaps {
		if visible(g.Repo) {
			out.Gaps = append(out.Gaps, g)
		}
	}
	for _, id := range c.QueryOnly {
		if kept[id] {
			out.QueryOnly = append(out.QueryOnly, id)
		}
	}
	for _, x := range c.UnlinkedFKs {
		if i := strings.LastIndexByte(x, '.'); i > 0 && kept[x[:i]] {
			out.UnlinkedFKs = append(out.UnlinkedFKs, x)
		}
	}
	out.totals()
	return out
}
