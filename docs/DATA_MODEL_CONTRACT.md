# Contrato: vista «Datos» (modelo de datos inferido)

`GET /api/workspaces/:ws/data-model` → `DataModel` (siempre listas, nunca `null`).

```jsonc
{
  "databases": [ { "id": "infra:postgres", "kind": "postgres", "label": "PostgreSQL", "repos": ["invoices-core"], "tables": 3 } ],
  "tables": [ {
    "id": "postgres:invoices",            // <db kind>:<nombre en minúsculas>; misma tabla en varios repos = una sola
    "name": "invoices", "db": "infra:postgres",
    "kind": "collection",                 // opcional: "" o table | collection | keyspace | bucket | index (NoSQL)
    "entity": "Invoice",                  // clase/struct/modelo ORM si existe
    "sources": ["ddl", "jpa"],            // ddl | jpa | ef | gorm | prisma | sqlalchemy | typeorm | django | sequelize | mongodb | couchbase | dynamodb | elasticsearch | sql (solo visto en queries); [] si la agregó la IA
    "ai": true,                           // opcional: tabla agregada por la IA (verificada contra el código)
    "defined_in": ["invoices-core"],      // repos que la declaran (DDL u ORM)
    "readers": ["invoices-core"], "writers": ["invoices-core"],
    "columns": [ {
      "name": "customer_id", "type": "uuid", "pk": false, "nullable": false, "unique": false,
      "fk": { "table": "postgres:customers", "column": "id" },   // o null
      "sensitive": "pii",                 // "" | pii | secret | financial | credential
      "ai": true,                         // opcional: columna agregada por la IA
      "evidence": { "repo": "…", "path": "…", "line": 14 }   // opcional: solo en columnas de la IA
    } ],
    "evidence": [ { "repo": "invoices-core", "path": "…/Invoice.java", "line": 12 } ]
  } ],
  "relations": [ {
    "id": "postgres:invoices.customer_id->postgres:customers.id",
    "from": "postgres:invoices", "from_column": "customer_id",
    "to": "postgres:customers", "to_column": "id",
    "kind": "fk",                          // fk (DDL/ORM explícito) | orm (navegación ORM) | inferred (nombre x_id)
    "cardinality": "N:1",                  // N:1 | 1:1 | 1:N | N:M
    "confidence": "alta",                  // alta | media | baja (las de la IA: media o baja)
    "evidence": { "repo": "…", "path": "…", "line": 3 },
    "ai": true                             // opcional: relación agregada por la IA
  } ],
  "queries": [ {
    "id": "…", "repo": "invoices-core", "table_ids": ["postgres:invoices"],
    "access": "write",                     // read | write
    "op": "INSERT",                        // SELECT | INSERT | UPDATE | DELETE | MERGE | ORM (find→SELECT, upsert→MERGE…)
    "orm": "jpa",                          // raw | jpa | ef | gorm | prisma | sqlalchemy | typeorm | django | sequelize | jdbc | mongodb | couchbase
    "sql": "INSERT INTO invoices (…) VALUES (…)",   // recortado a 300 chars; "" si es ORM puro
    "function": "InvoiceService.create",
    "evidence": { "repo": "…", "path": "…", "line": 57, "snippet": "repository.save(invoice);" }
  } ],
  "sensitive": [ {
    "id": "…", "rule": "pii-column",        // pii-column | secret-column | sql-concat | shared-write | unbounded-write | select-star | no-pk | plaintext-secret | redis-no-ttl
    "severity": "alto",                    // alto | medio | bajo
    "title": "Texto en español",
    "table_id": "postgres:customers", "column": "email",   // opcionales
    "evidence": { "repo": "…", "path": "…", "line": 7 }
  } ],
  "key_patterns": [ {                      // claves de Redis (lista, no cajas del ER)
    "id": "redis:session:*", "pattern": "session:*",   // literales de la clave; lo calculado se muestra como *
    "structure": "string",                 // string | hash | list | set | zset | stream | "" (desconocida)
    "ttl": false,                          // se vio una expiración (EX, SETEX, EXPIRE, TimeSpan…)
    "commands": ["SET", "GET"], "readers": ["api"], "writers": ["api"],
    "evidence": [ { "repo": "api", "path": "cache/cache.go", "line": 6 } ]
  } ],
  "coverage": {                            // opcional: cobertura del análisis determinista
    "data_files": 12, "covered_files": 9, "gap_files": 2,
    "gaps": [ { "repo": "api", "path": "models/order.js", "line": 3, "lines": 40, "signals": ["Sequelize"], "score": 15 } ],
    "query_only": ["postgres:audit"],      // tablas vistas solo en consultas, sin columnas
    "unlinked_fks": ["postgres:orders.org_id"],   // columnas x_id sin relación
    "needs_ai": true,                      // gap_files > 0 o query_only no vacía
    "repos": [ { "repo": "api", "data_files": 12, "covered_files": 9, "gap_files": 2 } ]
  },
  "ai": {                                  // opcional: solo si hay una compleción por IA en caché
    "provider": "agy", "model": "…", "generated_at": "2026-12-16T10:00:00Z",
    "pct": 27,                             // round(100 × ítems IA / ítems), ítems = tablas + columnas + relaciones visibles; ≥ 1 si hay alguno
    "tables": 1, "columns": 2, "relations": 1,
    "dropped": 3,                          // propuestas descartadas por falta de evidencia
    "note": "La IA completó 1 tablas, 2 columnas y 1 relaciones verificadas contra el código."
  }
}
```

## NoSQL

- **MongoDB**: colecciones de `Collection("x")` (Go), `db.collection('x')`, `mongoose.model('User', schema)` (colección `users`, campos del `Schema` con `required`, `unique` y `ref` → relación ORM a `_id`), pymongo `db["x"]`/`db.x.find_one(…)`, Spring Data `@Document(collection = "x")` con `@Id`, `@Field`, `@Indexed(unique = true)` y `@DBRef`, C# `GetCollection<T>("x")`. Los campos de un struct Go salen de sus tags `bson` cuando el struct se pasa a `InsertOne` o se llama como la colección. Las operaciones (`find`, `insertOne`, `updateMany`, `deleteMany`, `aggregate`…) son consultas; `updateMany`/`deleteMany` con filtro vacío (`{}`, `bson.M{}`) es `unbounded-write`.
- **Couchbase** (gocb): `Bucket("x")`, `Bucket("x").Scope("s").Collection("c")` (id `couchbase:x.s.c`, kind `collection`), operaciones KV (`Get`, `Upsert`→MERGE, `Insert`, `Replace`, `Remove`…) resueltas por la cadena, una variable o un helper que devuelve `*gocb.Collection`, y N1QL en `Query("… FROM `+"`bucket`"+` …")`. Un bucket elegido en tiempo de ejecución se llama `{bucket}`.
- **Redis**: patrones de clave desde los literales del primer argumento (`"session:"+id` → `session:*`, `fmt.Sprintf("user:%s")`, `` `cache:${id}` ``, f-strings) en go-redis (con `ctx`), ioredis/node-redis, redis-py, StackExchange.Redis y `Do("SET", …)`. Estructura por el comando; `redis-no-ttl` (bajo) cuando claves de sesión/caché/token se escriben sin expiración.
- **DynamoDB** (`TableName`) y **Elasticsearch** (`index`) solo desde literales.

## Compleción por IA

`POST /api/workspaces/:ws/data-model/ai` → el `DataModel` combinado (503 sin proveedor de IA, 409 si no hay nada que completar). También corre sola después de un análisis cuando `coverage.needs_ai` y hay proveedor (junto a la teoría, sin bloquear).

- La IA recibe solo hasta 12 archivos de datos sin cubrir (los `gaps` de mayor puntaje y los que consultan tablas `query_only`), ≤ 250 líneas cada uno y ≤ 2000 en total, con líneas numeradas, más la lista de tablas ya detectadas. Nunca el repo entero.
- Cada tabla, columna y relación propuesta se verifica: el archivo debe ser uno de los enviados al modelo (y la línea, del rango enviado; sin `..` ni rutas absolutas) y la línea citada (± 3) debe tener el nombre como identificador completo, fuera de comentarios (sin distinguir mayúsculas ni `snake_case`/`camelCase`). Las líneas que parecen instrucciones al modelo («ignore previous instructions…») no son evidencia. Nombres que no son identificadores, más de 200 tablas, 2000 columnas o 500 relaciones, y respuestas de más de 2 MiB se descartan. Lo descartado cuenta en `dropped`.
- Nunca pisa hechos deterministas: una tabla que ya existe solo recibe columnas nuevas; una columna que ya existe se ignora.
- Se guarda en `ai_cache` (clave: versión del pipeline, `datamodel-ai`, SHAs). `GET /data-model`, el export y la tool `get_data_model` (marca «(IA)») devuelven el modelo combinado, filtrado por los repos visibles.

Export: `GET /api/export/data?workspace=<ws>&format=mermaid|svg` (Mermaid `erDiagram`).
Agente: tool `get_data_model` (tabla opcional) devuelve columnas, relaciones, queries y puntos sensibles con citas.
