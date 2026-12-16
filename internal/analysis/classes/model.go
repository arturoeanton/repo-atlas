// Package classes builds the UML class diagram of a workspace from its
// stored sources: classes, interfaces, structs, enums and records with their
// fields and methods, and the relations between them (inheritance,
// implementation, composition, association). Everything comes from parsing
// the code (go/parser for Go, tree-sitter for the rest); nothing is executed
// and nothing is guessed: a relation exists only when the code names the
// other type and that type is declared in the same repo.
package classes

import "github.com/arturoeanton/repo-atlas/internal/analysis/model"

// Kinds of types.
const (
	KindClass     = "class"
	KindInterface = "interface"
	KindStruct    = "struct"
	KindEnum      = "enum"
	KindRecord    = "record"
	KindObject    = "object" // Kotlin object
	KindType      = "type"   // Go named type with methods (type X int…)
)

// Relation kinds (UML).
const (
	RelExtends     = "extends"     // generalization: hollow triangle
	RelImplements  = "implements"  // realization: dashed, hollow triangle
	RelComposition = "composition" // owns a value of the type: filled diamond
	RelAssociation = "association" // holds a reference: open arrow
	RelEmbeds      = "embeds"      // Go embedding: drawn as composition «embebe»
)

// Member is a field or a method.
type Member struct {
	Name string `json:"name"`
	// Type is the field type or the method's return type, as written.
	Type string `json:"type,omitempty"`
	// Params is the method's parameter list, as written (shortened).
	Params     string `json:"params,omitempty"`
	Visibility string `json:"vis,omitempty"` // + public, - private, # protected, ~ package/internal
	Static     bool   `json:"static,omitempty"`
	Abstract   bool   `json:"abstract,omitempty"`
	Line       int    `json:"line"`
}

// Class is one type of the diagram.
type Class struct {
	ID       string         `json:"id"` // repo:dir:Name
	Name     string         `json:"name"`
	Kind     string         `json:"kind"`
	Abstract bool           `json:"abstract,omitempty"`
	Repo     string         `json:"repo"`
	Package  string         `json:"package"` // package id: repo:dir
	Lang     string         `json:"lang"`
	Evidence model.Evidence `json:"evidence"`
	Fields   []Member       `json:"fields"`
	Methods  []Member       `json:"methods"`
	Values   []string       `json:"values,omitempty"` // enum members
	// MoreFields / MoreMethods count the members left out of a long class.
	MoreFields  int `json:"more_fields,omitempty"`
	MoreMethods int `json:"more_methods,omitempty"`
	// External are supertypes the code names but the repo does not declare
	// (framework or library types: models.Model, JpaRepository<User, Long>…).
	External []string `json:"external,omitempty"`
	// FieldsKnown is false when the language's fields could not be read
	// (only methods and relations are shown then).
	FieldsKnown bool `json:"fields_known"`

	bases  []base
	refs   []fieldRef
	sigs   map[string]string
	iface  []string // Go interface: embedded interface names
	imp    map[string]string
	pkgDir string
	drop   bool
}

// Relation is an edge of the diagram, from the dependent type to the one it
// depends on (subclass → superclass, owner → part, implementer → interface).
type Relation struct {
	ID       string         `json:"id"`
	From     string         `json:"from"`
	To       string         `json:"to"`
	Kind     string         `json:"kind"`
	Label    string         `json:"label,omitempty"` // field name
	Mult     string         `json:"mult,omitempty"`  // "*", "0..1"
	Evidence model.Evidence `json:"evidence"`
}

// Package groups the types of one directory.
type Package struct {
	ID         string `json:"id"` // repo:dir
	Repo       string `json:"repo"`
	Dir        string `json:"dir"`
	Lang       string `json:"lang"`
	Classes    int    `json:"classes"`
	Interfaces int    `json:"interfaces"`
	Relations  int    `json:"relations"`
}

// IndexEntry is a light entry for search across packages.
type IndexEntry struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Package string `json:"package"`
}

// Model is the whole workspace diagram (all repos given).
type Model struct {
	Classes   []*Class
	Relations []Relation
	Packages  []Package
	Notes     []string // what was skipped (parse failures, limits)
	byID      map[string]*Class
}

// View is what the page draws: one package (or one class and its
// neighbours) plus the types of other packages it is related to.
type View struct {
	Packages  []Package    `json:"packages"`
	Index     []IndexEntry `json:"index"`
	Package   string       `json:"package"`
	Focus     string       `json:"focus,omitempty"`
	Classes   []Class      `json:"classes"`
	Ghosts    []Class      `json:"ghosts"` // related types of other packages (no members)
	Relations []Relation   `json:"relations"`
	// Trimmed counts the types of the package left out of the drawing.
	Trimmed int      `json:"trimmed,omitempty"`
	Total   int      `json:"total"`
	Notes   []string `json:"notes,omitempty"`
	// NoFields lists the languages whose fields are not extracted.
	NoFields []string `json:"no_fields,omitempty"`
}

type base struct {
	name string // as written (may be qualified / generic)
	kind string // RelExtends | RelImplements | "" (decide by target kind)
	line int
}

type fieldRef struct {
	field string
	typ   string // type expression as written
	line  int
	// go: pointer/interface → association; value → composition
	pointer  bool
	embedded bool
	mult     string
}
