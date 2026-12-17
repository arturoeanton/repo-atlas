package coverage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseFormats(t *testing.T) {
	cases := map[string]struct {
		name, body string
		want       float64
	}{
		"lcov":             {"lcov.info", "SF:a.js\nLF:10\nLH:8\nend_of_record\nSF:b.js\nLF:10\nLH:2\nend_of_record\n", 50},
		"cobertura":        {"coverage.xml", `<?xml version="1.0"?><coverage line-rate="0.8312" branch-rate="0.5"></coverage>`, 83.1},
		"jacoco":           {"jacoco.xml", `<report name="x"><package><counter type="LINE" missed="90" covered="10"/></package><counter type="LINE" missed="25" covered="75"/></report>`, 75},
		"go profile":       {"coverage.out", "mode: set\na.go:1.1,2.2 3 1\na.go:3.1,4.2 1 0\na.go:1.1,2.2 3 0\n", 75},
		"istanbul summary": {"coverage-summary.json", `{"total":{"lines":{"total":200,"covered":150,"pct":75.25}}}`, 75.3},
		"line_rate":        {"x.json", `{"line_rate":0.9}`, 90},
		"covered/total":    {"x.json", `{"lines":{"covered":1,"total":4}}`, 25},
	}
	for name, c := range cases {
		got := Parse(c.name, []byte(c.body))
		if got == nil || *got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	for name, body := range map[string]string{
		"not a report": "hello", "empty json": "{}", "out of range": `{"line_rate":83}`, "html": "<html></html>",
		"junit": `<testsuite tests="3" failures="1"></testsuite>`, "go without blocks": "mode: set\n",
	} {
		if got := Parse("x", []byte(body)); got != nil {
			t.Errorf("%s: %v, want nil", name, *got)
		}
	}
}

func TestFindNearestReport(t *testing.T) {
	dir := t.TempDir()
	write := func(p, s string) {
		t.Helper()
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if v, p := Find(dir); v != nil || p != "" {
		t.Fatalf("empty repo: %v %s", v, p)
	}
	write("node_modules/pkg/coverage/lcov.info", "LF:10\nLH:10\n")
	write("services/api/coverage/lcov.info", "LF:10\nLH:1\n")
	write("coverage/lcov.info", "LF:10\nLH:7\n")
	write("coverage.xml", "not a report")
	v, p := Find(dir)
	if v == nil || *v != 70 || p != "coverage/lcov.info" {
		t.Fatalf("got %v %q", v, p)
	}
	// A link is not followed out of the repo.
	out := filepath.Join(t.TempDir(), "lcov.info")
	if err := os.WriteFile(out, []byte("LF:10\nLH:10\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if os.Symlink(out, filepath.Join(dir, "coverage.info")) == nil {
		if v, p := Find(dir); p == "coverage.info" || v == nil || *v != 70 {
			t.Errorf("followed a link: %v %q", v, p)
		}
	}
}
