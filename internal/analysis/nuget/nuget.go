// Package nuget gives the Roslyn indexer the real types of the public SDKs a
// C# repo uses: it reads the package references the projects declare,
// downloads those packages from nuget.org and unpacks their reference
// assemblies into a cache.
//
// Nothing of the analyzed repo runs: there is no restore, no MSBuild, no
// script of the package. The assemblies are only read as metadata.
//
// Only packages of the SDK catalog are requested from nuget.org (database
// drivers, brokers, cloud SDKs): the name of a private package never goes
// there. The packages of an organization come from its own feed, when the
// operator configures one (see Private): only the ids under the prefixes the
// operator names are asked for, and only to that feed.
package nuget

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/sdk"
)

const (
	feed         = "https://api.nuget.org/v3-flatcontainer"
	maxPackages  = 60
	maxProjFiles = 2000
	maxProjBytes = 2 << 20
	maxNupkg     = 96 << 20
	maxDLL       = 48 << 20
	maxDLLs      = 40
	maxDepth     = 2
	maxNuspec    = 1 << 20
	nuspecName   = "package.nuspec"
	// Timeout bounds the whole resolution of a repo's packages.
	Timeout = 90 * time.Second
)

// Ref is a package a project declares.
type Ref struct{ ID, Version string }

var (
	tagRe     = regexp.MustCompile(`(?s)<Package(Reference|Version)\b([^>]*?)(/>|>(.*?)</Package(?:Reference|Version)>)`)
	attrRe    = regexp.MustCompile(`\b(Include|Update|Version|VersionOverride)\s*=\s*"([^"]*)"`)
	childRe   = regexp.MustCompile(`<Version>\s*([^<\s]+)\s*</Version>`)
	idRe      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
	versionRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+){1,3}(-[0-9A-Za-z.-]{1,40})?$`)
)

// publicIDs are packages of the catalog's SDKs whose id is not the namespace
// the catalog knows them by.
var publicIDs = map[string]bool{
	"awssdk.s3": true, "awssdk.sqs": true, "awssdk.dynamodbv2": true, "awssdk.simplenotificationservice": true,
	"awssdk.simpleemail": true, "awssdk.core": true, "rabbitmq.client": true, "confluent.kafka": true,
	"masstransit": true, "masstransit.abstractions": true, "stripe.net": true, "azure.core": true,
	"microsoft.entityframeworkcore.relational": true, "microsoft.entityframeworkcore.abstractions": true,
	"mongodb.driver.core": true, "mongodb.bson": true, "nest": true, "elasticsearch.net": true,
}

// Public reports whether a package id is a public SDK of the catalog: the
// only ones this package asks nuget.org for.
func Public(id string) bool {
	if !idRe.MatchString(id) {
		return false
	}
	if publicIDs[strings.ToLower(id)] {
		return true
	}
	if _, ok := sdk.Lookup(id); ok {
		return true
	}
	// The .NET Aspire integration of a public SDK (Aspire.StackExchange.Redis,
	// Aspire.Npgsql.EntityFrameworkCore.PostgreSQL): the SDK comes with it.
	if rest, ok := strings.CutPrefix(strings.ToLower(id), "aspire."); ok && !strings.HasPrefix(rest, "hosting") {
		_, ok := lookupFold(id[len("aspire."):])
		return ok
	}
	return false
}

// lookupFold is sdk.Lookup for an id whose case may differ from the catalog's.
func lookupFold(id string) (sdk.Lib, bool) {
	if l, ok := sdk.Lookup(id); ok {
		return l, true
	}
	for _, alt := range []string{"StackExchange.Redis", "RabbitMQ.Client", "Npgsql", "Microsoft.EntityFrameworkCore.SqlServer", "Microsoft.Data.SqlClient",
		"MongoDB.Driver", "Confluent.Kafka", "Azure.Messaging.ServiceBus", "Azure.Storage.Blobs", "MySqlConnector", "NATS.Net", "Azure.AI.OpenAI", "OpenAI",
		"Microsoft.Azure.Cosmos", "Elastic.Clients.Elasticsearch", "Pomelo.EntityFrameworkCore.MySql", "Oracle.EntityFrameworkCore", "Azure.Messaging.EventHubs"} {
		if strings.HasPrefix(strings.ToLower(id), strings.ToLower(alt)) {
			return sdk.Lookup(alt)
		}
	}
	return sdk.Lib{}, false
}

// References reads the package references of every project of dir
// (*.csproj, *.fsproj, *.props): PackageReference items, with the versions
// of central package management (PackageVersion) when they carry none.
func References(dir string) []Ref {
	versions := map[string]string{}
	ids := map[string]string{} // lowercased id -> id as written
	n := 0
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "bin", "obj", "node_modules", "packages":
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		switch strings.ToLower(filepath.Ext(p)) {
		case ".csproj", ".fsproj", ".props", ".targets":
		default:
			return nil
		}
		if n++; n > maxProjFiles {
			return fs.SkipAll
		}
		if st, err := d.Info(); err != nil || st.Size() > maxProjBytes {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		for _, m := range tagRe.FindAllSubmatch(b, -1) {
			id, ver := "", ""
			for _, a := range attrRe.FindAllSubmatch(m[2], -1) {
				switch string(a[1]) {
				case "Include", "Update":
					id = string(a[2])
				default:
					ver = string(a[2])
				}
			}
			if c := childRe.FindSubmatch(m[4]); c != nil && ver == "" {
				ver = string(c[1])
			}
			if !idRe.MatchString(id) {
				continue
			}
			k := strings.ToLower(id)
			if string(m[1]) == "Reference" {
				ids[k] = id
			}
			if ver != "" && versions[k] == "" {
				versions[k] = ver
			}
		}
		return nil
	})
	var out []Ref
	for k, id := range ids {
		out = append(out, Ref{ID: id, Version: versions[k]})
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].ID) < strings.ToLower(out[j].ID) })
	return out
}

// Resolver downloads packages into Cache.
type Resolver struct {
	Cache  string       // directory of the cache
	Client *http.Client // nil: a client with a timeout
	Feed   string       // "" = nuget.org
	// Private is the organization's own feed, nil when there is none.
	Private *Private
	// Warn receives what a person should know (the private feed rejected
	// the credentials); never a secret. nil: nothing is reported.
	Warn func(string)
}

// Private is a NuGet v3 feed of an organization (Azure Artifacts, GitHub
// Packages, a self-hosted one) and the package ids that live in it.
type Private struct {
	// URL is the feed: its service index (…/index.json) or the base of its
	// flat container.
	URL string
	// User and Token authenticate (HTTP Basic). They are sent only to the
	// host of URL, over HTTPS, and never logged.
	User, Token string
	// Prefixes are the ids that belong to the feed («Acme.» matches
	// Acme.Contracts). A package outside them is never asked to it.
	Prefixes []string

	base string // the flat container, resolved once
	dead bool   // the feed failed in a way that will not change during this run
}

// PrivateFromEnv reads the organization's feed from the environment:
// NUGET_PRIVATE_FEED, NUGET_PRIVATE_PREFIXES (comma separated) and, when it
// needs them, NUGET_PRIVATE_USER and NUGET_PRIVATE_TOKEN. nil when it is not
// configured, or is configured in a way that would be unsafe (credentials
// over plain HTTP, no prefixes).
func PrivateFromEnv() (*Private, error) {
	u := strings.TrimSpace(os.Getenv("NUGET_PRIVATE_FEED"))
	if u == "" {
		return nil, nil
	}
	p := &Private{URL: u, User: os.Getenv("NUGET_PRIVATE_USER"), Token: os.Getenv("NUGET_PRIVATE_TOKEN")}
	for _, x := range strings.Split(os.Getenv("NUGET_PRIVATE_PREFIXES"), ",") {
		if x = strings.TrimSpace(x); x != "" {
			p.Prefixes = append(p.Prefixes, x)
		}
	}
	if err := p.valid(); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *Private) valid() error {
	pu, err := url.Parse(p.URL)
	if err != nil || pu.Host == "" || pu.Scheme != "https" && pu.Scheme != "http" {
		return errors.New("feed privado de NuGet: NUGET_PRIVATE_FEED no es una URL http(s)")
	}
	if pu.User != nil {
		return errors.New("feed privado de NuGet: las credenciales no van en la URL (usa NUGET_PRIVATE_USER y NUGET_PRIVATE_TOKEN)")
	}
	if pu.Scheme == "http" && p.Token != "" && !loopback(pu.Hostname()) {
		return errors.New("feed privado de NuGet: con credenciales el feed debe ser https")
	}
	if len(p.Prefixes) == 0 {
		return errors.New("feed privado de NuGet: falta NUGET_PRIVATE_PREFIXES (qué paquetes son de ese feed)")
	}
	for _, x := range p.Prefixes {
		if !idRe.MatchString(x) {
			return errors.New("feed privado de NuGet: prefijo de paquete inválido en NUGET_PRIVATE_PREFIXES")
		}
	}
	return nil
}

func loopback(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// owns reports whether a package id belongs to the private feed.
func (p *Private) owns(id string) bool {
	if p == nil || !idRe.MatchString(id) {
		return false
	}
	for _, x := range p.Prefixes {
		if len(id) >= len(x) && strings.EqualFold(id[:len(x)], x) {
			return true
		}
	}
	return false
}

// wanted: the package may be requested, and from which feed. A private id
// is never asked to nuget.org, whatever the catalog says.
func (r Resolver) wanted(id string) bool { return r.Private.owns(id) || Public(id) }

// DefaultCache is the cache directory when none is configured.
func DefaultCache() string {
	if d := os.Getenv("NUGET_CACHE_DIR"); d != "" {
		return d
	}
	if d, err := os.UserCacheDir(); err == nil {
		return filepath.Join(d, "repoatlas", "nuget")
	}
	return filepath.Join(os.TempDir(), "repoatlas-nuget")
}

// Assemblies returns the reference assemblies of the public SDK packages
// dir's projects declare, and the packages they come from («Id Version»).
// A package that cannot be fetched is skipped: its types then stay known by
// name only, as without this step.
func (r Resolver) Assemblies(ctx context.Context, dir string) (dlls, packages []string) {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	n := 0
	seen := map[string]bool{}
	type item struct {
		ref   Ref
		depth int
	}
	var queue []item
	for _, ref := range References(dir) {
		queue = append(queue, item{ref, 0})
	}
	for len(queue) > 0 {
		it := queue[0]
		queue = queue[1:]
		id := strings.ToLower(it.ref.ID)
		if seen[id] || !r.wanted(it.ref.ID) {
			continue
		}
		seen[id] = true
		if n++; n > maxPackages || ctx.Err() != nil {
			break
		}
		ver, files, err := r.fetch(ctx, id, it.ref.Version)
		if err != nil {
			continue
		}
		if len(files) > 0 {
			dlls = append(dlls, files...)
			packages = append(packages, it.ref.ID+" "+ver)
		}
		// The packages it depends on carry the types its API exposes
		// (Aspire.StackExchange.Redis → StackExchange.Redis). Only those of
		// the catalog are followed.
		if it.depth < maxDepth {
			for _, d := range dependencies(filepath.Join(r.Cache, id, ver)) {
				if !seen[strings.ToLower(d.ID)] && r.wanted(d.ID) {
					queue = append(queue, item{d, it.depth + 1})
				}
			}
		}
	}
	return dlls, packages
}

var depRe = regexp.MustCompile(`<dependency\s+id="([^"]+)"(?:\s+version="([^"]*)")?`)

// dependencies reads the packages an unpacked package depends on, with the
// lowest version each range accepts.
func dependencies(dir string) []Ref {
	b, err := os.ReadFile(filepath.Join(dir, nuspecName))
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []Ref
	for _, m := range depRe.FindAllSubmatch(b, -1) {
		id := string(m[1])
		if !idRe.MatchString(id) || seen[strings.ToLower(id)] {
			continue
		}
		seen[strings.ToLower(id)] = true
		ver := strings.Trim(strings.TrimSpace(string(m[2])), "[]() ")
		if i := strings.IndexByte(ver, ','); i >= 0 {
			ver = strings.TrimSpace(ver[:i])
		}
		out = append(out, Ref{ID: id, Version: ver})
	}
	return out
}

func (r Resolver) feed() string {
	if r.Feed != "" {
		return strings.TrimRight(r.Feed, "/")
	}
	return feed
}

// errPrivate: the private feed cannot be used in this run.
var errPrivate = errors.New("nuget: feed privado no disponible")

// feedFor returns the flat container a package is fetched from, and the
// private feed when it is that one.
func (r Resolver) feedFor(ctx context.Context, id string) (string, *Private, error) {
	p := r.Private
	if !p.owns(id) {
		return r.feed(), nil, nil
	}
	if p.dead {
		return "", p, errPrivate
	}
	if p.base == "" {
		base := strings.TrimRight(p.URL, "/")
		if strings.HasSuffix(strings.ToLower(base), "/index.json") {
			// The service index names the flat container.
			b, err := r.getFrom(ctx, p.URL, 2<<20, p)
			if err != nil {
				return "", p, err
			}
			var ix struct {
				Resources []struct {
					ID   string `json:"@id"`
					Type string `json:"@type"`
				} `json:"resources"`
			}
			base = ""
			if json.Unmarshal(b, &ix) == nil {
				for _, res := range ix.Resources {
					if strings.HasPrefix(res.Type, "PackageBaseAddress") && sameHost(p.URL, res.ID) {
						base = strings.TrimRight(res.ID, "/")
						break
					}
				}
			}
			if base == "" {
				p.dead = true
				r.warn("feed privado de NuGet: su índice no publica un contenedor de paquetes (PackageBaseAddress) en el mismo host")
				return "", p, errPrivate
			}
		}
		p.base = base
	}
	return p.base, p, nil
}

func (r Resolver) warn(msg string) {
	if r.Warn != nil {
		r.Warn(msg)
	}
}

// sameHost: the credentials are sent to the host the operator named, never
// to one a response points at.
func sameHost(a, b string) bool {
	ua, err1 := url.Parse(a)
	ub, err2 := url.Parse(b)
	return err1 == nil && err2 == nil && ua.Scheme == ub.Scheme && strings.EqualFold(ua.Host, ub.Host)
}

func (r Resolver) getFrom(ctx context.Context, url string, limit int64, p *Private) ([]byte, error) {
	c := r.Client
	if c == nil {
		c = &http.Client{Timeout: 60 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "repoatlas-csindex")
	if p != nil && p.Token != "" && sameHost(p.URL, url) {
		// Go drops the header when a redirect leaves the host (the blob
		// store a feed hands the download to).
		req.SetBasicAuth(p.User, p.Token)
	}
	res, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close() //nolint:errcheck // read-only
	if p != nil && (res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden) {
		if !p.dead {
			p.dead = true
			r.warn(fmt.Sprintf("feed privado de NuGet: rechazó las credenciales (%d); los tipos de sus paquetes quedan sin resolver", res.StatusCode))
		}
		return nil, errPrivate
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("nuget: %s", res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, errors.New("nuget: paquete demasiado grande")
	}
	return b, nil
}

// fetch returns the assemblies of one package, from the cache or the feed.
func (r Resolver) fetch(ctx context.Context, id, want string) (string, []string, error) {
	base, priv, err := r.feedFor(ctx, id)
	if err != nil {
		return "", nil, err
	}
	ver := strings.ToLower(strings.TrimSpace(want))
	if !versionRe.MatchString(ver) {
		// Floating or range («1.*», «[7.0,8.0)», none): the feed's newest
		// version that matches the fixed prefix. A cached one is as good.
		prefix := ""
		if i := strings.IndexByte(ver, '*'); i >= 0 && regexp.MustCompile(`^[0-9.]*$`).MatchString(ver[:i]) {
			prefix = ver[:i]
		}
		if v := r.cached(id, prefix); v != "" {
			ver = v
		} else {
			b, err := r.getFrom(ctx, base+"/"+id+"/index.json", 4<<20, priv)
			if err != nil {
				return "", nil, err
			}
			var ix struct {
				Versions []string `json:"versions"`
			}
			if err := json.Unmarshal(b, &ix); err != nil {
				return "", nil, err
			}
			if ver = newest(ix.Versions, prefix); ver == "" {
				return "", nil, errors.New("nuget: sin versión")
			}
		}
	}
	dst := filepath.Join(r.Cache, id, ver)
	if unpacked(dst) {
		return ver, listDLLs(dst), nil
	}
	b, err := r.getFrom(ctx, base+"/"+id+"/"+ver+"/"+id+"."+ver+".nupkg", maxNupkg, priv)
	if err != nil {
		return "", nil, err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", nil, err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dst), ".tmp-")
	if err != nil {
		return "", nil, err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck // already renamed when it worked
	if err := unpack(b, tmp); err != nil {
		return "", nil, err
	}
	if _, err := os.Stat(filepath.Join(tmp, nuspecName)); err != nil {
		// A package without a manifest has no dependencies: say so, or the
		// entry would look like one unpacked before manifests were kept.
		if err := os.WriteFile(filepath.Join(tmp, nuspecName), nil, 0o644); err != nil {
			return "", nil, err
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, ".ok"), nil, 0o644); err != nil {
		return "", nil, err
	}
	if _, err := os.Stat(dst); err == nil && !unpacked(dst) {
		_ = os.RemoveAll(dst) // an entry of an older layout: replaced whole
	}
	if err := os.Rename(tmp, dst); err != nil {
		if !unpacked(dst) { // not unpacked by another analysis meanwhile
			return "", nil, err
		}
	}
	return ver, listDLLs(dst), nil
}

// unpacked reports whether dir holds a whole package: finished, and with
// its manifest. An entry unpacked before manifests were kept has no
// dependencies to follow — the analysis would silently know less than a
// fresh cache gives — so it does not count and is fetched again.
func unpacked(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, ".ok")); err != nil {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, nuspecName))
	return err == nil
}

// cached is the newest unpacked version of id with the prefix, "" if none.
func (r Resolver) cached(id, prefix string) string {
	es, err := os.ReadDir(filepath.Join(r.Cache, id))
	if err != nil {
		return ""
	}
	var vs []string
	for _, e := range es {
		if unpacked(filepath.Join(r.Cache, id, e.Name())) {
			vs = append(vs, e.Name())
		}
	}
	return newest(vs, prefix)
}

func listDLLs(dir string) []string {
	es, _ := os.ReadDir(dir)
	var out []string
	for _, e := range es {
		if strings.HasSuffix(e.Name(), ".dll") && e.Type().IsRegular() {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

// newest picks the highest stable version with the prefix (a prerelease
// only when there is no stable one).
func newest(vs []string, prefix string) string {
	best, bestPre := "", ""
	for _, v := range vs {
		v = strings.ToLower(v)
		if !versionRe.MatchString(v) || !strings.HasPrefix(v, prefix) {
			continue
		}
		if strings.Contains(v, "-") {
			if bestPre == "" || less(bestPre, v) {
				bestPre = v
			}
		} else if best == "" || less(best, v) {
			best = v
		}
	}
	if best == "" {
		return bestPre
	}
	return best
}

func less(a, b string) bool {
	an, _, _ := strings.Cut(a, "-")
	bn, _, _ := strings.Cut(b, "-")
	as, bs := strings.Split(an, "."), strings.Split(bn, ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		x, y := 0, 0
		if i < len(as) {
			x, _ = strconv.Atoi(as[i])
		}
		if i < len(bs) {
			y, _ = strconv.Atoi(bs[i])
		}
		if x != y {
			return x < y
		}
	}
	return a < b
}

var netRe = regexp.MustCompile(`^net(\d+)\.(\d+)$`)

// tfmRank orders target frameworks: modern .NET first, then .NET Standard,
// then the rest. 0 means not usable (a platform-specific build).
func tfmRank(tfm string) int {
	tfm = strings.ToLower(tfm)
	if m := netRe.FindStringSubmatch(tfm); m != nil {
		major, _ := strconv.Atoi(m[1])
		if major >= 5 {
			return 1000 + major
		}
	}
	switch {
	case tfm == "netstandard2.1":
		return 900
	case tfm == "netstandard2.0":
		return 890
	case strings.HasPrefix(tfm, "netcoreapp"):
		return 800
	case strings.HasPrefix(tfm, "netstandard"):
		return 700
	case regexp.MustCompile(`^net4\d*$`).MatchString(tfm):
		return 600
	}
	return 0
}

// unpack writes the assemblies of the package's best target framework into
// dst: «ref/<tfm>/*.dll» when the package ships reference assemblies, else
// «lib/<tfm>/*.dll». Only file names are used: no entry can leave dst.
func unpack(nupkg []byte, dst string) error {
	zr, err := zip.NewReader(strings.NewReader(string(nupkg)), int64(len(nupkg)))
	if err != nil {
		return err
	}
	type group struct {
		rank  int
		files []*zip.File
	}
	groups := map[string]*group{}
	for _, f := range zr.File {
		parts := strings.Split(f.Name, "/")
		if len(parts) != 3 || parts[0] != "lib" && parts[0] != "ref" || !strings.HasSuffix(strings.ToLower(parts[2]), ".dll") {
			continue
		}
		rank := tfmRank(parts[1])
		if rank == 0 {
			continue
		}
		if parts[0] == "lib" {
			rank += 5000 // the implementation carries every public type
		}
		k := parts[0] + "/" + parts[1]
		if groups[k] == nil {
			groups[k] = &group{rank: rank}
		}
		groups[k].files = append(groups[k].files, f)
	}
	// The manifest names what the package depends on.
	for _, f := range zr.File {
		if strings.Contains(f.Name, "/") || !strings.HasSuffix(strings.ToLower(f.Name), ".nuspec") || f.UncompressedSize64 > maxNuspec {
			continue
		}
		if rc, err := f.Open(); err == nil {
			b, err := io.ReadAll(io.LimitReader(rc, maxNuspec))
			rc.Close() //nolint:errcheck // read-only
			if err == nil {
				_ = os.WriteFile(filepath.Join(dst, nuspecName), b, 0o644)
			}
		}
		break
	}
	var best *group
	for _, g := range groups {
		if best == nil || g.rank > best.rank {
			best = g
		}
	}
	if best == nil {
		return nil // a meta-package: nothing to reference
	}
	for i, f := range best.files {
		name := path.Base(f.Name)
		if i >= maxDLLs || f.UncompressedSize64 > maxDLL || name == "." || strings.ContainsAny(name, `/\`) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(rc, maxDLL+1))
		rc.Close() //nolint:errcheck // read-only
		if err != nil {
			return err
		}
		if len(b) > maxDLL {
			continue
		}
		if err := os.WriteFile(filepath.Join(dst, name), b, 0o644); err != nil {
			return err
		}
	}
	return nil
}
