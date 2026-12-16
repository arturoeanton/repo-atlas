package monorepo

import (
	"bytes"
	"encoding/xml"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

var (
	slnProjRe   = regexp.MustCompile(`Project\("[^"]*"\)\s*=\s*"([^"]+)",\s*"([^"]+\.(?:csproj|fsproj|vbproj))"`)
	namespaceRe = regexp.MustCompile(`(?m)^\s*namespace\s+([A-Za-z_][\w.]*)`)
)

type csprojXML struct {
	Sdk            string `xml:"Sdk,attr"`
	PropertyGroups []struct {
		OutputType    string `xml:"OutputType"`
		AssemblyName  string `xml:"AssemblyName"`
		RootNamespace string `xml:"RootNamespace"`
		IsTestProject string `xml:"IsTestProject"`
	} `xml:"PropertyGroup"`
	ItemGroups []struct {
		ProjectRefs []struct {
			Include string `xml:"Include,attr"`
		} `xml:"ProjectReference"`
		PackageRefs []struct {
			Include string `xml:"Include,attr"`
		} `xml:"PackageReference"`
	} `xml:"ItemGroup"`
}

// slnProject is a project listed by a solution, path relative to the repo.
type slnProject struct{ name, path string }

// parseSln lists the projects of a classic .sln. Paths are relative to the
// solution's directory and use backslashes.
func parseSln(slnPath string, b []byte) []slnProject {
	var out []slnProject
	dir := path.Dir(slnPath)
	for _, m := range slnProjRe.FindAllStringSubmatch(string(b), -1) {
		if p := joinRel(dir, m[2]); p != "" {
			out = append(out, slnProject{name: m[1], path: p})
		}
	}
	return out
}

// parseSlnx lists the <Project Path="…"> entries of an XML .slnx solution,
// at any folder depth.
func parseSlnx(slnPath string, b []byte) []slnProject {
	var out []slnProject
	dir := path.Dir(slnPath)
	dec := xml.NewDecoder(bytes.NewReader(stripBOM(b)))
	for {
		tok, err := dec.Token()
		if err == io.EOF || err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "Project" {
			continue
		}
		for _, a := range se.Attr {
			if a.Name.Local == "Path" {
				if p := joinRel(dir, a.Value); p != "" && strings.HasSuffix(strings.ToLower(p), "proj") {
					base := path.Base(p)
					out = append(out, slnProject{name: strings.TrimSuffix(base, path.Ext(base)), path: p})
				}
			}
		}
	}
	return out
}

// dotnet registers the projects of every .sln/.slnx and resolves their
// <ProjectReference> items to packages.
func (s *scan) dotnet(slnx []string) {
	var projects []slnProject
	for _, m := range s.in.Inv.Manifests {
		low := strings.ToLower(m)
		switch {
		case strings.HasSuffix(low, ".sln"):
			projects = append(projects, parseSln(m, s.read(m))...)
		case strings.HasSuffix(low, ".slnx") && !contains(slnx, m):
			projects = append(projects, parseSlnx(m, s.read(m))...)
		}
	}
	for _, m := range slnx {
		projects = append(projects, parseSlnx(m, s.read(m))...)
	}
	type parsed struct {
		p    *pkgInfo
		refs []string
	}
	var all []parsed
	for _, pr := range projects {
		dir := path.Dir(pr.path)
		var cp csprojXML
		b := s.read(pr.path)
		_ = xml.Unmarshal(stripBOM(b), &cp)
		lang := "C#"
		switch strings.ToLower(path.Ext(pr.path)) {
		case ".fsproj":
			lang = "F#"
		case ".vbproj":
			lang = "Visual Basic"
		}
		p := &pkgInfo{Package: model.Package{Name: pr.name, Dir: dir, Manifest: pr.path, Lang: lang, Framework: ".NET", Kind: csprojKind(cp)}, eco: ecoDotnet}
		roots := []string{pr.name}
		var refs []string
		for _, g := range cp.PropertyGroups {
			if g.RootNamespace != "" {
				roots = append(roots, g.RootNamespace)
			}
			if g.AssemblyName != "" {
				roots = append(roots, g.AssemblyName)
			}
		}
		for _, g := range cp.ItemGroups {
			for _, r := range g.ProjectRefs {
				if ref := joinRel(dir, r.Include); ref != "" {
					refs = append(refs, ref)
					base := path.Base(ref)
					p.Declared = append(p.Declared, strings.TrimSuffix(base, path.Ext(base)))
				}
			}
		}
		p.roots = uniqSorted(roots)
		p.Declared = uniqSorted(p.Declared)
		if b == nil {
			p.Kind = ""
		}
		if q := s.addPkg(p); q != nil {
			all = append(all, parsed{q, refs})
		}
	}
	byManifest := map[string]*pkgInfo{}
	for _, p := range s.pkgs {
		byManifest[strings.ToLower(p.Manifest)] = p
	}
	for _, x := range all {
		for _, ref := range x.refs {
			if t := byManifest[strings.ToLower(ref)]; t != nil {
				x.p.declIDs = append(x.p.declIDs, t.ID)
			}
		}
	}
}

// csprojKind: Web/Worker/Blazor SDKs and Exe output types are apps, test
// projects are tests, the rest are libraries.
func csprojKind(cp csprojXML) string {
	for _, g := range cp.ItemGroups {
		for _, r := range g.PackageRefs {
			if r.Include == "Microsoft.NET.Test.Sdk" {
				return kindTest
			}
		}
	}
	for _, g := range cp.PropertyGroups {
		if strings.EqualFold(g.IsTestProject, "true") {
			return kindTest
		}
	}
	switch cp.Sdk {
	case "Microsoft.NET.Sdk.Web", "Microsoft.NET.Sdk.Worker", "Microsoft.NET.Sdk.BlazorWebAssembly", "Aspire.AppHost.Sdk":
		return kindApp
	}
	for _, g := range cp.PropertyGroups {
		switch strings.ToLower(g.OutputType) {
		case "exe", "winexe", "appcontainerexe":
			return kindApp
		}
	}
	return kindLibrary
}

type nsIndex struct {
	exact map[string][]*pkgInfo // namespaces declared in sources
	roots map[string][]*pkgInfo // RootNamespace / AssemblyName / project name
}

func (s *scan) dotnetIndex() *nsIndex {
	idx := &nsIndex{exact: map[string][]*pkgInfo{}, roots: map[string][]*pkgInfo{}}
	for _, p := range s.pkgs {
		if p.eco != ecoDotnet {
			continue
		}
		seen := map[string]bool{}
		for _, f := range s.ownedFiles(p, ".cs", ".fs", ".vb") {
			for _, m := range namespaceRe.FindAllSubmatch(s.in.Sources[f], -1) {
				if ns := string(m[1]); !seen[ns] {
					seen[ns] = true
					idx.exact[ns] = append(idx.exact[ns], p)
				}
			}
		}
		for _, r := range p.roots {
			idx.roots[r] = append(idx.roots[r], p)
		}
	}
	return idx
}

// dotnetTargets resolves a using directive (a namespace) to the projects
// declaring exactly that namespace, falling back to the longest root
// namespace prefix.
func (s *scan) dotnetTargets(from *pkgInfo, mod string) []importTarget {
	if s.nsIdx == nil {
		s.nsIdx = s.dotnetIndex()
	}
	mod = strings.TrimSuffix(strings.TrimSpace(mod), ";")
	mod = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(mod, "global "), "using "))
	static := strings.HasPrefix(mod, "static ")
	mod = strings.TrimSpace(strings.TrimPrefix(mod, "static "))
	if i := strings.Index(mod, "="); i >= 0 { // using A = X.Y;
		mod = strings.TrimSpace(mod[i+1:])
	}
	pick := func(owners []*pkgInfo) []importTarget {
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
	if owners, ok := s.nsIdx.exact[mod]; ok {
		return pick(owners)
	}
	if static && strings.Contains(mod, ".") {
		if owners, ok := s.nsIdx.exact[mod[:strings.LastIndex(mod, ".")]]; ok {
			return pick(owners)
		}
	}
	for cand := mod; cand != ""; {
		if owners, ok := s.nsIdx.roots[cand]; ok {
			return pick(owners)
		}
		i := strings.LastIndex(cand, ".")
		if i < 0 {
			break
		}
		cand = cand[:i]
	}
	return nil
}
