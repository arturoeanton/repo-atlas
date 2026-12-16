package github

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/gitexec"
)

// CloneOptions configure a shallow clone.
type CloneOptions struct {
	URL    string // https://github.com/<owner>/<repo>(.git)
	Token  string // optional; never written to disk, argv or logs
	Branch string
	Depth  int
	// MaxBytes caps the clone on disk (.git plus checkout); 0 = no cap.
	MaxBytes int64
	// MaxFiles caps the number of files of the checkout; 0 = no cap.
	MaxFiles int
	// Home is an empty directory used as HOME for git, so the user's
	// gitconfig and credentials are never read. Defaults to a sibling of dir.
	Home string
}

var (
	cloneURLRe = regexp.MustCompile(`^https://github\.com/([A-Za-z0-9](?:[A-Za-z0-9-]{0,38}))/([A-Za-z0-9._-]{1,100})$`)
	// ErrTooLarge is returned when a clone exceeds MaxBytes or MaxFiles.
	ErrTooLarge = errors.New("el repo supera el límite de tamaño")
)

// ValidateCloneURL accepts only https://github.com/<owner>/<repo>(.git): no
// other host, scheme, userinfo, port, query, option-looking value or path
// traversal reaches git.
func ValidateCloneURL(u string) error {
	m := cloneURLRe.FindStringSubmatch(u)
	if m == nil {
		return fmt.Errorf("URL de clonado no permitida (solo https://github.com/<owner>/<repo>)")
	}
	name := strings.TrimSuffix(m[2], ".git")
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, "-") {
		return fmt.Errorf("URL de clonado no permitida (nombre de repo inválido)")
	}
	return nil
}

// ValidateBranch rejects ref names git itself would reject and anything that
// could be read as an option.
func ValidateBranch(b string) error {
	if b == "" {
		return nil
	}
	bad := len(b) > 255 || strings.HasPrefix(b, "-") || strings.HasPrefix(b, "/") || strings.HasSuffix(b, "/") ||
		strings.HasSuffix(b, ".lock") || strings.HasSuffix(b, ".") || strings.Contains(b, "..") || strings.Contains(b, "//") ||
		strings.Contains(b, "@{") || b == "@"
	for _, r := range b {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(" ~^:?*[\\", r) {
			bad = true
		}
	}
	if bad {
		return fmt.Errorf("rama inválida")
	}
	return nil
}

// Clone does a shallow, single-branch clone into dir.
//
// The token travels in an http.extraHeader passed through GIT_CONFIG_*
// environment variables, so it is neither in the process arguments nor in
// .git/config. git runs with gitexec's locked-down configuration (no
// hooks, LFS, submodules, fsmonitor, symlinks or user/system config) and a
// minimal environment. The clone is done with --no-checkout first: the tree
// is listed and checked against MaxBytes/MaxFiles before a single file is
// written, so a tiny pack that expands to gigabytes (zeros compress well)
// is rejected. A watcher also aborts the download if .git grows past the cap.
func Clone(ctx context.Context, opts CloneOptions, dir string) error {
	if err := ValidateCloneURL(opts.URL); err != nil {
		return err
	}
	if err := ValidateBranch(opts.Branch); err != nil {
		return err
	}
	return clone(ctx, opts, dir)
}

// testEnv lets tests clone from local file:// fixtures (never set otherwise).
var testEnv []string

// clone runs git without validating the URL (tests use local servers).
func clone(ctx context.Context, opts CloneOptions, dir string) error {
	if opts.Depth <= 0 {
		opts.Depth = 500
	}
	if opts.Home == "" {
		opts.Home = filepath.Join(filepath.Dir(dir), ".home")
	}
	if err := os.MkdirAll(opts.Home, 0o700); err != nil {
		return err
	}
	var extra []string
	if opts.Token != "" {
		basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + opts.Token))
		extra = append(extra, "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=http.extraHeader", "GIT_CONFIG_VALUE_0=Authorization: Basic "+basic)
	}
	cctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	run := func(args ...string) error {
		cmd := gitexec.Command(cctx, opts.Home, args...)
		cmd.Env = append(cmd.Env, extra...)
		cmd.Env = append(cmd.Env, testEnv...)
		var stderr bytes.Buffer
		cmd.Stderr = gitexec.LimitedBuffer(&stderr, 16*1024)
		if err := cmd.Run(); err != nil {
			if c := context.Cause(cctx); c != nil && errors.Is(c, ErrTooLarge) {
				return c
			}
			if ctx.Err() != nil {
				return fmt.Errorf("el clonado superó el tiempo límite")
			}
			return fmt.Errorf("git %s falló: %s", args[0], Redact(strings.TrimSpace(stderr.String()), opts.Token))
		}
		return nil
	}
	args := []string{"clone", "--quiet", "--no-tags", "--single-branch", "--no-checkout", "--no-recurse-submodules",
		"--template=", "--depth", strconv.Itoa(opts.Depth)}
	if opts.Branch != "" {
		args = append(args, "--branch", opts.Branch)
	}
	args = append(args, "--", opts.URL, dir)
	stop := watchSize(cctx, cancel, dir, opts.MaxBytes)
	err := run(args...)
	stop()
	if err != nil {
		return err
	}
	used, _, err := dirUsage(dir, opts.MaxBytes)
	if err != nil {
		return err
	}
	if err := checkTree(cctx, opts, dir, used); err != nil {
		return err
	}
	stop = watchSize(cctx, cancel, dir, opts.MaxBytes)
	err = run("-C", dir, "checkout", "--quiet", "--force", "--no-recurse-submodules")
	stop()
	if err != nil {
		return err
	}
	used, files, err := dirUsage(dir, opts.MaxBytes)
	if err != nil {
		return err
	}
	if (opts.MaxBytes > 0 && used > opts.MaxBytes) || (opts.MaxFiles > 0 && files > opts.MaxFiles) {
		return ErrTooLarge
	}
	return nil
}

// checkTree lists HEAD with sizes and rejects trees that would exceed the
// caps once checked out. used is what .git already takes.
func checkTree(ctx context.Context, opts CloneOptions, dir string, used int64) error {
	if opts.MaxBytes <= 0 && opts.MaxFiles <= 0 {
		return nil
	}
	cmd := gitexec.Command(ctx, opts.Home, "-C", dir, "ls-tree", "-r", "-l", "-z", "--full-tree", "HEAD")
	out, err := gitexec.Output(cmd, 256<<20)
	if err != nil {
		if errors.Is(err, gitexec.ErrOutputTooLarge) {
			return ErrTooLarge
		}
		return fmt.Errorf("git ls-tree falló: %s", Redact(err.Error(), opts.Token))
	}
	total, files := used, 0
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	sc.Split(splitNUL)
	for sc.Scan() {
		// "<mode> SP <type> SP <object> SP+ <size> TAB <path>"
		meta, _, ok := strings.Cut(sc.Text(), "\t")
		if !ok {
			continue
		}
		f := strings.Fields(meta)
		if len(f) < 4 || f[1] != "blob" {
			continue
		}
		files++
		if n, err := strconv.ParseInt(f[3], 10, 64); err == nil {
			total += n
		}
		if (opts.MaxBytes > 0 && total > opts.MaxBytes) || (opts.MaxFiles > 0 && files > opts.MaxFiles) {
			return ErrTooLarge
		}
	}
	return sc.Err()
}

func splitNUL(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, 0); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// watchSize cancels the clone if dir grows past max while git writes it.
func watchSize(ctx context.Context, cancel context.CancelCauseFunc, dir string, max int64) (stop func()) {
	if max <= 0 {
		return func() {}
	}
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		wait := 200 * time.Millisecond
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			start := time.Now()
			if used, _, _ := dirUsage(dir, max); used > max {
				cancel(ErrTooLarge)
				return
			}
			// Walking a big tree is not free: poll less often then.
			wait = max64(200*time.Millisecond, 4*time.Since(start))
		}
	}()
	return func() {
		close(done)
		<-finished
	}
}

func max64(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}

// dirUsage sums the apparent size of the regular files under dir (symlinks
// are not followed) and counts the files outside .git. It stops early once
// max is exceeded.
func dirUsage(dir string, max int64) (int64, int, error) {
	var total int64
	files := 0
	gitDir := filepath.Join(dir, ".git")
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // vanished while git writes, or unreadable: skip
		}
		if d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
			if !strings.HasPrefix(p, gitDir+string(filepath.Separator)) {
				files++
			}
			if max > 0 && total > max {
				return filepath.SkipAll
			}
		}
		return nil
	})
	return total, files, err
}
