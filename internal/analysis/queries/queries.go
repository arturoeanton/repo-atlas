// Package queries embeds the tree-sitter queries used by the extractor, one
// directory per language. Each query uses a "kind" capture (@function, @call,
// @new, @annotation, @import, @enum, @class, @const, @typeconst) plus
// sub-captures (@name, @callee, @args, @module, @value, @type, @members).
package queries

import "embed"

//go:embed */*.scm
var FS embed.FS

// Load returns the facts query for a language directory.
func Load(lang string) (string, error) {
	b, err := FS.ReadFile(lang + "/facts.scm")
	return string(b), err
}
