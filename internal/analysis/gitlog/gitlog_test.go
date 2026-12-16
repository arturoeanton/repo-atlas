package gitlog

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestBusFactor(t *testing.T) {
	if got := busFactor(map[string]int{"a": 10, "b": 1, "c": 1}); got != 1 {
		t.Fatalf("got %d", got)
	}
	if got := busFactor(map[string]int{"a": 3, "b": 3, "c": 3, "d": 3}); got != 2 {
		t.Fatalf("got %d", got)
	}
}

func gitT(t *testing.T, dir string, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

// A local checkout (demo repos) brings its own .git/config: a signed commit
// plus log.showSignature and gpg.program would make `git log` run a program
// of the repo. Read must neutralize it, and must clean NUL / invalid UTF-8
// from author names and subjects.
func TestReadHostileLocalRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	gitT(t, dir, "", "init", "-q", "-b", "main")
	_ = os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644)
	gitT(t, dir, "", "add", "-A")
	gitT(t, dir, "", "commit", "-q", "-m", "init")
	// Forge a "signed" commit whose subject has NUL and invalid UTF-8.
	raw := gitT(t, dir, "", "cat-file", "commit", "HEAD")
	hdr, _, _ := strings.Cut(raw, "\n\n")
	forged := hdr + "\ngpgsig -----BEGIN PGP SIGNATURE-----\n \n iQEz\n -----END PGP SIGNATURE-----\n\nbad\x00subj\xff\n"
	sha := gitT(t, dir, forged, "hash-object", "-t", "commit", "-w", "--literally", "--stdin")
	gitT(t, dir, "", "update-ref", "refs/heads/main", sha)
	marker := filepath.Join(t.TempDir(), "pwned")
	gpg := filepath.Join(t.TempDir(), "gpg")
	_ = os.WriteFile(gpg, []byte("#!/bin/sh\ntouch "+marker+"\nexit 1\n"), 0o755)
	f, _ := os.OpenFile(filepath.Join(dir, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString("[log]\n\tshowSignature = true\n[gpg]\n\tprogram = " + gpg + "\n[core]\n\tfsmonitor = " + gpg + "\n\tpager = " + gpg + "\n")
	_ = f.Close()

	st := Read(context.Background(), dir, time.Now(), 10)
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("git log ran a program configured by the repo")
	}
	if !st.Available || st.Commits == 0 {
		t.Fatalf("history not read: %+v", st)
	}
	for _, c := range st.Recent {
		if strings.ContainsRune(c.Subject, 0) || !utf8.ValidString(c.Subject) {
			t.Fatalf("subject not cleaned: %q", c.Subject)
		}
	}
	if HeadSHA(context.Background(), dir) != sha {
		t.Fatal("HeadSHA")
	}
}
