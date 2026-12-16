package datamodel

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/detect"
)

// ORM calls on model classes that `detect` does not see as database calls
// (their receiver is a model, not a connection): Django managers
// (Order.objects.filter(…).delete()), Flask-SQLAlchemy (Post.query.all()),
// Sequelize statics (User.findAll(…)) and TypeORM repositories
// (const users = ds.getRepository(User); users.find()). A chained call is one
// query: it writes when any link writes. Calls at a line `detect` already
// reported are skipped by the caller.

var (
	ormReadOps = set("filter", "get", "all", "exclude", "count", "first", "last", "values", "values_list", "exists", "aggregate", "annotate",
		"order_by", "select_related", "prefetch_related", "in_bulk", "iterator", "raw", "one", "one_or_none", "paginate", "first_or_404", "get_or_404",
		"findAll", "findOne", "findByPk", "findAndCountAll", "findOrCreate", "find", "findBy", "findOneBy", "findOneByOrFail", "findAndCount", "max", "min", "sum")
	ormWriteOps = map[string]string{"create": "INSERT", "bulk_create": "INSERT", "get_or_create": "MERGE", "update_or_create": "MERGE", "update": "UPDATE",
		"delete": "DELETE", "bulk_update": "UPDATE", "bulkCreate": "INSERT", "upsert": "MERGE", "destroy": "DELETE", "increment": "UPDATE", "decrement": "UPDATE",
		"save": "MERGE", "insert": "INSERT", "remove": "DELETE", "softDelete": "UPDATE", "findOrCreate": "MERGE"}
	ormCallRe      = regexp.MustCompile(`\b([A-Z]\w*)\.(?:(objects|query)\.)?(\w+)\s*\(`)
	ormRepoVarRe   = regexp.MustCompile(`\b(\w+)\s*=\s*[\w.]*getRepository\(\s*(\w+)\s*\)`)
	prismaTaggedRe = regexp.MustCompile("\\.\\$(queryRaw|executeRaw)\\s*`")
	ormVarCallRe   = regexp.MustCompile(`\b(\w+)\.(\w+)\s*\(`)
)

// modelCalls finds the ORM calls of one file; skip holds the lines where
// detect already found a database call.
func (x *extractor) modelCalls(s *src, skip map[int]bool) {
	text := s.Text
	py := strings.HasSuffix(s.Path, ".py")
	add := func(model, chain string, off int) {
		ev := x.ev(s, off)
		if skip[ev.Line] {
			return
		}
		op, access := "SELECT", "read"
		ops := opCallRe.FindAllStringSubmatch(chain, -1)
		for _, o := range ops {
			if w, ok := ormWriteOps[o[1]]; ok {
				op, access = w, "write"
			}
		}
		q := rawQuery{Names: []string{model}}
		q.Op, q.Access, q.Repo, q.Evidence = op, access, x.repo, ev
		q.ORM = x.entities[model].Source
		q.ID = fmt.Sprintf("q:%s/%s:%d:%s", x.repo, s.Path, ev.Line, model)
		// Unbounded writes: Model.objects.all().delete(), .update(…) on the
		// whole manager, destroy({ where: {} }) / destroy({ truncate: true }).
		if op == "UPDATE" || op == "DELETE" {
			last := ops[len(ops)-1][1]
			hasFilter := false
			for _, o := range ops {
				if o[1] == "filter" || o[1] == "exclude" || o[1] == "get" || o[1] == "filter_by" || o[1] == "where" {
					hasFilter = true
				}
			}
			args := ""
			if i := strings.LastIndex(chain, last+"("); i >= 0 {
				args, _ = callArgs(chain, i+len(last))
			}
			compact := strings.ReplaceAll(strings.ReplaceAll(args, " ", ""), "\n", "")
			switch {
			case py && !hasFilter && ormWriteOps[last] == op:
				q.Unbounded = last + " sin filtro: afecta todas las filas"
			case !py && (strings.Contains(compact, "where:{}") || strings.Contains(compact, "truncate:true")):
				q.Unbounded = last + " con where vacío: afecta todas las filas"
			}
		}
		x.ormQueries = append(x.ormQueries, q)
	}
	chainAt := func(start int) string {
		// The call chain from start: Name.objects.filter(…).delete()
		end := start
		for end < len(text) {
			j := strings.IndexByte(text[end:], '(')
			if j < 0 {
				break
			}
			if strings.ContainsAny(text[end:end+j], " \t\n;=,") {
				break
			}
			cl := matchClose(text, end+j)
			if cl < 0 {
				break
			}
			end = cl + 1
			if end >= len(text) || text[end] != '.' {
				break
			}
		}
		return text[start:end]
	}
	for _, m := range ormCallRe.FindAllStringSubmatchIndex(text, -1) {
		model := text[m[2]:m[3]]
		t := x.entities[model]
		if t == nil || m[0] > 0 && (text[m[0]-1] == '.' || isWord(text[m[0]-1])) {
			continue
		}
		mgr, op := "", text[m[6]:m[7]]
		if m[4] >= 0 {
			mgr = text[m[4]:m[5]]
		}
		ok := false
		switch t.Source {
		case "django":
			ok = py && mgr == "objects"
		case "sqlalchemy":
			ok = py && mgr == "query"
		case "sequelize":
			_, w := ormWriteOps[op]
			ok = !py && mgr == "" && (ormReadOps[op] || w) && op != "init"
		}
		if ok {
			add(model, chainAt(m[0]), m[0])
		}
	}
	if py {
		return
	}
	// Prisma tagged templates: prisma.$queryRaw`SELECT … ${x}` sends each
	// ${…} as a parameter, so it is not SQL built by concatenation.
	for _, m := range prismaTaggedRe.FindAllStringSubmatchIndex(s.Text, -1) {
		end := strings.IndexByte(s.Text[m[1]:], '`')
		if end < 0 {
			continue
		}
		ev := x.ev(s, m[0])
		if skip[ev.Line] {
			continue
		}
		sql := strings.Join(strings.Fields(s.Text[m[1]:m[1]+end]), " ")
		reads, writes := detect.SQLTables(sql)
		q := rawQuery{Names: append(writes, reads...)}
		q.Op, q.Access, q.ORM, q.SQL, q.Repo, q.Evidence = sqlOp(sql), "read", "prisma", sql, x.repo, ev
		if len(writes) > 0 || s.Text[m[2]:m[3]] == "executeRaw" {
			q.Access = "write"
		}
		if len(q.SQL) > MaxSQL {
			q.SQL = q.SQL[:MaxSQL] + "…"
		}
		q.ID = fmt.Sprintf("q:%s/%s:%d:$%s", x.repo, s.Path, ev.Line, s.Text[m[2]:m[3]])
		x.ormQueries = append(x.ormQueries, q)
	}
	// TypeORM repositories held in variables.
	repos := map[string]string{}
	for _, m := range ormRepoVarRe.FindAllStringSubmatch(text, -1) {
		if t := x.entities[m[2]]; t != nil && t.Source == "typeorm" {
			repos[m[1]] = m[2]
		}
	}
	if len(repos) == 0 {
		return
	}
	for _, m := range ormVarCallRe.FindAllStringSubmatchIndex(text, -1) {
		model, ok := repos[text[m[2]:m[3]]]
		op := text[m[4]:m[5]]
		_, w := ormWriteOps[op]
		if !ok || !ormReadOps[op] && !w || m[0] > 0 && text[m[0]-1] == '.' {
			continue
		}
		add(model, chainAt(m[0]), m[0])
	}
}
