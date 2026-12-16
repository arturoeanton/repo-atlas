package people

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

type author struct{ name, email string }

var (
	ana   = author{"Ana Pérez", "ana@example.com"}
	ana2  = author{"ana perez", "ana@example.com"} // same email: same person
	juan  = author{"Juan Gómez", "4242+juang@users.noreply.github.com"}
	bot   = author{"dependabot[bot]", "49699333+dependabot[bot]@users.noreply.github.com"}
	marta = author{"Marta Ruiz", "marta@corp.example"}
)

func run(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.hooksPath=/dev/null", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = append(os.Environ(), append([]string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}, env...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commitAs(t *testing.T, dir string, a author, when time.Time, msg string, files map[string]string) {
	t.Helper()
	for p, c := range files {
		full := filepath.Join(dir, p)
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d := when.Format(time.RFC3339)
	env := []string{"GIT_AUTHOR_NAME=" + a.name, "GIT_AUTHOR_EMAIL=" + a.email, "GIT_COMMITTER_NAME=" + a.name, "GIT_COMMITTER_EMAIL=" + a.email,
		"GIT_AUTHOR_DATE=" + d, "GIT_COMMITTER_DATE=" + d}
	run(t, dir, env, "add", "-A")
	run(t, dir, env, "commit", "-q", "-m", msg)
}

var now = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// fixture builds a small history: Ana writes billing, Juan writes api and
// later edits billing, a bot bumps deps and Marta adds a TODO.
func fixture(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run(t, dir, nil, "init", "-q", "-b", "main")
	billing := "package billing\n\nfunc Charge() {}\n\nfunc Refund() {}\n\nfunc Settle() {}\n"
	commitAs(t, dir, ana, now.AddDate(0, -10, 0), "Cobros: primera versión", map[string]string{"billing/charge.go": billing, "README.md": "# demo\n"})
	commitAs(t, dir, ana2, now.AddDate(0, -9, 0), "Cobros: reintentos", map[string]string{"billing/retry.go": "package billing\n\nfunc Retry() {}\n"})
	commitAs(t, dir, juan, now.AddDate(0, -2, 0), "API: rutas de cobro", map[string]string{"api/routes.go": "package api\n\nfunc Routes() {}\n\nfunc Health() {}\n"})
	commitAs(t, dir, juan, now.AddDate(0, 0, -20), "Cobros: idempotencia", map[string]string{"billing/charge.go": billing + "\nfunc Idempotent() {}\n"})
	commitAs(t, dir, bot, now.AddDate(0, 0, -10), "Bump deps", map[string]string{"go.mod": "module x\n"})
	commitAs(t, dir, marta, now.AddDate(0, 0, -3), "Nota de conciliación", map[string]string{"billing/settle.go": "package billing\n\n// TODO: conciliar con el banco antes del cierre (ana@example.com)\nfunc Close() {}\n"})
	return dir
}

func inputFor(dir string) Input {
	src := map[string][]byte{}
	var files []model.FileInfo
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || strings.Contains(p, string(filepath.Separator)+".git"+string(filepath.Separator)) {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		b, _ := os.ReadFile(p)
		src[rel] = b
		lang := ""
		if strings.HasSuffix(rel, ".go") {
			lang = "Go"
		}
		files = append(files, model.FileInfo{Path: rel, Lang: lang, Lines: strings.Count(string(b), "\n")})
		return nil
	})
	return Input{Repo: "demo", Dir: dir, Files: files, Sources: src,
		Entries:    []model.Entry{{Evidence: model.Evidence{Path: "api/routes.go", Line: 3}}},
		CodeOwners: []model.OwnerRule{{Pattern: "/billing/", Owners: []string{"@acme/pagos", "pagos@acme.example"}}}}
}

func TestAnalyze(t *testing.T) {
	dir := fixture(t)
	r := Analyze(context.Background(), inputFor(dir), Options{Now: now, MaxCommits: 500})
	if !r.Available || r.Window.Commits != 6 || r.Window.Shallow {
		t.Fatalf("window: %+v (%s)", r.Window, r.Reason)
	}
	// Ana (two spellings, one email) is one person; the bot is flagged.
	names := map[string]Person{}
	for _, p := range r.Contributors {
		names[p.Name] = p
	}
	if len(r.Contributors) != 4 {
		t.Fatalf("contributors: %+v", r.Contributors)
	}
	if p, ok := names["Juan Gómez"]; !ok || p.Login != "juang" || !strings.Contains(p.AvatarURL, "/u/4242") {
		t.Fatalf("juan: %+v", names)
	}
	if !names["dependabot[bot]"].Bot {
		t.Fatal("bot not flagged")
	}
	// Most recently active first, not by volume.
	if r.Contributors[0].Name != "Marta Ruiz" {
		t.Fatalf("order: %s", r.Contributors[0].Name)
	}
	billing := r.Area("billing")
	if billing == nil || len(billing.Experts) == 0 {
		t.Fatalf("billing area: %+v", r.Areas)
	}
	if got := r.Person(billing.Experts[0].ID).Name; got != "Ana Pérez" && got != "ana perez" {
		t.Fatalf("billing expert: %s (%+v)", got, billing.Experts)
	}
	if len(billing.DeclaredOwners) != 1 || billing.DeclaredOwners[0] != "@acme/pagos" {
		t.Fatalf("declared owners: %v", billing.DeclaredOwners)
	}
	for _, e := range billing.Experts {
		if r.Person(e.ID).Bot {
			t.Fatal("a bot is an expert")
		}
	}
	// Who brought line 9 of charge.go (Idempotent) → Juan's commit.
	lo := r.Line("billing/charge.go", 9)
	if !lo.Blamed || lo.Commit == nil || lo.Commit.Subject != "Cobros: idempotencia" || r.Person(lo.Commit.Author).Name != "Juan Gómez" {
		t.Fatalf("line origin: %+v", lo)
	}
	// Notes: Marta's TODO, with author and age; emails in the text are masked.
	if len(r.Notes) != 1 || r.Notes[0].Kind != "todo" || r.Person(r.Notes[0].Author).Name != "Marta Ruiz" || r.Notes[0].AgeDays == nil || *r.Notes[0].AgeDays != 3 || strings.Contains(r.Notes[0].Text, "@") {
		t.Fatalf("notes: %+v", r.Notes)
	}
	// Weekly series has 52 weeks and adds up to the commits in range.
	total := 0
	for _, w := range r.Weekly {
		total += w.Commits
	}
	if len(r.Weekly) != 52 || total != 6 {
		t.Fatalf("weekly: %d weeks, %d commits", len(r.Weekly), total)
	}
	// Privacy: no email anywhere in the stored JSON.
	b, _ := json.Marshal(r)
	for _, e := range []string{"marta@corp.example", "ana@example.com", "noreply", "4242+juang"} {
		if strings.Contains(string(b), e) {
			t.Fatalf("stored data leaks %q", e)
		}
	}
	pub, _ := json.Marshal(r.Public())
	if strings.Contains(string(pub), `"blame"`) {
		t.Fatal("public data carries raw blame")
	}
}

// In a shallow clone the boundary commit "adds" every file: its lines are
// older than the analyzed history and it is not an expert of everything.
func TestAnalyzeShallow(t *testing.T) {
	src := fixture(t)
	dst := filepath.Join(t.TempDir(), "clone")
	cmd := exec.Command("git", "-c", "protocol.file.allow=always", "clone", "-q", "--depth", "2", "file://"+src, dst)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("clone: %v %s", err, out)
	}
	r := Analyze(context.Background(), inputFor(dst), Options{Now: now, MaxCommits: 2})
	if !r.Available || !r.Window.Shallow || r.Window.Commits != 2 {
		t.Fatalf("window: %+v", r.Window)
	}
	lo := r.Line("api/routes.go", 3)
	if !lo.Blamed || !lo.PreWindow {
		t.Fatalf("pre-window line: %+v", lo)
	}
	if a := r.Area("api"); a != nil && len(a.Experts) > 0 {
		t.Fatalf("api experts from the boundary commit: %+v", a.Experts)
	}
	if lo := r.Line("billing/settle.go", 3); lo.Commit == nil || r.Person(lo.Commit.Author).Name != "Marta Ruiz" {
		t.Fatalf("in-window line: %+v", lo)
	}
}

func TestAnalyzeNoGit(t *testing.T) {
	r := Analyze(context.Background(), Input{Repo: "x", Dir: t.TempDir()}, Options{Now: now})
	if r.Available || !strings.Contains(r.Reason, "no tiene historial git") || r.Contributors == nil || r.Weekly == nil {
		t.Fatalf("%+v", r)
	}
}

// A local checkout brings its own .git/config: nothing it configures may run.
func TestAnalyzeHostileConfig(t *testing.T) {
	dir := fixture(t)
	marker := filepath.Join(t.TempDir(), "pwned")
	prog := filepath.Join(t.TempDir(), "prog")
	_ = os.WriteFile(prog, []byte("#!/bin/sh\ntouch "+marker+"\nexit 1\n"), 0o755)
	f, _ := os.OpenFile(filepath.Join(dir, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString("[core]\n\tfsmonitor = " + prog + "\n\tpager = " + prog + "\n[diff]\n\texternal = " + prog + "\n[diff \"x\"]\n\ttextconv = " + prog +
		"\n[gpg]\n\tprogram = " + prog + "\n[log]\n\tshowSignature = true\n")
	_ = f.Close()
	_ = os.WriteFile(filepath.Join(dir, ".gitattributes"), []byte("*.go diff=x\n"), 0o644)
	r := Analyze(context.Background(), inputFor(dir), Options{Now: now})
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("git ran a program configured by the repo")
	}
	if !r.Available || r.BlamedFiles == 0 {
		t.Fatalf("not analyzed: %+v", r.Window)
	}
}

func TestDeclaredOwners(t *testing.T) {
	rules := []model.OwnerRule{
		{Pattern: "*", Owners: []string{"@acme/plataforma"}},
		{Pattern: "*.proto", Owners: []string{"@acme/contratos", "x@y.z"}},
		{Pattern: "/apps/web/", Owners: []string{"@lucia"}},
		{Pattern: "docs/**", Owners: []string{"@docs"}},
	}
	cases := []struct {
		path string
		dir  bool
		want string
	}{
		{"main.go", false, "@acme/plataforma"},
		{"proto/a.proto", false, "@acme/contratos"},
		{"apps/web", true, "@lucia"},
		{"apps/web/src/App.tsx", false, "@lucia"},
		{"apps/api/x.go", false, "@acme/plataforma"},
		{"docs/guide/a.md", false, "@docs"},
	}
	for _, c := range cases {
		got := declaredOwners(rules, c.path, c.dir)
		if strings.Join(got, ",") != c.want {
			t.Errorf("%s: %v, want %s", c.path, got, c.want)
		}
	}
}

func TestMatchNote(t *testing.T) {
	cases := map[string]string{
		"\t// TODO: revisar el reintento":             "todo",
		"# FIXME(ana) el timeout es fijo":             "fixme",
		" * @deprecated usar ChargeV2":                "deprecated",
		"/* HACK: el banco devuelve 200 con error */": "hack",
		"x := 1 // NOTE: en centavos":                 "note",
		"[Obsolete(\"usar V2\")]":                     "deprecated",
		"todoList := []string{}":                      "",
		"fmt.Println(\"TODO\")":                       "",
		"// TODO":                                     "",
	}
	for l, want := range cases {
		if got, _ := matchNote(l); got != want {
			t.Errorf("%q: %q, want %q", l, got, want)
		}
	}
	if _, txt := matchNote("/* HACK: el banco devuelve 200 con error */"); txt != "el banco devuelve 200 con error" {
		t.Errorf("text: %q", txt)
	}
}

func TestNoreplyLogin(t *testing.T) {
	if l, id := NoreplyLogin("123+Octo-Cat@users.noreply.github.com"); l != "octo-cat" || id != 123 {
		t.Fatalf("%s %d", l, id)
	}
	if l, _ := NoreplyLogin("ana@example.com"); l != "" {
		t.Fatal(l)
	}
}

// Commit days follow the author's own timezone, like git log and GitHub: a
// commit at 22:10 -03:00 on Dec 1 is Dec 1 (in UTC it would be Dec 2). Real
// case: go-r2-ide's calendar showed 3 commits on Dec 1 where git log shows 5.
func TestCalendarUsesAuthorTimezone(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run(t, dir, nil, "init", "-q", "-b", "main")
	art := time.FixedZone("-0300", -3*3600)
	commitAs(t, dir, ana, time.Date(2026, 11, 30, 11, 0, 0, 0, art), "lunes", map[string]string{"a.go": "package a\n"})
	commitAs(t, dir, ana, time.Date(2026, 12, 1, 22, 10, 0, 0, art), "noche", map[string]string{"b.go": "package a\n"})
	commitAs(t, dir, ana, time.Date(2026, 12, 6, 23, 30, 0, 0, art), "domingo noche", map[string]string{"c.go": "package a\n"})
	in := inputFor(dir)
	in.Entries, in.CodeOwners = nil, nil
	r := Analyze(context.Background(), in, Options{Now: time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC), MaxCommits: 500})
	got := map[string]int{}
	for _, d := range r.Calendar {
		got[d.Date] = d.Commits
	}
	if got["2026-12-01"] != 1 || got["2026-12-02"] != 0 || got["2026-12-06"] != 1 {
		t.Fatalf("calendar = %v", got)
	}
	// Sunday 23:30 -03:00 stays in the week of Monday Nov 30 (UTC would push it to Dec 7).
	wk := map[string]int{}
	for _, w := range r.Weekly {
		wk[w.Week] = w.Commits
	}
	if wk["2026-11-30"] != 3 || wk["2026-12-07"] != 0 {
		t.Fatalf("weeks = %v", wk)
	}
	// Blame keeps the author's day too.
	for _, f := range r.Files {
		if f.Path == "b.go" && f.Last.Date != "2026-12-01" {
			t.Fatalf("b.go last touch %s", f.Last.Date)
		}
	}
}
