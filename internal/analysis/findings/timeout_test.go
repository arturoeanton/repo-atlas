package findings

import (
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func TestTimeoutFromCode(t *testing.T) {
	src := map[string][]byte{
		"mp/client.go": []byte("package mp\nfunc New() *Client { return &Client{httpClient: &http.Client{Timeout: 15 * time.Second}} }\n"),
		"svc/ia.go":    []byte("package svc\nfunc Ask() { client := &http.Client{}\n client.Do(req) }\n"),
	}
	cases := []struct {
		callee, name, body string
		want               timeoutVerdict
	}{
		{"c.httpClient.Do", "Do", "", timeoutSet},                     // built with Timeout in another file
		{"client.Do", "Do", string(src["svc/ia.go"]), timeoutMissing}, // &http.Client{} in the function
		{"http.Get", "Get", "", timeoutMissing},
		{"http.DefaultClient.Do", "Do", "", timeoutMissing},
		{"s.deps.HTTP.Do", "Do", "", timeoutUnknown}, // built where we cannot see: not reported
	}
	for _, c := range cases {
		got := goTimeout(model.Call{Path: "x.go", Callee: c.callee, Name: c.name}, c.body, src)
		if got != c.want {
			t.Errorf("%s: got %d want %d", c.callee, got, c.want)
		}
	}
	if timeoutOf(model.Call{Path: "Api/C.cs", Callee: "_http.GetAsync", Name: "GetAsync"}, "", src) != timeoutSet {
		t.Error("HttpClient has a 100 s default")
	}
}

func TestBrowserScript(t *testing.T) {
	if !isBrowserScript("static/js/api.js", []byte("function post(u){ fetch(u) }"), nil) {
		t.Error("a script with no package.json above it runs in the browser")
	}
	if isBrowserScript("server/api.js", []byte("const x = require('axios'); fetch(u)"), []string{"server"}) {
		t.Error("Node code is not browser code")
	}
}
