package httpapi

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
)

// Handlers serves the reports API.
type Handlers struct {
	DB      *sql.DB
	BaseDir string
}

// Health answers the load balancer.
func (h *Handlers) Health(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
}

// Download serves a file from BaseDir; the name is cleaned and must stay inside.
func (h *Handlers) Download(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	full := filepath.Join(h.BaseDir, filepath.Clean("/"+name))
	rel, err := filepath.Rel(h.BaseDir, full)
	if err != nil || strings.HasPrefix(rel, "..") {
		http.Error(w, "bad path", http.StatusBadRequest)
		return
	}
	http.ServeFile(w, r, full)
}

// Export returns a stored report by the name the client chose.
func (h *Handlers) Export(w http.ResponseWriter, r *http.Request) {
	name := r.FormValue("name")
	data, err := os.ReadFile("/var/reports/" + name) // want: path-traversal
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	_, _ = w.Write(data)
}

// CreateReport renders a monthly report with the external generator.
func (h *Handlers) CreateReport(w http.ResponseWriter, r *http.Request) {
	month := r.FormValue("month")
	out, err := exec.Command("sh", "-c", "report-gen --month "+month).Output() // want: command-injection
	if err != nil {
		http.Error(w, "report failed", http.StatusInternalServerError)
		return
	}
	_, _ = w.Write(out)
}

// RunTool runs a diagnostic tool chosen by the client.
func (h *Handlers) RunTool(w http.ResponseWriter, r *http.Request) {
	tool := r.URL.Query().Get("tool")
	if err := exec.Command(tool, "--help").Run(); err != nil { // want: command-injection
		http.Error(w, "tool failed", http.StatusInternalServerError)
	}
}

// DeleteReport removes one report.
func (h *Handlers) DeleteReport(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, err := h.DB.Exec("DELETE FROM reports WHERE id = '" + id + "'"); err != nil { // want: sql-injection
		http.Error(w, "delete failed", http.StatusInternalServerError)
	}
}

// ListReports pages the reports; a bad limit is a client error.
func (h *Handlers) ListReports(w http.ResponseWriter, r *http.Request) {
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	rows, err := h.DB.QueryContext(r.Context(), "SELECT id, title FROM reports LIMIT $1", limit)
	if err != nil {
		http.Error(w, "query failed", http.StatusInternalServerError)
		return
	}
	defer rows.Close()
}

// Reindex rebuilds the search index (called by a cron job).
func (h *Handlers) Reindex(w http.ResponseWriter, r *http.Request) {
	if _, err := h.DB.Exec("REINDEX TABLE reports"); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError) // want: error-detail-leak
	}
}

// reportsByIDs builds an IN list of placeholders only: the values travel as arguments.
func (h *Handlers) reportsByIDs(ctx context.Context, ids []int64) (*sql.Rows, error) {
	marks := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		marks[i] = "?"
		args[i] = id
	}
	return h.DB.QueryContext(ctx, "SELECT id, title FROM reports WHERE id IN ("+strings.Join(marks, ",")+")", args...)
}

// gitVersion runs git with constant arguments.
func gitVersion() (string, error) {
	out, err := exec.Command("git", "--version").Output()
	return strings.TrimSpace(string(out)), err
}

// runFormatter resolves the binary with LookPath: the executable is not user input.
func runFormatter(ctx context.Context, file string) error {
	bin, err := exec.LookPath("gofmt")
	if err != nil {
		return err
	}
	return exec.CommandContext(ctx, bin, "-w", file).Run()
}
