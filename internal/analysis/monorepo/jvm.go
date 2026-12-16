package monorepo

import (
	"encoding/xml"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

type pomCoord struct {
	GroupID    string `xml:"groupId"`
	ArtifactID string `xml:"artifactId"`
	Scope      string `xml:"scope"`
}

type pomPlugin struct {
	GroupID    string `xml:"groupId"`
	ArtifactID string `xml:"artifactId"`
}

// pomXML is the part of a pom.xml the stage needs. encoding/xml matches the
// local names, so the POM namespace does not matter, and only direct
// children are read: <parent>'s artifactId or <dependencyManagement> /
// <plugins> entries never leak into the module name or its dependencies.
type pomXML struct {
	GroupID    string     `xml:"groupId"`
	ArtifactID string     `xml:"artifactId"`
	Name       string     `xml:"name"`
	Packaging  string     `xml:"packaging"`
	Parent     pomCoord   `xml:"parent"`
	Modules    []string   `xml:"modules>module"`
	Deps       []pomCoord `xml:"dependencies>dependency"`
	Profiles   []struct {
		Modules []string `xml:"modules>module"`
	} `xml:"profiles>profile"`
	Plugins []pomPlugin `xml:"build>plugins>plugin"`
}

func parsePom(b []byte) (pomXML, bool) {
	var p pomXML
	if len(b) == 0 || xml.Unmarshal(stripBOM(b), &p) != nil {
		return p, false
	}
	return p, true
}

// maven walks the <modules> of the root pom.xml recursively (nested
// aggregators) and registers every module with its declared dependencies.
func (s *scan) maven() {
	if s.read("pom.xml") == nil {
		return
	}
	seen := map[string]bool{}
	var walk func(pomPath string, depth int)
	walk = func(pomPath string, depth int) {
		if seen[pomPath] || depth > 12 {
			return
		}
		seen[pomPath] = true
		pom, ok := parsePom(s.read(pomPath))
		if !ok {
			return
		}
		dir := path.Dir(pomPath)
		modules := pom.Modules
		for _, pr := range pom.Profiles {
			modules = append(modules, pr.Modules...)
		}
		if dir != "." && pom.ArtifactID != "" && (len(pom.Modules) == 0 || pom.Packaging != "pom") {
			p := &pkgInfo{Package: model.Package{Name: pom.ArtifactID, Dir: dir, Manifest: pomPath, Lang: langOf(s.in.Files, dir, "Java"), Framework: "Maven", Kind: mavenKind(pom)}, eco: ecoJVM}
			for _, d := range pom.Deps {
				if a := strings.TrimSpace(d.ArtifactID); a != "" {
					p.Declared = append(p.Declared, a)
				}
			}
			p.Declared = uniqSorted(p.Declared)
			s.addPkg(p)
		}
		for _, m := range modules {
			child := joinRel(dir, m)
			if child == "" {
				continue
			}
			if !strings.HasSuffix(child, ".xml") {
				child = path.Join(child, "pom.xml")
			}
			walk(child, depth+1)
		}
	}
	walk("pom.xml", 0)
}

func mavenKind(p pomXML) string {
	switch p.Packaging {
	case "war", "ear":
		return kindApp
	case "pom":
		return ""
	}
	for _, pl := range p.Plugins {
		switch pl.ArtifactID {
		case "spring-boot-maven-plugin", "quarkus-maven-plugin", "micronaut-maven-plugin", "exec-maven-plugin", "jib-maven-plugin":
			return kindApp
		}
	}
	return kindLibrary
}

var (
	gradleProjectDirRe = regexp.MustCompile(`project\(\s*["']([^"']+)["']\s*\)\s*\.projectDir\s*=\s*(?:file\(|new\s+File\(\s*[^,]*,)\s*["']([^"']+)["']`)
	gradleProjectRe    = regexp.MustCompile(`\bproject\s*\(\s*(?:path\s*[:=]\s*)?["']([^"']+)["']`)
	gradleAccessorRe   = regexp.MustCompile(`\bprojects\.([A-Za-z0-9_.]+)`)
	gradleAppRe        = regexp.MustCompile(`(?m)\bid\s*\(?\s*["'](?:application|org\.springframework\.boot|com\.android\.application|io\.quarkus|io\.micronaut\.application)["']|apply\s+plugin\s*:\s*["'](?:application|org\.springframework\.boot|com\.android\.application)["']|(?:^|[{;])\s*` + "`?application`?" + `\s*(?:$|[};])`)
)

// gradleIncludes parses include(...) / include '...' statements of a
// settings.gradle(.kts) file. Arguments may span lines after a comma.
func gradleIncludes(src string) []string {
	src = stripLineComments(src)
	var out []string
	for i := 0; i < len(src); {
		j := strings.Index(src[i:], "include")
		if j < 0 {
			break
		}
		k := i + j + len("include")
		i = k
		if before := i - len("include") - 1; before >= 0 && isIdent(rune(src[before])) {
			continue
		}
		if k < len(src) && isIdent(rune(src[k])) { // includeBuild, includeFlat…
			continue
		}
		// Arguments: quoted strings separated by commas, optionally in ( ).
		pos := k
		skip := func(allowNL bool) {
			for pos < len(src) && (src[pos] == ' ' || src[pos] == '\t' || src[pos] == '\r' || (allowNL && src[pos] == '\n')) {
				pos++
			}
		}
		skip(false)
		paren := pos < len(src) && src[pos] == '('
		if paren {
			pos++
		}
		for {
			skip(paren)
			if pos >= len(src) || (src[pos] != '"' && src[pos] != '\'') {
				break
			}
			q := src[pos]
			end := strings.IndexByte(src[pos+1:], q)
			if end < 0 {
				break
			}
			out = append(out, src[pos+1:pos+1+end])
			pos += end + 2
			skip(paren)
			if pos < len(src) && src[pos] == ',' {
				pos++
				skip(true)
				continue
			}
			break
		}
		i = pos
	}
	return out
}

func isIdent(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// stripLineComments removes // and /* */ comments outside string literals.
func stripLineComments(src string) string {
	var b strings.Builder
	var q byte
	for i := 0; i < len(src); i++ {
		c := src[i]
		if q != 0 {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(src) {
				i++
				b.WriteByte(src[i])
			} else if c == q || c == '\n' {
				q = 0
			}
			continue
		}
		switch {
		case c == '"' || c == '\'':
			q = c
			b.WriteByte(c)
		case c == '/' && i+1 < len(src) && src[i+1] == '/':
			for i < len(src) && src[i] != '\n' {
				i++
			}
			if i < len(src) {
				b.WriteByte('\n')
			}
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			i += 2
			for i+1 < len(src) && (src[i] != '*' || src[i+1] != '/') {
				i++
			}
			i++
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// gradlePath normalizes ":a:b" / "a:b" to ":a:b".
func gradlePath(p string) string {
	p = strings.TrimSpace(p)
	if !strings.HasPrefix(p, ":") {
		p = ":" + p
	}
	return p
}

// gradleAccessor is the type-safe accessor of a project path
// (":core-model:api" -> "coreModel.api").
func gradleAccessor(p string) string {
	segs := strings.Split(strings.TrimPrefix(p, ":"), ":")
	for i, s := range segs {
		var b strings.Builder
		up := false
		for _, r := range s {
			if r == '-' || r == '_' || r == '.' {
				up = true
				continue
			}
			if up && b.Len() > 0 {
				r = unicode.ToUpper(r)
			}
			up = false
			b.WriteRune(r)
		}
		segs[i] = b.String()
	}
	return strings.Join(segs, ".")
}

// gradle registers the projects included in settings.gradle(.kts) and the
// project(":x") dependencies of their build files.
func (s *scan) gradle() {
	var settings []byte
	for _, f := range []string{"settings.gradle.kts", "settings.gradle"} {
		if settings = s.read(f); settings != nil {
			break
		}
	}
	if settings == nil {
		return
	}
	src := stripLineComments(string(settings))
	dirs := map[string]string{} // gradle path -> dir
	var order []string
	for _, inc := range gradleIncludes(src) {
		gp := gradlePath(inc)
		if gp == ":" {
			continue
		}
		if _, ok := dirs[gp]; !ok {
			order = append(order, gp)
		}
		dirs[gp] = strings.ReplaceAll(strings.TrimPrefix(gp, ":"), ":", "/")
	}
	for _, m := range gradleProjectDirRe.FindAllStringSubmatch(src, -1) {
		gp := gradlePath(m[1])
		if _, ok := dirs[gp]; ok {
			if d := cleanRel(m[2]); d != "" {
				dirs[gp] = d
			}
		}
	}
	byPath := map[string]string{}   // gradle path -> package ID
	byAccess := map[string]string{} // accessor -> package ID
	var added []*pkgInfo
	for _, gp := range order {
		dir := cleanRel(dirs[gp])
		if dir == "" {
			continue
		}
		build := ""
		for _, f := range []string{"build.gradle.kts", "build.gradle"} {
			if s.has(path.Join(dir, f)) {
				build = path.Join(dir, f)
				break
			}
		}
		manifest := build
		if manifest == "" {
			manifest = path.Join(dir, "build.gradle")
		}
		p := &pkgInfo{Package: model.Package{Name: gp, Dir: dir, Manifest: manifest, Lang: langOf(s.in.Files, dir, "Java"), Framework: "Gradle", Kind: kindLibrary}, eco: ecoJVM}
		if build != "" && gradleAppRe.MatchString(stripLineComments(string(s.read(build)))) {
			p.Kind = kindApp
		}
		if q := s.addPkg(p); q != nil {
			byPath[gp] = q.ID
			byAccess[gradleAccessor(gp)] = q.ID
			if q == p {
				added = append(added, p)
			}
		}
	}
	for _, p := range added {
		b := s.read(p.Manifest)
		if b == nil {
			continue
		}
		body := stripLineComments(string(b))
		for _, m := range gradleProjectRe.FindAllStringSubmatch(body, -1) {
			if id, ok := byPath[gradlePath(m[1])]; ok {
				p.declIDs = append(p.declIDs, id)
				p.Declared = append(p.Declared, gradlePath(m[1]))
			}
		}
		for _, m := range gradleAccessorRe.FindAllStringSubmatch(body, -1) {
			acc := m[1]
			// The longest accessor prefix that names a project.
			for acc != "" {
				if id, ok := byAccess[acc]; ok {
					p.declIDs = append(p.declIDs, id)
					break
				}
				i := strings.LastIndex(acc, ".")
				if i < 0 {
					break
				}
				acc = acc[:i]
			}
		}
		p.Declared = uniqSorted(p.Declared)
	}
}

var (
	javaPackageRe = regexp.MustCompile(`(?m)^\s*package\s+([A-Za-z_][\w.]*)\s*;?\s*$`)
)

// jvmIndex maps every Java/Kotlin package declared in a module's sources to
// the module(s) declaring it.
func (s *scan) jvmIndex() map[string][]*pkgInfo {
	idx := map[string][]*pkgInfo{}
	for _, p := range s.pkgs {
		if p.eco != ecoJVM {
			continue
		}
		seen := map[string]bool{}
		for _, f := range s.ownedFiles(p, ".java", ".kt", ".scala", ".groovy") {
			if m := javaPackageRe.FindSubmatch(s.in.Sources[f]); m != nil && !seen[string(m[1])] {
				seen[string(m[1])] = true
				idx[string(m[1])] = append(idx[string(m[1])], p)
			}
		}
	}
	return idx
}

// jvmTargets resolves a Java/Kotlin import (a type or package, not an
// artifact) to the modules whose sources declare the longest matching
// package. Imports of packages the importer itself declares are local.
func (s *scan) jvmTargets(from *pkgInfo, mod string) []importTarget {
	if s.jvmIdx == nil {
		s.jvmIdx = s.jvmIndex()
	}
	mod = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(mod), "static "))
	mod = strings.TrimSuffix(strings.TrimSuffix(mod, ";"), ".*")
	if i := strings.Index(mod, " as "); i >= 0 { // Kotlin alias
		mod = mod[:i]
	}
	for cand := mod; strings.Count(cand, ".") >= 1; cand = cand[:strings.LastIndex(cand, ".")] {
		owners, ok := s.jvmIdx[cand]
		if !ok {
			continue
		}
		var out []importTarget
		for _, o := range owners {
			if o == from {
				return nil
			}
			out = append(out, importTarget{pkg: o})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].pkg.ID < out[j].pkg.ID })
		return out
	}
	return nil
}
