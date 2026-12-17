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
	"sort"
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
		"Acme.Library.Secret": false, "Acme.Library.Contracts": false, "../x": false, "": false,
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

// The packages of an organization come from its own feed: only the ids
// under its prefixes, only to it, with its credentials; nuget.org is never
// asked for them nor sees the credentials.
func TestPrivateFeed(t *testing.T) {
	var public, private []string
	pub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		public = append(public, r.URL.Path)
		if r.Header.Get("Authorization") != "" {
			t.Errorf("the public feed received credentials: %s", r.URL.Path)
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/index.json"):
			w.Write([]byte(`{"versions":["8.0.3"]}`))
		case strings.HasSuffix(r.URL.Path, ".nupkg"):
			w.Write(nupkg(t, map[string]string{"lib/net8.0/Npgsql.dll": "pg", "Npgsql.nuspec": "<x/>"}))
		default:
			http.NotFound(w, r)
		}
	}))
	defer pub.Close()
	token := "t0ken"
	var priv *httptest.Server
	priv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		private = append(private, r.URL.Path)
		if u, p, ok := r.BasicAuth(); !ok || u != "ci" || p != token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v3/index.json":
			w.Write([]byte(`{"resources":[{"@id":"https://evil.example/flat/","@type":"PackageBaseAddress/3.0.0"},{"@id":"` + priv.URL + `/flat/","@type":"PackageBaseAddress/3.0.0"}]}`))
		case "/flat/acme.contracts/1.2.0/acme.contracts.1.2.0.nupkg":
			w.Write(nupkg(t, map[string]string{"lib/net8.0/Acme.Contracts.dll": "contracts",
				"Acme.Contracts.nuspec": `<package><dependencies><dependency id="Acme.Core" version="2.0.0" /><dependency id="Other.Private" version="1.0.0" /></dependencies></package>`}))
		case "/flat/acme.core/2.0.0/acme.core.2.0.0.nupkg":
			w.Write(nupkg(t, map[string]string{"lib/net8.0/Acme.Core.dll": "core", "Acme.Core.nuspec": "<x/>"}))
		default:
			http.NotFound(w, r)
		}
	}))
	defer priv.Close()

	repo := t.TempDir()
	write(t, filepath.Join(repo, "a.csproj"), `<PackageReference Include="Npgsql" Version="8.0.3" /><PackageReference Include="Acme.Contracts" Version="1.2.0" /><PackageReference Include="Other.Private" Version="1.0.0" />`)
	names := func(dlls []string) string {
		var out []string
		for _, d := range dlls {
			out = append(out, filepath.Base(d))
		}
		sort.Strings(out)
		return strings.Join(out, " ")
	}

	var warns []string
	r := Resolver{Cache: t.TempDir(), Feed: pub.URL, Warn: func(m string) { warns = append(warns, m) },
		Private: &Private{URL: priv.URL + "/v3/index.json", User: "ci", Token: token, Prefixes: []string{"Acme."}}}
	dlls, _ := r.Assemblies(context.Background(), repo)
	if got := names(dlls); got != "Acme.Contracts.dll Acme.Core.dll Npgsql.dll" {
		t.Errorf("assemblies: %s", got)
	}
	for _, p := range public {
		if l := strings.ToLower(p); strings.Contains(l, "acme") || strings.Contains(l, "other") {
			t.Errorf("the public feed was asked for a private package: %s", p)
		}
	}
	for _, p := range private {
		if l := strings.ToLower(p); strings.Contains(l, "npgsql") || strings.Contains(l, "other") {
			t.Errorf("the private feed was asked for a package outside its prefixes: %s", p)
		}
	}
	if len(warns) != 0 {
		t.Errorf("warnings: %v", warns)
	}

	// Rejected credentials: said once, without the token, and the public
	// packages still resolve.
	warns, private = nil, nil
	r = Resolver{Cache: t.TempDir(), Feed: pub.URL, Warn: func(m string) { warns = append(warns, m) },
		Private: &Private{URL: priv.URL + "/flat", User: "ci", Token: "wrong-" + token, Prefixes: []string{"Acme."}}}
	dlls, _ = r.Assemblies(context.Background(), repo)
	if got := names(dlls); got != "Npgsql.dll" {
		t.Errorf("assemblies with rejected credentials: %s", got)
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "rechazó las credenciales") || strings.Contains(warns[0], token) {
		t.Errorf("warnings: %q", warns)
	}
	if len(private) != 1 {
		t.Errorf("a feed that rejects the credentials was asked %d times", len(private))
	}
}

func TestPrivateFeedSettings(t *testing.T) {
	for name, c := range map[string]struct {
		feed, prefixes, token string
		ok, nilFeed           bool
	}{
		"not configured":             {"", "", "", true, true},
		"https with a token":         {"https://pkgs.example/v3/index.json", "Acme., Contoso.", "x", true, false},
		"a token over plain http":    {"http://pkgs.example/v3/index.json", "Acme.", "x", false, true},
		"plain http on this machine": {"http://localhost:5000/v3/index.json", "Acme.", "x", true, false},
		"without prefixes":           {"https://pkgs.example/v3/index.json", "", "x", false, true},
		"credentials in the URL":     {"https://ci:x@pkgs.example/v3/index.json", "Acme.", "", false, true},
		"a prefix that is no id":     {"https://pkgs.example/v3/index.json", "../x", "", false, true},
	} {
		t.Setenv("NUGET_PRIVATE_FEED", c.feed)
		t.Setenv("NUGET_PRIVATE_PREFIXES", c.prefixes)
		t.Setenv("NUGET_PRIVATE_TOKEN", c.token)
		p, err := PrivateFromEnv()
		if (err == nil) != c.ok || (p == nil) != c.nilFeed {
			t.Errorf("%s: feed=%v err=%v", name, p != nil, err)
		}
		if err != nil && c.token != "" && strings.Contains(err.Error(), "ci:x") {
			t.Errorf("%s: the error repeats the URL with its credentials", name)
		}
	}
	p := &Private{Prefixes: []string{"Acme."}}
	for id, want := range map[string]bool{"Acme.Contracts": true, "acme.core": true, "Acme": false, "AcmeX.Lib": false, "Npgsql": false, "Acme./../x": false} {
		if p.owns(id) != want {
			t.Errorf("owns(%q) = %v", id, !want)
		}
	}
}
