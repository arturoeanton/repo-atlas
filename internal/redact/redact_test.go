package redact

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

// Planted fake secrets: every test greps outputs for these.
const (
	fakeAWS      = "AKIAQWERTYUIOPASDFGH"
	fakeGitHub   = "ghp_0123456789abcdefghijABCDEFGHIJ012345"
	fakePAT      = "github_pat_11ABCDEFG0123456789_abcdefghijklmnop"
	fakePassword = "hunter2hunter2"
	pemBody      = "MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQC7"
)

// Planted is a source file with one of each kind of secret (exported to
// the tests of other packages through Fixture).
var planted = strings.Join([]string{
	`aws_access_key_id = "` + fakeAWS + `"`,
	`const tok = "` + fakeGitHub + `"`,
	`GITHUB=` + fakePAT,
	`password="` + fakePassword + `"`,
	`db: postgres://app:` + fakePassword + `@db:5432/app`,
	`Authorization: Bearer abcdefghijklmnopqrstuvwxyz012345`,
	`-----BEGIN PRIVATE KEY-----`,
	pemBody,
	`-----END PRIVATE KEY-----`,
	`apiKey := os.Getenv("API_KEY")`,
}, "\n")

func assertClean(t *testing.T, where, out string) {
	t.Helper()
	for _, s := range []string{fakeAWS, fakeGitHub, fakePAT, fakePassword, pemBody, "abcdefghijklmnopqrstuvwxyz012345"} {
		if strings.Contains(out, s) {
			t.Errorf("%s leaks %q:\n%s", where, s, out)
		}
	}
}

func TestBlockHidesPlantedSecrets(t *testing.T) {
	out := Block(planted)
	assertClean(t, "Block", out)
	if !strings.Contains(out, `os.Getenv("API_KEY")`) {
		t.Errorf("env reads must stay readable:\n%s", out)
	}
	if strings.Count(out, "\n") != strings.Count(planted, "\n") {
		t.Errorf("line count changed")
	}
	if got := Text(`password: "hunter22"`); got != `password: "`+Mask+`"` {
		t.Errorf("Text: %s", got)
	}
	// Markup around a value survives (SVG/HTML labels).
	if got := Text(`<text>token=abc123def</text>`); got != `<text>token=`+Mask+`</text>` {
		t.Errorf("markup: %s", got)
	}
}

func TestLinesCountsMasked(t *testing.T) {
	out, n := Lines(strings.Split(planted, "\n"))
	if n < 7 {
		t.Errorf("masked %d lines, want ≥ 7", n)
	}
	assertClean(t, "Lines", strings.Join(out, "\n"))
}

func TestJSONKeepsSyntax(t *testing.T) {
	in, _ := json.Marshal(map[string]any{"answer": "el valor es " + fakeGitHub + " y password=\"" + fakePassword + "\"", "n": 3, "list": []any{fakeAWS, true}})
	out := JSON(in)
	assertClean(t, "JSON", string(out))
	var v map[string]any
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatalf("invalid JSON after redaction: %v\n%s", err, out)
	}
	if string(JSON([]byte(`{"a":1}`))) != `{"a":1}` {
		t.Error("clean JSON must be returned as is")
	}
}

func TestStringsWalksStructs(t *testing.T) {
	type inner struct {
		Snippet string
		Tags    []string
		M       map[string]string
		Any     any
	}
	type outer struct {
		Title string
		In    *inner
		List  []inner
		raw   string
	}
	o := outer{Title: fakeAWS, In: &inner{Snippet: "x " + fakeGitHub, Tags: []string{fakePAT}, M: map[string]string{"k": fakeAWS}, Any: "password=" + fakePassword}, List: []inner{{Snippet: fakeGitHub}}, raw: fakeAWS}
	Strings(&o)
	b, _ := json.Marshal(struct {
		O  outer
		In inner
	}{o, *o.In})
	assertClean(t, "Strings", string(b))
	if o.raw != fakeAWS {
		t.Error("unexported fields are not touched")
	}
}

func TestSlogRedactor(t *testing.T) {
	var buf bytes.Buffer
	log := NewTextLogger(&buf, slog.LevelInfo)
	log.Info("token "+fakeGitHub+" usado", "token", "anything", "authorization", "Basic xyz", "cookie", "ra_session=abc",
		"err", errors.New("git clone https://x-access-token:"+fakePAT+"@github.com/a/b falló"), "detail", "password="+fakePassword,
		slog.Group("g", slog.String("api_key", "k"), slog.String("v", fakeAWS)))
	out := buf.String()
	assertClean(t, "slog", out)
	for _, s := range []string{"anything", "Basic xyz", "ra_session=abc"} {
		if strings.Contains(out, s) {
			t.Errorf("sensitive key value logged: %s\n%s", s, out)
		}
	}
	if !strings.Contains(out, "usado") {
		t.Errorf("message lost: %s", out)
	}
}

func TestToken(t *testing.T) {
	if got := Token("fatal: auth failed for tok123456", "tok123456"); strings.Contains(got, "tok123456") {
		t.Error(got)
	}
	if Token("abc", "") != "abc" {
		t.Error("empty token must be a no-op")
	}
}

func TestTextKeepsNonLiterals(t *testing.T) {
	for _, s := range []string{`token: string;`, `password?: string`, `password = req.body.password`, `secret: config.jwt.secret`, `api_key: process.env.API_KEY`, `token = getToken()`, `PASSWORD=${DB_PASSWORD}`} {
		if got := Text(s); got != s {
			t.Errorf("%q → %q", s, got)
		}
	}
}
