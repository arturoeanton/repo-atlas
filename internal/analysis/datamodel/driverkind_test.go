package datamodel

import (
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func TestEnginePerFileThenDir(t *testing.T) {
	ki := newKindIndex([]model.Import{
		{Path: "internal/store/db.go", Module: "modernc.org/sqlite"},
		{Path: "internal/inspector/mysql.go", Module: "github.com/go-sql-driver/mysql"},
		{Path: "internal/inspector/pg.go", Module: "github.com/jackc/pgx/v5/stdlib"},
	})
	cases := map[string]string{
		"internal/store/store.go":     "sqlite",   // same dir as the driver import
		"internal/inspector/mysql.go": "mysql",    // file-level wins
		"internal/inspector/pg.go":    "postgres", // file-level wins
		"internal/inspector/util.go":  "mysql",    // dir is ambiguous → repo default
		"cmd/main.go":                 "mysql",
	}
	for p, want := range cases {
		if got := ki.of(p, "mysql"); got != want {
			t.Errorf("%s: %s, quiero %s", p, got, want)
		}
	}
}
