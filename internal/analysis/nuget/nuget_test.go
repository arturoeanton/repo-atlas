package nuget

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReferences(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "Api/Api.csproj"), `<Project><ItemGroup>
  <PackageReference Include="Azure.Messaging.ServiceBus" Version="7.18.2" />
  <PackageReference Version="1.*" Include="Temporalio" />
  <PackageReference Include="Npgsql" />
  <PackageReference Include="Acme.Library.Secret"><Version>1.2.3</Version></PackageReference>
  <PackageReference Include="../../evil" Version="1.0.0" />
</ItemGroup></Project>`)
	write(t, filepath.Join(dir, "Directory.Packages.props"), `<Project><ItemGroup><PackageVersion Include="Npgsql" Version="8.0.3" /></ItemGroup></Project>`)
	write(t, filepath.Join(dir, "obj/x.csproj"), `<PackageReference Include="Dapper" Version="2.0.0" />`)
	want := []Ref{{"Acme.Library.Secret", "1.2.3"}, {"Azure.Messaging.ServiceBus", "7.18.2"}, {"Npgsql", "8.0.3"}, {"Temporalio", "1.*"}}
	if got := References(dir); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

func TestPublicOnlyCatalogSDKs(t *testing.T) {
	for id, want := range map[string]bool{
		"Azure.Messaging.ServiceBus": true, "StackExchange.Redis": true, "Temporalio": true, "AWSSDK.S3": true,
		"Acme.Library.Secret": false, "Siigo.Library.Contracts": false, "../x": false, "": false,
	} {
		if Public(id) != want {
			t.Errorf("Public(%q) = %v", id, !want)
		}
	}
}

func TestNewest(t *testing.T) {
	vs := []string{"1.0.0", "1.10.0", "1.9.3", "2.0.0-beta.1", "2.0.0", "3.0.0-rc.1"}
	if got := newest(vs, "1."); got != "1.10.0" {
		t.Errorf("1.* -> %s", got)
	}
	if got := newest(vs, ""); got != "2.0.0" {
		t.Errorf("latest -> %s", got)
	}
	if got := newest(vs, "3."); got != "3.0.0-rc.1" {
		t.Errorf("3.* -> %s", got)
	}
}

func nupkg(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, c := range files {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(c))
	}
	zw.Close()
	return buf.Bytes()
}

// Only catalog SDKs are asked for; the best target framework is unpacked,
// by file name only; a second run uses the cache.
func TestAssemblies(t *testing.T) {
	var asked []string
	pkg := nupkg(t, map[string]string{
		"lib/netstandard2.0/Npgsql.dll": "old", "lib/net8.0/Npgsql.dll": "new", "lib/net8.0-windows7.0/Npgsql.dll": "win",
		"lib/net8.0/../../../escape.dll": "x", "tools/install.ps1": "boom", "Npgsql.nuspec": "<x/>",
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		switch {
		case strings.HasSuffix(r.URL.Path, "/index.json"):
			w.Write([]byte(`{"versions":["7.0.0","8.0.3","9.0.0-preview.1"]}`))
		case strings.HasSuffix(r.URL.Path, ".nupkg"):
			w.Write(pkg)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	repo, cache := t.TempDir(), t.TempDir()
	write(t, filepath.Join(repo, "a.csproj"), `<PackageReference Include="Npgsql" Version="8.*" /><PackageReference Include="Acme.Private.Lib" Version="1.0.0" />`)
	r := Resolver{Cache: cache, Feed: srv.URL}
	dlls, pkgs := r.Assemblies(context.Background(), repo)
	if len(dlls) != 1 || filepath.Base(dlls[0]) != "Npgsql.dll" || !reflect.DeepEqual(pkgs, []string{"Npgsql 8.0.3"}) {
		t.Fatalf("dlls=%v pkgs=%v", dlls, pkgs)
	}
	if b, _ := os.ReadFile(dlls[0]); string(b) != "new" {
		t.Errorf("unpacked %q", b)
	}
	for _, p := range asked {
		if strings.Contains(strings.ToLower(p), "acme") {
			t.Errorf("asked the feed for a private package: %s", p)
		}
	}
	// Only the assembly, the manifest and the marker are kept.
	es, _ := os.ReadDir(filepath.Join(cache, "npgsql", "8.0.3"))
	for _, e := range es {
		if n := e.Name(); n != "Npgsql.dll" && n != ".ok" && n != nuspecName {
			t.Errorf("cache holds %s", n)
		}
	}
	if len(es) < 2 {
		t.Errorf("cache holds %d entries", len(es))
	}
	n := len(asked)
	if dlls2, _ := r.Assemblies(context.Background(), repo); len(dlls2) != 1 || len(asked) != n {
		t.Errorf("second run asked the feed again: %v", asked[n:])
	}
}

// An entry unpacked before manifests were kept has no dependencies to
// follow: it is fetched again, so an old cache gives what a fresh one does.
func TestCacheEntryWithoutManifestIsFetchedAgain(t *testing.T) {
	pkg := nupkg(t, map[string]string{"lib/net8.0/Npgsql.dll": "new", "Npgsql.nuspec": "<x/>"})
	fetched := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".nupkg") {
			fetched++
			w.Write(pkg) //nolint:errcheck // test server
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	repo, cache := t.TempDir(), t.TempDir()
	write(t, filepath.Join(repo, "a.csproj"), `<PackageReference Include="Npgsql" Version="8.0.3" />`)
	old := filepath.Join(cache, "npgsql", "8.0.3")
	write(t, filepath.Join(old, "Npgsql.dll"), "old")
	write(t, filepath.Join(old, ".ok"), "")
	r := Resolver{Cache: cache, Feed: srv.URL}
	dlls, _ := r.Assemblies(context.Background(), repo)
	if fetched != 1 || len(dlls) != 1 {
		t.Fatalf("fetched=%d dlls=%v", fetched, dlls)
	}
	if b, _ := os.ReadFile(dlls[0]); string(b) != "new" {
		t.Errorf("the old entry was kept: %q", b)
	}
	if _, err := os.Stat(filepath.Join(old, nuspecName)); err != nil {
		t.Error("the manifest was not kept")
	}
	if r.Assemblies(context.Background(), repo); fetched != 1 {
		t.Errorf("a whole entry was fetched again (%d)", fetched)
	}
}
