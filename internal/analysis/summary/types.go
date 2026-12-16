// Package summary builds the deterministic «Resumen» card of each repo: what
// kind of repo it is, its stack, how it runs, what it exposes and depends on,
// its domain vocabulary, README/license, size and where to start reading.
// Every fact carries evidence (repo/path:line); the card also renders a short
// Spanish summary from templates (no AI), so the view is useful without a
// provider. Nothing from the analyzed repos is executed.
package summary

import "github.com/arturoeanton/repo-atlas/internal/analysis/model"

// Card kinds (richer than repotype: a service may be a worker, a CLI…).
const (
	KindBackend     = "backend"
	KindFrontend    = "frontend"
	KindLibrary     = "library"
	KindCLI         = "cli"
	KindWorker      = "worker"
	KindMonorepo    = "monorepo"
	KindInfra       = "infra"
	KindApplication = "application"
)

// Cite is a validated code reference (same JSON as ai.Citation).
type Cite struct {
	Repo      string `json:"repo"`
	Path      string `json:"path"`
	LineStart int    `json:"line_start,omitempty"`
	LineEnd   int    `json:"line_end,omitempty"`
}

// Fact is one statement of the card with its evidence.
type Fact struct {
	Label    string         `json:"label"`
	Detail   string         `json:"detail,omitempty"`
	Category string         `json:"category,omitempty"` // web | ui | orm | db | broker | cli | worker | rpc | auth | deploy | runtime
	Evidence model.Evidence `json:"evidence"`
}

// Lang is a language of the repo's own code (vendored/minified files excluded).
type Lang struct {
	Name  string  `json:"name"`
	Lines int     `json:"lines"`
	Pct   float64 `json:"pct"`
}

// Resource groups HTTP routes by their first meaningful path segment.
type Resource struct {
	Name     string         `json:"name"`
	Count    int            `json:"count"`
	Methods  []string       `json:"methods"`
	Sample   string         `json:"sample"`
	Ops      bool           `json:"ops,omitempty"` // health/metrics/static: not representative
	Evidence model.Evidence `json:"evidence"`
}

// Exposes is what the repo offers to others.
type Exposes struct {
	HTTP      int        `json:"http"`
	GRPC      int        `json:"grpc"`
	Consumers int        `json:"consumers"`
	Crons     int        `json:"crons"`
	CLI       int        `json:"cli"`
	Resources []Resource `json:"resources"` // up to MaxResources, ops last
	Services  []Fact     `json:"services"`  // gRPC services
	Topics    []Fact     `json:"topics"`    // consumed topics
	Jobs      []Fact     `json:"jobs"`      // crons
	Commands  []Fact     `json:"commands"`  // CLI commands
}

// Dep is something the repo depends on at runtime.
type Dep struct {
	Kind     string         `json:"kind"` // db | cache | search | broker | repo | external
	Name     string         `json:"name"`
	Target   string         `json:"target,omitempty"` // topology node id (infra:postgres, repo:billing) for links
	Evidence model.Evidence `json:"evidence"`
}

// Term is a word of the domain vocabulary.
type Term struct {
	Term     string         `json:"term"`
	Sources  []string       `json:"sources"` // tabla | entidad | ruta | proto
	Count    int            `json:"count"`
	Evidence model.Evidence `json:"evidence"`
}

// Readme is the README first paragraph (a source, not trusted blindly).
type Readme struct {
	Path      string         `json:"path"`
	Title     string         `json:"title,omitempty"`
	Paragraph string         `json:"paragraph,omitempty"`
	Lines     int            `json:"lines"`
	Useful    bool           `json:"useful"` // has a descriptive paragraph
	Evidence  model.Evidence `json:"evidence"`
}

// Stats is the size of the repo.
type Stats struct {
	LOC       int  `json:"loc"`
	Files     int  `json:"files"`
	TestFiles int  `json:"test_files"`
	HasTests  bool `json:"has_tests"`
	Endpoints int  `json:"endpoints"`
	Tables    int  `json:"tables"`
	Vendored  int  `json:"vendored_files,omitempty"` // minified/vendored files left out of LOC
}

// Reading is a file to start reading, with the reason.
type Reading struct {
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
	Why  string `json:"why"`
}

// Sentence is one cited sentence. Text carries [repo/path:line] markers;
// Citations are the markers that exist in the analysis.
type Sentence struct {
	Text      string `json:"text"`
	Verified  bool   `json:"verified"`
	Citations []Cite `json:"citations"`
}

// GlossaryItem is a domain term explained.
type GlossaryItem struct {
	Term      string `json:"term"`
	Meaning   string `json:"meaning"`
	Verified  bool   `json:"verified"`
	Citations []Cite `json:"citations"`
}

// Text is the readable summary (deterministic or AI, same shape).
type Text struct {
	Headline     Sentence       `json:"headline"`
	WhatItDoes   []Sentence     `json:"what_it_does"`
	HowItWorks   []Sentence     `json:"how_it_works"`
	Capabilities []Sentence     `json:"main_capabilities"`
	Tech         string         `json:"tech"`
	StartReading []Reading      `json:"start_reading"`
	Glossary     []GlossaryItem `json:"glossary"`
}

// Card is the deterministic summary of one repo.
type Card struct {
	Repo         string          `json:"repo"`
	FullName     string          `json:"full_name,omitempty"`
	CommitSHA    string          `json:"commit_sha"`
	Kind         string          `json:"kind"`
	KindLabel    string          `json:"kind_label"`
	KindReason   string          `json:"kind_reason"`
	KindEvidence *model.Evidence `json:"kind_evidence,omitempty"`
	Languages    []Lang          `json:"languages"`
	Runtime      string          `json:"runtime,omitempty"`
	Frameworks   []Fact          `json:"frameworks"`
	Run          []Fact          `json:"run"`
	EntryFiles   []Fact          `json:"entry_files"` // files that register most entries (Detail: "22 rutas")
	Packages     []Fact          `json:"packages"`    // monorepo packages (Detail: framework or language)
	Exposes      Exposes         `json:"exposes"`
	DependsOn    []Dep           `json:"depends_on"`
	Vocabulary   []Term          `json:"vocabulary"`
	Readme       *Readme         `json:"readme,omitempty"`
	License      *Fact           `json:"license,omitempty"`
	Stats        Stats           `json:"stats"`
	StartReading []Reading       `json:"start_reading"`
	Text         Text            `json:"text"` // deterministic summary from templates
}

// Limits of the card.
const (
	MaxResources = 6
	MaxRun       = 5
	MaxDeps      = 10
	MaxTerms     = 8
	MaxReading   = 5
	MaxGlossary  = 6
)
