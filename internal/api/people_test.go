package api_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// «Personas» on the demo: the scripted history gives fictional people,
// areas with experts and the line endpoint resolves who brought a line.
// No email ever reaches the response.
func TestAPIPeople(t *testing.T) {
	c := setup(t)
	if code, b := c.do(http.MethodPost, "/api/auth/dev", ""); code != 200 {
		t.Fatalf("dev login: %d %s", code, b)
	}
	code, raw := c.do(http.MethodGet, "/api/workspaces/acme/people", "")
	if code != 200 {
		t.Fatalf("people: %d %s", code, raw)
	}
	for _, leak := range []string{"noreply", "@users.", "\"blame\""} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("people response leaks %q", leak)
		}
	}
	var out struct {
		Analyzed  bool `json:"analyzed"`
		Fictional bool `json:"fictional"`
		Window    struct {
			Commits int `json:"commits"`
		} `json:"window"`
		Repos []struct {
			Repo         string `json:"repo"`
			Available    bool   `json:"available"`
			Contributors []struct {
				ID, Name, Login string
			} `json:"contributors"`
			Areas []struct {
				Path    string `json:"path"`
				Experts []struct {
					ID string `json:"id"`
				} `json:"experts"`
			} `json:"areas"`
			Files []struct {
				Path   string `json:"path"`
				Blamed bool   `json:"blamed"`
			} `json:"files"`
			Notes []struct {
				Kind, Path string
			} `json:"notes"`
			Weekly []struct {
				Commits int `json:"commits"`
			} `json:"activity_weekly"`
		} `json:"repos"`
	}
	c.json("/api/workspaces/acme/people", &out)
	if !out.Analyzed || !out.Fictional || out.Window.Commits == 0 || len(out.Repos) < 7 {
		t.Fatalf("people: analyzed=%v fictional=%v commits=%d repos=%d", out.Analyzed, out.Fictional, out.Window.Commits, len(out.Repos))
	}
	var blamedRepo, blamedPath string
	notes := 0
	for _, r := range out.Repos {
		if !r.Available || len(r.Contributors) == 0 || len(r.Weekly) != 52 {
			t.Fatalf("%s: available=%v contributors=%d weeks=%d", r.Repo, r.Available, len(r.Contributors), len(r.Weekly))
		}
		for _, f := range r.Files {
			if f.Blamed && blamedPath == "" {
				blamedRepo, blamedPath = r.Repo, f.Path
			}
		}
		notes += len(r.Notes)
	}
	if blamedPath == "" || notes == 0 {
		t.Fatalf("no blamed files (%q) or notes (%d)", blamedPath, notes)
	}
	q := url.Values{"repo": {blamedRepo}, "path": {blamedPath}, "line": {"1"}}
	var line struct {
		Blamed bool `json:"blamed"`
		Commit *struct {
			SHA, Subject string
			Person       *struct{ Name string } `json:"person"`
		} `json:"commit"`
		Experts []struct{ Name string } `json:"experts"`
	}
	c.json("/api/workspaces/acme/people/line?"+q.Encode(), &line)
	if !line.Blamed || line.Commit == nil || line.Commit.Person == nil || line.Commit.Person.Name == "" || len(line.Experts) == 0 {
		t.Fatalf("line: %+v", line)
	}
	// A repo outside the workspace (or not visible) is not served.
	if code, _ := c.do(http.MethodGet, "/api/workspaces/acme/people/file?repo=nope&path=a.go", ""); code != 404 {
		t.Fatalf("unknown repo: %d", code)
	}
	if code, _ := c.do(http.MethodGet, "/api/workspaces/acme/people/line?"+url.Values{"repo": {blamedRepo}, "path": {blamedPath}, "line": {"x"}}.Encode(), ""); code != 400 {
		t.Fatalf("bad line: %d", code)
	}
}
