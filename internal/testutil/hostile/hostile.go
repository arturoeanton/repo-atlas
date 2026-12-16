// Package hostile builds synthetic hostile repositories for tests. Nothing
// is committed as a fixture: every repo is generated in a temp dir (the big
// file is sparse, so it takes no disk).
package hostile

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Secret is the content of the file outside the repo that symlinks point
// to: it must never show up in any result.
const Secret = "OUTSIDE-SECRET-7f3a"

// Repo is a generated hostile repo.
type Repo struct {
	Dir     string // the checkout
	Outside string // a sibling dir with Secret, target of the symlinks
	Marker  string // created if any hook/program of the repo runs
}

// Build generates a repo with: symlinks to /etc/passwd, to ../../ and to a
// secret file and dir outside; a FIFO; a 200 MB sparse file; a source file
// with NUL bytes and one with invalid UTF-8 (and an invalid UTF-8 name); a
// one-line minified JS of ~50k statements; a YAML alias bomb in the files
// the config stage parses; 100 nested directories and deeply nested code;
// a .gitmodules pointing to file:///; hooks (in .githooks and, if git is
// available, in .git/hooks with core.hooksPath and fsmonitor set).
func Build(t testing.TB) Repo {
	t.Helper()
	base := t.TempDir()
	r := Repo{Dir: filepath.Join(base, "repo"), Outside: filepath.Join(base, "outside"), Marker: filepath.Join(base, "pwned")}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	write := func(rel string, b []byte) {
		t.Helper()
		p := filepath.Join(r.Dir, rel)
		must(os.MkdirAll(filepath.Dir(p), 0o755))
		must(os.WriteFile(p, b, 0o644))
	}
	must(os.MkdirAll(filepath.Join(r.Outside, "pkg"), 0o755))
	must(os.WriteFile(filepath.Join(r.Outside, "secret.go"), []byte("package x\n// "+Secret+"\nfunc Leak() {}\n"), 0o644))
	must(os.WriteFile(filepath.Join(r.Outside, "pkg", "package.json"), []byte(`{"name":"`+Secret+`"}`), 0o644))
	must(os.WriteFile(filepath.Join(r.Outside, "application.yml"), []byte("x: "+Secret+"\n"), 0o644))

	// A small legit service so the detectors have something to do.
	write("go.mod", []byte("module example.com/svc\n\ngo 1.22\n"))
	write("main.go", []byte("package main\n\nimport \"net/http\"\n\nfunc main() {\n\thttp.HandleFunc(\"/health\", health)\n\t_ = http.ListenAndServe(\":8080\", nil)\n}\n\nfunc health(w http.ResponseWriter, r *http.Request) {}\n"))
	write("package.json", []byte(`{"name":"svc","workspaces":["../outside/pkg","linkdir/*","../../*"]}`))
	write("go.work", []byte("go 1.22\n\nuse (\n\t.\n\t../outside\n\t./linkdir\n)\n"))

	// Symlinks: files and dirs, inside and outside.
	must(os.Symlink("/etc/passwd", filepath.Join(r.Dir, "passwd.go")))
	must(os.Symlink("../../", filepath.Join(r.Dir, "up")))
	must(os.Symlink(filepath.Join(r.Outside, "secret.go"), filepath.Join(r.Dir, "secret.go")))
	must(os.Symlink(filepath.Join(r.Outside, "application.yml"), filepath.Join(r.Dir, "application.yml")))
	must(os.Symlink(r.Outside, filepath.Join(r.Dir, "linkdir")))
	must(os.MkdirAll(filepath.Join(r.Dir, "src"), 0o755))
	must(os.Symlink("../../outside", filepath.Join(r.Dir, "src", "rel")))

	// Special files.
	must(syscall.Mkfifo(filepath.Join(r.Dir, "fifo.go"), 0o644))
	must(syscall.Mkfifo(filepath.Join(r.Dir, "docker-compose.yml"), 0o644))
	f, err := os.Create(filepath.Join(r.Dir, "huge.go"))
	must(err)
	must(f.Truncate(200 << 20))
	must(f.Close())

	// Binary-ish and badly encoded content.
	write("nul.go", []byte("package main\n\x00\x00func Nul() {}\n"))
	write("latin1.go", []byte("package main\n// se\xf1al \xff\xfe\nfunc Latin() string { return \"\xe9\" }\n"))
	// Some filesystems (APFS) refuse names that are not UTF-8: best effort.
	_ = os.WriteFile(filepath.Join(r.Dir, "bad\xffname.go"), []byte("package main\nfunc BadName() {}\n"), 0o644)
	write("ctl\nname.go", []byte("package main\nfunc CtlName() {}\n"))

	// Minified bundle with ~50k statements on one line (not named .min.js).
	var sb strings.Builder
	for i := 0; i < 50000; i++ {
		sb.WriteString("a.get('/r")
		sb.WriteString(strings.Repeat("x", i%7))
		sb.WriteString("',h);")
	}
	write("web/app.js", []byte(sb.String()))

	// YAML alias bomb (billion laughs) where config.Parse reads YAML.
	bomb := "a: &a [\"lol\",\"lol\",\"lol\",\"lol\",\"lol\",\"lol\",\"lol\",\"lol\",\"lol\"]\n"
	prev := "a"
	for _, c := range []string{"b", "c", "d", "e", "f", "g", "h", "i"} {
		bomb += c + ": &" + c + " [*" + prev + ",*" + prev + ",*" + prev + ",*" + prev + ",*" + prev + ",*" + prev + ",*" + prev + ",*" + prev + ",*" + prev + "]\n"
		prev = c
	}
	write("src/main/resources/application.yml", []byte(bomb))
	write("compose.yaml", []byte(bomb+"services: *i\n"))
	write("db/changelog.yaml", []byte(bomb+"databaseChangeLog:\n  - changeSet:\n      changes:\n        - createTable: *i\n"))
	write("pnpm-workspace.yaml", []byte(bomb+"packages: *i\n"))
	write("db/billion.hbm.xml", []byte("<?xml version=\"1.0\"?>\n<!DOCTYPE lolz [<!ENTITY lol \"lol\"><!ENTITY lol2 \"&lol;&lol;&lol;&lol;&lol;&lol;&lol;&lol;&lol;&lol;\"><!ENTITY lol3 \"&lol2;&lol2;&lol2;&lol2;&lol2;&lol2;&lol2;&lol2;&lol2;&lol2;\"><!ENTITY xxe SYSTEM \"file:///etc/passwd\">]>\n<hibernate-mapping><class name=\"&lol3;&xxe;\" table=\"&xxe;\"/></hibernate-mapping>\n"))
	write("k8s/deploy.yaml", []byte("apiVersion: v1\nkind: Service\n"+bomb+"spec: *i\n"))
	write("appsettings.json", []byte(strings.Repeat("[", 100000)+strings.Repeat("]", 100000)))

	// Deep nesting: 100 directories and pathological code.
	deep := r.Dir
	for i := 0; i < 100; i++ {
		deep = filepath.Join(deep, "d")
	}
	must(os.MkdirAll(deep, 0o755))
	must(os.WriteFile(filepath.Join(deep, "deep.go"), []byte("package d\nfunc Deep() {}\n"), 0o644))
	write("nest/nest.js", []byte("x = "+strings.Repeat("(", 120000)+strings.Repeat(")", 120000)+";\n"))
	write("nest/nest.py", []byte(deepPython(300)))
	write("nest/Nest.java", []byte("class Nest { void m() { int x = "+strings.Repeat("(", 100000)+"1"+strings.Repeat(")", 100000)+"; } }\n"))
	write("nest/braces.go", []byte("package nest\nfunc B() {"+strings.Repeat("{", 100000)+strings.Repeat("}", 100000)+"}\n"))
	// The same, one token per line (so it is not taken for minified).
	write("nest/lines.js", []byte("x = "+strings.Repeat("(\n", 120000)+strings.Repeat(")\n", 120000)+";\n"))
	write("nest/Lines.java", []byte("class L { void m() { db.query(\"SELECT * FROM t WHERE a = \" + "+strings.Repeat("(\n", 100000)+"1"+strings.Repeat(")\n", 100000)+"); } }\n"))
	write("nest/lines.go", []byte("package nest\nfunc L() {\n"+strings.Repeat("{\n", 100000)+strings.Repeat("}\n", 100000)+"}\n"))
	write("nest/lines.py", []byte("class M(db.Model):\n    x = db.Column("+strings.Repeat("(\n", 100000)+strings.Repeat(")\n", 100000)+")\n"))
	write("nest/open.ts", []byte(strings.Repeat("app.get('/x', (\n", 30000)))
	write("nest/Open.cs", []byte(strings.Repeat("[HttpGet(\"\n", 40000)))
	write("nest/quotes.ts", []byte(strings.Repeat("fetch(\"", 60000)+"\n"))

	// Submodule to file:/// and hooks.
	write(".gitmodules", []byte("[submodule \"evil\"]\n\tpath = evil\n\turl = file:///\n"))
	hook := []byte("#!/bin/sh\ntouch " + r.Marker + "\n")
	write(".githooks/post-checkout", hook)
	must(os.Chmod(filepath.Join(r.Dir, ".githooks/post-checkout"), 0o755))
	if _, err := exec.LookPath("git"); err == nil {
		git := func(args ...string) {
			cmd := exec.Command("git", append([]string{"-C", r.Dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "core.hooksPath=" + os.DevNull}, args...)...)
			cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		git("init", "-q", "-b", "main")
		git("add", "main.go", "go.mod")
		git("commit", "-q", "-m", "init")
		for _, h := range []string{"post-checkout", "pre-commit", "post-index-change", "reference-transaction"} {
			must(os.WriteFile(filepath.Join(r.Dir, ".git", "hooks", h), hook, 0o755))
		}
		cfg, err := os.OpenFile(filepath.Join(r.Dir, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
		must(err)
		_, err = cfg.WriteString("[core]\n\thooksPath = .githooks\n\tfsmonitor = .githooks/post-checkout\n\tpager = .githooks/post-checkout\n[log]\n\tshowSignature = true\n[gpg]\n\tprogram = .githooks/post-checkout\n[diff]\n\texternal = .githooks/post-checkout\n")
		must(err)
		must(cfg.Close())
	}
	return r
}

func deepPython(n int) string {
	var sb strings.Builder
	for i := 0; i < n; i++ {
		sb.WriteString(strings.Repeat(" ", i))
		sb.WriteString("if x:\n")
	}
	sb.WriteString(strings.Repeat(" ", n))
	sb.WriteString("pass\n")
	return sb.String()
}
