package github

import (
	"context"
	"encoding/base64"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Hardening session 2: after a clone with a token, nothing on disk (the
// checkout, .git/config, the private HOME) holds the token, and no
// credential helper stored it.
func TestCloneLeavesNoTokenOnDisk(t *testing.T) {
	src := hostileRemote(t, 0)
	testEnv = []string{"GIT_ALLOW_PROTOCOL=file:https"}
	t.Cleanup(func() { testEnv = nil })
	tok := "ghp_0123456789abcdefghijABCDEFGHIJ012345"
	basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + tok))
	root := t.TempDir()
	dir := filepath.Join(root, "c")
	home := filepath.Join(root, ".home")
	if err := clone(context.Background(), CloneOptions{URL: "file://" + src, Token: tok, Depth: 1, Home: home, MaxBytes: 64 << 20, MaxFiles: 100}, dir); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(home); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("HOME de git: %v %v", fi, err)
	}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return nil
		}
		b, _ := os.ReadFile(p)
		if strings.Contains(string(b), tok) || strings.Contains(string(b), basic) {
			t.Errorf("token on disk: %s", p)
		}
		if strings.HasSuffix(p, ".git-credentials") {
			t.Errorf("credential store written: %s", p)
		}
		return nil
	})
	cfg, _ := os.ReadFile(filepath.Join(dir, ".git", "config"))
	if strings.Contains(string(cfg), "extraheader") || strings.Contains(string(cfg), "helper") {
		t.Errorf(".git/config keeps auth settings:\n%s", cfg)
	}
}
