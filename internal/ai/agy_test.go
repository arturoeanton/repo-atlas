//go:build unix

package ai

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestAgyArgs(t *testing.T) {
	prompt := "--dangerously-skip-permissions\n$(rm -rf ~) `id` ; | & > /tmp/x"
	args, err := AgyArgs("gemini-2.5-pro", "low", time.Minute, prompt, map[string]any{"type": "object"})
	if err != nil {
		t.Fatal(err)
	}
	if args[len(args)-1] != "--print="+prompt {
		t.Errorf("el prompt no viaja como un solo argumento --print=: %q", args[len(args)-1])
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--sandbox", "--disable-slash-commands", `"read_file(*)"`, `"command(*)"`, `"read_url(*)"`, `"write_file(*)"`, `"mcp(*)"`} {
		if !strings.Contains(joined, want) {
			t.Errorf("falta %s en %v", want, args)
		}
	}
	for _, a := range args[:len(args)-1] {
		if a == "--dangerously-skip-permissions" {
			t.Error("el prompt se coló como flag")
		}
	}
	if _, err := AgyArgs("x --dangerously-skip-permissions", "", time.Minute, "hola", nil); err == nil {
		t.Error("modelo con espacios aceptado")
	}
	if _, err := AgyArgs("", "", time.Minute, strings.Repeat("x", AgyMaxPrompt+1), nil); err == nil {
		t.Error("prompt gigante aceptado")
	}
}

// fakeAgy writes a script that records cwd, env and argv, and behaves as
// asked by the prompt: hang (with a child), flood stdout or answer.
func fakeAgy(t *testing.T) (bin, log string) {
	dir := t.TempDir()
	log = filepath.Join(dir, "log")
	bin = filepath.Join(dir, "agy")
	script := `#!/bin/sh
{ echo "cwd=$(pwd)"; echo "files=$(ls -A | wc -l | tr -d ' ')"; env; } > ` + log + `
for a in "$@"; do last="$a"; done
case "$last" in
  *HANG*) sleep 30 & echo $! > ` + log + `.child; wait ;;
  *FLOOD*) yes AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA ;;
  *) echo '{"status":"SUCCESS","response":"hola"}' ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin, log
}

func TestRunAgySandbox(t *testing.T) {
	bin, log := fakeAgy(t)
	t.Setenv("APP_SECRET_KEY", "s3cr3t-app-key")
	t.Setenv("DATABASE_URL", "postgres://u:p@h/db")
	t.Setenv("AGY_BRIDGE_TOKEN", "bridge-token")
	// A connection under any other name is just as secret.
	t.Setenv("TEST_DATABASE_URL", "postgres://u:p@h/test")
	t.Setenv("REPORTING_DSN", "host=h password=dsn-pass")
	t.Setenv("UPSTREAM", "https://svc:url-pass@internal.example/x")
	out, err := RunAgy(context.Background(), bin, "", "", 10*time.Second, "hola", nil)
	if err != nil || out != "hola" {
		t.Fatalf("out %q err %v", out, err)
	}
	b, _ := os.ReadFile(log)
	s := string(b)
	for _, bad := range []string{"s3cr3t-app-key", "postgres://", "bridge-token", "dsn-pass", "url-pass"} {
		if strings.Contains(s, bad) {
			t.Errorf("agy recibió %q en su entorno", bad)
		}
	}
	wd, _ := os.Getwd()
	if !strings.Contains(s, "files=0") || strings.Contains(s, "cwd="+wd+"\n") {
		t.Errorf("agy no corre en un directorio vacío: %s", s[:min(len(s), 200)])
	}
}

func TestRunAgyLimits(t *testing.T) {
	bin, log := fakeAgy(t)
	start := time.Now()
	if _, err := RunAgy(context.Background(), bin, "", "", time.Second, "HANG", nil); err == nil {
		t.Fatal("sin error al superar el tiempo")
	}
	if time.Since(start) > 10*time.Second {
		t.Errorf("tardó %v", time.Since(start))
	}
	// The child of agy dies with its process group.
	b, err := os.ReadFile(log + ".child")
	if err != nil {
		t.Fatal(err)
	}
	pid := atoi(strings.TrimSpace(string(b)))
	deadline := time.Now().Add(3 * time.Second)
	for syscall.Kill(pid, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if syscall.Kill(pid, 0) == nil {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		t.Errorf("el hijo %d de agy sigue vivo", pid)
	}
	if _, err := RunAgy(context.Background(), bin, "", "", 20*time.Second, "FLOOD", nil); err == nil || !strings.Contains(err.Error(), "límite") {
		t.Errorf("salida sin tope: %v", err)
	}
}
