// Package app wires configuration, the analysis job and workspace loading
// shared by cmd/api and cmd/worker.
package app

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/ai"
)

// Config is read from the environment.
type Config struct {
	Env         string
	Addr        string
	DatabaseURL string
	SecretKey   string
	// PreviousSecretKeys (APP_SECRET_KEY_PREVIOUS, comma separated) only
	// open tokens sealed before a key rotation (`api rotate-key`).
	PreviousSecretKeys []string
	// AdminLogins may change server-wide settings (AI) from the UI. In
	// development everyone can.
	AdminLogins    []string
	WebURL         string
	APIURL         string
	GitHubClientID string
	GitHubSecret   string
	GitHubToken    string // dev mode: log in with this token
	DevLogin       bool   // allow the demo user without GitHub
	DemoReposDir   string
	CloneDepth     int
	RepoTimeout    time.Duration
	// GitHubTime and PeopleTime bound the two stages that grow with the
	// number of repos: reading the GitHub API and git blame.
	GitHubTime        time.Duration
	PeopleTime        time.Duration
	MaxRepoMB         int
	MaxCloneMB        int // disk cap of one clone (.git + checkout)
	MaxFiles          int // file-count cap of one checkout
	TmpDir            string
	BuildIndexers     bool
	MaxPRs            int
	DeployWorkflowRe  string
	IncidentLabel     string
	WorkerConcurrency int
	// KeepResults is how many analyses per workspace are kept (older results
	// and the stored sources of commits nobody references are pruned).
	KeepResults int
	// AIBackground bounds the background AI generations (theory, summaries,
	// data model) running at once in the API process.
	AIBackground int
	AI           ai.Config
}

func env(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return n
	}
	return def
}

func envBool(k string, def bool) bool {
	switch strings.ToLower(os.Getenv(k)) {
	case "1", "true", "yes", "si", "sí":
		return true
	case "0", "false", "no":
		return false
	}
	return def
}

func envDur(k string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(os.Getenv(k)); err == nil {
		return d
	}
	return def
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// devSecret is only used when APP_ENV=development and no key is set.
const devSecret = "repoatlas-dev-secret-do-not-use-in-production"

// Load reads the configuration.
func Load() Config {
	c := Config{
		Env:                env("APP_ENV", "development"),
		Addr:               env("API_ADDR", ":8080"),
		DatabaseURL:        env("DATABASE_URL", "postgres://repoatlas:repoatlas@localhost:5432/repoatlas?sslmode=disable"),
		SecretKey:          os.Getenv("APP_SECRET_KEY"),
		PreviousSecretKeys: splitList(os.Getenv("APP_SECRET_KEY_PREVIOUS")),
		WebURL:             strings.TrimRight(env("WEB_URL", "http://localhost:5173"), "/"),
		APIURL:             strings.TrimRight(env("API_URL", "http://localhost:8080"), "/"),
		GitHubClientID:     os.Getenv("GITHUB_CLIENT_ID"),
		GitHubSecret:       os.Getenv("GITHUB_CLIENT_SECRET"),
		GitHubToken:        os.Getenv("GITHUB_TOKEN"),
		DemoReposDir:       env("DEMO_REPOS_DIR", "testdata/repos"),
		CloneDepth:         envInt("ANALYSIS_CLONE_DEPTH", 500),
		RepoTimeout:        envDur("ANALYSIS_REPO_TIMEOUT", 10*time.Minute),
		GitHubTime:         envDur("ANALYSIS_GITHUB_TIME", 6*time.Minute),
		PeopleTime:         envDur("ANALYSIS_PEOPLE_TIME", 8*time.Minute),
		MaxRepoMB:          envInt("ANALYSIS_MAX_REPO_MB", 500),
		MaxCloneMB:         envInt("ANALYSIS_MAX_CLONE_MB", 1024),
		MaxFiles:           envInt("ANALYSIS_MAX_FILES", 200000),
		TmpDir:             env("ANALYSIS_TMP_DIR", os.TempDir()),
		BuildIndexers:      envBool("ANALYSIS_ENABLE_BUILD_INDEXERS", false),
		MaxPRs:             envInt("METRICS_MAX_PRS", 50),
		DeployWorkflowRe:   env("METRICS_DEPLOY_WORKFLOW_REGEX", `(?i)deploy|release`),
		IncidentLabel:      env("METRICS_INCIDENT_LABEL", "incident"),
		WorkerConcurrency:  envInt("WORKER_CONCURRENCY", 2),
		KeepResults:        envInt("ANALYSIS_KEEP_RESULTS", 5),
		AIBackground:       envInt("AI_BACKGROUND_CONCURRENCY", 1),
		AI: ai.Config{
			Provider:       env("AI_PROVIDER", "auto"),
			AgyBin:         env("AGY_BIN", "agy"),
			AgyModel:       os.Getenv("AGY_MODEL"),
			AgyBridgeURL:   os.Getenv("AGY_BRIDGE_URL"),
			AgyTimeout:     envDur("AGY_TIMEOUT", 3*time.Minute),
			AgyEffort:      env("AGY_EFFORT", "low"),
			LMStudioURL:    env("LMSTUDIO_URL", "http://localhost:1234"),
			LMStudioModel:  os.Getenv("LMSTUDIO_MODEL"),
			AnthropicKey:   os.Getenv("ANTHROPIC_API_KEY"),
			AnthropicModel: env("ANTHROPIC_MODEL", "claude-sonnet-5-5"),
			OllamaURL:      os.Getenv("OLLAMA_URL"),
			OllamaModel:    os.Getenv("OLLAMA_MODEL"),
			OllamaKey:      os.Getenv("OLLAMA_API_KEY"),
			OpenAIURL:      os.Getenv("OPENAI_BASE_URL"),
			OpenAIModel:    os.Getenv("OPENAI_MODEL"),
			OpenAIKey:      os.Getenv("OPENAI_API_KEY"),
			CodexBin:       env("CODEX_BIN", "codex"),
			CodexModel:     os.Getenv("CODEX_MODEL"),
			CodexTimeout:   envDur("CODEX_TIMEOUT", 3*time.Minute),
		},
	}
	for _, l := range strings.Split(os.Getenv("ADMIN_LOGINS"), ",") {
		if l = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "@"))); l != "" {
			c.AdminLogins = append(c.AdminLogins, l)
		}
	}
	c.DevLogin = envBool("DEV_LOGIN", c.IsDev())
	if c.DevLogin && !c.IsDev() {
		slog.Warn("DEV_LOGIN=true fuera de desarrollo: cualquiera puede entrar como el usuario demo")
	}
	if c.SecretKey == "" && c.IsDev() {
		slog.Warn("APP_SECRET_KEY no está definida: se usa una clave de desarrollo")
		c.SecretKey = devSecret
	}
	if abs, err := filepath.Abs(c.DemoReposDir); err == nil {
		c.DemoReposDir = abs
	}
	return c
}

// IsDev reports whether APP_ENV is a development environment.
func (c Config) IsDev() bool { return c.Env == "development" || c.Env == "dev" }

// minSecretLen is the shortest APP_SECRET_KEY accepted outside development
// (a passphrase is hashed with SHA-256; 32 hex/base64 bytes are used as is).
const minSecretLen = 32

// knownWeakSecrets are defaults shipped in this repo; they must never protect
// real tokens.
var knownWeakSecrets = map[string]bool{devSecret: true, "repoatlas-dev-secret-change-me": true}

// Validate fails fast on unsafe production settings: a missing, short or
// default APP_SECRET_KEY, or the demo/dev login enabled outside development.
func (c Config) Validate() error {
	if c.IsDev() {
		return nil
	}
	switch {
	case c.SecretKey == "":
		return errors.New("APP_SECRET_KEY es obligatoria fuera de desarrollo (openssl rand -hex 32)")
	case len(c.SecretKey) < minSecretLen:
		return fmt.Errorf("APP_SECRET_KEY es demasiado corta: mínimo %d caracteres (openssl rand -hex 32)", minSecretLen)
	case knownWeakSecrets[c.SecretKey]:
		return errors.New("APP_SECRET_KEY usa el valor de ejemplo: genera una con openssl rand -hex 32")
	case c.DevLogin:
		// The dev login signs in as the owner of GITHUB_TOKEN: on a reachable
		// server anyone would get that account's repositories.
		return errors.New("DEV_LOGIN=true no se permite fuera de desarrollo: cualquiera entraría con el GITHUB_TOKEN del servidor; usa GitHub OAuth")
	case !secureOrLocal(c.WebURL):
		// Without https the session cookie travels in clear (no Secure flag).
		return fmt.Errorf("WEB_URL debe ser https fuera de desarrollo (es %q): la cookie de sesión viajaría sin cifrar", c.WebURL)
	}
	return nil
}

// secureOrLocal accepts https URLs, and http only on the local machine.
func secureOrLocal(u string) bool {
	if strings.HasPrefix(u, "https://") {
		return true
	}
	rest, ok := strings.CutPrefix(u, "http://")
	if !ok {
		return false
	}
	host := rest
	if i := strings.IndexAny(host, "/"); i >= 0 {
		host = host[:i]
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return host == "localhost" || host == "127.0.0.1" || host == "[::1]" || host == "::1"
}

// IsAdmin reports whether login may change server-wide settings.
func (c Config) IsAdmin(login string) bool {
	if c.IsDev() {
		return true
	}
	for _, a := range c.AdminLogins {
		if strings.EqualFold(a, login) {
			return true
		}
	}
	return false
}
