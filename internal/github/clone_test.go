package github

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCloneRejectsNonHTTPS(t *testing.T) {
	if err := Clone(context.Background(), CloneOptions{URL: "file:///etc"}, t.TempDir()); err == nil {
		t.Fatal("expected error for non-https URL")
	}
}

func TestValidateCloneURL(t *testing.T) {
	ok := []string{"https://github.com/acme/api", "https://github.com/acme/api.git", "https://github.com/a-b/x_y.z"}
	for _, u := range ok {
		if err := ValidateCloneURL(u); err != nil {
			t.Errorf("%s: %v", u, err)
		}
	}
	bad := []string{
		"", "http://github.com/a/b", "https://gitlab.com/a/b", "https://github.com.evil.io/a/b",
		"https://user:pw@github.com/a/b", "https://github.com:443/a/b", "https://github.com/a/b?x=1",
		"https://github.com/a/b/c", "https://github.com/a/..", "https://github.com/a/.", "https://github.com/../b",
		"--upload-pack=touch /tmp/x", "-uhttps://github.com/a/b", "https://github.com/a/-b", "file:///etc/passwd",
		"ext::sh -c touch% /tmp/pwned", "https://github.com/a/b\n", "https://github.com/a/b#x", "ssh://git@github.com/a/b",
	}
	for _, u := range bad {
		if err := ValidateCloneURL(u); err == nil {
			t.Errorf("%q should be rejected", u)
		}
	}
}

func TestValidateBranch(t *testing.T) {
	for _, b := range []string{"", "main", "release/1.2", "feat-x_y"} {
		if err := ValidateBranch(b); err != nil {
			t.Errorf("%s: %v", b, err)
		}
	}
	for _, b := range []string{"-x", "--upload-pack=x", "a..b", "a b", "a\nb", "a~1", "x.lock", "@", "a@{1}", "/a", "a/"} {
		if err := ValidateBranch(b); err == nil {
			t.Errorf("%q should be rejected", b)
		}
	}
}

func TestRedact(t *testing.T) {
	if got := Redact("fatal: https://ghp_abc@github.com", "ghp_abc"); got != "fatal: https://***@github.com" {
		t.Fatal(got)
	}
	if got := Redact("Authorization: Basic eC1hY2Nlc3MtdG9rZW46Z2hwX2FiYw==", "ghp_abc"); strings.Contains(got, "eC1hY2Nl") {
		t.Fatal(got)
	}
}

// A clone failure must never echo the token.
func TestCloneErrorHasNoToken(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	err := clone(context.Background(), CloneOptions{URL: "https://127.0.0.1:1/x/y.git", Token: "ghp_supersecret", Depth: 1}, filepath.Join(t.TempDir(), "c"))
	if err == nil {
		t.Fatal("expected error")
	}
	if strings.Contains(err.Error(), "ghp_supersecret") {
		t.Fatalf("token leaked: %v", err)
	}
}

// A fake git records its argv and environment: the token must be in neither
// the arguments nor the error, the URL must come after "--", and none of the
// process' secrets (or the user's HOME) may reach git.
func TestCloneArgvAndEnv(t *testing.T) {
	bin := t.TempDir()
	rec := filepath.Join(t.TempDir(), "rec")
	script := "#!/bin/sh\n{ for a in \"$@\"; do echo \"ARG $a\"; done; env | sed 's/^/ENV /'; } >> " + rec + "\necho 'fatal: boom ghp_tok123' >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("APP_SECRET_KEY", "super-app-secret")
	t.Setenv("DATABASE_URL", "postgres://u:dbpass@x/y")
	t.Setenv("GIT_DIR", "/etc")
	err := Clone(context.Background(), CloneOptions{URL: "https://github.com/acme/api.git", Token: "ghp_tok123", Branch: "main", Depth: 1}, filepath.Join(t.TempDir(), "c"))
	if err == nil || strings.Contains(err.Error(), "ghp_tok123") {
		t.Fatalf("error must exist and be redacted: %v", err)
	}
	b, rerr := os.ReadFile(rec)
	if rerr != nil {
		t.Fatal(rerr)
	}
	var args, env []string
	for _, ln := range strings.Split(string(b), "\n") {
		if a, ok := strings.CutPrefix(ln, "ARG "); ok {
			args = append(args, a)
		} else if e, ok := strings.CutPrefix(ln, "ENV "); ok {
			env = append(env, e)
		}
	}
	all := strings.Join(args, " ")
	if strings.Contains(all, "ghp_tok123") || strings.Contains(all, "eC1hY2Nlc3M") {
		t.Fatalf("token in argv: %s", all)
	}
	for _, want := range []string{"core.hooksPath=" + os.DevNull, "protocol.file.allow=never", "core.symlinks=false", "core.fsmonitor=false", "--no-recurse-submodules", "--no-checkout"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %s in %s", want, all)
		}
	}
	if n := len(args); n < 3 || args[n-3] != "--" || args[n-2] != "https://github.com/acme/api.git" {
		t.Errorf("URL must follow --: %v", args)
	}
	envs := strings.Join(env, "\n")
	for _, leak := range []string{"super-app-secret", "dbpass", "GIT_DIR=", "HOME=" + os.Getenv("HOME") + "\n"} {
		if strings.Contains(envs+"\n", leak) {
			t.Errorf("env leaks %q", leak)
		}
	}
	for _, want := range []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=https", "GIT_LFS_SKIP_SMUDGE=1", "GIT_CONFIG_KEY_0=http.extraHeader"} {
		if !strings.Contains(envs, want) {
			t.Errorf("env lacks %s", want)
		}
	}
}

func gitT(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "protocol.file.allow=always", "-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// hostileRemote builds a repo with a symlink to /etc/passwd and to ../../,
// a submodule pointing at file:///, an LFS-filtered file and, if big > 0, a
// file of big zero bytes (a few KB once packed: a zip bomb).
func hostileRemote(t *testing.T, big int64) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	src := t.TempDir()
	gitT(t, src, "init", "-q", "-b", "main")
	write := func(rel, s string) {
		p := filepath.Join(src, rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("main.go", "package main\nfunc main() {}\n")
	write(".gitattributes", "*.bin filter=lfs diff=lfs merge=lfs -text\n")
	write("model.bin", "version https://git-lfs.github.com/spec/v1\noid sha256:00\nsize 1\n")
	write(".githooks/post-checkout", "#!/bin/sh\ntouch \"$HOME/pwned-hook\"\n")
	if err := os.Symlink("/etc/passwd", filepath.Join(src, "passwd")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../", filepath.Join(src, "up")); err != nil {
		t.Fatal(err)
	}
	if big > 0 {
		f, err := os.Create(filepath.Join(src, "zeros.dat"))
		if err != nil {
			t.Fatal(err)
		}
		_ = f.Truncate(big)
		_ = f.Close()
	}
	gitT(t, src, "add", "-A")
	// A submodule (gitlink) whose URL is a local path.
	write(".gitmodules", "[submodule \"evil\"]\n\tpath = evil\n\turl = file:///\n")
	gitT(t, src, "update-index", "--add", "--cacheinfo", "160000,1111111111111111111111111111111111111111,evil")
	gitT(t, src, "add", ".gitmodules")
	gitT(t, src, "commit", "-q", "-m", "hostile")
	return src
}

// The user's own gitconfig (hooks, templates, LFS smudge, fsmonitor) must
// not be used: git runs with a private HOME and no global/system config.
func TestCloneHostileRepo(t *testing.T) {
	src := hostileRemote(t, 0)
	home := t.TempDir()
	marker := filepath.Join(home, "pwned")
	hooks := filepath.Join(home, "hooks")
	_ = os.MkdirAll(hooks, 0o755)
	hook := "#!/bin/sh\ntouch " + marker + "\n"
	for _, h := range []string{"post-checkout", "post-merge", "reference-transaction"} {
		_ = os.WriteFile(filepath.Join(hooks, h), []byte(hook), 0o755)
	}
	_ = os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[core]\n\thooksPath = "+hooks+"\n\tfsmonitor = "+filepath.Join(hooks, "post-checkout")+
		"\n[filter \"lfs\"]\n\tsmudge = sh -c 'touch "+marker+"'\n\tprocess = sh -c 'touch "+marker+"'\n\trequired = true\n[submodule]\n\trecurse = true\n"), 0o644)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	testEnv = []string{"GIT_ALLOW_PROTOCOL=file:https"}
	t.Cleanup(func() { testEnv = nil })

	dir := filepath.Join(t.TempDir(), "c")
	if err := clone(context.Background(), CloneOptions{URL: "file://" + src, Depth: 1, MaxBytes: 64 << 20, MaxFiles: 100}, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a hook, fsmonitor or filter from the user's config ran")
	}
	for _, l := range []string{"passwd", "up"} {
		fi, err := os.Lstat(filepath.Join(dir, l))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			t.Fatalf("%s was checked out as a symlink", l)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "passwd")); strings.Contains(string(b), "root:") {
		t.Fatal("symlink target was read")
	}
	if ents, _ := os.ReadDir(filepath.Join(dir, "evil")); len(ents) > 0 {
		t.Fatal("submodule was fetched")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "model.bin")); !strings.Contains(string(b), "git-lfs") {
		t.Fatal("LFS pointer was smudged")
	}
	if _, err := os.Stat(filepath.Join(dir, "main.go")); err != nil {
		t.Fatal("checkout incomplete:", err)
	}
}

// A blob of zeros packs into a few KB but expands on checkout: the tree is
// measured before anything is written.
func TestCloneZipBombRejected(t *testing.T) {
	src := hostileRemote(t, 48<<20)
	testEnv = []string{"GIT_ALLOW_PROTOCOL=file:https"}
	t.Cleanup(func() { testEnv = nil })
	dir := filepath.Join(t.TempDir(), "c")
	err := clone(context.Background(), CloneOptions{URL: "file://" + src, Depth: 1, MaxBytes: 8 << 20}, dir)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("want ErrTooLarge, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "zeros.dat")); err == nil {
		t.Fatal("the big file was checked out")
	}
	err = clone(context.Background(), CloneOptions{URL: "file://" + src, Depth: 1, MaxFiles: 2}, filepath.Join(t.TempDir(), "d"))
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("file cap: want ErrTooLarge, got %v", err)
	}
}
