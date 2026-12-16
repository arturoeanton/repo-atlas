// Package report builds the exportable analysis report of a workspace: one
// document model (sections made of blocks) and two renderers, GitHub-flavored
// Markdown and a self-contained, print-quality HTML page (the PDF is that HTML
// printed by headless Chrome, see internal/report/pdf).
//
// Rules: nothing is invented (missing values are «—» and empty sections say
// «sin datos suficientes»), every item cites repo/path:line, and secret values
// never appear (only their kind and location).
package report

import "time"

// NoData is the one-line body of a section without data.
const NoData = "sin datos suficientes"

// Dash is a missing value.
const Dash = "—"

// Report is the whole document.
type Report struct {
	Meta     Meta
	Sections []Section
}

// Meta is the cover page.
type Meta struct {
	Workspace   string
	Name        string
	GeneratedAt time.Time
	AnalyzedAt  time.Time
	Version     string
	Repos       []RepoMeta
}

// RepoMeta is one analyzed repo on the cover.
type RepoMeta struct {
	Name      string
	FullName  string
	Kind      string
	Languages string
	Commit    string // short SHA without the "content-" prefix
	Git       bool   // false when the commit is a content hash (no git history)
}

// Section is a numbered chapter of the report.
type Section struct {
	ID     string // anchor, e.g. "seguridad"
	Title  string
	Lead   string // one-line description under the title
	Empty  string // set when there is no data: the only line of the section
	Blocks []Block
}

// Block kinds.
const (
	KindHeading = "heading" // Text, Level (3 or 4), Tag
	KindPara    = "para"    // Text, Tone ("" | muted | note)
	KindStats   = "stats"   // Stats
	KindTable   = "table"   // Table
	KindDiagram = "diagram" // Diagram
	KindChart   = "chart"   // Chart
	KindCallout = "callout" // Text, Tone (info | warn | danger | ok)
	KindList    = "list"    // Items
	KindFinding = "finding" // Finding
)

// Block is one piece of a section. Only the fields of its Kind are set.
type Block struct {
	Kind    string
	Text    string
	Level   int
	Tone    string
	Tag     string
	Stats   []Stat
	Table   *Table
	Diagram *Diagram
	Chart   *Chart
	Items   []Item
	Finding *Finding
}

// Stat is a headline number.
type Stat struct {
	Label string
	Value string
	Hint  string
	Tone  string // "" | ok | warn | danger
}

// Cell kinds.
const (
	CellText  = ""
	CellCode  = "code"
	CellCite  = "cite"
	CellSev   = "sev"
	CellConf  = "conf"
	CellNum   = "num"
	CellMuted = "muted"
)

// Cell is a table cell. Tag is an extra badge (e.g. "IA").
type Cell struct {
	Text string
	Kind string
	Tag  string
}

// Table is a data table. Note is shown under it (e.g. "se muestran 50 de 80").
type Table struct {
	Head []string
	Rows [][]Cell
	Note string
	// Compact uses a smaller font (long catalogs).
	Compact bool
}

// Diagram is a rendered diagram: SVG for HTML/PDF, Mermaid for Markdown.
type Diagram struct {
	Title   string
	SVG     string
	Mermaid string
	Note    string
}

// Chart is an inline SVG chart; Data is its content as a table (Markdown).
type Chart struct {
	Title string
	SVG   string
	Data  *Table
}

// Item is a list entry with an optional citation and badge.
type Item struct {
	Text string
	Cite string
	Tag  string
	Sev  string
}

// Finding is a detailed security/quality finding.
type Finding struct {
	Severity    string
	Title       string
	Meta        []string // rule, category, confidence, CWE, OWASP
	Where       string   // repo/path:line
	Function    string
	Entry       string
	Snippet     string // already redacted; empty for secrets
	Description string
	Attack      string
	Fix         string
}
