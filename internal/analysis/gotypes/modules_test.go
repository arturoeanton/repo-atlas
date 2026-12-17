package gotypes

import "testing"

// A module rooted in a folder of the repo: its import paths do not carry the
// folder, and a package of another module that only shares a name is not it.
func TestPackageOfNestedModule(t *testing.T) {
	g := Build(map[string][]byte{
		"go_service/service/settings.go": []byte(`package service

import (
	"poc/settings"
	"poc/auth"
	other "github.com/acme/lib/handlers"
)

func List() { settings.ListLive(); auth.Check(); other.Do() }
`),
		"go_service/settings/repository.go": []byte("package settings\n\nfunc ListLive() {}\n"),
		"go_service/auth/auth.go":           []byte("package auth\n\nfunc Check() {}\n"),
		"go_service/handlers/h.go":          []byte("package handlers\n\nfunc Do() {}\n"),
	})
	for _, c := range []struct {
		pkg, dir string
		ext      bool
	}{
		{"settings", "go_service/settings", false},
		{"auth", "go_service/auth", false},
		{"other", "", true},
	} {
		dir, ext, ok := g.PackageOf("go_service/service/settings.go", "List", "", c.pkg)
		if !ok || dir != c.dir || ext != c.ext {
			t.Errorf("%s: %q %v %v", c.pkg, dir, ext, ok)
		}
	}
}
