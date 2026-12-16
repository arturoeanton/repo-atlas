package pdf

import (
	"bytes"
	"context"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/report"
)

// pageCount counts page objects (Chrome writes them uncompressed).
func pageCount(pdf []byte) int {
	return len(regexp.MustCompile(`/Type\s*/Page[^s]`).FindAll(pdf, -1))
}

func TestRenderPDF(t *testing.T) {
	path := FindChrome()
	if path == "" {
		t.Skip("sin Chrome/Chromium (definí CHROME_PATH)")
	}
	rep := report.Build(context.Background(), report.Input{Workspace: "demo", Name: "Demo", GeneratedAt: time.Now(), Version: "test"})
	page := report.HTML(rep)
	// An external resource must never be fetched: the CSP, the Fetch
	// interception and the host resolver rules all block it.
	page = strings.Replace(page, "</main>", `<img src="https://example.invalid/pixel.png" alt=""></main>`, 1)
	r := New(path)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	buf, err := r.Render(ctx, page, Options{Header: "RepoAtlas · Demo"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(buf, []byte("%PDF")) {
		t.Fatalf("no es un PDF: %.20q", buf)
	}
	if n := pageCount(buf); n < 2 {
		t.Fatalf("páginas: %d, quiero > 1", n)
	}
	if out := os.Getenv("REPORT_PDF_OUT"); out != "" {
		_ = os.WriteFile(out, buf, 0o600)
	}
}

func TestRenderTooLarge(t *testing.T) {
	r := New("/nonexistent/chrome")
	if _, err := r.Render(context.Background(), strings.Repeat("x", MaxHTMLSize+1), Options{}); err != ErrTooLarge {
		t.Fatalf("err = %v, quiero ErrTooLarge", err)
	}
}

func TestUnavailable(t *testing.T) {
	var r *Renderer
	if _, err := r.Render(context.Background(), "<p>x</p>", Options{}); err != ErrUnavailable {
		t.Fatalf("err = %v", err)
	}
	t.Setenv("CHROME_PATH", "/nonexistent/chrome")
	if p := FindChrome(); p != "" {
		t.Fatalf("CHROME_PATH inexistente debería dar vacío, dio %q", p)
	}
}
