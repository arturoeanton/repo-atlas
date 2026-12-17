// Package inventory is stage 1: languages, lines of code and the manifests,
// deployment descriptors and contracts present in a repo.
package inventory

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// Limits on what the analysis reads from a (possibly hostile) checkout.
const (
	// MaxFileBytes is the largest file the analysis reads.
	MaxFileBytes = 512 * 1024
	// MaxFiles caps the files walked per repo; the rest is ignored.
	MaxFiles = 100_000
	// MaxDepth caps directory nesting.
	MaxDepth = 48
	// MaxSourceBytes caps the content kept in memory per repo.
	MaxSourceBytes = 256 << 20
	// MaxLineBytes: a code file with a longer line is minified or generated
	// (and costly to parse): it is counted but not parsed.
	MaxLineBytes = 16 * 1024
	// MaxNesting: a code file with brackets nested deeper is pathological
	// (tree-sitter queries slow down with depth); counted, not parsed.
	MaxNesting = 512
)

var skipDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "dist": true, "build": true, "target": true,
	"bin": true, "obj": true, "__pycache__": true, ".venv": true, "venv": true, ".next": true,
	".turbo": true, ".idea": true, ".vscode": true, "coverage": true, ".gradle": true, ".mypy_cache": true,
	".pytest_cache": true, "out": true, "bower_components": true, "jspm_packages": true,
}

// SampleDirs hold example apps, fixtures and test data: they are not part of
// the product's architecture, so they are not analyzed (a sample Express app
// under demo/ must not become a route of the repo).
var SampleDirs = map[string]bool{
	"testdata": true, "fixtures": true, "__fixtures__": true, "examples": true, "example": true,
	"samples": true, "sample": true, "demo": true, "demos": true,
}

// jvmPackageRe: below a JVM source root every directory is a package, and a
// package may well be called «samples» (com.acme.samples.bank).
var jvmPackageRe = regexp.MustCompile(`(^|/)src/(main|test)/(java|kotlin|scala|groovy)/`)

// IsSampleDir reports whether a directory of the repo (slash-separated,
// relative) holds samples rather than the product's code.
func IsSampleDir(rel string) bool {
	rel = strings.Trim(rel, "/")
	return SampleDirs[strings.ToLower(path.Base(rel))] && !jvmPackageRe.MatchString(rel+"/")
}

var langByExt = map[string]string{
	".go": "Go", ".java": "Java", ".kt": "Kotlin", ".kts": "Kotlin", ".scala": "Scala", ".cs": "C#", ".fs": "F#",
	".py": "Python", ".ts": "TypeScript", ".tsx": "TypeScript", ".mts": "TypeScript", ".cts": "TypeScript",
	".js": "JavaScript", ".jsx": "JavaScript", ".mjs": "JavaScript", ".cjs": "JavaScript",
	".dart": "Dart", ".proto": "Protobuf", ".rb": "Ruby", ".php": "PHP", ".rs": "Rust", ".swift": "Swift",
	".c": "C", ".h": "C", ".cpp": "C++", ".cc": "C++", ".hpp": "C++", ".sql": "SQL", ".sh": "Shell",
}

// LangColor is used by the UI legend; kept here so the backend can export SVG.
var LangColor = map[string]string{
	"Go": "#00A3CC", "TypeScript": "#C9930A", "JavaScript": "#C9930A", "C#": "#6E4BD8", "Java": "#D9822B",
	"Kotlin": "#D9822B", "Python": "#3572A5", "Protobuf": "#64748B", "Dart": "#0F8FCF",
}

// File is a walked file.
type File struct {
	Rel  string
	Abs  string
	Lang string
	Size int64
}

// Walk lists analyzable files under root. Only regular files are listed:
// symlinks (to /etc/passwd, to ../..), FIFOs, sockets and devices are
// skipped and never followed; so are files over MaxFileBytes (by size, before
// reading), names that are not valid UTF-8 or carry control characters,
// directories deeper than MaxDepth and minified bundles. At most MaxFiles
// are returned; truncated reports whether some were left out.
// pageFileRe matches the files that are pages of a user interface.
var pageFileRe = regexp.MustCompile(`(?i)\.(razor|cshtml|vue|svelte)$|(^|/)(templates|views|pages)/([^/]+/)*[^/]+\.(html|tmpl|gohtml|jinja2?|ejs|hbs|pug)$`)

func Walk(root string) (files []File, truncated bool, err error) {
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if p == root {
			return nil
		}
		name := d.Name()
		if !SafeName(name) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if skipDirs[name] || IsSampleDir(filepath.ToSlash(p[len(root):])) || (strings.HasPrefix(name, ".") && name != ".github") ||
				strings.Count(p[len(root):], string(filepath.Separator)) > MaxDepth {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || Generated(name) {
			return nil
		}
		info, err := d.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() > MaxFileBytes {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil || !filepath.IsLocal(rel) {
			return nil
		}
		if len(files) >= MaxFiles {
			truncated = true
			return filepath.SkipAll
		}
		files = append(files, File{Rel: filepath.ToSlash(rel), Abs: p, Lang: langByExt[strings.ToLower(filepath.Ext(name))], Size: info.Size()})
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].Rel < files[j].Rel })
	return files, truncated, err
}

// SafeName reports whether a file or directory name can be stored and shown:
// valid UTF-8 and no control characters (NUL, newlines, escapes…).
func SafeName(name string) bool {
	if name == "" || len(name) > 255 || !utf8.ValidString(name) {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			return false
		}
	}
	return true
}

var (
	// thirdPartyHeadRe: the first lines of a library someone copied into
	// the repo (its license banner) or of a bundle a build produced.
	thirdPartyHeadRe = regexp.MustCompile(`(?i)^\s*/\*!|@license\b|\bwebpackBootstrap\b|__webpack_require__|\bDistributed under an? \w+ license|\bReleased under the \w+ license|\bLicensed under (?:the )?MIT\b`)
	// versionDirRe: a directory named after a library version
	// (bootstrap/5.0.1, codemirror-5.61.1, jquery@3.6.0).
	versionDirRe = regexp.MustCompile(`^(?:[\w.-]*[-@])?v?\d+\.\d+(?:\.\d+)?$`)
	// copyrightRe / licenseRe: the opening comment of a library
	// («(c) 2009-2018 Torstein Honsi … License: …», «Copyright 2006 Google
	// Inc. Licensed under the Apache License»).
	copyrightRe = regexp.MustCompile(`(?i)\(c\)|©|copyright`)
	licenseRe   = regexp.MustCompile(`(?i)\blicen[cs]e`)
	// vendorDirs hold copied libraries in a site's assets.
	vendorDirs = map[string]bool{"vendor": true, "vendors": true, "plugins": true, "libs": true, "third_party": true, "third-party": true, "thirdparty": true, "external": true, "bower_components": true}
)

// ThirdParty reports whether a JS or CSS file is a library copied into the
// repo or a generated bundle, judged from the file itself: the license
// banner libraries ship with, webpack's runtime, a directory named after a
// version, or a UMD/ES5 build name. Their innerHTML, eval or HTTP calls are
// not the product's: reporting them buried the real findings.
func ThirdParty(rel string, b []byte, nodeRoots []string) bool {
	lower := strings.ToLower(rel)
	switch filepath.Ext(lower) {
	case ".js", ".mjs", ".cjs", ".css":
	default:
		return false
	}
	base := filepath.Base(lower)
	for _, suf := range []string{".umd.js", ".es5.js", ".esm.js", ".iife.js", ".amd.js"} {
		if strings.HasSuffix(base, suf) {
			return true
		}
	}
	dirs := strings.Split(lower, "/")
	vendorDir := false
	for _, d := range dirs[:len(dirs)-1] {
		if versionDirRe.MatchString(d) {
			return true
		}
		vendorDir = vendorDir || vendorDirs[d]
	}
	head := b[:min(len(b), 1500)]
	if thirdPartyHeadRe.Match(head) {
		return true
	}
	// A Node project's own sources may carry a license header; a script
	// served as is (no package.json above it) or kept under plugins/,
	// vendor/… with a copyright-and-license banner is someone else's code.
	inNode := false
	for _, r := range nodeRoots {
		if r == "" || strings.HasPrefix(rel, r+"/") {
			inNode = true
			break
		}
	}
	if inNode && !vendorDir {
		return false
	}
	c := leadingComment(head)
	return vendorDir && c != "" || copyrightRe.MatchString(c) && licenseRe.MatchString(c)
}

// leadingComment is the comment a file starts with (/* … */ or // lines).
func leadingComment(b []byte) string {
	s := strings.TrimLeft(string(b), " \t\r\n\ufeff")
	if strings.HasPrefix(s, "/*") {
		if i := strings.Index(s, "*/"); i >= 0 {
			return s[:i]
		}
		return s
	}
	var out strings.Builder
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, "//") {
			break
		}
		out.WriteString(l)
		out.WriteByte('\n')
	}
	return out.String()
}

// NodeRoots are the directories of the package.json files among paths ("" for
// the root one).
func NodeRoots(paths []string) []string {
	var out []string
	for _, p := range paths {
		if filepath.Base(p) == "package.json" {
			d := filepath.ToSlash(filepath.Dir(p))
			if d == "." {
				d = ""
			}
			out = append(out, d)
		}
	}
	return out
}

// Generated reports minified bundles and source maps by name.
func Generated(name string) bool {
	l := strings.ToLower(name)
	for _, suf := range []string{".min.js", ".min.mjs", ".min.cjs", ".min.css", "-min.js", ".bundle.js", ".chunk.js", ".js.map", ".css.map", ".map"} {
		if strings.HasSuffix(l, suf) {
			return true
		}
	}
	return false
}

// ReadFile reads a walked file without following symlinks out of root and
// without blocking on FIFOs: it must still be a regular file no larger than
// MaxFileBytes when opened (the checkout could change under us).
func ReadFile(root *os.Root, rel string) ([]byte, bool) {
	f, err := root.OpenFile(filepath.FromSlash(rel), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, false
	}
	defer f.Close() //nolint:errcheck // read-only
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() || fi.Size() > MaxFileBytes {
		return nil, false
	}
	b, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil || len(b) > MaxFileBytes {
		return nil, false
	}
	return b, true
}

// Sanitize makes file content safe to analyze and store: files with NUL
// bytes are binary (ok=false); invalid UTF-8 (Latin-1 sources…) is replaced
// with U+FFFD so Postgres text columns accept it.
func Sanitize(b []byte) ([]byte, bool) {
	if bytes.IndexByte(b, 0) >= 0 {
		return nil, false
	}
	if !utf8.Valid(b) {
		b = bytes.ToValidUTF8(b, []byte("\uFFFD"))
	}
	return b, true
}

// maxNesting returns the deepest raw nesting of (), [] and {} in b (quotes
// are ignored on purpose: a stray quote must not hide the brackets).
func maxNesting(b []byte) int {
	depth, deepest := 0, 0
	for _, c := range b {
		switch c {
		case '(', '[', '{':
			depth++
			deepest = max(deepest, depth)
		case ')', ']', '}':
			depth = max(0, depth-1)
		}
	}
	return deepest
}

// longestLine returns the length of the longest line of b.
func longestLine(b []byte) int {
	longest := 0
	for len(b) > 0 {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			i = len(b)
		}
		longest = max(longest, i)
		b = b[min(i+1, len(b)):]
	}
	return longest
}

// CountLines returns non-blank lines.
func CountLines(b []byte) int {
	n := 0
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64*1024), MaxFileBytes)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) > 0 {
			n++
		}
	}
	return n
}

var flutterDepRe = regexp.MustCompile(`(?m)^\s+sdk:\s*flutter\s*$`)

var manifestNames = map[string]bool{
	"go.mod": true, "go.work": true, "package.json": true, "pnpm-workspace.yaml": true, "turbo.json": true,
	"nx.json": true, "lerna.json": true, "pom.xml": true, "build.gradle": true, "build.gradle.kts": true,
	"settings.gradle": true, "settings.gradle.kts": true, "pyproject.toml": true, "setup.py": true, "Pipfile": true,
}

var (
	k8sRe     = regexp.MustCompile(`(?m)^apiVersion:\s*\S+`)
	k8sKindRe = regexp.MustCompile(`(?m)^kind:\s*\S+`)
	openapiRe = regexp.MustCompile(`(?m)^\s*"?(openapi|swagger)"?\s*:\s*["']?[23]`)
)

// Result bundles the inventory and the per-file info.
type Result struct {
	Inventory model.Inventory
	Files     []model.FileInfo
	Sources   map[string][]byte // repo-relative path -> content for parseable/config files
	// Docs are root README/LICENSE files and Dockerfiles: read only by the
	// «Resumen» card (and stored for citations), never by the detectors, so
	// code samples in a README cannot become routes.
	Docs map[string][]byte
	// Skipped explains what was left out (truncated walk, minified files,
	// memory cap) so the stage is reported as partial.
	Skipped []string
	// Notes are expected exclusions (minified/generated code): informative,
	// they don't make the analysis "partial".
	Notes []string
}

// Run computes the inventory of a checked-out repo.
func Run(root string) (Result, error) {
	files, truncated, err := Walk(root)
	if err != nil {
		return Result{}, err
	}
	rt, err := os.OpenRoot(root)
	if err != nil {
		return Result{}, err
	}
	defer rt.Close() //nolint:errcheck // read-only
	res := Result{Sources: map[string][]byte{}, Docs: map[string][]byte{}}
	if truncated {
		res.Skipped = append(res.Skipped, fmt.Sprintf("solo se analizaron los primeros %d archivos", MaxFiles))
	}
	var kept int64
	minified, overBudget, thirdParty := 0, 0, 0
	rels := make([]string, len(files))
	for i, f := range files {
		rels[i] = f.Rel
	}
	roots := NodeRoots(rels)
	inv := &res.Inventory
	byLang := map[string]*model.LangStat{}
	for _, f := range files {
		base := filepath.Base(f.Rel)
		lower := strings.ToLower(base)
		b, ok := ReadFile(rt, f.Rel)
		if !ok {
			continue // unreadable, or no longer a regular file
		}
		if b, ok = Sanitize(b); !ok {
			continue // binary
		}
		inv.TotalFiles++
		if pageFileRe.MatchString(f.Rel) {
			if d := filepath.ToSlash(filepath.Dir(f.Rel)); len(inv.Pages) < 400 && !slices.Contains(inv.Pages, d) {
				inv.Pages = append(inv.Pages, d)
			}
		}
		switch {
		case manifestNames[base], strings.HasSuffix(lower, ".csproj"), strings.HasSuffix(lower, ".sln"), strings.HasSuffix(lower, ".slnx"),
			strings.HasSuffix(lower, ".fsproj"), strings.HasPrefix(lower, "requirements") && strings.HasSuffix(lower, ".txt"):
			inv.Manifests = append(inv.Manifests, f.Rel)
		case lower == "dockerfile" || strings.HasPrefix(lower, "dockerfile.") || strings.HasSuffix(lower, ".dockerfile"):
			inv.Dockerfiles = append(inv.Dockerfiles, f.Rel)
		case (strings.HasPrefix(lower, "docker-compose") || strings.HasPrefix(lower, "compose")) && (strings.HasSuffix(lower, ".yml") || strings.HasSuffix(lower, ".yaml")):
			inv.Compose = append(inv.Compose, f.Rel)
		case lower == "chart.yaml":
			inv.Helm = append(inv.Helm, f.Rel)
		case strings.HasSuffix(lower, ".tf") && !strings.Contains(f.Rel, ".terraform/"):
			inv.Terraform = append(inv.Terraform, f.Rel)
		case lower == "codeowners":
			inv.CodeOwners = append(inv.CodeOwners, ParseCodeOwners(b)...)
		}
		if ThirdParty(f.Rel, b, roots) {
			thirdParty++
			continue // a copied library or a bundle: not the product's code
		}
		ext := strings.ToLower(filepath.Ext(base))
		if ext == ".proto" {
			inv.Protos = append(inv.Protos, f.Rel)
		}
		if ext == ".yaml" || ext == ".yml" || ext == ".json" {
			head := b[:min(len(b), 4000)]
			if openapiRe.Match(head) {
				inv.OpenAPI = append(inv.OpenAPI, f.Rel)
			} else if ext != ".json" && k8sRe.Match(head) && k8sKindRe.Match(head) && !strings.Contains(f.Rel, "templates/") {
				inv.K8s = append(inv.K8s, f.Rel)
			} else if strings.Contains(f.Rel, "templates/") && k8sKindRe.Match(head) {
				inv.Helm = append(inv.Helm, f.Rel)
			}
		}
		if isConfigFile(f.Rel) || strings.HasSuffix(lower, ".tf") || symbols.LangKeyForPath(f.Rel) != "" || ext == ".proto" || ext == ".sql" || ext == ".prisma" || isDataMappingXML(lower, b) || manifestNames[base] ||
			strings.HasSuffix(lower, ".csproj") || strings.HasSuffix(lower, ".sln") || strings.HasSuffix(lower, ".slnx") || lower == "codeowners" ||
			strings.HasPrefix(lower, "requirements") || endpointJSON(ext, b) {
			switch {
			case (f.Lang != "" || symbols.LangKeyForPath(f.Rel) != "") && (longestLine(b) > MaxLineBytes || maxNesting(b) > MaxNesting):
				minified++
			case kept+int64(len(b)) > MaxSourceBytes:
				overBudget++
			default:
				kept += int64(len(b))
				res.Sources[f.Rel] = b
			}
		}
		if IsDoc(f.Rel) {
			res.Docs[f.Rel] = b
		}
		if f.Lang == "" {
			continue
		}
		lines := CountLines(b)
		st, ok := byLang[f.Lang]
		if !ok {
			st = &model.LangStat{Name: f.Lang}
			byLang[f.Lang] = st
		}
		st.Files++
		st.Lines += lines
		inv.TotalLines += lines
		res.Files = append(res.Files, model.FileInfo{Path: f.Rel, Lang: f.Lang, Lines: lines, Test: symbols.IsTestPath(f.Rel)})
	}
	if minified > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d archivos minificados, con líneas de más de %d KB o anidados más de %d niveles no se parsearon", minified, MaxLineBytes/1024, MaxNesting))
	}
	if thirdParty > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d archivos de librerías de terceros copiadas en el repo o bundles generados (jQuery, Bootstrap, webpack…) no se analizaron", thirdParty))
	}
	if overBudget > 0 {
		res.Skipped = append(res.Skipped, fmt.Sprintf("%d archivos no se analizaron por superar %d MB de fuentes", overBudget, MaxSourceBytes>>20))
	}
	for _, st := range byLang {
		if inv.TotalLines > 0 {
			st.Pct = float64(int(float64(st.Lines)*1000/float64(inv.TotalLines))) / 10
		}
		inv.Languages = append(inv.Languages, *st)
	}
	sort.Slice(inv.Languages, func(i, j int) bool { return inv.Languages[i].Lines > inv.Languages[j].Lines })
	inv.Frameworks, inv.Runtime = detectFrameworks(res.Sources)
	return res, nil
}

// IsDoc reports whether a file is a root README/LICENSE/COPYING, a Procfile
// or a Dockerfile (kept in Result.Docs).
func IsDoc(rel string) bool {
	lower := strings.ToLower(filepath.Base(rel))
	if lower == "dockerfile" || strings.HasPrefix(lower, "dockerfile.") || strings.HasSuffix(lower, ".dockerfile") {
		return true
	}
	if strings.Contains(rel, "/") {
		return false
	}
	stem := strings.TrimSuffix(lower, filepath.Ext(lower))
	return stem == "readme" || stem == "license" || stem == "licence" || stem == "copying" || lower == "procfile"
}

// endpointJSON keeps small JSON files that declare endpoints ("endpoint":
// "/Users"): routers that register one route per resource type read them at
// runtime, and detection expands those routes from them (read-only).
func endpointJSON(ext string, b []byte) bool {
	return ext == ".json" && len(b) < 64<<10 && endpointKeyRe.Match(b)
}

var endpointKeyRe = regexp.MustCompile(`(?i)"endpoint"\s*:\s*"/`)

func isConfigFile(rel string) bool {
	lower := strings.ToLower(filepath.Base(rel))
	ext := filepath.Ext(lower)
	return strings.HasPrefix(lower, ".env") || ext == ".yml" || ext == ".yaml" || ext == ".properties" ||
		(ext == ".json" && (strings.HasPrefix(lower, "appsettings") || lower == "package.json" || lower == "turbo.json" || lower == "nx.json" || lower == "lerna.json")) ||
		ext == ".toml"
}

// isDataMappingXML keeps the XML files the «Datos» view reads: Hibernate
// mappings (*.hbm.xml) and Liquibase changelogs.
func isDataMappingXML(lower string, b []byte) bool {
	if !strings.HasSuffix(lower, ".xml") {
		return false
	}
	head := b[:min(len(b), 4000)]
	return strings.HasSuffix(lower, ".hbm.xml") || bytes.Contains(head, []byte("<databaseChangeLog")) || bytes.Contains(head, []byte("<hibernate-mapping"))
}

// ParseCodeOwners parses a CODEOWNERS file.
func ParseCodeOwners(b []byte) []model.OwnerRule {
	var out []model.OwnerRule
	for _, ln := range strings.Split(string(b), "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		f := strings.Fields(ln)
		if len(f) < 2 {
			continue
		}
		out = append(out, model.OwnerRule{Pattern: f[0], Owners: f[1:]})
	}
	return out
}

var (
	javaVerRe = regexp.MustCompile(`<java\.version>\s*(\d+)\s*</java\.version>`)
	dotnetRe  = regexp.MustCompile(`<TargetFramework>\s*net(\d+)\.\d+\s*</TargetFramework>`)
	goVerRe   = regexp.MustCompile(`(?m)^go\s+(\d+\.\d+)`)
	pyVerRe   = regexp.MustCompile(`requires-python\s*=\s*"[>=~^]*\s*(\d+\.\d+)`)
	nextVerRe = regexp.MustCompile(`"next"\s*:\s*"[\^~]?(\d+)`)
	springVer = regexp.MustCompile(`spring-boot-starter-parent</artifactId>\s*<version>(\d+)`)
)

func detectFrameworks(src map[string][]byte) ([]string, string) {
	seen := map[string]bool{}
	var fw []string
	add := func(s string) {
		if !seen[s] {
			seen[s] = true
			fw = append(fw, s)
		}
	}
	runtime := ""
	keys := make([]string, 0, len(src))
	for k := range src {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, p := range keys {
		b := src[p]
		base := strings.ToLower(filepath.Base(p))
		s := string(b)
		switch {
		case base == "pom.xml" || strings.HasPrefix(base, "build.gradle"):
			if strings.Contains(s, "spring-boot") {
				if m := springVer.FindStringSubmatch(s); m != nil {
					add("Spring Boot " + m[1])
				} else {
					add("Spring Boot")
				}
			}
			if m := javaVerRe.FindStringSubmatch(s); m != nil && runtime == "" {
				runtime = "Java " + m[1]
			}
		case strings.HasSuffix(base, ".csproj"):
			if m := dotnetRe.FindStringSubmatch(s); m != nil && runtime == "" {
				runtime = ".NET " + m[1]
			}
			if strings.Contains(s, "Sdk.Web") {
				add("ASP.NET Core")
			}
		case base == "go.mod":
			if m := goVerRe.FindStringSubmatch(s); m != nil && runtime == "" {
				runtime = "Go " + m[1]
			}
			for _, f := range [][2]string{{"go-chi/chi", "chi"}, {"gin-gonic/gin", "gin"}, {"labstack/echo", "echo"}, {"google.golang.org/grpc", "gRPC"}} {
				if strings.Contains(s, f[0]) {
					add(f[1])
				}
			}
		case base == "pyproject.toml" || strings.HasPrefix(base, "requirements"):
			for _, f := range [][2]string{{"fastapi", "FastAPI"}, {"django", "Django"}, {"flask", "Flask"}} {
				if strings.Contains(strings.ToLower(s), f[0]) {
					add(f[1])
				}
			}
			if m := pyVerRe.FindStringSubmatch(s); m != nil && runtime == "" {
				runtime = "Python " + m[1]
			}
		case base == "pubspec.yaml":
			// An app of Flutter depends on the SDK («sdk: flutter»).
			if flutterDepRe.MatchString(s) {
				add("Flutter")
			}
		case base == "package.json":
			if m := nextVerRe.FindStringSubmatch(s); m != nil {
				add("Next.js " + m[1])
			}
			for _, f := range [][2]string{{`"@nestjs/core"`, "NestJS"}, {`"react"`, "React"}, {`"vite"`, "Vite"}, {`"express"`, "Express"}, {`"vue"`, "Vue"}, {`"@angular/core"`, "Angular"}} {
				if strings.Contains(s, f[0]) {
					add(f[1])
				}
			}
		}
	}
	return fw, runtime
}
