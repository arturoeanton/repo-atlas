package ai

import (
	"strings"
	"testing"
)

func TestVerifySQLExplain(t *testing.T) {
	sql := "WITH next AS (SELECT id FROM judges WHERE status = 'pending' ORDER BY created_at LIMIT 1) UPDATE judges SET status = 'running' WHERE id IN (SELECT id FROM next)"
	x, err := VerifySQLExplain(sql, SQLExplainAI{
		Summary: "Toma el juez `pending` más antiguo de `judges` y lo pasa a `running`.",
		Steps: []string{
			"La CTE `next` elige el `id` con menor `created_at` usando `ORDER BY` y `LIMIT 1`.",
			"Luego actualiza `judges.status` de esas filas.",
			"Usa el índice `idx_judges_status` para ir rápido.", // invented
			"Filtra también por tenant_id.",                     // invented, without backticks
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(x.Steps) != 2 || x.Dropped != 2 {
		t.Errorf("steps = %q dropped = %d", x.Steps, x.Dropped)
	}
	if _, err := VerifySQLExplain(sql, SQLExplainAI{Summary: "Lee la tabla `users`."}); err == nil {
		t.Error("a summary naming a table not in the SQL is rejected")
	}
}

func TestExtractJSONWithFenceInsideString(t *testing.T) {
	ans := "```json\n{\"summary\": \"Lee `appointments`.\", \"steps\": [\"Ejemplo: ```sql SELECT 1``` y listo\"]}\n```"
	v, err := ExtractJSON(ans)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(v), "y listo") {
		t.Errorf("got %s", v)
	}
	if _, err := ExtractJSON("texto {\"a\": 1} más texto"); err != nil {
		t.Error(err)
	}
}

func TestVerifySQLExplainQuotedLiteral(t *testing.T) {
	sql := "SELECT EXISTS(SELECT 1 FROM appointments WHERE (starts_at AT TIME ZONE 'America/Argentina/Buenos_Aires')::date = $4::date)"
	x, err := VerifySQLExplain(sql, SQLExplainAI{Summary: "Compara `starts_at` en `'America/Argentina/Buenos_Aires'` con `$4::date`.", Steps: []string{"Usa `AT TIME ZONE 'America/Argentina/Buenos_Aires'`.", "Lee `patients`."}})
	if err != nil {
		t.Fatal(err)
	}
	if len(x.Steps) != 1 || x.Dropped != 1 {
		t.Errorf("steps = %q", x.Steps)
	}
}
