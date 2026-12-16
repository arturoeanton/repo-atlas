package jobs

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/arturoeanton/repo-atlas/internal/github"
)

// Network failures are retried; deterministic ones (invalid URL, missing
// repo, size limits, timeout) are not.
func TestRetryClassification(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{fmt.Errorf("acme/x: git clone falló: fatal: unable to access 'https://github.com/acme/x/': Could not resolve host: github.com"), true},
		{fmt.Errorf("acme/x: git fetch falló: error: RPC failed; curl 56 GnuTLS recv error; fatal: early EOF"), true},
		{fmt.Errorf("acme/x: The requested URL returned error: 503"), true},
		{fmt.Errorf("acme/x: git clone falló: remote: Repository not found."), false},
		{fmt.Errorf("acme/x: %w", github.ErrTooLarge), false},
		{fmt.Errorf("URL de clonado inválida"), false},
	} {
		if got := transientClone(c.err); got != c.want {
			t.Errorf("transientClone(%q) = %v, quiero %v", c.err, got, c.want)
		}
	}
	if !transientDB(&pgconn.PgError{Code: "08006"}) || !transientDB(&pgconn.PgError{Code: "40P01"}) {
		t.Error("conexión caída y deadlock son transitorios")
	}
	if transientDB(&pgconn.PgError{Code: "23505"}) || transientDB(&pgconn.PgError{Code: "54000"}) {
		t.Error("una restricción o un dato demasiado grande no se reintentan")
	}
	if !Retryable(&analysisError{msg: "x", retry: true}) || Retryable(&analysisError{msg: "x"}) || Retryable(errors.New("x")) {
		t.Error("Retryable")
	}
	var te transientError
	if !errors.As(fmt.Errorf("w: %w", transient(context.Canceled)), &te) {
		t.Error("transient debe sobrevivir al wrapping")
	}
	if humanDur(MaxAnalysisTime) != "2 h" || humanDur(90*60e9) != "90 min" {
		t.Errorf("humanDur: %s", humanDur(MaxAnalysisTime))
	}
	if (AnalyzeArgs{}).InsertOpts().MaxAttempts < 2 || !(AnalyzeArgs{}).InsertOpts().UniqueOpts.ByArgs {
		t.Error("el job debe reintentarse y ser único por análisis")
	}
}
