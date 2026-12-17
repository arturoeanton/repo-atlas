package detect

import "github.com/arturoeanton/repo-atlas/internal/analysis/sdk"

// DriverKind returns the data store a driver import talks to (postgres,
// mongodb, redis…), or "". A repo can talk to several (an IDE with its own
// SQLite catalog that also inspects MySQL), so the engine is decided per
// file, then per directory, and only then per repo.
func DriverKind(module string) string {
	if l, ok := sdk.Lookup(module); ok && l.Kind != "" {
		switch l.Cat {
		case sdk.CatSQL, sdk.CatDoc, sdk.CatKV, sdk.CatSearch:
			return l.Kind
		}
	}
	return ""
}

// sideStore reports whether a store sits beside the main database (a cache,
// a search index): importing its driver does not make it the engine the
// repo's queries run on.
func sideStore(kind string) bool {
	switch sdk.CatOf(kind) {
	case sdk.CatKV, sdk.CatSearch:
		return kind != "bolt" && kind != "badger"
	}
	return false
}
