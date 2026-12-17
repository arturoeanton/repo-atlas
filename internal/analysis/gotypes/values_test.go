package gotypes

import (
	"reflect"
	"testing"
)

// The base URL of a client comes from the environment, through the config
// struct, a constructor parameter and a field.
func TestValuesThroughConfigAndParams(t *testing.T) {
	g := Build(map[string][]byte{
		"internal/config/config.go": []byte(`package config

import "os"

type Config struct {
	OllamaBaseURL string
	Relay         string
}

func getEnv(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func Load() (*Config, error) {
	return &Config{
		OllamaBaseURL: getEnv("OLLAMA_BASE_URL", "https://ollama.com"),
		Relay:         os.Getenv("RELAY_URL"),
	}, nil
}
`),
		"internal/ollama/ollama.go": []byte(`package ollama

import "fmt"

type Provider struct{ baseURL string }

func New(apiKey, baseURL string) *Provider {
	return &Provider{baseURL: baseURL}
}

func (p *Provider) Chat() {
	endpoint := fmt.Sprintf("%s/api/chat", p.baseURL)
	_ = endpoint
}
`),
		"cmd/server/main.go": []byte(`package main

import (
	"example.com/app/internal/config"
	"example.com/app/internal/ollama"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	_ = ollama.New("k", cfg.OllamaBaseURL)
	relay(cfg.Relay)
}

func relay(u string) {
	target := u + "/admin/logo"
	_ = target
}
`),
		"go.mod": []byte("module example.com/app\n"),
	})
	got := g.Values("internal/ollama/ollama.go", "Chat", "Provider", "endpoint")
	want := []Value{{Lit: "https://ollama.com", Env: "OLLAMA_BASE_URL", Suffix: "/api/chat"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("endpoint: %+v", got)
	}
	got = g.Values("cmd/server/main.go", "relay", "", "target")
	want = []Value{{Env: "RELAY_URL", Suffix: "/admin/logo"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("target: %+v", got)
	}
	if s := g.Strings("internal/ollama/ollama.go", "Chat", "Provider", "endpoint"); len(s) != 0 {
		t.Errorf("Strings must not report environment values: %v", s)
	}
}

// One name for an interface and a struct of two packages: a value field of
// the interface's package dispatches; a pointer or the struct's package is
// the struct itself.
func TestSameNameInterfaceAndStruct(t *testing.T) {
	g := Build(map[string][]byte{
		"ports/ports.go":  []byte("package ports\n\ntype Auth interface{ Login() string }\n"),
		"svc/auth.go":     []byte("package svc\n\ntype Auth struct{}\n\nfunc (a *Auth) Login() string { return \"\" }\n"),
		"other/impl.go":   []byte("package other\n\ntype Impl struct{}\n\nfunc (i *Impl) Login() string { return \"\" }\n"),
		"web/handlers.go": []byte("package web\n\nimport (\n\t\"x/ports\"\n\t\"x/svc\"\n)\n\ntype H struct {\n\tp *svc.Auth\n\tv svc.Auth\n\ti ports.Auth\n}\n\nfunc (h *H) Run() {\n\th.p.Login()\n\th.v.Login()\n\th.i.Login()\n}\n"),
	})
	for callee, want := range map[string]string{"h.p.Login": "Auth/", "h.v.Login": "Auth/", "h.i.Login": "Impl/Auth"} {
		rs := g.Resolve("web/handlers.go", "Run", "H", callee)
		got := ""
		for _, r := range rs {
			got += r.Type + "/" + r.Iface
		}
		if got != want {
			t.Errorf("%s: %q, want %q", callee, got, want)
		}
	}
}
