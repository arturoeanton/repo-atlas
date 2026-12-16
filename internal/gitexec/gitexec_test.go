package gitexec

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// git's helpers (git-remote-https, index-pack) are children: on timeout the
// whole process group must die, or a grandchild holding stdout keeps Wait
// (and the job) hanging.
func TestTimeoutKillsProcessGroup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", "sleep 30 & sleep 30")
	setProcessGroup(cmd)
	var out bytes.Buffer
	cmd.Stdout = &out
	start := time.Now()
	_ = cmd.Run()
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("grandchild kept the command alive for %s", d)
	}
}

func TestOutputLimit(t *testing.T) {
	cmd := exec.CommandContext(context.Background(), "sh", "-c", "yes")
	setProcessGroup(cmd)
	b, err := Output(cmd, 1<<16)
	if !errors.Is(err, ErrOutputTooLarge) || len(b) != 1<<16 {
		t.Fatalf("got %d bytes, %v", len(b), err)
	}
}

func TestEnvIsMinimal(t *testing.T) {
	t.Setenv("APP_SECRET_KEY", "s3cr3t")
	t.Setenv("GIT_DIR", "/etc")
	t.Setenv("GIT_SSH_COMMAND", "touch /tmp/x")
	env := strings.Join(Env("/nonexistent"), "\n")
	for _, bad := range []string{"s3cr3t", "GIT_DIR", "GIT_SSH_COMMAND", "HOME=" + os.Getenv("HOME") + "\n"} {
		if strings.Contains(env+"\n", bad) {
			t.Errorf("env leaks %q", bad)
		}
	}
	for _, want := range []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "HOME=/nonexistent", "GIT_ALLOW_PROTOCOL=https", "GIT_TERMINAL_PROMPT=0"} {
		if !strings.Contains(env, want) {
			t.Errorf("missing %s", want)
		}
	}
}
