package api

import (
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
)

func TestSafeNext(t *testing.T) {
	ok := []string{"/repos", "/w/acme/topology", "/w/acme/flows?id=a:b"}
	bad := []string{"", "repos", "//evil.com", "/\\evil.com", "/\t/evil.com", "/\n/evil.com", "/%2F/evil.com", "/%2f%2fevil.com", "/%5Cevil.com",
		"javascript:alert(1)", "https://evil.com", "/" + strings.Repeat("a", 600), "/a\x00b"}
	for _, v := range ok {
		if safeNext(v) != v {
			t.Errorf("safeNext(%q) rechazado", v)
		}
	}
	for _, v := range bad {
		if safeNext(v) != "" {
			t.Errorf("safeNext(%q) aceptado", v)
		}
	}
}

func TestValidRepoPathAndSlug(t *testing.T) {
	for _, p := range []string{"cmd/main.go", "a/b/.github/x.yml", "src/My File.ts"} {
		if !validRepoPath(p) {
			t.Errorf("ruta válida rechazada: %q", p)
		}
	}
	for _, p := range []string{"", "/etc/passwd", "../x", "a/../../b", "a/./b", `a\b`, "a\x00b", "a\nb", strings.Repeat("a", 1025)} {
		if validRepoPath(p) {
			t.Errorf("ruta inválida aceptada: %q", p)
		}
	}
	for _, s := range []string{"acme", "my-org-2"} {
		if !validSlug(s) {
			t.Errorf("slug válido rechazado: %q", s)
		}
	}
	for _, s := range []string{"", "ACME", "../x", "a b", "a'b", strings.Repeat("a", 101)} {
		if validSlug(s) {
			t.Errorf("slug inválido aceptado: %q", s)
		}
	}
}

func TestLimiterTokenBucket(t *testing.T) {
	now := time.Unix(1000, 0)
	l := newLimiter()
	l.now = func() time.Time { return now }
	r := rateRules["analysis"]
	for i := 0; i < int(r.Burst); i++ {
		if ok, _ := l.allow("analysis", "u:1"); !ok {
			t.Fatalf("petición %d rechazada dentro de la ráfaga", i)
		}
	}
	ok, wait := l.allow("analysis", "u:1")
	if ok || wait <= 0 || wait > r.Every {
		t.Fatalf("ráfaga agotada: ok=%v wait=%v", ok, wait)
	}
	if ok, _ := l.allow("analysis", "u:2"); !ok {
		t.Fatal("el límite de un usuario afecta a otro")
	}
	now = now.Add(r.Every)
	if ok, _ := l.allow("analysis", "u:1"); !ok {
		t.Fatal("el bucket no se recarga")
	}
	if ok, _ := l.allow("unknown", "u:1"); !ok {
		t.Fatal("regla desconocida bloquea")
	}
}

func TestLimiterStreams(t *testing.T) {
	l := newLimiter()
	for i := 0; i < maxStreamsPerUser; i++ {
		if !l.openStream(7) {
			t.Fatal("stream rechazado bajo el límite")
		}
	}
	if l.openStream(7) {
		t.Fatal("stream aceptado sobre el límite")
	}
	if !l.openStream(8) {
		t.Fatal("el límite de un usuario afecta a otro")
	}
	l.closeStream(7)
	if !l.openStream(7) {
		t.Fatal("cerrar un stream no libera el cupo")
	}
}

// Internal errors (SQL, paths, tokens) are logged, never returned.
func TestErrorHandlerHidesInternals(t *testing.T) {
	a := fiber.New(fiber.Config{ErrorHandler: errorHandler})
	a.Get("/x", func(fiber.Ctx) error {
		return errors.New(`ERROR: relation "users" at /srv/app/x.go token=ghp_secret`)
	})
	a.Get("/y", func(fiber.Ctx) error {
		return fiber.NewError(fiber.StatusBadGateway, "dial tcp 10.0.0.5:5432: refused")
	})
	for _, p := range []string{"/x", "/y"} {
		resp, err := a.Test(httptest.NewRequest("GET", p, nil))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode < 500 || strings.Contains(string(b), "ghp_") || strings.Contains(string(b), "/srv") || strings.Contains(string(b), "10.0.0.5") {
			t.Fatalf("%s: %d %s", p, resp.StatusCode, b)
		}
	}
}

func TestTruncRunes(t *testing.T) {
	if got := truncRunes("ñañaña", 3); got != "ñañ" {
		t.Fatalf("truncRunes: %q", got)
	}
}
