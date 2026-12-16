package inventory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A bundled/minified asset is an expected exclusion: it is noted but does not
// mark the analysis as partial (real case: a Flask app shipping minified JS
// libraries showed "Análisis parcial: Inventario").
func TestMinifiedFilesAreNotesNotSkips(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "app.py"), []byte("print('hola')\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(dir, "static"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "static", "lib.js"), []byte("var a=1;"+strings.Repeat("a=a+1;", 5000)+"\n"), 0o644)
	res, err := Run(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skipped) != 0 {
		t.Fatalf("Skipped = %v, quiero vacío", res.Skipped)
	}
	if len(res.Notes) != 1 {
		t.Fatalf("Notes = %v, quiero 1 nota", res.Notes)
	}
}
