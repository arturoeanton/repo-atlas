package detect

import "testing"

func TestSystemCatalogsAreNotTables(t *testing.T) {
	for _, sql := range []string{
		"SELECT COLUMN_NAME FROM information_schema.COLUMNS c WHERE c.TABLE_NAME = ?",
		"SELECT name FROM sqlite_master WHERE type='table'",
		"SELECT p.proname FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace",
		"SELECT o.name FROM sys.objects o",
		"SELECT d::date FROM generate_series(now(), now() + interval '7 days', interval '1 day') d",
	} {
		if r, w := SQLTables(sql); len(r)+len(w) != 0 {
			t.Errorf("%q → lee %v escribe %v; quiero nada", sql, r, w)
		}
	}
	if r, _ := SQLTables("SELECT id FROM projects p JOIN information_schema.TABLES t ON t.TABLE_NAME = p.name"); len(r) != 1 || r[0] != "projects" {
		t.Errorf("tabla de usuario perdida: %v", r)
	}
}
