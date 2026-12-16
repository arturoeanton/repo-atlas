package datamodel

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// NoSQL stores: MongoDB collections (Go driver, Mongoose, Node driver,
// pymongo, Spring Data @Document, C# GetCollection), Couchbase buckets and
// keyspaces (gocb, N1QL), Redis key patterns, DynamoDB tables and
// Elasticsearch indices. Everything comes from string literals (or string
// constants) in the code; a name built at runtime is shown as {bucket}.

// Entity kinds (Table.Kind).
const (
	KindTable      = "table"
	KindCollection = "collection"
	KindKeyspace   = "keyspace"
	KindBucket     = "bucket"
	KindIndex      = "index"
)

// Dynamic is the name of a bucket chosen at runtime.
const Dynamic = "{bucket}"

func (x *extractor) noSQLTable(engine, kind, name, entity string, ev model.Evidence) *rawTable {
	key := engine + ":" + strings.ToLower(name)
	if x.nosql == nil {
		x.nosql = map[string]*rawTable{}
	}
	if t, ok := x.nosql[key]; ok {
		if t.Entity == "" {
			t.Entity = entity
		}
		return t
	}
	t := &rawTable{Name: name, Entity: entity, Source: engine, Engine: engine, Kind: kind, Ev: ev}
	x.nosql[key] = t
	x.tables = append(x.tables, t)
	if entity != "" {
		x.entities[entity] = t
	}
	return t
}

// fileUses tells which NoSQL drivers a file imports (by text).
func fileUses(ext, text string) map[string]bool {
	u := map[string]bool{}
	has := func(xs ...string) bool {
		for _, x := range xs {
			if strings.Contains(text, x) {
				return true
			}
		}
		return false
	}
	switch ext {
	case ".go":
		u["mongodb"] = has("go.mongodb.org/mongo-driver")
		u["redis"] = has("github.com/redis/go-redis", "github.com/go-redis/redis", "github.com/gomodule/redigo")
		u["couchbase"] = has("github.com/couchbase/gocb")
		u["dynamodb"] = has("service/dynamodb")
		u["elasticsearch"] = has("go-elasticsearch", "olivere/elastic")
	case ".ts", ".tsx", ".js", ".mjs", ".cjs":
		u["mongodb"] = has("'mongoose'", `"mongoose"`, "'mongodb'", `"mongodb"`)
		u["redis"] = has("'ioredis'", `"ioredis"`, "'redis'", `"redis"`)
		u["couchbase"] = has("'couchbase'", `"couchbase"`)
		u["dynamodb"] = has("client-dynamodb", "lib-dynamodb", "DynamoDB")
		u["elasticsearch"] = has("@elastic/elasticsearch")
	case ".py":
		u["mongodb"] = has("pymongo", "motor.motor_asyncio", "from motor")
		u["redis"] = has("import redis", "from redis", "aioredis")
		u["couchbase"] = has("from couchbase", "import couchbase")
		u["dynamodb"] = has("dynamodb")
		u["elasticsearch"] = has("from elasticsearch", "import elasticsearch")
	case ".cs":
		u["mongodb"] = has("MongoDB.Driver")
		u["redis"] = has("StackExchange.Redis")
		u["couchbase"] = has("using Couchbase")
	case ".java", ".kt":
		u["mongodb"] = has("org.springframework.data.mongodb", "com.mongodb")
		u["redis"] = has("org.springframework.data.redis", "redis.clients.jedis")
	}
	return u
}

// nameArg resolves a name argument: a string literal, a known constant or
// (allowDyn) a runtime expression shown as Dynamic.
func nameArg(expr string, consts map[string]string, allowDyn bool) (string, bool) {
	e := strings.TrimSpace(expr)
	if v, ok := strValue(e); ok && v != "" && !strings.ContainsAny(v, "{}$%") {
		return v, true
	}
	if v, ok := consts[e]; ok && v != "" {
		return v, true
	}
	if v, ok := consts[lastDotSeg(e)]; ok && v != "" && identRe.MatchString(lastDotSeg(e)) {
		return v, true
	}
	if allowDyn && e != "" {
		return Dynamic, true
	}
	return "", false
}

// callArgs returns the argument text of the call whose "(" is at open.
func callArgs(text string, open int) (string, int) {
	end := matchClose(text, open)
	if end < 0 {
		return "", -1
	}
	return text[open+1 : end], end
}

// receiverBefore returns the expression before the "." at dot (identifiers,
// dots, balanced calls and indexes).
func receiverBefore(text string, dot int) string {
	i := dot
	for i > 0 {
		c := text[i-1]
		switch {
		case isWord(c) || c == '.' || c == '$':
			i--
		case c == ')' || c == ']':
			open := map[byte]byte{')': '(', ']': '['}[c]
			depth := 0
			j := i - 1
			for ; j >= 0; j-- {
				if text[j] == c {
					depth++
				} else if text[j] == open {
					depth--
					if depth == 0 {
						break
					}
				}
			}
			if j < 0 {
				return text[i:dot]
			}
			i = j
		default:
			return text[i:dot]
		}
	}
	return text[i:dot]
}

// ---- MongoDB ----

var (
	mongoCollRe      = regexp.MustCompile(`\.(?:Collection|collection|GetCollection<\s*([\w.]+)\s*>|getCollection)\(\s*([^,()]+?)\s*[,)]`)
	mongoIndexRe     = regexp.MustCompile(`^\s*(\w+)\s*\[\s*("[^"]+"|'[^']+')\s*\]\s*$`)
	mongoVarRe       = regexp.MustCompile(`(?m)(?:^|[\s;(])(?:(?:const|let|var|final|private|readonly)\s+)*(?:[\w<>.]+\s+)?(\w+)\s*(?::=|=)\s*([^\n;]+)`)
	mongooseModelRe  = regexp.MustCompile(`(?:mongoose\.)?model\s*(?:<[^>]*>)?\(\s*['"](\w+)['"]\s*,\s*(\w+)(?:\s*,\s*['"]([\w.-]+)['"])?`)
	mongooseSchemaRe = regexp.MustCompile(`(\w+)\s*=\s*new\s+(?:mongoose\.)?Schema(?:<[^>]*>)?\s*\(\s*\{`)
	springDocRe      = regexp.MustCompile(`@Document\s*\(([^)]*)\)`)
	goFieldInitRe    = regexp.MustCompile(`(?m)[{,\s](\w+)\s*:\s*([\w.]+\.Collection\([^()\n]*\))`)
	opCallRe         = regexp.MustCompile(`\.(\w+)\s*\(`)
	bsonTagRe        = regexp.MustCompile("bson:\"([^\",]*)")
	insertTypeRe     = regexp.MustCompile(`^\s*(?:\w+\s*,\s*)?&?(\w+)\s*\{`)
)

// mongoOps maps normalized operation names to the contract op.
var mongoOps = map[string]string{
	"find": "SELECT", "findone": "SELECT", "aggregate": "SELECT", "countdocuments": "SELECT", "distinct": "SELECT", "estimateddocumentcount": "SELECT",
	"insertone": "INSERT", "insertmany": "INSERT", "updateone": "UPDATE", "updatemany": "UPDATE", "replaceone": "UPDATE",
	"findoneandupdate": "UPDATE", "findoneandreplace": "UPDATE", "deleteone": "DELETE", "deletemany": "DELETE", "findoneanddelete": "DELETE",
	"bulkwrite": "MERGE", "findbyid": "SELECT", "findbyidandupdate": "UPDATE", "findbyidanddelete": "DELETE",
}

func normOp(s string) string { return strings.ToLower(strings.ReplaceAll(s, "_", "")) }

func opAccess(op string) string {
	if op == "SELECT" {
		return "read"
	}
	return "write"
}

func emptyFilter(args string) bool {
	parts, _ := splitTop(args, ',')
	i := 0
	if len(parts) > 1 && identRe.MatchString(strings.TrimSpace(parts[0])) && strings.Contains(strings.ToLower(parts[0]), "ctx") {
		i = 1 // Go: ctx first
	}
	f := strings.ReplaceAll(strings.TrimSpace(parts[i]), " ", "")
	return f == "{}" || f == "bson.M{}" || f == "bson.D{}" || strings.HasSuffix(f, ".Filter.Empty")
}

func (x *extractor) parseMongo(s *src, consts map[string]string, structs map[string]*goStruct) {
	ext := strings.ToLower(path.Ext(s.Path))
	text := s.Text
	vars := map[string]string{} // variable -> collection
	for k, v := range x.mongoModels {
		vars[k] = v // Mongoose models defined in other files
	}
	collOf := func(expr string) (string, string) {
		if m := mongoCollRe.FindStringSubmatch(expr); m != nil {
			if n, ok := nameArg(m[2], consts, false); ok {
				return n, lastDotSeg(m[1])
			}
			return "", ""
		}
		if m := mongoIndexRe.FindStringSubmatch(expr); m != nil {
			v, _ := strValue(m[2])
			return v, ""
		}
		return "", ""
	}
	// Collections named in calls.
	for _, m := range mongoCollRe.FindAllStringSubmatchIndex(text, -1) {
		n, ok := nameArg(text[m[4]:m[5]], consts, false)
		if !ok {
			continue
		}
		ent := ""
		if m[2] >= 0 {
			ent = lastDotSeg(text[m[2]:m[3]])
		}
		x.noSQLTable("mongodb", KindCollection, n, ent, x.ev(s, m[0]))
	}
	if ext == ".py" {
		for _, m := range regexp.MustCompile(`\b(\w*(?:db|database|client)\w*)\s*\[\s*("[^"]+"|'[^']+')\s*\]`).FindAllStringSubmatchIndex(text, -1) {
			v, _ := strValue(text[m[4]:m[5]])
			x.noSQLTable("mongodb", KindCollection, v, "", x.ev(s, m[0]))
		}
	}
	// Variables holding a collection (or a Mongoose model).
	for _, m := range mongoVarRe.FindAllStringSubmatch(text, -1) {
		if n, _ := collOf(m[2]); n != "" {
			vars[m[1]] = n
		}
	}
	if ext == ".go" { // &Store{events: db.Collection("events")}
		for _, m := range goFieldInitRe.FindAllStringSubmatch(text, -1) {
			if n, _ := collOf(m[2]); n != "" {
				vars[m[1]] = n
			}
		}
	}
	// Mongoose schemas and models.
	schemas := map[string]int{}
	for _, m := range mongooseSchemaRe.FindAllStringSubmatchIndex(text, -1) {
		schemas[text[m[2]:m[3]]] = m[1] - 1
	}
	for _, m := range mongooseModelRe.FindAllStringSubmatchIndex(text, -1) {
		model := text[m[2]:m[3]]
		coll := plural(strings.ToLower(model))
		if m[6] >= 0 {
			coll = text[m[6]:m[7]]
		}
		t := x.noSQLTable("mongodb", KindCollection, coll, model, x.ev(s, m[0]))
		if open, ok := schemas[text[m[4]:m[5]]]; ok {
			x.mongooseFields(s, t, open)
		}
		// const User = mongoose.model('User', …): the variable is the model.
		lineStart := strings.LastIndexByte(text[:m[0]], '\n') + 1
		if vm := regexp.MustCompile(`(\w+)\s*=\s*$`).FindStringSubmatch(strings.TrimSpace(text[lineStart:m[0]]) + " "); vm != nil {
			vars[vm[1]] = coll
		} else if vm := regexp.MustCompile(`(?:const|let|var)\s+(\w+)\s*=`).FindStringSubmatch(text[lineStart:m[0]]); vm != nil {
			vars[vm[1]] = coll
		}
		vars[model] = coll
	}
	// Spring Data @Document classes.
	if ext == ".java" || ext == ".kt" {
		for _, m := range springDocRe.FindAllStringSubmatchIndex(text, -1) {
			name, open, closeIdx, ok := classAt(text, m[1])
			if !ok {
				continue
			}
			args := text[m[2]:m[3]]
			coll := strings.ToLower(name[:1]) + name[1:]
			if v, ok := kwArg(args, "collection"); ok && v != "" {
				coll = v
			} else if v, ok := kwArg(args, "value"); ok && v != "" {
				coll = v
			} else if ps := posArgs(args); len(ps) > 0 {
				if v, ok := strValue(ps[0]); ok && v != "" {
					coll = v
				}
			}
			t := x.noSQLTable("mongodb", KindCollection, coll, name, x.ev(s, m[0]))
			x.springDocFields(s, t, open, closeIdx)
		}
	}
	// Operations.
	for _, m := range opCallRe.FindAllStringSubmatchIndex(text, -1) {
		op, ok := mongoOps[normOp(text[m[2]:m[3]])]
		if !ok {
			continue
		}
		recv := receiverBefore(text, m[0])
		coll, _ := collOf(recv)
		if coll == "" {
			coll = vars[lastDotSeg(recv)]
		}
		if coll == "" && ext == ".py" {
			if segs := strings.Split(recv, "."); len(segs) == 2 && strings.Contains(strings.ToLower(segs[0]), "db") {
				coll = segs[1]
				x.noSQLTable("mongodb", KindCollection, coll, "", x.ev(s, m[0]))
			}
		}
		if coll == "" {
			continue
		}
		args, _ := callArgs(text, m[1]-1)
		q := rawQuery{Names: []string{coll}, Engine: "mongodb"}
		q.Op, q.Access, q.ORM = op, opAccess(op), "mongodb"
		ev := x.ev(s, m[2])
		q.Evidence = ev
		q.ID = fmt.Sprintf("q:%s/%s:%d:%s", x.repo, s.Path, ev.Line, text[m[2]:m[3]])
		if (op == "UPDATE" || op == "DELETE") && strings.HasSuffix(normOp(text[m[2]:m[3]]), "many") && emptyFilter(args) {
			q.Unbounded = text[m[2]:m[3]] + " con filtro vacío: afecta todos los documentos"
		}
		// Go: InsertOne(ctx, &User{…}) gives the document fields.
		if ext == ".go" && op == "INSERT" {
			if parts, _ := splitTop(args, ','); len(parts) > 1 {
				if tm := insertTypeRe.FindStringSubmatch(parts[1]); tm != nil {
					if st, ok := structs[tm[1]]; ok {
						x.bsonFields(x.noSQLTable("mongodb", KindCollection, coll, tm[1], ev), st)
					}
				}
			}
		}
		x.nosqlQueries = append(x.nosqlQueries, q)
	}
	// Go: a struct with bson tags named like a collection.
	if ext == ".go" {
		for name, st := range structs {
			if st.s != s {
				continue
			}
			for _, cand := range []string{plural(snake(name)), snake(name), strings.ToLower(name)} {
				if t, ok := x.nosql["mongodb:"+cand]; ok {
					if t.Entity == "" {
						t.Entity = name
					}
					x.bsonFields(t, st)
					break
				}
			}
		}
	}
}

func (x *extractor) bsonFields(t *rawTable, st *goStruct) {
	for _, f := range st.fields {
		m := bsonTagRe.FindStringSubmatch(f.raw)
		if m == nil || m[1] == "-" {
			continue
		}
		name := m[1]
		if name == "" {
			name = strings.ToLower(f.name)
		}
		c := t.col(name)
		if c.Ev.Path == "" {
			c.Ev = x.ev(st.s, f.off)
		}
		c.Type = f.typ
		c.PK = name == "_id"
		c.Nullable = !c.PK
	}
}

// mongooseFields reads the top-level keys of a Schema({…}) object literal.
func (x *extractor) mongooseFields(s *src, t *rawTable, open int) {
	body, end := callArgs(s.Text, open-0)
	if end < 0 {
		return
	}
	// callArgs works for any bracket: open points at "{".
	parts, offs := splitTop(body, ',')
	for i, p := range parts {
		k, v, ok := strings.Cut(p, ":")
		if !ok {
			continue
		}
		key := strings.Trim(strings.TrimSpace(k), `'"`)
		if !identRe.MatchString(key) {
			continue
		}
		v = strings.TrimSpace(v)
		lead := len(p) - len(strings.TrimLeft(p, " \t\r\n"))
		c := t.col(key)
		c.Ev = x.ev(s, open+1+offs[i]+lead)
		typ := v
		if strings.HasPrefix(v, "{") {
			inner := strings.TrimSuffix(strings.TrimPrefix(v, "{"), "}")
			if tv, ok := kwArgColon(inner, "type"); ok {
				typ = tv
			} else {
				typ = "Object"
			}
			if rv, ok := kwArgColon(inner, "required"); ok && strings.HasPrefix(rv, "true") {
				c.Nullable = false
			}
			if uv, ok := kwArgColon(inner, "unique"); ok && uv == "true" {
				c.Unique = true
			}
			if rv, ok := kwArgColon(inner, "ref"); ok {
				if ref, ok := strValue(rv); ok && ref != "" {
					c.FKEntity, c.FKColumn, c.RelKind, c.Conf, c.Card = ref, "_id", RelORM, model.ConfHigh, "N:1"
				}
			}
		}
		c.Type = strings.TrimPrefix(strings.TrimPrefix(typ, "mongoose."), "Schema.Types.")
	}
	id := t.col("_id")
	id.PK, id.Nullable, id.Type = true, false, "ObjectId"
	if id.Ev.Path == "" {
		id.Ev = t.Ev
	}
	// _id first.
	cols := []*rawCol{id}
	for _, c := range t.Columns {
		if c != id {
			cols = append(cols, c)
		}
	}
	t.Columns = cols
}

// kwArgColon reads key: value from a JS object body (top level).
func kwArgColon(body, key string) (string, bool) {
	parts, _ := splitTop(body, ',')
	for _, p := range parts {
		k, v, ok := strings.Cut(p, ":")
		if ok && strings.Trim(strings.TrimSpace(k), `'"`) == key {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

func (x *extractor) springDocFields(s *src, t *rawTable, open, closeIdx int) {
	for _, m := range members(s.Text, open+1, closeIdx, langJava) {
		decl := strings.TrimSpace(javaModsRe.ReplaceAllString(strings.TrimSpace(m.Decl), ""))
		if strings.ContainsAny(decl, "({") || m.has("Transient") || javaSkipRe.MatchString(m.Decl) {
			continue
		}
		fm := javaFieldRe.FindStringSubmatch(strings.TrimSuffix(decl, ";"))
		if fm == nil {
			continue
		}
		name := fm[2]
		if a, ok := m.ann("Field"); ok {
			if v, ok := kwArg(a.Args, "name"); ok && v != "" {
				name = v
			} else if ps := posArgs(a.Args); len(ps) > 0 {
				if v, ok := strValue(ps[0]); ok && v != "" {
					name = v
				}
			}
		}
		c := t.col(name)
		c.Type, c.Ev = fm[1], x.ev(s, m.Off)
		if m.has("Id") {
			c.PK, c.Nullable = true, false
		}
		if a, ok := m.ann("Indexed"); ok && strings.Contains(a.Args, "unique") && strings.Contains(a.Args, "true") {
			c.Unique = true
		}
		if m.has("DBRef") || m.has("DocumentReference") {
			c.FKEntity, c.FKColumn, c.RelKind, c.Conf, c.Card = lastDotSeg(genericOr(fm[1])), "_id", RelORM, model.ConfHigh, "N:1"
		}
	}
}

func genericOr(t string) string {
	if g := genericArg(t); g != "" {
		return g
	}
	return t
}

// ---- Couchbase ----

var (
	cbChainRe  = regexp.MustCompile(`\.Bucket\(\s*([^()]*?)\s*\)(?:\s*\.\s*Scope\(\s*([^()]*?)\s*\)\s*\.\s*Collection\(\s*([^()]*?)\s*\)|\s*\.\s*DefaultCollection\(\s*\))?`)
	cbHelperRe = regexp.MustCompile(`func\s*(?:\([^)]*\)\s*)?(\w+)\([^)]*\)\s*\*gocb\.(?:Collection|Bucket)\s*\{`)
	cbKVRe     = regexp.MustCompile(`\.(Get|Upsert|Insert|Replace|Remove|MutateIn|LookupIn|GetAndTouch|GetAndLock|Touch|Exists)\s*\(`)
	cbQueryRe  = regexp.MustCompile(`\.Query\s*\(`)
	n1qlFromRe = regexp.MustCompile("(?i)\\b(?:FROM|INTO|UPDATE|JOIN)\\s+`([\\w-]+)`(?:\\.`([\\w-]+)`\\.`([\\w-]+)`)?")
	n1qlDynRe  = regexp.MustCompile("(?i)\\b(?:FROM|INTO|UPDATE|JOIN)\\s+`\"\\s*\\+")
)

var cbKVOp = map[string]string{"Get": "SELECT", "GetAndTouch": "SELECT", "GetAndLock": "SELECT", "LookupIn": "SELECT", "Exists": "SELECT",
	"Upsert": "MERGE", "Insert": "INSERT", "Replace": "UPDATE", "MutateIn": "UPDATE", "Touch": "UPDATE", "Remove": "DELETE"}

func cbName(m []string, consts map[string]string) string {
	b, _ := nameArg(m[1], consts, true)
	if m[2] != "" || m[3] != "" {
		sc, ok1 := nameArg(m[2], consts, false)
		co, ok2 := nameArg(m[3], consts, false)
		if ok1 && ok2 {
			return b + "." + sc + "." + co
		}
	}
	return b
}

func cbKind(name string) string {
	if strings.Count(name, ".") == 2 {
		return KindCollection
	}
	return KindBucket
}

func (x *extractor) parseCouchbase(s *src, consts map[string]string) {
	text := s.Text
	helpers := map[string]string{} // func returning a collection -> keyspace
	for _, m := range cbHelperRe.FindAllStringSubmatchIndex(text, -1) {
		end := matchClose(text, m[1]-1)
		if end < 0 {
			continue
		}
		if cm := cbChainRe.FindStringSubmatch(text[m[1]:end]); cm != nil {
			helpers[text[m[2]:m[3]]] = cbName(cm, consts)
		}
	}
	type assign struct {
		name, value string
		off         int
	}
	var vars []assign // in file order: the nearest one before a call wins
	for _, m := range mongoVarRe.FindAllStringSubmatchIndex(text, -1) {
		lhs, rhs := text[m[2]:m[3]], text[m[4]:m[5]]
		if cm := cbChainRe.FindStringSubmatch(rhs); cm != nil {
			vars = append(vars, assign{lhs, cbName(cm, consts), m[0]})
		} else if i := strings.IndexByte(rhs, '('); i > 0 {
			if h, ok := helpers[lastDotSeg(strings.TrimSpace(rhs[:i]))]; ok {
				vars = append(vars, assign{lhs, h, m[0]})
			}
		}
	}
	varAt := func(name string, off int) string {
		v := ""
		for _, a := range vars {
			if a.off < off && a.name == name {
				v = a.value
			}
		}
		return v
	}
	for _, m := range cbChainRe.FindAllStringSubmatchIndex(text, -1) {
		sm := make([]string, 4)
		for g := 0; g < 4; g++ {
			if m[2*g] >= 0 {
				sm[g] = text[m[2*g]:m[2*g+1]]
			}
		}
		n := cbName(sm, consts)
		x.noSQLTable("couchbase", cbKind(n), n, "", x.ev(s, m[0]))
	}
	resolve := func(recv string, off int) string {
		if cm := cbChainRe.FindStringSubmatch(recv); cm != nil {
			return cbName(cm, consts)
		}
		if i := strings.LastIndexByte(recv, '('); i > 0 {
			if h, ok := helpers[lastDotSeg(recv[:i])]; ok {
				return h
			}
		}
		return varAt(lastDotSeg(recv), off)
	}
	add := func(name, method, op string, off int, sql string) {
		ev := x.ev(s, off)
		q := rawQuery{Names: []string{name}, Engine: "couchbase"}
		q.Op, q.Access, q.ORM, q.Evidence, q.SQL = op, opAccess(op), "couchbase", ev, sql
		q.ID = fmt.Sprintf("q:%s/%s:%d:%s", x.repo, s.Path, ev.Line, method)
		x.nosqlQueries = append(x.nosqlQueries, q)
	}
	for _, m := range cbKVRe.FindAllStringSubmatchIndex(text, -1) {
		name := resolve(receiverBefore(text, m[0]), m[0])
		if name == "" {
			continue
		}
		method := text[m[2]:m[3]]
		x.noSQLTable("couchbase", cbKind(name), name, "", x.ev(s, m[0]))
		add(name, method, cbKVOp[method], m[2], "")
	}
	// N1QL: cluster.Query("SELECT … FROM `bucket` …") or a variable built above.
	for _, m := range cbQueryRe.FindAllStringIndex(text, -1) {
		args, _ := callArgs(text, m[1]-1)
		parts, _ := splitTop(args, ',')
		first := strings.TrimSpace(parts[0])
		expr := first
		if identRe.MatchString(first) || strings.Contains(first, ".") && identRe.MatchString(lastDotSeg(first)) {
			re := regexp.MustCompile(`\b` + regexp.QuoteMeta(lastDotSeg(first)) + `\s*(?::=|=)\s*([^\n]+)`)
			lo := max(0, m[0]-4000)
			if all := re.FindAllStringSubmatch(text[lo:m[0]], -1); all != nil {
				expr = all[len(all)-1][1]
			}
		}
		lits, _ := literals(expr)
		var names []string
		for _, fm := range n1qlFromRe.FindAllStringSubmatch(lits, -1) {
			n := fm[1]
			if fm[2] != "" {
				n += "." + fm[2] + "." + fm[3]
			}
			names = append(names, n)
		}
		if len(names) == 0 && n1qlDynRe.MatchString(expr) {
			names = append(names, Dynamic)
		}
		if len(names) == 0 {
			continue
		}
		sql := strings.TrimSpace(lits)
		if len(sql) > 300 {
			sql = sql[:300] + "…"
		}
		for _, n := range names {
			x.noSQLTable("couchbase", cbKind(n), n, "", x.ev(s, m[0]))
		}
		ev := x.ev(s, m[0]+1)
		q := rawQuery{Names: names, Engine: "couchbase"}
		q.Op = sqlOp(sql)
		if q.Op == "ORM" {
			q.Op = "SELECT"
		}
		q.Access, q.ORM, q.Evidence, q.SQL = opAccess(q.Op), "couchbase", ev, sql
		q.ID = fmt.Sprintf("q:%s/%s:%d:Query", x.repo, s.Path, ev.Line)
		x.nosqlQueries = append(x.nosqlQueries, q)
	}
}

// ---- DynamoDB and Elasticsearch (names from literals only) ----

var (
	dynamoTableRe = regexp.MustCompile(`\bTableName\s*[:=]\s*(?:aws\.String\(\s*)?("[^"]+"|'[^']+')`)
	esIndexRe     = regexp.MustCompile(`(?:\bIndex\s*:\s*(?:\[\]string\{\s*)?|\bindex\s*[:=]\s*|\.Index\(\s*|\.indices\.create\(\s*(?:index\s*=\s*)?)("[^"]+"|'[^']+')`)
)

func (x *extractor) parseDynamoES(s *src, uses map[string]bool) {
	if uses["dynamodb"] {
		for _, m := range dynamoTableRe.FindAllStringSubmatchIndex(s.Text, -1) {
			if v, ok := strValue(s.Text[m[2]:m[3]]); ok && v != "" {
				x.noSQLTable("dynamodb", KindTable, v, "", x.ev(s, m[0]))
			}
		}
	}
	if uses["elasticsearch"] {
		for _, m := range esIndexRe.FindAllStringSubmatchIndex(s.Text, -1) {
			if v, ok := strValue(s.Text[m[2]:m[3]]); ok && v != "" && !strings.ContainsAny(v, "{}*") {
				x.noSQLTable("elasticsearch", KindIndex, v, "", x.ev(s, m[0]))
			}
		}
	}
}

// parseNoSQL runs the NoSQL extractors over one file.
func (x *extractor) parseNoSQL(s *src, consts map[string]string, structs map[string]*goStruct) {
	ext := strings.ToLower(path.Ext(s.Path))
	uses := fileUses(ext, s.Raw)
	if ext == ".go" {
		consts = withGoConsts(s.Text, consts)
	}
	if uses["mongodb"] || x.usesMongoModel(ext, s.Text) {
		x.parseMongo(s, consts, structs)
	}
	if uses["couchbase"] && ext == ".go" {
		x.parseCouchbase(s, consts)
	}
	if uses["redis"] {
		x.parseRedis(s, consts)
	}
	x.parseDynamoES(s, uses)
}

var (
	goConstRe      = regexp.MustCompile(`\bconst\s+(\w+)\s*(?:string\s*)?=\s*"([^"]*)"`)
	goConstBlockRe = regexp.MustCompile(`\bconst\s*\(`)
	goConstLineRe  = regexp.MustCompile(`(?m)^\s*(\w+)\s*(?:string\s*)?=\s*"([^"]*)"\s*$`)
)

// withGoConsts adds the string constants declared in a Go file (the facts
// may not carry them all).
func withGoConsts(text string, consts map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range consts {
		out[k] = v
	}
	add := func(k, v string) {
		if _, ok := out[k]; !ok {
			out[k] = v
		}
	}
	for _, m := range goConstRe.FindAllStringSubmatch(text, -1) {
		add(m[1], m[2])
	}
	for _, loc := range goConstBlockRe.FindAllStringIndex(text, -1) {
		end := matchClose(text, loc[1]-1)
		if end < 0 {
			continue
		}
		for _, m := range goConstLineRe.FindAllStringSubmatch(text[loc[1]:end], -1) {
			add(m[1], m[2])
		}
	}
	return out
}

// collectMongoose records the Mongoose models of a file (model name and the
// variable holding it → collection) so that files requiring the model, without
// importing mongoose, resolve their operations.
func (x *extractor) collectMongoose(s *src) {
	if !strings.Contains(s.Text, "mongoose") {
		return
	}
	if x.mongoModels == nil {
		x.mongoModels = map[string]string{}
	}
	for _, m := range mongooseModelRe.FindAllStringSubmatch(s.Text, -1) {
		coll := plural(strings.ToLower(m[1]))
		if m[3] != "" {
			coll = m[3]
		}
		x.mongoModels[m[1]] = coll
	}
}

// usesMongoModel tells whether a JS/TS file calls a known Mongoose model.
func (x *extractor) usesMongoModel(ext, text string) bool {
	if len(x.mongoModels) == 0 || !strings.Contains(".js .ts .mjs .cjs .tsx", ext) {
		return false
	}
	for name := range x.mongoModels {
		if regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\.\w+\(`).MatchString(text) {
			return true
		}
	}
	return false
}
