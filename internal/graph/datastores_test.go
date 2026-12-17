package graph

import (
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func dbOut(db, access string, tables ...string) model.Outbound {
	return model.Outbound{Kind: model.OutDB, DB: db, Access: access, Tables: tables, Resolved: true, Evidence: model.Evidence{Path: "x", Line: 1}}
}

func repoWith(name, dbName string, outs ...model.Outbound) model.RepoResult {
	r := model.RepoResult{Repo: model.RepoRef{Name: name}, Outbounds: outs}
	if dbName != "" {
		r.Config.Infra = []model.InfraRef{{Kind: "postgres", Database: dbName}}
	}
	return r
}

func TestStoresAndSharedData(t *testing.T) {
	repos := []model.RepoResult{
		repoWith("invoices-core", "invoices", dbOut("postgres", "write", "invoices"), dbOut("postgres", "read", "invoices")),
		repoWith("ml-scoring", "scoring", dbOut("postgres", "read", "invoices"), dbOut("postgres", "write", "scores")),
		repoWith("reports", "invoices", dbOut("postgres", "read", "invoices")),
		repoWith("cache-only", "", dbOut("redis", "read")),
	}
	stores := Stores(repos)
	if len(stores) != 3 {
		t.Fatalf("stores: %+v", stores)
	}
	var inv Store
	for _, s := range stores {
		if s.ID == "infra:postgres/invoices" {
			inv = s
		}
	}
	if !inv.Shared || len(inv.Users) != 2 || inv.Users[0].Access != "lee y escribe" || inv.Users[1].Access != "lee" || inv.Name != "invoices" {
		t.Errorf("invoices store: %+v", inv)
	}
	fs := SharedData(repos, stores)
	var rules []string
	for _, f := range fs {
		rules = append(rules, f.Rule+" "+f.Repo)
	}
	// The store two repos name is shared; ml-scoring reads a table another
	// service writes from a database of its own; reports is covered by the
	// shared store, not reported twice.
	want := "shared-database invoices-core|shared-database reports|shared-table ml-scoring"
	if got := strings.Join(rules, "|"); got != want {
		t.Errorf("findings:\n got %s\nwant %s", got, want)
	}
}
