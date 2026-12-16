package sqlexplain

import (
	"strings"
	"testing"
)

func TestExplain(t *testing.T) {
	cases := []struct {
		sql  string
		o    Options
		want []string
		warn []string
		cx   bool
	}{
		{sql: `UPDATE tenants t SET status = 'CHURNED' FROM subscriptions s WHERE s.tenant_id = t.id AND t.status = 'ACTIVE' AND s.status = 'TRIAL' AND s.trial_ends_at < $1`,
			want: []string{"Cambia en tenants status a «CHURNED»", "status es «ACTIVE»", "subscriptions.status es «TRIAL»", "subscriptions.trial_ends_at < el parámetro $1", "cruzando con subscriptions", "parámetros: $1"}},
		{sql: `SELECT id, starts_at, patient_name FROM appointments WHERE tenant_id = $1 AND day = $2 ORDER BY starts_at LIMIT 50`,
			o:    Options{TenantColumn: map[string]string{"appointments": "tenant_id"}},
			want: []string{"Lee id, starts_at y patient_name de appointments cuando tenant_id es el parámetro $1 y day es el parámetro $2", "ordena por starts_at", "máximo 50 filas"}},
		{sql: `SELECT COUNT(*) FILTER (WHERE created_at >= now() - interval '24 hours'), COUNT(*) FILTER (WHERE created_at >= now() - interval '30 days') FROM appointments`,
			want: []string{"Calcula 2 totales (COUNT, SUM…) sobre appointments, 2 de ellos con su propio filtro (FILTER)"}, cx: true},
		{sql: `SELECT a.id, a.tenant_id FROM appointments a WHERE a.id = $1`, o: Options{TenantColumn: map[string]string{"appointments": "tenant_id"}}, warn: []string{"no-tenant"}},
		{sql: `DELETE FROM sessions`, want: []string{"Borra filas de sessions"}, warn: []string{"no-where"}},
		{sql: `SELECT * FROM appointments WHERE day = $1`, o: Options{TenantColumn: map[string]string{"appointments": "tenant_id"}}, warn: []string{"select-star", "no-tenant"}},
		{sql: `INSERT INTO scores (customer_id, score) VALUES (:c, :s) ON CONFLICT (customer_id) DO UPDATE SET score = EXCLUDED.score`,
			want: []string{"Inserta una fila en scores (customer_id, score)", "si ya existe, la actualiza"}},
		{sql: `WITH next AS (SELECT id FROM judges WHERE status = 'pending' ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED) UPDATE judges SET status = 'running' WHERE id IN (SELECT id FROM next)`,
			want: []string{"Cambia en judges status a «running»"}, cx: true},
		{sql: `SELECT count(*) FROM users WHERE status IN ('a', 'b')`, want: []string{"Cuenta las filas de users cuando status es «a» o «b»"}},
		{sql: `SELECT a.id, p.full_name, COALESCE(s.name, '') FROM appointments a JOIN patients p ON p.id = a.patient_id LEFT JOIN services s ON s.id = a.service_id WHERE a.tenant_id = $1 AND a.starts_at >= now() ORDER BY a.starts_at DESC LIMIT 1`,
			want: []string{"Lee id, patients.full_name y services.name de appointments junto con patients y services", "starts_at ≥ la fecha actual", "(de mayor a menor)", "solo la primera fila"}, cx: true},
		{sql: `UPDATE email_notifications SET resend_id = $2, sent_at = now() WHERE id = $10`, want: []string{"resend_id al parámetro $2 y sent_at a la fecha actual", "parámetros: $2, $10"}},
		{sql: `SELECT u.role, EXISTS (SELECT 1 FROM revoked_sessions r WHERE r.token_hash=$3) FROM users u WHERE u.id=$1`, want: []string{"Lee role y (subconsulta) de users"}, cx: true},
	}
	for _, c := range cases {
		e := Explain(c.sql, c.o)
		for _, w := range c.want {
			if !strings.Contains(e.Sentence, w) {
				t.Errorf("%s\n  sentence %q\n  missing %q", c.sql, e.Sentence, w)
			}
		}
		var rules []string
		for _, w := range e.Warnings {
			rules = append(rules, w.Rule)
		}
		for _, w := range c.warn {
			if !strings.Contains(strings.Join(rules, ","), w) {
				t.Errorf("%s: warnings %v missing %s", c.sql, rules, w)
			}
		}
		if e.Complex != c.cx {
			t.Errorf("%s: complex=%v %v", c.sql, e.Complex, e.ComplexWhy)
		}
	}
}

func TestIdentifiers(t *testing.T) {
	ids := Identifiers(`SELECT t.name FROM tenants t WHERE t.status = 'X'`)
	for _, w := range []string{"tenants", "name", "status", "t.name"} {
		if !ids[w] {
			t.Errorf("missing %s in %v", w, ids)
		}
	}
	if ids["x"] {
		t.Error("string literals are not identifiers")
	}
}

// DISTINCT ON (PostgreSQL) once emptied the select list (its ON was read as
// a join condition) and the explainer panicked, which took the data model of
// the whole repo down with it.
func TestDistinctOn(t *testing.T) {
	cases := map[string]string{
		`SELECT DISTINCT ON (c.user_id) c.user_id, m.body FROM conversations c JOIN messages m ON m.conversation_id = c.id WHERE c.bot_id = $1 ORDER BY c.user_id, m.created_at DESC`: "Lee user_id y messages.body de conversations junto con messages, una sola fila por cada user_id (la primera según el orden) cuando bot_id es el parámetro $1",
		`SELECT DISTINCT ON (user_id) * FROM messages ORDER BY user_id, created_at DESC`:                                                                                              "Lee todas las columnas de messages, una sola fila por cada user_id",
		`select distinct on(chat_id, kind) chat_id, kind, payload from events order by chat_id, kind, ts desc`:                                                                        "una sola fila por cada chat_id y kind",
	}
	for sql, want := range cases {
		e := Explain(sql, Options{})
		if !strings.Contains(e.Sentence, want) {
			t.Errorf("%s\n got %q\nwant %q", sql, e.Sentence, want)
		}
	}
}

// Whatever the statement, Explain never panics.
func TestExplainNeverPanics(t *testing.T) {
	for _, sql := range []string{`SELECT DISTINCT ON`, `SELECT DISTINCT FROM t`, `SELECT FROM users ORDER BY`, `SELECT a FROM b ORDER BY ,`, `SELECT DISTINCT ON ( FROM x`} {
		_ = Explain(sql, Options{})
	}
}
