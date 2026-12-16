package ai

import (
	"fmt"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// dm is the data model restricted to the repos the user can see.
// AI items (verified completion) are marked «(IA)».
func (t *Tools) dm() datamodel.DataModel {
	dm := t.W.Result.DataModel
	if t.W.DataModelAI != nil {
		dm = datamodel.ApplyAI(dm, t.W.DataModelAI)
	}
	return dm.Filter(func(r string) bool { return t.W.Allowed == nil || t.W.Allowed[r] })
}

func cite(e model.Evidence) string { return fmt.Sprintf("[%s/%s:%d]", e.Repo, e.Path, e.Line) }

func iaTag(ai bool) string {
	if ai {
		return " (IA)"
	}
	return ""
}

func orDash(xs []string) string {
	if len(xs) == 0 {
		return "—"
	}
	return strings.Join(xs, ", ")
}

func (t *Tools) dataModel(table string) (string, string) {
	dm := t.dm()
	var lines []string
	if table == "" {
		for _, d := range dm.Databases {
			lines = append(lines, fmt.Sprintf("base %s (%s): %d tablas, repos %s", d.ID, d.Label, d.Tables, orDash(d.Repos)))
		}
		for _, tb := range dm.Tables {
			sens := 0
			for _, s := range dm.Sensitive {
				if s.TableID == tb.ID {
					sens++
				}
			}
			ev := ""
			if len(tb.Evidence) > 0 {
				ev = " " + cite(tb.Evidence[0])
			}
			kind := ""
			if tb.Kind != "" && tb.Kind != "table" {
				kind = " [" + tb.Kind + "]"
			}
			lines = append(lines, fmt.Sprintf("tabla %s%s%s (id %s, %s): %d columnas, definida en %s, lee %s, escribe %s, %d puntos sensibles%s",
				tb.Name, kind, iaTag(tb.AI), tb.ID, strings.Join(tb.Sources, "/"), len(tb.Columns), orDash(tb.DefinedIn), orDash(tb.Readers), orDash(tb.Writers), sens, ev))
		}
		var global []string
		for _, s := range dm.Sensitive {
			if s.TableID == "" {
				global = append(global, fmt.Sprintf("punto sensible %s (%s): %s %s", s.Rule, s.Severity, s.Title, cite(s.Evidence)))
			}
		}
		lines = append(lines, global...)
		for _, k := range dm.KeyPatterns {
			ev := ""
			if len(k.Evidence) > 0 {
				ev = " " + cite(k.Evidence[0])
			}
			lines = append(lines, fmt.Sprintf("clave de Redis %s (%s, TTL=%v): escriben %s, leen %s%s", k.Pattern, orDefault(k.Structure, "?"), k.TTL, orDash(k.Writers), orDash(k.Readers), ev))
		}
		if dm.AI != nil {
			lines = append(lines, fmt.Sprintf("modelo completado en un %d %% con IA (%s): los elementos marcados (IA) se verificaron contra el código; %d propuestas sin evidencia se descartaron", dm.AI.Pct, dm.AI.Provider, dm.AI.Dropped))
		}
		if len(lines) > 0 {
			lines = append(lines, "Los ids de tabla (p. ej. postgres:invoices) se pueden resaltar con highlight_nodes en la vista Datos.")
		}
		return orNone(lines), "get_data_model · lista"
	}
	var tb *datamodel.Table
	for i := range dm.Tables {
		x := &dm.Tables[i]
		if strings.EqualFold(x.ID, table) || strings.EqualFold(x.Name, table) || strings.EqualFold(x.Entity, table) {
			tb = x
			break
		}
	}
	if tb == nil {
		return "no existe la tabla " + table + " en el modelo de datos analizado", "get_data_model · " + table
	}
	lines = append(lines, fmt.Sprintf("tabla %s%s (id %s, resaltable con highlight_nodes) en %s, entidad %q, fuentes %s, definida en %s, lee %s, escribe %s",
		tb.Name, iaTag(tb.AI), tb.ID, tb.DB, tb.Entity, strings.Join(tb.Sources, "/"), orDash(tb.DefinedIn), orDash(tb.Readers), orDash(tb.Writers)))
	for _, e := range tb.Evidence {
		lines = append(lines, "definición "+cite(e))
	}
	for _, c := range tb.Columns {
		var tags []string
		if c.PK {
			tags = append(tags, "PK")
		}
		if c.FK != nil {
			tags = append(tags, "FK→"+c.FK.Table+"."+c.FK.Column)
		}
		if c.Unique {
			tags = append(tags, "único")
		}
		if !c.Nullable {
			tags = append(tags, "not null")
		}
		if c.Sensitive != "" {
			tags = append(tags, "SENSIBLE:"+c.Sensitive)
		}
		ev := ""
		if c.Evidence != nil {
			ev = " " + cite(*c.Evidence)
		}
		lines = append(lines, fmt.Sprintf("columna %s%s %s %s%s", c.Name, iaTag(c.AI), c.Type, strings.Join(tags, " "), ev))
	}
	for _, r := range dm.Relations {
		if r.From == tb.ID || r.To == tb.ID {
			lines = append(lines, fmt.Sprintf("relación%s %s.%s -> %s.%s %s %s confianza=%s %s", iaTag(r.AI), r.From, r.FromColumn, r.To, r.ToColumn, r.Kind, r.Cardinality, r.Confidence, cite(r.Evidence)))
		}
	}
	for _, q := range dm.Queries {
		for _, id := range q.TableIDs {
			if id == tb.ID {
				sql := ""
				if q.SQL != "" {
					sql = " SQL: " + trunc(q.SQL, 160)
				}
				lines = append(lines, fmt.Sprintf("consulta %s %s %s (%s) en %s %s%s", q.Repo, q.Access, q.Op, q.ORM, orDefault(q.Function, "?"), cite(q.Evidence), sql))
				break
			}
		}
	}
	for _, s := range dm.Sensitive {
		if s.TableID == tb.ID {
			lines = append(lines, fmt.Sprintf("punto sensible %s (%s): %s %s", s.Rule, s.Severity, s.Title, cite(s.Evidence)))
		}
	}
	return orNone(lines), "get_data_model · " + tb.Name
}
