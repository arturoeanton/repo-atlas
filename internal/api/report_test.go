package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/report/pdf"
)

// get returns status, headers and body of an authenticated GET.
func (c *client) get(path string) (int, http.Header, []byte) {
	c.t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if c.cookie != "" {
		req.Header.Set("Cookie", c.cookie)
	}
	resp, err := c.srv.App().Test(req, fiberTestConfig())
	if err != nil {
		c.t.Fatalf("GET %s: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, b
}

func TestAPIReport(t *testing.T) {
	c := setup(t)
	// Without a session the report is not served.
	if code, _, _ := c.get("/api/workspaces/acme/report.md"); code != 401 {
		t.Fatalf("informe sin sesión: %d, quiero 401", code)
	}
	if code, b := c.do(http.MethodPost, "/api/auth/dev", ""); code != 200 {
		t.Fatalf("dev login: %d %s", code, b)
	}

	code, h, b := c.get("/api/workspaces/acme/report.md")
	md := string(b)
	if dir := os.Getenv("REPORT_OUT_DIR"); dir != "" {
		_ = os.WriteFile(filepath.Join(dir, "acme-test.md"), b, 0o600)
	}
	if code != 200 || !strings.HasPrefix(h.Get("Content-Type"), "text/markdown") {
		t.Fatalf("report.md: %d %s %.300s", code, h.Get("Content-Type"), b)
	}
	if cd := h.Get("Content-Disposition"); !strings.Contains(cd, `attachment; filename="repoatlas-acme-`) || !strings.HasSuffix(cd, `.md"`) {
		t.Fatalf("Content-Disposition: %q", cd)
	}
	// Sections are matched by title, not by number (other sections can be added).
	for _, title := range []string{"Resumen ejecutivo", "Topología", "Catálogo de endpoints", "Flujos y secuencias", "Máquinas de estado",
		"Casos de uso", "Modelo de datos", "Seguridad", "Calidad", "Métricas", "Monorepo", "Apéndice"} {
		if !regexp.MustCompile(`(?m)^## \d+\. ` + regexp.QuoteMeta(title)).MatchString(md) {
			t.Errorf("report.md no tiene la sección %q", title)
		}
	}
	for _, want := range []string{"# Informe de análisis", "```mermaid\nflowchart LR", "```mermaid\nsequenceDiagram", "```mermaid\nerDiagram", "stateDiagram-v2", "Superficie de ataque", "platform-monorepo"} {
		if !strings.Contains(md, want) {
			t.Errorf("report.md no contiene %q", want)
		}
	}
	if strings.Contains(md, "AKIA2DEMOFAKE7Q4X9ZB") {
		t.Fatal("report.md filtra el valor de un secreto")
	}
	if strings.Contains(md, "content-") {
		t.Error("report.md muestra el prefijo content- del commit")
	}

	code, h, b = c.get("/api/workspaces/acme/report.html")
	page := string(b)
	if code != 200 || !strings.HasPrefix(h.Get("Content-Type"), "text/html") {
		t.Fatalf("report.html: %d %s", code, h.Get("Content-Type"))
	}
	if csp := h.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Fatalf("report.html sin CSP: %q", csp)
	}
	for _, want := range []string{"<!DOCTYPE html>", `class="cover"`, `id="resumen"`, `id="seguridad"`, `id="datos"`, "<svg", "@page", "Hallazgos por severidad"} {
		if !strings.Contains(page, want) {
			t.Errorf("report.html no contiene %q", want)
		}
	}
	if strings.Contains(page, "AKIA2DEMOFAKE7Q4X9ZB") || strings.Contains(page, `src="http`) || strings.Contains(page, `href="http`) {
		t.Fatal("report.html filtra un secreto o pide recursos externos")
	}

	// ?sections= keeps only those sections, in the report's order; the cover stays.
	code, _, b = c.get("/api/workspaces/acme/report.md?sections=seguridad,topologia,inventada")
	part := string(b)
	if code != 200 || !strings.Contains(part, "# Informe de análisis") {
		t.Fatalf("report.md?sections: %d %.200s", code, b)
	}
	if !regexp.MustCompile(`(?m)^## 1\. Topología`).MatchString(part) || !regexp.MustCompile(`(?m)^## 2\. Seguridad`).MatchString(part) {
		t.Errorf("report.md?sections no numera Topología y Seguridad como 1 y 2")
	}
	for _, gone := range []string{"Resumen ejecutivo", "Modelo de datos", "Apéndice"} {
		if regexp.MustCompile(`(?m)^## \d+\. ` + regexp.QuoteMeta(gone)).MatchString(part) {
			t.Errorf("report.md?sections incluye %q, que no se pidió", gone)
		}
	}
	code, _, b = c.get("/api/workspaces/acme/report.html?sections=datos")
	if code != 200 || !strings.Contains(string(b), `id="datos"`) || strings.Contains(string(b), `id="seguridad"`) {
		t.Errorf("report.html?sections=datos: %d", code)
	}
	if code, _, _ := c.get("/api/workspaces/acme/report.md?sections=inventada"); code != 400 {
		t.Errorf("informe sin ninguna sección válida: %d, quiero 400", code)
	}

	if code, _, _ := c.get("/api/workspaces/nope/report.md"); code != 404 {
		t.Fatalf("informe de un workspace inexistente: %d", code)
	}

	// PDF: 503 with a clear message without Chrome; a real PDF with it.
	code, h, b = c.get("/api/workspaces/acme/report.pdf")
	if pdf.FindChrome() == "" {
		var e struct{ Error, Message string }
		_ = json.Unmarshal(b, &e)
		if code != 503 || e.Error != "pdf_unavailable" || !strings.Contains(e.Message, "CHROME_PATH") {
			t.Fatalf("report.pdf sin Chrome: %d %s", code, b)
		}
		return
	}
	if code != 200 || h.Get("Content-Type") != "application/pdf" || !bytes.HasPrefix(b, []byte("%PDF")) {
		t.Fatalf("report.pdf: %d %s %.40q", code, h.Get("Content-Type"), b)
	}
	// REPORT_OUT_DIR keeps the files for a visual check.
	if dir := os.Getenv("REPORT_OUT_DIR"); dir != "" {
		_ = os.WriteFile(filepath.Join(dir, "acme-test.pdf"), b, 0o600)
		_ = os.WriteFile(filepath.Join(dir, "acme-test.html"), []byte(page), 0o600)
		_ = os.WriteFile(filepath.Join(dir, "acme-test.md"), []byte(md), 0o600)
	}
}
