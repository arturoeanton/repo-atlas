package config

import (
	"strings"
	"testing"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func aliasBomb(levels int) string {
	b := "a: &a [\"lol\",\"lol\",\"lol\",\"lol\",\"lol\",\"lol\",\"lol\",\"lol\",\"lol\"]\n"
	prev := "a"
	for i := 0; i < levels; i++ {
		c := string(rune('b' + i))
		b += c + ": &" + c + " [" + strings.TrimSuffix(strings.Repeat("*"+prev+",", 9), ",") + "]\n"
		prev = c
	}
	return b
}

// Billion laughs in every YAML the config stage parses (Spring
// application.yml, compose, k8s): yaml.v3 refuses excessive aliasing, so
// parsing ends quickly instead of expanding 9^9 nodes; deeply nested JSON is
// bounded by encoding/json's depth limit.
func TestParseYAMLAliasBomb(t *testing.T) {
	bomb := aliasBomb(8)
	src := map[string][]byte{
		"src/main/resources/application.yml": []byte(bomb),
		"docker-compose.yml":                 []byte(bomb + "services: *i\n"),
		"k8s/svc.yaml":                       []byte("apiVersion: v1\nkind: Service\n" + bomb + "spec: *i\n"),
		"appsettings.json":                   []byte(strings.Repeat("[", 200000) + strings.Repeat("]", 200000)),
		"package.json":                       []byte(`{"dependencies":` + strings.Repeat(`{"a":`, 100000) + "1" + strings.Repeat("}", 100000) + "}"),
	}
	inv := model.Inventory{Compose: []string{"docker-compose.yml"}, K8s: []string{"k8s/svc.yaml"}, Manifests: []string{"package.json"}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = Parse("evil", inv, src)
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("config parsing did not finish: alias bomb expanded?")
	}
}
