// Package gitexec runs git over untrusted repositories with a locked-down
// configuration: no user or system gitconfig, no hooks, no fsmonitor, no
// filters (LFS), no submodules, no prompts and https as the only transport.
// Nothing from the repository is ever executed.
package gitexec

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// SafeConfig are the `-c` options prepended to every git invocation. They
// override anything a repository's .git/config could set (local checkouts)
// and close every path that runs a program: hooks, fsmonitor, smudge/clean
// filters, textconv, external diff, signature verification, credential
// helpers, askpass and non-https transports.
var SafeConfig = []string{
	"-c", "core.hooksPath=" + os.DevNull,
	"-c", "core.fsmonitor=false",
	"-c", "core.symlinks=false",
	"-c", "core.protectNTFS=true",
	"-c", "core.protectHFS=true",
	"-c", "core.askPass=",
	"-c", "core.sshCommand=false",
	"-c", "core.pager=cat",
	"-c", "credential.helper=",
	"-c", "protocol.allow=never",
	"-c", "protocol.https.allow=always",
	"-c", "protocol.file.allow=never",
	"-c", "protocol.ext.allow=never",
	"-c", "submodule.recurse=false",
	"-c", "fetch.recurseSubmodules=false",
	"-c", "filter.lfs.smudge=",
	"-c", "filter.lfs.process=",
	"-c", "filter.lfs.clean=",
	"-c", "filter.lfs.required=false",
	"-c", "diff.external=",
	"-c", "log.showSignature=false",
	"-c", "gpg.program=false",
}

// passEnv are the only variables of the parent process git inherits: the
// API's secrets (APP_SECRET_KEY, DATABASE_URL, API keys) never reach it.
var passEnv = []string{"PATH", "TMPDIR", "SYSTEMROOT", "HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy",
	"NO_PROXY", "no_proxy", "ALL_PROXY", "all_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR", "GIT_SSL_CAINFO", "GIT_EXEC_PATH"}

// Env is the environment git runs with. home replaces HOME so no user
// configuration (~/.gitconfig, ~/.git-credentials, ~/.config/git) is read;
// extra holds additional VAR=value pairs (e.g. the GIT_CONFIG_* carrying an
// auth header).
func Env(home string, extra ...string) []string {
	if home == "" {
		home = filepath.Join(os.TempDir(), "repoatlas-nohome")
	}
	env := []string{
		"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_TERMINAL_PROMPT=0", "GIT_LFS_SKIP_SMUDGE=1",
		"GIT_ALLOW_PROTOCOL=https", "GIT_PROTOCOL_FROM_USER=0",
		"GIT_NO_REPLACE_OBJECTS=1", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C",
	}
	for _, k := range passEnv {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return append(env, extra...)
}

// Command builds a git command with SafeConfig, the restricted Env and a
// process group that is killed as a whole when ctx ends (git spawns
// git-remote-https, index-pack… that would otherwise outlive it).
func Command(ctx context.Context, home string, args ...string) *exec.Cmd {
	all := append(append([]string{}, SafeConfig...), args...)
	cmd := exec.CommandContext(ctx, "git", all...)
	cmd.Env = Env(home)
	cmd.Stdin = nil
	setProcessGroup(cmd)
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

// ProcessGroup puts cmd in its own process group that is killed as a whole
// when its context ends. Also used for non-git children (the agy CLI).
func ProcessGroup(cmd *exec.Cmd) { setProcessGroup(cmd) }

// ErrOutputTooLarge is returned by Output when the command writes more than
// the allowed bytes.
var ErrOutputTooLarge = errors.New("la salida de git supera el límite")

// Output runs cmd and returns at most max bytes of stdout; if git writes
// more, it is killed and ErrOutputTooLarge is returned with what was read.
func Output(cmd *exec.Cmd, max int64) ([]byte, error) {
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &limitedWriter{w: &stderr, n: 64 * 1024}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	b, rerr := io.ReadAll(io.LimitReader(out, max+1))
	if int64(len(b)) > max {
		killGroup(cmd)
		_ = cmd.Wait()
		return b[:max], ErrOutputTooLarge
	}
	werr := cmd.Wait()
	if rerr != nil {
		return b, rerr
	}
	if werr != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return b, errors.New(msg)
		}
	}
	return b, werr
}

type limitedWriter struct {
	w io.Writer
	n int64
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.n > 0 {
		q := p
		if int64(len(q)) > l.n {
			q = q[:l.n]
		}
		n, _ := l.w.Write(q)
		l.n -= int64(n)
	}
	return len(p), nil
}

// LimitedBuffer returns a writer that keeps at most n bytes (for stderr).
func LimitedBuffer(buf *bytes.Buffer, n int64) io.Writer { return &limitedWriter{w: buf, n: n} }
