// Package people answers "who should I ask about this?" from the git history
// of an analyzed clone: authorship of the current lines (git blame), recent
// activity per area, intent comments (TODO/FIXME/NOTE…) and, optionally,
// pull requests read from the GitHub API.
//
// It is about context, not audit: shares say who knows an area best, never
// who is to blame. Emails are read from git only to merge identities and to
// recognize GitHub noreply addresses; they are never stored or returned.
// git runs with gitexec's locked-down configuration and nothing from the
// repo is executed.
package people

// Workspace is the people data of a workspace analysis.
type Workspace struct {
	Repos []Repo `json:"repos"`
}

// Window describes the history that was analyzed.
type Window struct {
	// Commits read (non-merge) and the limit used (clone depth).
	Commits int `json:"commits"`
	Limit   int `json:"limit"`
	// Since/Until are the dates (YYYY-MM-DD) of the oldest/newest commit read.
	Since string `json:"since,omitempty"`
	Until string `json:"until,omitempty"`
	// Shallow is true when the clone stops at Limit commits: lines older than
	// the boundary are "anteriores al historial analizado".
	Shallow bool `json:"shallow"`
}

// Repo is everything computed for one repo.
type Repo struct {
	Repo      string `json:"repo"`
	Available bool   `json:"available"`
	// Reason explains why there is no history (Available false).
	Reason string `json:"reason,omitempty"`
	Window Window `json:"window"`
	// Weeks are the Mondays (YYYY-MM-DD) of the activity series, oldest first.
	Weekly       []Week      `json:"activity_weekly"`
	Calendar     []Day       `json:"calendar"`
	Contributors []Person    `json:"contributors"`
	Areas        []Area      `json:"areas"`
	Files        []File      `json:"files"`
	Notes        []Note      `json:"notes"`
	PRs          []PR        `json:"prs,omitempty"`
	Blame        []FileBlame `json:"blame,omitempty"`
	// Commits referenced by Blame (index → commit). Pre-window lines use -1.
	BlameCommits []CommitRef `json:"blame_commits,omitempty"`
	// Stats on the work done (for the UI note and the report).
	BlamedFiles int  `json:"blamed_files"`
	BudgetHit   bool `json:"budget_hit,omitempty"`
}

// Week is the activity of one week.
type Week struct {
	Week    string `json:"week"`
	Commits int    `json:"commits"`
	Authors int    `json:"authors"`
}

// Day is a day with commits (days without commits are omitted).
type Day struct {
	Date    string `json:"date"`
	Commits int    `json:"commits"`
}

// Person is a contributor of the analyzed window.
type Person struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Login       string      `json:"login,omitempty"`
	AvatarURL   string      `json:"avatar_url,omitempty"`
	Commits     int         `json:"commits"`
	FirstActive string      `json:"first_active"`
	LastActive  string      `json:"last_active"`
	Areas       []AreaShare `json:"areas"`
	Languages   []string    `json:"languages"`
	Recent      []CommitRef `json:"recent"`
	// Weekly commits aligned with Repo.Weekly (small multiples).
	Weekly []int `json:"weekly"`
	Bot    bool  `json:"bot,omitempty"`
}

// AreaShare is how well a person knows an area (0–1).
type AreaShare struct {
	Path  string  `json:"path"`
	Share float64 `json:"share"`
}

// Expert is a person who knows a file or area.
type Expert struct {
	ID        string  `json:"id"`
	Share     float64 `json:"share"`
	LastTouch string  `json:"last_touch,omitempty"`
	// Lines is the share of current lines they wrote (blame), when known.
	Lines *float64 `json:"lines,omitempty"`
}

// CommitRef is a commit shown as context.
type CommitRef struct {
	SHA     string `json:"sha"`
	Subject string `json:"subject"`
	Author  string `json:"author"` // Person.ID
	Date    string `json:"date"`
}

// Area is a directory with the people who know it.
type Area struct {
	Path           string      `json:"path"`
	Files          int         `json:"files"`
	Commits        int         `json:"commits"`
	LastTouch      string      `json:"last_touch,omitempty"`
	Experts        []Expert    `json:"experts"`
	DeclaredOwners []string    `json:"declared_owners"`
	Recent         []CommitRef `json:"recent"`
	// PreWindow is the share of blamed lines older than the analyzed history.
	PreWindow float64 `json:"pre_window"`
}

// File is a file with its people context.
type File struct {
	Path           string     `json:"path"`
	Blamed         bool       `json:"blamed"`
	Commits        int        `json:"commits"`
	Experts        []Expert   `json:"experts"`
	DeclaredOwners []string   `json:"declared_owners"`
	Last           *CommitRef `json:"last,omitempty"`
	PreWindow      float64    `json:"pre_window"`
}

// Note is an intent comment (TODO, FIXME, HACK, NOTE, deprecated).
type Note struct {
	Repo string `json:"repo"`
	Path string `json:"path"`
	Line int    `json:"line"`
	Area string `json:"area"`
	Kind string `json:"kind"` // todo | fixme | hack | note | deprecated
	Text string `json:"text"`
	// Author is a Person.ID; empty when the line predates the window.
	Author    string `json:"author,omitempty"`
	AgeDays   *int   `json:"age_days,omitempty"`
	PreWindow bool   `json:"pre_window,omitempty"`
}

// PR is a merged pull request that touched one of the top files.
type PR struct {
	Number   int      `json:"number"`
	Title    string   `json:"title"`
	Author   string   `json:"author"` // GitHub login
	MergedAt string   `json:"merged_at"`
	URL      string   `json:"url"`
	Paths    []string `json:"paths"`
	shas     []string // commits looked up (not stored)
}

// FileBlame is the compact blame of one file: consecutive lines with the
// same commit form a range.
type FileBlame struct {
	Path   string     `json:"path"`
	Ranges [][3]int32 `json:"ranges"` // [start, end, commit index or -1]
}
